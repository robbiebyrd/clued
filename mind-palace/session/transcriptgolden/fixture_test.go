package transcriptgolden

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/backfill"
	"github.com/robbiebyrd/clued/mind-palace/session/enrich"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// The fixed facts of the synthetic session.
const (
	sessionID  = "golden-session"
	accountID  = "golden-account"
	project    = "/home/dev/shop"
	otherDir   = "/home/dev/other"
	projectDir = "-home-dev-shop" // project as Claude Code names its folder
	gitOrigin  = "git@github.com:example/shop.git"
	gitBranch  = "fix/coupon"
)

// storedAt stands for every time a store reads from its own clock (the
// created_at of lines and blobs); now is the clock of the query service.
var (
	storedAt = time.Date(2026, 1, 16, 9, 30, 0, 0, time.UTC)
	now      = storedAt.Add(time.Minute)
	host     = &session.HostInfo{Hostname: "golden-host", Username: "dev", UID: 1000, Platform: "linux", Arch: "x64"}
	discard  = slog.New(slog.NewTextHandler(io.Discard, nil))
)

func fixturePath(elem ...string) string {
	return filepath.Join(append([]string{"testdata", "session"}, elem...)...)
}

// rows are the non-blank lines of a JSONL file.
func rows(t testing.TB, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// lines are the session's transcript lines (line number i has seq i), as
// every capture path decodes them.
func lines(t testing.TB) []session.TranscriptLine {
	t.Helper()
	var out []session.TranscriptLine
	for i, text := range rows(t, fixturePath("main.jsonl")) {
		out = append(out, session.TranscriptLine{SessionID: sessionID, Seq: i, AccountID: accountID, Line: tail.DecodeLine(text)})
	}
	return out
}

// subagentLines are the lines of the session's one subagent.
func subagentLines(t testing.TB) []session.SubagentLine {
	t.Helper()
	var out []session.SubagentLine
	for i, text := range rows(t, fixturePath("subagents", "agent-review.jsonl")) {
		out = append(out, session.SubagentLine{SessionID: sessionID, SubagentID: "agent-review", Seq: i, AccountID: accountID, Line: tail.DecodeLine(text)})
	}
	return out
}

// label names a line in a golden: its uuid, which says what the line is for.
func label(line any) string {
	switch l := line.(type) {
	case map[string]any:
		if id, _ := l["uuid"].(string); id != "" {
			return id
		}
		if _, ok := l["raw"]; ok {
			return "raw-not-json"
		}
	case string:
		if strings.HasSuffix(l, "{") { // the text of the line that is not JSON
			return "raw-not-json"
		}
		return "bare-json-string"
	}
	return "unnamed-line"
}

// seeded is the session loaded into one store and enriched.
type seeded struct {
	store session.Store
	svc   *query.Service
	names []string // the label of each line, by seq
}

// name is the label of the line with that seq.
func (s *seeded) name(seq int) string {
	if seq < 0 || seq >= len(s.names) {
		return fmt.Sprintf("seq %d", seq)
	}
	return s.names[seq]
}

// seed loads the session as `session backfill` and the artifact mirror do,
// adds its hook events, and runs every transcript enricher over it.
func seed(t *testing.T, inner session.Store) *seeded {
	t.Helper()
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	st := agentstore.Wrap(linestore.Wrap(&fixedStore{Store: inner, at: storedAt}), adapters.Default())

	projects := t.TempDir()
	folder := filepath.Join(projects, projectDir)
	must(os.MkdirAll(folder, 0o700))
	main, err := os.ReadFile(fixturePath("main.jsonl"))
	must(err)
	must(os.WriteFile(filepath.Join(folder, sessionID+".jsonl"), main, 0o600))
	git := func(context.Context, string) (string, string) { return gitOrigin, gitBranch }
	stats, err := backfill.Run(ctx, st, projects, accountID, git, discard)
	must(err)
	all := lines(t)
	if stats.Sessions != 1 || stats.Lines != len(all) {
		t.Fatalf("backfill stored %+v, want 1 session of %d lines", stats, len(all))
	}
	_, _, err = tail.MirrorArtifacts(ctx, st, accountID, sessionID, fixturePath(), "", host, nil)
	must(err)
	// Every line has its neutral record, so a golden that stays the same
	// shows that no reader returns it.
	for _, collection := range []string{"transcript_lines", "subagent_lines"} {
		docs, err := inner.Unenriched(ctx, collection, "none", 0)
		must(err)
		if len(docs) == 0 {
			t.Fatalf("no document in %s", collection)
		}
		for _, d := range docs {
			if d.Map("agent_line")["agent"] != session.AgentClaudeCode {
				t.Fatalf("%s: line %v has no agent_line", collection, d["seq"])
			}
		}
	}

	// Backfill recorded the temporary path of the copy, and knows neither
	// the folder nor the host.
	doc, err := st.GetSession(ctx, accountID, sessionID)
	must(err)
	last, _ := doc["last_seen"].(time.Time)
	must(st.UpsertSession(ctx, session.Session{SessionID: sessionID, AccountID: accountID, Cwd: project, Host: host, LastSeen: last,
		TranscriptPath: "/home/dev/.claude/projects/" + projectDir + "/" + sessionID + ".jsonl"}))

	for _, text := range rows(t, fixturePath("hooks.jsonl")) {
		var ev session.Doc
		must(json.Unmarshal([]byte(text), &ev))
		for _, k := range []string{"created_at", "at"} {
			if s, ok := ev[k].(string); ok {
				at, err := time.Parse(time.RFC3339, s)
				must(err)
				ev[k] = at
			}
		}
		ev["account_id"] = accountID
		must(st.InsertHookEvent(ctx, ev))
	}

	active := transcriptEnrichers()
	for i := range active {
		active[i].BatchLimit = 10 * len(all) // one pass reads every line
	}
	must(enrich.Pass(ctx, st, active, discard))

	s := &seeded{store: st, svc: &query.Service{Store: st, AccountID: accountID, Now: func() time.Time { return now }}}
	for _, l := range all {
		s.names = append(s.names, label(l.Line))
	}
	return s
}

// transcriptEnrichers are the registered enrichers of transcript lines,
// those that ship disabled included, and the embedding enricher, which is
// built with an embedder instead of being registered.
func transcriptEnrichers() []session.Enricher {
	var out []session.Enricher
	for _, e := range session.Registered() {
		if e.Collection == "transcript_lines" {
			out = append(out, e)
		}
	}
	return append(out, enrichers.Embedding(fakeEmbedder{}, nil))
}

// fakeEmbedder turns a text into its counts of characters and words, so a
// golden vector changes with the text that was sent.
type fakeEmbedder struct{}

func (fakeEmbedder) Model() string { return "fake" }
func (fakeEmbedder) Dim() int      { return 2 }
func (fakeEmbedder) Embed(_ context.Context, texts []string, _ session.InputKind) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, text := range texts {
		out[i] = []float32{float32(len([]rune(text))), float32(len(strings.Fields(text)))}
	}
	return out, nil
}

// fixedStore hides what a store takes from its clock and its counters: the
// created_at of lines and blobs reads as at, a ModelChanged event is stored
// at the time it names (at when its line had none, so it is the test's), and
// a hook event's id is the tool call it belongs to.
type fixedStore struct {
	session.Store
	at time.Time
}

func (s *fixedStore) fixed(docs []session.Doc, err error) ([]session.Doc, error) {
	for _, d := range docs {
		if _, ok := d["created_at"]; ok {
			d["created_at"] = s.at
		}
	}
	return docs, err
}

func (s *fixedStore) TranscriptLines(ctx context.Context, q session.LineQuery) ([]session.Doc, error) {
	return s.fixed(s.Store.TranscriptLines(ctx, q))
}

func (s *fixedStore) SubagentLines(ctx context.Context, accountID, sessionID, subagentID string) ([]session.Doc, error) {
	return s.fixed(s.Store.SubagentLines(ctx, accountID, sessionID, subagentID))
}

func (s *fixedStore) Blobs(ctx context.Context, accountID, sessionID string) ([]session.Doc, error) {
	return s.fixed(s.Store.Blobs(ctx, accountID, sessionID))
}

func (s *fixedStore) Activities(ctx context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	return s.fixed(s.Store.Activities(ctx, q))
}

func (s *fixedStore) ErrorLines(ctx context.Context, q session.ErrorQuery) ([]session.Doc, error) {
	return s.fixed(s.Store.ErrorLines(ctx, q))
}

func (s *fixedStore) RejectedToolUses(ctx context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	return s.fixed(s.Store.RejectedToolUses(ctx, q))
}

func (s *fixedStore) SearchTranscripts(ctx context.Context, q session.TextQuery) ([]session.Doc, error) {
	return s.fixed(s.Store.SearchTranscripts(ctx, q))
}

func (s *fixedStore) UnenrichedSince(ctx context.Context, collection, enricher string, since time.Time, limit int) ([]session.Doc, error) {
	return s.fixed(s.Store.UnenrichedSince(ctx, collection, enricher, since, limit))
}

func (s *fixedStore) FullSession(ctx context.Context, accountID, sessionID string, lists ...string) (session.Doc, error) {
	full, err := s.Store.FullSession(ctx, accountID, sessionID, lists...)
	for _, part := range []string{"transcript_lines", "subagent_lines", "blobs"} {
		_, _ = s.fixed(full.Docs(part), nil)
	}
	return full, err
}

func (s *fixedStore) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	if ev["hook_event_name"] == session.ModelChangedEventName {
		if at, _ := ev["at"].(time.Time); at.After(s.at) {
			ev["at"] = s.at
		}
		ev["created_at"] = ev["at"]
	}
	return s.Store.InsertHookEvent(ctx, ev)
}

func (s *fixedStore) HookEventIDsByToolUse(ctx context.Context, accountID, sessionID string, toolUseIDs []string) ([]string, error) {
	var out []string
	for _, id := range toolUseIDs {
		found, err := s.Store.HookEventIDsByToolUse(ctx, accountID, sessionID, []string{id})
		if err != nil {
			return nil, err
		}
		for i := range found {
			out = append(out, fmt.Sprintf("hook event %d of %s", i+1, id))
		}
	}
	return out, nil
}

// jsonText is v as compact JSON, keys sorted and HTML left as it is.
func jsonText(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Sprintf("not JSON: %v", err)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}
