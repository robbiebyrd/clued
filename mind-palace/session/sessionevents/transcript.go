package sessionevents

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

const (
	typeLinesAppended   = "cloud.clued.transcript.lines_appended"
	typeSubagentAppends = "cloud.clued.transcript.subagent_lines_appended"
	typeBlobStored      = "cloud.clued.transcript.blob_stored"

	// defaultCoalesceWindow is how long the lines of a session wait for
	// more before they are published as one event.
	defaultCoalesceWindow = 250 * time.Millisecond
	// maxBatchLines is the lines one lines_appended event covers.
	maxBatchLines = 50
	// maxBatchExcerpts is the budget of the excerpts one event lists, in
	// encoded bytes; the lines past it are counted, not listed.
	maxBatchExcerpts = 8 << 10
	// maxLineExcerpt is the characters of one line's text that an event
	// carries.
	maxLineExcerpt = 512
	// maxPendingSessions bounds the sessions with a pending batch; past it
	// the oldest batch is published at once.
	maxPendingSessions = 4096
)

// transcriptFetch tells a consumer where to read the whole lines of a batch.
func transcriptFetch(sessionID string, from, to int) *events.Fetch {
	return &events.Fetch{
		REST: "POST /api/v1/session/transcript-lines/query",
		MCP: &events.FetchMCP{Tool: "get_lines", Args: map[string]any{
			"session_id": sessionID, "from_seq": from, "to_seq": to,
		}},
	}
}

// lineExcerpt is one line of a batch as it is published.
type lineExcerpt struct {
	Seq     int    `json:"seq"`
	Type    string `json:"type"`
	Excerpt string `json:"excerpt"`
}

// batch is the lines of one session waiting to be published.
type batch struct {
	key      fifoKey
	order    int64 // creation order, for the bound
	at       time.Time
	fromSeq  int
	toSeq    int
	count    int
	lines    []lineExcerpt
	bytes    int
	trunc    bool
	firstOf  int64 // the call that started the batch
	stopWait func() bool
}

// transcriptState is the coalescing state; it has its own mutex.
type transcriptState struct {
	mu      sync.Mutex
	pending map[fifoKey]*batch
	order   int64
	calls   atomic.Int64
	closed  bool
	// max bounds pending (maxPendingSessions; tests lower it).
	max int
}

// capturedLine is a line read before the inner call.
type capturedLine struct {
	account, session string
	lineExcerpt
}

// excerptText is the text a transcript line of the agent says, for its
// excerpt: that of its message, copies of one included, with the thoughts,
// calls and results in it. A line without one says what the raw line has as
// its own text.
func excerptText(agent string, seq int, line map[string]any) string {
	var parts []string
	add := func(s string) {
		if s != "" {
			parts = append(parts, s)
		}
	}
	r := agentline.Decode(agent, seq, line)
	if typ, _, _ := strings.Cut(r.Native, ":"); r.Agent != session.AgentClaudeCode || typ != record.SourceSystem {
		for _, e := range r.Events {
			if e.Step != nil {
				addStep(add, r.Agent, e.Step)
			}
			if e.Action != nil {
				addAction(add, r.Agent, e.Action)
			}
		}
	}
	for _, k := range []string{"content", "text", "summary", "raw"} {
		if len(parts) > 0 {
			break
		}
		addRaw(add, line[k])
	}
	text := strings.Join(parts, " ")
	if r.Agent != session.AgentClaudeCode {
		text = agentline.WithoutPictures(text)
	}
	return text
}

// addRaw adds the texts of content no record has read: a text, or blocks with
// a text, a thought, a call or content of their own.
func addRaw(add func(string), content any) {
	if text, ok := content.(string); ok {
		add(text)
	}
	blocks, _ := content.([]any)
	for _, item := range blocks {
		b, ok := item.(map[string]any)
		if !ok {
			continue
		}
		for _, k := range []string{"text", "thinking"} {
			if text, ok := b[k].(string); ok {
				add(text)
			}
		}
		if name, ok := b["name"].(string); ok {
			in, _ := json.Marshal(b["input"])
			add(name + " " + string(in))
		}
		addRaw(add, b["content"])
	}
}

func addStep(add func(string), agent string, s *record.Step) {
	calls := s.Actions // one for each action part, in the same order
	for _, p := range s.Content {
		switch {
		case p.Type == record.PartAction && len(calls) > 0:
			addAction(add, agent, &calls[0])
			calls = calls[1:]
		case p.Text != nil:
			add(*p.Text)
		case p.Reasoning != nil:
			add(p.Reasoning.Text)
		case p.Data != nil: // a block of a type no part is for
			addRaw(add, []any{p.Data})
		}
	}
	if s.Compaction != nil {
		add(s.Compaction.Summary)
	}
}

// addAction adds a call, its result, or both.
func addAction(add func(string), agent string, a *record.Action) {
	if a.Name != "" {
		text := a.Name
		if in := agentline.CallInput(agent, a); in != "" {
			text += " " + in
		}
		add(text)
	}
	for _, p := range a.Output {
		if p.Text != nil {
			add(*p.Text)
		} else if p.Data != nil {
			addRaw(add, []any{p.Data})
		}
	}
}

func lineMap(v any) map[string]any {
	switch m := v.(type) {
	case map[string]any:
		return m
	case session.Doc:
		return m
	case nil:
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return m
}

// captureLines reads what is published from the lines, before the inner
// call, so a store that keeps or changes them cannot affect the events.
func captureLines(lines []session.TranscriptLine) []capturedLine {
	out := make([]capturedLine, 0, len(lines))
	for _, l := range lines {
		if l.AccountID == "" || l.SessionID == "" {
			continue
		}
		m := lineMap(l.Line)
		typ, _ := m["type"].(string)
		out = append(out, capturedLine{
			account: l.AccountID, session: l.SessionID,
			lineExcerpt: lineExcerpt{
				Seq: l.Seq, Type: capRunes(typ, maxNameRunes),
				Excerpt: capRunes(excerptText(l.Agent, l.Seq, m), maxLineExcerpt),
			},
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

func (s *store) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	if replayed(ctx) {
		return s.Store.UpsertTranscriptLines(ctx, lines)
	}
	captured := captureLines(lines)
	if err := s.Store.UpsertTranscriptLines(ctx, lines); err != nil {
		return err
	}
	if len(captured) > 0 {
		s.addTranscript(captured)
	}
	return nil
}

// encodedLen is the bytes the excerpt takes in the encoded event.
func encodedLen(l lineExcerpt) int {
	raw, _ := json.Marshal(l)
	return len(raw)
}

// addTranscript adds the lines of one call to the pending batches.
func (s *store) addTranscript(lines []capturedLine) {
	call := s.tr.calls.Add(1)
	s.tr.mu.Lock()
	defer s.tr.mu.Unlock()
	if s.tr.closed {
		return
	}
	for _, l := range lines {
		key := fifoKey{l.account, l.session}
		b := s.tr.pending[key]
		size := encodedLen(l.lineExcerpt)
		if b != nil && b.firstOf != call && b.bytes+size > maxBatchExcerpts {
			// Another call's lines would not fit the budget: send what is
			// pending first.
			s.flushBatchLocked(b)
			b = nil
		}
		if b == nil {
			b = s.newBatchLocked(key, call)
		}
		if b.count == 0 || l.Seq < b.fromSeq {
			b.fromSeq = l.Seq
		}
		if l.Seq > b.toSeq || b.count == 0 {
			b.toSeq = l.Seq
		}
		b.count++
		if b.bytes+size <= maxBatchExcerpts {
			b.lines = append(b.lines, l.lineExcerpt)
			b.bytes += size
		} else {
			b.trunc = true
		}
		if b.count >= maxBatchLines {
			s.flushBatchLocked(b)
		}
	}
}

func (s *store) newBatchLocked(key fifoKey, call int64) *batch {
	if len(s.tr.pending) >= s.tr.max {
		var oldest *batch
		for _, p := range s.tr.pending {
			if oldest == nil || p.order < oldest.order {
				oldest = p
			}
		}
		s.flushBatchLocked(oldest)
	}
	s.tr.order++
	b := &batch{key: key, order: s.tr.order, at: s.opts.Now(), firstOf: call}
	s.tr.pending[key] = b
	b.stopWait = s.opts.AfterFunc(s.opts.CoalesceWindow, func() {
		s.tr.mu.Lock()
		defer s.tr.mu.Unlock()
		if s.tr.pending[key] == b {
			s.flushBatchLocked(b)
		}
	})
	return b
}

// flushBatchLocked publishes a batch and forgets it. During Close the store
// holds nothing, so the batch goes out at the project the cache knows, or
// at account scope, instead of waiting for a lookup Close cancels.
func (s *store) flushBatchLocked(b *batch) {
	delete(s.tr.pending, b.key)
	if b.stopWait != nil {
		b.stopWait()
	}
	if b.count == 0 {
		return
	}
	lines := b.lines
	if lines == nil {
		lines = []lineExcerpt{}
	}
	h := held{
		typ: typeLinesAppended, at: b.at,
		data: map[string]any{
			"session_id": b.key.session, "from_seq": b.fromSeq, "to_seq": b.toSeq,
			"count": b.count, "lines": lines, "truncated": b.trunc,
		},
		preview: map[string]any{
			"session_id": b.key.session, "from_seq": b.fromSeq, "to_seq": b.toSeq,
			"count": b.count, "truncated": true,
		},
		fetch: transcriptFetch(b.key.session, b.fromSeq, b.toSeq),
	}
	s.publishWith(b.key.account, b.key.session, h)
}

// flushTranscripts publishes every pending batch and refuses new ones.
func (s *store) flushTranscripts() {
	s.tr.mu.Lock()
	defer s.tr.mu.Unlock()
	s.tr.closed = true
	bs := make([]*batch, 0, len(s.tr.pending))
	for _, b := range s.tr.pending {
		bs = append(bs, b)
	}
	sort.Slice(bs, func(i, j int) bool { return bs[i].order < bs[j].order })
	for _, b := range bs {
		s.flushBatchLocked(b)
	}
}

func (s *store) UpsertSubagentLine(ctx context.Context, l session.SubagentLine) error {
	account, sessionID, sub, seq := l.AccountID, l.SessionID, l.SubagentID, l.Seq
	if err := s.Store.UpsertSubagentLine(ctx, l); err != nil || replayed(ctx) {
		return err
	}
	s.publishSubagentLine(account, sessionID, sub, seq)
	return nil
}

// UpsertSubagentLines publishes one event per line, as UpsertSubagentLine
// does, once the whole batch is stored.
func (s *store) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	type ref struct {
		account, session, sub string
		seq                   int
	}
	refs := make([]ref, len(lines))
	for i, l := range lines {
		refs[i] = ref{l.AccountID, l.SessionID, l.SubagentID, l.Seq}
	}
	if err := s.Store.UpsertSubagentLines(ctx, lines); err != nil || replayed(ctx) {
		return err
	}
	for _, r := range refs {
		s.publishSubagentLine(r.account, r.session, r.sub, r.seq)
	}
	return nil
}

func (s *store) publishSubagentLine(account, sessionID, sub string, seq int) {
	s.publish(account, sessionID, typeSubagentAppends, s.opts.Now(), map[string]any{
		"session_id": sessionID, "subagent_id": capRunes(sub, maxNameRunes), "seq": seq,
	})
}

func (s *store) UpsertBlob(ctx context.Context, b session.Blob) error {
	account, sessionID := b.AccountID, b.SessionID
	path := capRunes(b.BlobType+"/"+b.Name, 4*maxNameRunes)
	if err := s.Store.UpsertBlob(ctx, b); err != nil || replayed(ctx) {
		return err
	}
	s.publish(account, sessionID, typeBlobStored, s.opts.Now(), map[string]any{
		"session_id": sessionID, "path": path,
	})
	return nil
}
