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
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/render"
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

// ID is the bundle's session id.
func (b Bundle) ID() string {
	id, _ := b.Session.String("session_id")
	return id
}

// Load reads one of the account's sessions from the store.
func Load(ctx context.Context, store session.Store, accountID, sessionID string) (Bundle, error) {
	full, err := store.FullSession(ctx, accountID, sessionID, session.ListTranscript, session.ListSubagents, session.ListHookEvents)
	if err != nil {
		return Bundle{}, fmt.Errorf("session %s: %w", sessionID, err)
	}
	blobs, err := store.Blobs(ctx, accountID, sessionID)
	if err != nil {
		return Bundle{}, err
	}
	b := Bundle{Format: Format, Session: session.Doc{}, Blobs: blobs}
	for k, v := range full {
		switch k {
		case "transcript_lines":
			b.TranscriptLines = docs(v)
		case "subagent_lines":
			b.SubagentLines = docs(v)
		case "hook_events":
			b.HookEvents = docs(v)
		case "blobs", "_id":
		default:
			b.Session[k] = v
		}
	}
	for _, lines := range [][]session.Doc{b.TranscriptLines, b.SubagentLines} {
		if err := addOriginals(ctx, store, accountID, sessionID, lines); err != nil {
			return Bundle{}, err
		}
	}
	return b, nil
}

// addOriginals puts the original text beside each line of another agent than
// Claude Code. A store is not asked for the lines of Claude Code, which have
// none: a server from before the texts still exports its sessions.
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
		q := session.OriginalQuery{AccountID: accountID, SessionID: sessionID, SubagentID: subagent}
		for {
			page, err := store.OriginalLines(ctx, q)
			if err != nil {
				return fmt.Errorf("session %s: the original text of its lines: %w", sessionID, err)
			}
			if len(page) == 0 {
				break
			}
			for _, o := range page {
				if l := bySeq[o.Seq]; l != nil {
					setOriginal(l, o.Original, o.OriginalBytes)
				}
			}
			next := page[len(page)-1].Seq + 1
			if next <= q.FromSeq { // past the largest int, or a server that ignores FromSeq
				break
			}
			q.FromSeq = next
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

// withoutOriginal counts the lines of another agent than Claude Code that have
// no original text: what is written of them is the decoded line.
func withoutOriginal(lines []session.Doc) (n int) {
	for _, l := range lines {
		if original, _ := l.String("original"); original == "" && ofOtherAgent(l) {
			n++
		}
	}
	return n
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

// Redact masks the bundle with r: every string of every document, and the
// original text of a line in place.
func (b Bundle) Redact(r *redact.Redactor) Bundle {
	mask := func(list []session.Doc) []session.Doc {
		out := make([]session.Doc, len(list))
		for i, d := range list {
			masked, _ := r.Value(d)
			out[i] = masked.(session.Doc)
		}
		return out
	}
	masked, _ := r.Value(b.Session)
	b.Session = masked.(session.Doc)
	lines := func(list []session.Doc) []session.Doc {
		out := make([]session.Doc, len(list))
		for i, l := range list {
			out[i] = maskLine(r, l)
		}
		return out
	}
	b.TranscriptLines = lines(b.TranscriptLines)
	b.SubagentLines = lines(b.SubagentLines)
	b.HookEvents = mask(b.HookEvents)
	blobs := make([]session.Doc, len(b.Blobs))
	for i, d := range b.Blobs {
		if enc, _ := d.String("encoding"); enc == "base64" {
			blobs[i] = d
			continue
		}
		m, _ := r.Value(d)
		blobs[i] = m.(session.Doc)
	}
	b.Blobs = blobs
	return b
}

// Model is the bundle as session/render reads it, usage given.
func (b Bundle) Model(usage *render.Usage) render.Model {
	return render.Build(render.Input{Session: b.Session, Lines: b.TranscriptLines, Usage: usage})
}

// WriteJSONL writes the transcript as the agent did, one stored line per row,
// by seq: the original text of a line that has one, else the decoded line, HTML
// not escaped, as restore writes it. The lines of a session with several
// rollouts follow each other in one file.
func (b Bundle) WriteJSONL(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, l := range b.TranscriptLines {
		if original, _ := l.String("original"); original != "" {
			if _, err := io.WriteString(w, original+"\n"); err != nil {
				return err
			}
			continue
		}
		if err := enc.Encode(l["line"]); err != nil {
			return err
		}
	}
	return nil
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

// WriteZip writes the bundles into one zip: <id>/session.json (the bundle,
// what import reads), <id>/<id>.jsonl and <id>/<id>.md. models gives the
// rendered Markdown of each bundle, by id. A bundle that import would not read
// back is an error.
func WriteZip(w io.Writer, bundles []Bundle, models map[string]render.Model) error {
	zw := zip.NewWriter(w)
	for _, b := range bundles {
		id := b.ID()
		if !filepath.IsLocal(id) || strings.ContainsAny(id, `/\`) {
			return fmt.Errorf("session id %q is not a single path element", id)
		}
		raw, err := json.MarshalIndent(session.JSONTimes(b), "", "  ")
		if err != nil {
			return err
		}
		if err := checkSize(uint64(len(raw))); err != nil {
			return fmt.Errorf("session %s: %w", id, err)
		}
		var jsonl bytes.Buffer
		if err := b.WriteJSONL(&jsonl); err != nil {
			return err
		}
		for name, content := range map[string][]byte{
			id + "/session.json":     raw,
			id + "/" + id + ".jsonl": jsonl.Bytes(),
			id + "/" + id + ".md":    render.Markdown(models[id]),
		} {
			f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()})
			if err != nil {
				return err
			}
			if _, err := f.Write(content); err != nil {
				return err
			}
		}
	}
	return zw.Close()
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
// A session of a zip that cannot be taken is named in Failed and the others go
// on. A failure that every session would meet (everySession) ends the import
// at once. The error is not nil in both cases, beside what was imported.
func Import(ctx context.Context, store session.Store, accountID, path string) (Imported, error) {
	out := Imported{Sessions: []string{}}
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
			b, err := readBundle(files[name])
			var stop error
			if err == nil {
				if err = importBundle(ctx, store, accountID, b, false, &out); err != nil {
					stop = everySession(ctx, store, accountID, err)
				}
			}
			if err != nil {
				out.Failed = append(out.Failed, Failed{File: name, SessionID: b.ID(), Reason: err.Error()})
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
	return out, importBundle(ctx, store, accountID, b, true, &out)
}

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

// readBundle reads one session.json. Its size is checked in the header: the zip
// reader ends with an error at content that is longer than that.
func readBundle(f *zip.File) (Bundle, error) {
	if err := checkSize(f.UncompressedSize64); err != nil {
		return Bundle{}, err
	}
	rc, err := f.Open()
	if err != nil {
		return Bundle{}, err
	}
	defer rc.Close()
	var b Bundle
	if err := json.NewDecoder(rc).Decode(&b); err != nil {
		return Bundle{}, err
	}
	if b.Format != Format {
		return Bundle{}, fmt.Errorf("format %q is not %s", b.Format, Format)
	}
	return b, nil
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

// importBundle writes one session. jsonl is set for a JSONL transcript, which
// names no agent.
func importBundle(ctx context.Context, store session.Store, accountID string, b Bundle, jsonl bool, out *Imported) error {
	id := b.ID()
	if id == "" || !filepath.IsLocal(id) || strings.ContainsAny(id, `/\`) {
		return fmt.Errorf("session id %q is not a single path element", id)
	}
	for _, list := range [][]session.Doc{b.TranscriptLines, b.SubagentLines} {
		for _, l := range list {
			if !validSeq(l["seq"]) {
				return fmt.Errorf("session %s: a line has the seq %v, which is not a whole number from 0 to %d", id, l["seq"], maxSeq)
			}
		}
	}
	stored, err := store.GetSession(ctx, accountID, id)
	existed := err == nil
	if err != nil && !errors.Is(err, session.ErrNotFound) {
		return err
	}
	if agent, _ := stored.String("agent"); jsonl && agent != "" && agent != session.AgentClaudeCode {
		return fmt.Errorf("session %s is stored for the agent %s, and a JSONL is read as Claude Code's; import it from a zip export", id, agent)
	}
	s := session.Session{SessionID: id, AccountID: accountID}
	s.ProjectPath, _ = b.Session.String("project_path")
	s.Cwd, _ = b.Session.String("cwd")
	s.TranscriptPath, _ = b.Session.String("transcript_path")
	s.GitOrigin, _ = b.Session.String("git_origin")
	s.GitBranch, _ = b.Session.String("git_branch")
	s.Agent, _ = b.Session.String("agent")
	s.RolloutFiles = rolloutFilesOf(b.Session["rollout_files"])
	s.LastSeen = timeOf(b.Session["last_seen"])
	if s.LastSeen.IsZero() {
		s.LastSeen = time.Now()
	}
	// A store sets started_at from the first upsert's last_seen, so a new
	// session is upserted at its start first.
	if started := timeOf(b.Session["started_at"]); !existed && !started.IsZero() && started.Before(s.LastSeen) {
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
			return nil
		} else if err != nil {
			return err
		}
	}
	lines := make([]session.TranscriptLine, 0, len(b.TranscriptLines))
	for _, l := range b.TranscriptLines {
		agent, cwd := agentOf(l, s.Cwd)
		original, _ := l.String("original")
		lines = append(lines, session.TranscriptLine{SessionID: id, Seq: intOf(l["seq"]), Line: l["line"], AccountID: accountID, Redacted: strs(l["redacted"]), Agent: agent, Cwd: cwd,
			Original: original, OriginalBytes: intOf(l["original_bytes"])})
	}
	tooLarge, subagentTooLarge := 0, 0
	for _, batch := range linebatch.Split(lines) {
		refused, err := linebatch.Refused(store.UpsertTranscriptLines(ctx, batch))
		if err != nil {
			return err
		}
		tooLarge += len(refused)
	}
	for _, l := range b.SubagentLines {
		subagent, _ := l.String("subagent_id")
		agent, cwd := agentOf(l, s.Cwd)
		original, _ := l.String("original")
		refused, err := linebatch.Refused(store.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: id, SubagentID: subagent, Seq: intOf(l["seq"]), Line: l["line"], AccountID: accountID, Redacted: strs(l["redacted"]), Agent: agent, Cwd: cwd,
			Original: original, OriginalBytes: intOf(l["original_bytes"])}))
		if err != nil {
			return err
		}
		subagentTooLarge += len(refused)
	}
	for _, d := range b.Blobs {
		blob := session.Blob{SessionID: id, AccountID: accountID, Redacted: strs(d["redacted"])}
		blob.BlobType, _ = d.String("blob_type")
		blob.Name, _ = d.String("name")
		blob.Content, _ = d.String("content")
		blob.Encoding, _ = d.String("encoding")
		if err := store.UpsertBlob(ctx, blob); err != nil {
			return err
		}
	}
	hookEvents := 0
	if !existed {
		for _, ev := range b.HookEvents {
			doc := session.Doc{}
			for k, v := range ev {
				if k != "_id" && k != "enrichments" {
					doc[k] = v
				}
			}
			doc["session_id"], doc["account_id"] = id, accountID
			if at := timeOf(doc["created_at"]); !at.IsZero() {
				doc["created_at"] = at
			}
			if err := store.InsertHookEvent(ctx, doc); err != nil {
				return err
			}
			hookEvents++
		}
	}
	out.Sessions = append(out.Sessions, id)
	out.Lines += len(lines) - tooLarge
	out.Subagents += len(b.SubagentLines) - subagentTooLarge
	out.TooLarge += tooLarge + subagentTooLarge
	out.Blobs += len(b.Blobs)
	out.HookEvents += hookEvents
	return nil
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
