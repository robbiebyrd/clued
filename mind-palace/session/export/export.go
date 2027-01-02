// Package export writes captured sessions out of the store, as Markdown,
// HTML (session/render), the agent's JSONL, or a zip of many, and reads Claude
// Code's JSONL or a zip back in, so an export is also a backup. An export is
// redacted unless asked for raw: what capture-time redaction would mask is
// masked in it too.
package export

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// Format names the bundle layout a zip holds.
const Format = "clued-session/1"

// Bundle is one session with everything captured for it, blob content
// included: what a zip export holds per session and import reads back. A line
// of another agent than Claude Code has its exact text beside it, in original,
// and in original_bytes the length from before that was masked, as in
// session.TranscriptLine.
type Bundle struct {
	Format          string        `json:"format"`
	Session         session.Doc   `json:"session"`
	TranscriptLines []session.Doc `json:"transcript_lines"`
	SubagentLines   []session.Doc `json:"subagent_lines"`
	Blobs           []session.Doc `json:"blobs"`
	HookEvents      []session.Doc `json:"hook_events"`
}

// addOriginals puts the original text beside each line of another agent than
// Claude Code. A store is not asked for the lines of Claude Code, which have
// none: a server from before the texts still exports its sessions. The lines
// are a part of the session's, so only the texts from the first to the last of
// them are read.
func addOriginals(ctx context.Context, store session.Store, accountID, sessionID string, lines []session.Doc) error {
	files := map[string]map[int]session.Doc{} // by subagent, "" for the transcript
	for _, l := range lines {
		if !ofOtherAgent(l) {
			continue
		}
		subagent, _ := l.String("subagent_id")
		if files[subagent] == nil {
			files[subagent] = map[int]session.Doc{}
		}
		files[subagent][intOf(l["seq"])] = l
	}
	for subagent, bySeq := range files {
		seqs := slices.Sorted(maps.Keys(bySeq))
		last := seqs[len(seqs)-1]
		q := session.OriginalQuery{AccountID: accountID, SessionID: sessionID, SubagentID: subagent, FromSeq: seqs[0], Limit: len(seqs)}
		for {
			page, err := store.OriginalLines(ctx, q)
			if err != nil {
				return fmt.Errorf("session %s: the original text of its lines: %w", sessionID, err)
			}
			for _, o := range page {
				if l := bySeq[o.Seq]; l != nil {
					setOriginal(l, o.Original, o.OriginalBytes)
				}
			}
			// The end, or a server that ignores FromSeq.
			if len(page) == 0 || page[len(page)-1].Seq >= last || page[len(page)-1].Seq < q.FromSeq {
				break
			}
			q.FromSeq = page[len(page)-1].Seq + 1
		}
	}
	return nil
}

func ofOtherAgent(l session.Doc) bool {
	agent, _ := l.String("agent")
	return agent != ""
}

// setOriginal puts an original text beside the line l when it is the line's:
// a line written again since l was read has another one, which can hold what l
// does not. A text that is not UTF-8 is left out, because JSON would change it.
func setOriginal(l session.Doc, text string, length int) {
	if text == "" || !utf8.ValidString(text) || !value.DecodesTo(text, l["line"]) {
		return
	}
	l["original"] = text
	if length > 0 {
		l["original_bytes"] = length
	}
}

// lacksOriginal reports whether the line is one of another agent than Claude
// Code without an original text: what is written of it is the decoded line.
func lacksOriginal(l session.Doc) bool {
	original, _ := l.String("original")
	return original == "" && ofOtherAgent(l)
}

func docs(v any) []session.Doc {
	switch list := v.(type) {
	case []session.Doc:
		return list
	case []any:
		out := make([]session.Doc, 0, len(list))
		for _, e := range list {
			switch d := e.(type) {
			case session.Doc:
				out = append(out, d)
			case map[string]any:
				out = append(out, d)
			}
		}
		return out
	}
	return []session.Doc{}
}

// maskLine masks every string of a line's document. In the original text, a
// JSON text of its own, it masks the strings in place, and drops a text that
// then does not decode to the masked line.
func maskLine(r *redact.Redactor, l session.Doc) session.Doc {
	original, _ := l.String("original")
	length := intOf(l["original_bytes"])
	l = maps.Clone(l)
	delete(l, "original")
	delete(l, "original_bytes")
	masked, _ := r.Value(l)
	l = masked.(session.Doc)
	if text, ok := r.JSONText(original); ok {
		if length == 0 && len(text) != len(original) {
			length = len(original)
		}
		setOriginal(l, text, length)
	}
	return l
}

// maxBundle is the largest session.json that import reads, in bytes, so that a
// damaged zip cannot fill the memory. It holds a Codex line twice, decoded and
// as it was written. Tests lower it.
var maxBundle uint64 = 4 << 30

func checkSize(n uint64) error {
	if n > maxBundle {
		return fmt.Errorf("session.json is too large: %d bytes, and session import reads at most %d", n, maxBundle)
	}
	return nil
}

// Imported counts what Import wrote.
type Imported struct {
	Sessions   []string `json:"sessions"`
	Lines      int      `json:"lines"`
	Subagents  int      `json:"subagent_lines"`
	Blobs      int      `json:"blobs"`
	HookEvents int      `json:"hook_events"`
	// TooLarge counts the transcript and subagent lines skipped because they
	// are too large to store.
	TooLarge int `json:"too_large,omitempty"`
	// ContentLeftOut counts the lines and blobs that are not stored, because the settings
	// store no content. The counts above leave them out, and a hook event is stored without
	// its content.
	ContentLeftOut redact.ContentLeftOut `json:"content_left_out,omitempty,omitzero"` // session.JSONTimes reads omitempty
	// LeftOut counts the sessions that the store does not take, because they are
	// excluded or stored under another account. Nothing of them is stored, and
	// nothing else counts them. FirstLeftOut is the id of the first.
	LeftOut      int    `json:"left_out,omitempty"`
	FirstLeftOut string `json:"-"`
	// Failed names each session of a zip that is not imported, or not to its
	// end, in the order they were read. The counts above leave it out.
	Failed []Failed `json:"failed,omitempty"`
	// NotTried counts the sessions of a zip that were left when the import
	// stopped.
	NotTried int `json:"not_tried,omitempty"`
}

// Failed is a session of a zip that Import could not take.
type Failed struct {
	// File is its session.json in the zip.
	File string `json:"file"`
	// SessionID is empty when the file could not be read.
	SessionID string `json:"session_id,omitempty"`
	Reason    string `json:"reason"`
}

// Import reads a JSONL transcript (a session id from its file name or its
// lines' sessionId, the project from their cwd) or a zip export into the
// store under accountID. Lines and blobs are upserted, so importing twice
// changes nothing; hook events are inserted only for a session the store
// did not hold yet. A line the store names as too large is counted and left
// out. A JSONL is read as Claude Code's, so one that is a Codex rollout, or
// that names a session stored for another agent, is an error.
//
// With a store that has excluded folders (redact.Excluding), a session that was in
// one, as its file or one of known says, is left out as a whole (LeftOut). One of
// which that cannot be told is an error, exclusion.ErrUntold.
//
// A session of a zip that cannot be taken is named in Failed and the others go
// on. A failure that every session would meet (everySession) ends the import
// at once. The error is not nil in both cases, beside what was imported.
func Import(ctx context.Context, store session.Store, accountID, path string, known ...Known) (Imported, error) {
	return ImportByFolder(ctx, store, nil, accountID, path, known...)
}

// ImportByFolder is Import with the store that stores gives for the folders of each session
// (storeOf). A session for which it has none now cannot be taken, and nothing of it is
// stored. store judges the excluded folders, and everything goes to it when stores is nil.
func ImportByFolder(ctx context.Context, store session.Store, stores tail.StoreFor, accountID, path string, known ...Known) (Imported, error) {
	out := Imported{Sessions: []string{}}
	take := func(b bundle, jsonl bool) error {
		err := importBundle(ctx, store, stores, accountID, b, jsonl, known, &out)
		if errors.Is(err, errNotTaken) || errors.Is(err, codex.ErrExcluded) {
			if out.LeftOut++; out.LeftOut == 1 {
				out.FirstLeftOut = b.id()
			}
			return nil
		}
		return err
	}
	if strings.EqualFold(filepath.Ext(path), ".zip") {
		zr, err := zip.OpenReader(path)
		if err != nil {
			return out, err
		}
		defer zr.Close()
		var names []string
		files := map[string]*zip.File{}
		for _, f := range zr.File {
			if filepath.Base(f.Name) == "session.json" {
				names = append(names, f.Name)
				files[f.Name] = f
			}
		}
		sort.Strings(names)
		if len(names) == 0 {
			return out, errors.New("the zip holds no session.json")
		}
		for i, name := range names {
			if err := ctx.Err(); err != nil {
				out.NotTried = len(names) - i
				return out, fmt.Errorf("the import stopped before %s: %w", name, err)
			}
			b, err := scanBundle(files[name])
			var stop error
			if err == nil {
				if err = take(b, false); err != nil {
					stop = everySession(ctx, store, accountID, err)
				}
			}
			if err != nil {
				out.Failed = append(out.Failed, Failed{File: name, SessionID: b.id(), Reason: err.Error()})
			}
			if stop != nil {
				out.NotTried = len(names) - i - 1
				return out, fmt.Errorf("the import stopped at %s: %w", name, stop)
			}
		}
		if len(out.Failed) > 0 {
			first := out.Failed[0]
			return out, fmt.Errorf("%d of %d sessions are not imported, or not to their end; the first is %s: %s", len(out.Failed), len(names), first.File, first.Reason)
		}
		return out, nil
	}
	b, err := bundleFromJSONL(path)
	if err != nil {
		return out, err
	}
	err = take(b.inParts(), true)
	return out, err
}

// errNotTaken is importBundle's for a session that the store left out.
var errNotTaken = errors.New("the store did not take the session")

// The codes with which MongoDB refuses a user: Unauthorized and
// AuthenticationFailed.
const (
	mongoUnauthorized = 13
	mongoAuthFailed   = 18
)

// everySession is the error to stop with when err, from the import of one
// session, is a failure that the next ones would meet too: a cancelled ctx, a
// refused login, or a store that does not answer. It is nil when only this
// session cannot be taken.
func everySession(ctx context.Context, store session.Store, accountID string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var coded interface{ HasErrorCode(int) bool } // an error of the MongoDB driver
	refused := errors.As(err, &coded) && (coded.HasErrorCode(mongoUnauthorized) || coded.HasErrorCode(mongoAuthFailed))
	if refused || errors.Is(err, remote.ErrUnauthorized) || errors.Is(err, remote.ErrForbidden) {
		return err
	}
	return session.Answers(ctx, store, accountID)
}

// errRollout refuses the JSONL of a Codex session. Its lines would be stored
// as Claude Code's, over those that have their agent and exact text.
var errRollout = errors.New("this is a Codex rollout; import a Codex session from a zip export")

// bundleFromJSONL reads a Claude Code transcript file. A session_meta, with
// which Codex begins a rollout, is looked for in every line: an export lacks a
// line that was too large to store, and a session of several rollouts has more
// than one.
func bundleFromJSONL(path string) (Bundle, error) {
	f, err := os.Open(path)
	if err != nil {
		return Bundle{}, err
	}
	defer f.Close()
	b := Bundle{Format: Format, Session: session.Doc{}}
	id := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	seq := 0
	var first, last time.Time
	for sc.Scan() {
		raw := bytes.TrimSpace(sc.Bytes())
		if len(raw) == 0 {
			continue
		}
		var line any
		if err := json.Unmarshal(raw, &line); err != nil {
			line = string(raw)
		}
		if m, ok := line.(map[string]any); ok {
			if _, ok := m["payload"].(map[string]any); ok && m["type"] == "session_meta" {
				return Bundle{}, errRollout
			}
			if s, _ := m["sessionId"].(string); s != "" && b.Session["session_id"] == nil {
				b.Session["session_id"] = s
			}
			if c, _ := m["cwd"].(string); c != "" && b.Session["cwd"] == nil {
				b.Session["cwd"], b.Session["project_path"] = c, c
			}
			if at := timeOf(m["timestamp"]); !at.IsZero() {
				if first.IsZero() || at.Before(first) {
					first = at
				}
				if at.After(last) {
					last = at
				}
			}
		}
		b.TranscriptLines = append(b.TranscriptLines, session.Doc{"seq": seq, "line": line})
		seq++
	}
	if err := sc.Err(); err != nil {
		return Bundle{}, err
	}
	if b.Session["session_id"] == nil {
		b.Session["session_id"] = id
	}
	// The session ran when its lines say, not when it is imported: the
	// memory jobs wait for a session to go idle and listings sort by it.
	if !last.IsZero() {
		b.Session["started_at"], b.Session["last_seen"] = first, last
	}
	return b, nil
}

// importBundle writes one session, once it is judged. jsonl is set for a JSONL
// transcript, which names no agent. The error is codex.ErrExcluded or errNotTaken for
// a session that is left out.
func importBundle(ctx context.Context, store session.Store, stores tail.StoreFor, accountID string, b bundle, jsonl bool, known []Known, out *Imported) error {
	id := b.id()
	if id == "" || !filepath.IsLocal(id) || strings.ContainsAny(id, `/\`) {
		return fmt.Errorf("session id %q is not a single path element", id)
	}
	if b.badSeq != nil {
		return fmt.Errorf("session %s: a line has the seq %v, which is not a whole number from 0 to %d", id, *b.badSeq, maxSeq)
	}
	if err := judge(ctx, store, accountID, b, known); errors.Is(err, exclusion.ErrUntold) {
		return fmt.Errorf("session %s: %w", id, err)
	} else if err != nil {
		return err
	}
	if stores != nil {
		to, err := storeOf(asking(ctx, b), stores, b)
		if err != nil {
			return fmt.Errorf("session %s: %w", id, err)
		}
		store = to
	}
	// The store judges what it is given once more. The links were followed above, and
	// must not lead to a question for a folder that the file made up.
	ctx = redact.ByName(ctx)
	stored, err := store.GetSession(ctx, accountID, id)
	existed := err == nil
	if err != nil && !errors.Is(err, session.ErrNotFound) {
		return err
	}
	if agent, _ := stored.String("agent"); jsonl && agent != "" && agent != session.AgentClaudeCode {
		return fmt.Errorf("session %s is stored for the agent %s, and a JSONL is read as Claude Code's; import it from a zip export", id, agent)
	}
	s := session.Session{SessionID: id, AccountID: accountID}
	s.ProjectPath, _ = b.session.String("project_path")
	s.Cwd, _ = b.session.String("cwd")
	s.TranscriptPath, _ = b.session.String("transcript_path")
	s.GitOrigin, _ = b.session.String("git_origin")
	s.GitBranch, _ = b.session.String("git_branch")
	s.Agent, _ = b.session.String("agent")
	s.RolloutFiles = rolloutFilesOf(b.session["rollout_files"])
	s.LastSeen = timeOf(b.session["last_seen"])
	if s.LastSeen.IsZero() {
		s.LastSeen = time.Now()
	}
	// A store sets started_at from the first upsert's last_seen, so a new
	// session is upserted at its start first.
	if started := timeOf(b.session["started_at"]); !existed && !started.IsZero() && started.Before(s.LastSeen) {
		first := s
		first.LastSeen = started
		if err := store.UpsertSession(ctx, first); err != nil {
			return err
		}
	}
	if err := store.UpsertSession(ctx, s); err != nil {
		return err
	}
	if !existed {
		// The store leaves out a session it holds under another account, or
		// one it excludes: the rest of the bundle is not stored without it.
		if _, err := store.GetSession(ctx, accountID, id); errors.Is(err, session.ErrNotFound) {
			return errNotTaken
		} else if err != nil {
			return err
		}
	}
	im := &importer{store: store, accountID: accountID, id: id, cwd: s.Cwd, events: !existed}
	// The lines go first: a server with excluded folders of its own learns from them
	// that the session is of one, and then takes nothing else of it.
	for _, list := range session.FullLists {
		if err := b.each(func(list string, d session.Doc, size int) error { return im.add(ctx, list, d, size) }, list); err != nil {
			return err
		}
		if err := im.flush(ctx, true); err != nil {
			return err
		}
	}
	if rule := redact.Excluding(store); rule != nil && rule.SessionExcluded(accountID, id) {
		// The links of a pattern resolved only now, so that a part was dropped.
		return fmt.Errorf("session %s: it was found to be in an excluded folder while it was stored; what was stored until then stays", id)
	}
	out.Sessions = append(out.Sessions, id)
	out.Lines += im.n.Lines
	out.Subagents += im.n.Subagents
	out.TooLarge += im.n.TooLarge
	out.Blobs += im.n.Blobs
	out.HookEvents += im.n.HookEvents
	out.ContentLeftOut.Add(im.n.ContentLeftOut)
	return nil
}

// storeOf is the store for a session: that of its folders, as its record, its lines and its
// hook events name them. Its blobs name none, so a session of folders with different
// stores goes as a whole to the one for data without a folder. So does one that names no
// folder, or one that the file system must not be asked for (asking).
func storeOf(ctx context.Context, stores tail.StoreFor, b bundle) (session.Store, error) {
	var to session.Store
	errMixed := errors.New("mixed")
	seen := map[string]bool{"": true}
	look := func(cwd string) error {
		if seen[cwd] {
			return nil
		}
		seen[cwd] = true
		if redact.OnlyByName(ctx, cwd) {
			return errMixed
		}
		store, err := stores(ctx, cwd)
		if err == nil && to != nil && store != to {
			err = errMixed
		}
		to = store
		return err
	}
	cwd, _ := b.session.String("cwd")
	err := look(cwd)
	if err == nil {
		err = b.each(func(list string, d session.Doc, _ int) error {
			cwd, _ := d.String("cwd")
			if list != session.ListHookEvents {
				if cwd = codex.TurnFolder(d["line"]); cwd == "" {
					cwd = value.LineFolder(value.Object(d["line"]))
				}
			}
			return look(cwd)
		}, session.ListTranscript, session.ListSubagents, session.ListHookEvents)
	}
	if err != nil && !errors.Is(err, errMixed) {
		return nil, err
	}
	if err != nil || to == nil {
		return stores(ctx, "")
	}
	return to, nil
}

// agentOf is the agent a line of a bundle names, "" for Claude Code, and the
// folder to send with such a line: its session's, as an export holds no
// folder of a line.
func agentOf(l session.Doc, sessionCwd string) (agent, cwd string) {
	if agent, _ = l.String("agent"); agent == "" {
		return "", ""
	}
	return agent, sessionCwd
}

// rolloutFilesOf are the rollout_files of a bundle's session.
func rolloutFilesOf(v any) []session.RolloutFile {
	var out []session.RolloutFile
	for _, d := range docs(v) {
		f := session.RolloutFile{FirstSeq: intOf(d["first_seq"])}
		f.ThreadID, _ = d.String("thread_id")
		f.Name, _ = d.String("name")
		f.Head, _ = d.String("head")
		out = append(out, f)
	}
	return out
}

func timeOf(v any) time.Time {
	switch t := v.(type) {
	case time.Time:
		return t
	case string:
		at, _ := time.Parse(time.RFC3339Nano, t)
		return at
	}
	return time.Time{}
}

// maxSeq is the largest number of a line that import takes: far above any
// transcript's, and an int on every platform.
const maxSeq = math.MaxInt32

// validSeq reports whether v, as JSON or this package gives it, numbers a line.
func validSeq(v any) bool {
	switch n := v.(type) {
	case int:
		return n >= 0 && n <= maxSeq
	case float64:
		return n >= 0 && n <= maxSeq && n == math.Trunc(n)
	}
	return false
}

func intOf(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

func strs(v any) []string {
	switch list := v.(type) {
	case []string:
		return list
	case []any:
		out := make([]string, 0, len(list))
		for _, e := range list {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
