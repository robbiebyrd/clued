package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex/codextest"
	"github.com/robbiebyrd/clued/mind-palace/session/backfill"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/limits"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/otel"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/restore"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

// codexFixture is a daemon with a Codex sessions folder. start begins to
// watch it, so that a test can put files there before.
type codexFixture struct {
	*fixture
	root string
	stop func()
}

func newCodexFixture(t *testing.T, store session.Store, change func(*Options)) *codexFixture {
	t.Helper()
	if store == nil {
		store = linestore.Wrap(storeUnderTest)
	}
	logs := &syncBuffer{}
	opts, tmp := newOptions(t, store, logs)
	opts.Config.CodexCapture = true
	opts.Config.CodexSessionsDir = filepath.Join(tmp, "codex", "sessions")
	if change != nil {
		change(&opts)
	}
	d := New(opts)
	if d.codex != nil {
		d.codex.sweep, d.codex.retry, d.codex.recheck = 20*time.Millisecond, 20*time.Millisecond, 20*time.Millisecond
	}
	srv := httptest.NewServer(d.Handler())
	f := &codexFixture{fixture: &fixture{d: d, store: store, srv: srv, logs: logs, tmp: tmp}, root: opts.Config.CodexSessionsDir}
	t.Cleanup(func() {
		srv.Close()
		if f.stop != nil {
			f.stop()
		}
		d.shutdown()
		if out := logs.String(); out != "" {
			t.Errorf("unexpected daemon log output:\n%s", out)
		}
	})
	return f
}

func (f *codexFixture) start() *codexFixture {
	f.stop = f.d.watchCodexRoot()
	return f
}

// again is a new daemon over the same store and folder, after the end of the
// first.
func (f *codexFixture) again(t *testing.T) *codexFixture {
	t.Helper()
	f.stop()
	f.d.shutdown()
	return newCodexFixture(t, f.store, func(o *Options) {
		o.Config = f.d.opts.Config
	})
}

const (
	codexThread = "01a2b000-0000-7000-8000-000000000001"
	codexChild  = "01a2b000-0000-7000-8000-000000000002"
)

func rolloutName(at, id string) string { return "rollout-2026-12-23T" + at + "-" + id + ".jsonl" }

func (f *codexFixture) write(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(f.root, "2026", "12", "23", name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
		t.Fatal(err)
	}
	return path
}

// replace gives the file at path another text in one step. os.WriteFile empties it
// first, and the daemon can look in between. The daemon opens a path anew for each
// look, so another file at the path is to it what one rewritten in place is.
func (f *codexFixture) replace(t *testing.T, path, text string) {
	t.Helper()
	next := filepath.Join(f.tmp, "next")
	if err := errors.Join(os.WriteFile(next, []byte(text), 0o600), os.Rename(next, path)); err != nil {
		t.Fatal(err)
	}
}

// recorded puts a recorded rollout into the folder.
func (f *codexFixture) recorded(t *testing.T, path string) (name, text string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "agents", "codex", "testdata", "rollouts", path))
	if err != nil {
		t.Fatal(err)
	}
	f.write(t, filepath.Base(path), string(raw))
	return filepath.Base(path), string(raw)
}

func appendText(t *testing.T, path, text string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString(text)
	if err := errors.Join(err, file.Close()); err != nil {
		t.Fatal(err)
	}
}

func rolloutText(thread, root, created, cwd string, n int) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"session_id":%q,"timestamp":%q,"cwd":%q}}`+"\n", created, thread, root, created, cwd) +
		rolloutLines(created, n)
}

func rolloutLines(tag string, n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, `{"timestamp":"2026-12-23T10:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"%s %d"}]}}`+"\n", tag, i)
	}
	return b.String()
}

// rolloutLinesNow is rolloutLines of this moment.
func rolloutLinesNow(tag string, n int) string {
	return strings.ReplaceAll(rolloutLines(tag, n), "2026-12-23T10:00:01Z", time.Now().UTC().Format(time.RFC3339Nano))
}

func turnLine(cwd, model string) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-23T10:00:00Z","type":"turn_context","payload":{"cwd":%q,"model":%q}}`+"\n", cwd, model)
}

func countLine(at time.Time, used int) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"model_context_window":1000,"last_token_usage":{"total_tokens":%d},"total_token_usage":{"total_tokens":1,"input_tokens":1}}}}`+"\n", at.UTC().Format(time.RFC3339Nano), used)
}

func originals(t *testing.T, st session.Store, id, subagent string) []string {
	t.Helper()
	var out []string
	for {
		page, err := st.OriginalLines(context.Background(), session.OriginalQuery{AccountID: testAccount, SessionID: id, SubagentID: subagent, FromSeq: len(out)})
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			return out
		}
		for _, l := range page {
			if l.Seq != len(out) {
				t.Fatalf("line %d comes after %d", l.Seq, len(out)-1)
			}
			out = append(out, l.Original)
		}
	}
}

// holds waits until the store has these texts, and no others.
func (f *codexFixture) holds(t *testing.T, id, subagent string, texts ...string) {
	t.Helper()
	want := strings.Split(strings.TrimSuffix(strings.Join(texts, ""), "\n"), "\n")
	eventually(t, "the lines of "+id+" "+subagent, func() bool { return len(originals(t, f.store, id, subagent)) >= len(want) })
	if got := originals(t, f.store, id, subagent); !slices.Equal(got, want) {
		t.Errorf("%s %s: %d lines are stored, want %d, as written", id, subagent, len(got), len(want))
	}
}

func codexHook(kind, sessionID, path string) map[string]any {
	return map[string]any{"hook_event_name": kind, "session_id": sessionID, "transcript_path": path, "cwd": "/work", "clued_agent": "codex"}
}

func (f *codexFixture) stopped(reason string) *daemonsock.CodexStopped {
	for _, s := range f.d.codexReport().Stopped {
		if s.Reason == reason {
			return &s
		}
	}
	return nil
}

func TestCodexCaptureOffOpensNothing(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newCodexFixture(t, nil, func(o *Options) {
			o.Config.CodexCapture = false
			o.Warm = func(context.Context, string) {}
		})
		path := f.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 2))
		opened := watchOpens(t, f.root)
		if err := os.Chmod(f.root, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(f.root, 0o700) })
		f.start()
		f.sendDoc(t, codexHook("UserPromptSubmit", codexThread, path))
		f.expectWarn(t, "transcript_path is outside the projects directory")
		eventually(t, "the session", func() bool { return sessionDoc(f.store, codexThread) != nil })
		time.Sleep(100 * time.Millisecond)
		f.settle()
		if got := opened(); len(got) != 0 {
			t.Errorf("opened %v", got)
		}
		if n := f.trackedCount(); n != 1 {
			t.Errorf("%d sessions are tracked, want 1", n)
		}
		if n, _ := f.store.CountTranscriptLines(context.Background(), testAccount, codexThread); n != 0 {
			t.Errorf("%d lines are stored", n)
		}
		if r := f.d.codexReport(); r.Capture || len(r.HooksMissing)+len(r.Stopped) != 0 {
			t.Errorf("report = %+v", r)
		}
	})
}

func TestCodexRolloutsAreStoredAsWritten(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newCodexFixture(t, nil, nil)
		_, one := f.recorded(t, "s-revert/rollout-2026-12-23T14-24-53-01a2a34a-6bdd-7f51-95fc-a58e67e735c2.jsonl")
		second, two := f.recorded(t, "s-revert/rollout-2026-12-23T14-25-18-01a2a34a-6bdd-7f51-95fc-a58e67e735c2_01a2a34a-d004-7671-92bd-3f0a6a886275.jsonl")
		const id = "01a2a34a-6bdd-7f51-95fc-a58e67e735c2"
		f.start()
		// The hook names the second file; the first goes before it.
		f.sendDoc(t, codexHook("UserPromptSubmit", id, filepath.Join(f.root, "2026", "12", "23", second)))
		f.holds(t, id, "", one, two)
		doc := sessionDoc(f.store, id)
		if doc["agent"] != "codex" || len(doc.Docs("rollout_files")) != 2 || doc.Docs("rollout_files")[1].Int("first_seq") != strings.Count(one, "\n") {
			t.Errorf("session = %v", doc)
		}
		eventually(t, "the model", func() bool { return sessionDoc(f.store, id)["model"] == "gpt-6-luna" })
		lines, err := f.store.TranscriptLines(context.Background(), session.LineQuery{AccountID: testAccount, SessionID: id, Limit: 1})
		if err != nil || len(lines) != 1 || lines[0]["agent"] != "codex" {
			t.Errorf("lines = %v, %v", lines, err)
		}
	})
}

func TestCodexFilesAreFollowed(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newCodexFixture(t, nil, nil).start()
		text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 2)
		path := f.write(t, rolloutName("10-00-00", codexThread), text[:50])
		time.Sleep(60 * time.Millisecond)
		if sessionDoc(f.store, codexThread) != nil {
			t.Fatal("a session with an unfinished first line is stored")
		}
		appendText(t, path, text[50:])
		f.holds(t, codexThread, "", text)
		appendText(t, path, turnLine("/work", "gpt-a"))
		f.holds(t, codexThread, "", text, turnLine("/work", "gpt-a"))
		eventually(t, "the model", func() bool { return sessionDoc(f.store, codexThread)["model"] == "gpt-a" })
	})
}

// A daemon that ends and starts again goes on where the first was.
func TestCodexCaptureGoesOnAfterARestart(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newCodexFixture(t, nil, nil).start()
		text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 30)
		path := f.write(t, rolloutName("10-00-00", codexThread), text)
		f.holds(t, codexThread, "", text)
		g := f.again(t)
		appendText(t, path, rolloutLines("while it was down", 3))
		later := rolloutText(codexThread, codexThread, "2026-12-23T11:00:00Z", "/work", 4)
		g.write(t, rolloutName("11-00-00", codexThread), later)
		g.start()
		g.holds(t, codexThread, "", text, rolloutLines("while it was down", 3), later)
	})
}

func TestCodexSessionWithoutHooksIsReported(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newCodexFixture(t, nil, nil)
		if f.d.codex != nil {
			if f.d.codex.grace != time.Minute {
				t.Errorf("the grace period is %v", f.d.codex.grace)
			}
			f.d.codex.grace = 50 * time.Millisecond
		}
		f.start()
		path := f.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 2)+rolloutLinesNow("now", 1))
		eventually(t, "the session without hooks", func() bool {
			return slices.Equal(f.d.codexReport().HooksMissing, []string{codexThread})
		})
		header := func() string {
			res, err := http.Get(f.srv.URL + "/health")
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			return res.Header.Get("X-Clued-Codex-Hooks")
		}
		if got := header(); got != "missing" {
			t.Errorf("X-Clued-Codex-Hooks = %q", got)
		}
		f.sendDoc(t, codexHook("UserPromptSubmit", codexThread, path))
		if got := header(); got != "" || len(f.d.codexReport().HooksMissing) != 0 {
			t.Errorf("after a hook event: %q", got)
		}
		appendText(t, path, rolloutLinesNow("more", 1))
		time.Sleep(150 * time.Millisecond)
		if got := header(); got != "" {
			t.Errorf("later: %q", got)
		}
		f.settle()

		// A daemon that starts in the middle of the session knows of the hook.
		g := f.again(t)
		g.d.codex.grace = 50 * time.Millisecond
		g.start()
		time.Sleep(30 * time.Millisecond)
		appendText(t, path, rolloutLinesNow("again", 1))
		time.Sleep(200 * time.Millisecond)
		if got := g.d.codexReport().HooksMissing; len(got) != 0 {
			t.Errorf("after a restart: %v", got)
		}
	})
}

// A file that was not written since the daemon started says nothing about the
// hooks.
func TestAnOldCodexSessionIsNotMissingHooks(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newCodexFixture(t, nil, nil)
		text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 2)
		path := f.write(t, rolloutName("10-00-00", codexThread), text)
		hourAgo := time.Now().Add(-time.Hour)
		if err := os.Chtimes(path, hourAgo, hourAgo); err != nil {
			t.Fatal(err)
		}
		f.d.codex.grace = 10 * time.Millisecond
		f.start()
		f.holds(t, codexThread, "", text)
		time.Sleep(100 * time.Millisecond)
		if got := f.d.codexReport().HooksMissing; len(got) != 0 {
			t.Errorf("missing = %v", got)
		}
	})
}

// A hook that found no daemon leaves its events in the write-ahead log. They
// are hook events all the same, for this daemon and for the next one.
func TestHooksInTheWriteAheadLogAreNotMissing(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newCodexFixture(t, nil, nil)
		path := f.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 1))
		ev := codexHook("UserPromptSubmit", codexThread, path)
		ev["account_id"], ev["created_at"] = testAccount, time.Now().UTC().Format(time.RFC3339Nano)
		if err := f.d.appendWAL(ev); err != nil {
			t.Fatal(err)
		}
		f.d.flushWAL(context.Background())
		for i := range 2 {
			f.d.codex.grace = 30 * time.Millisecond
			f.start()
			time.Sleep(30 * time.Millisecond)
			appendText(t, path, rolloutLinesNow("now", 1)+countLine(time.Now(), 100))
			f.holds(t, codexThread, "", readText(t, path))
			time.Sleep(150 * time.Millisecond)
			if got := f.d.codexReport().HooksMissing; len(got) != 0 {
				t.Errorf("daemon %d: missing = %v", i+1, got)
			}
			f.settle()
			f = f.again(t)
		}

		// What clued writes itself is no hook event.
		other := f.write(t, rolloutName("11-00-00", codexChild), rolloutText(codexChild, codexChild, "2026-12-23T11:00:00Z", "/work", 1))
		f.d.codex.grace = 30 * time.Millisecond
		f.start()
		appendText(t, other, turnLine("/work", "gpt-a")+countLine(time.Now(), 100))
		eventually(t, "the session without hooks", func() bool { return slices.Equal(f.d.codexReport().HooksMissing, []string{codexChild}) })
		if n := len(limitEvents(t, f.store, codexChild)); n != 1 {
			t.Errorf("%d samples, want 1", n)
		}

		// An event that comes by the log later counts as well.
		if err := f.d.appendWAL(codexHook("UserPromptSubmit", codexChild, other)); err != nil {
			t.Fatal(err)
		}
		f.d.flushWAL(context.Background())
		appendText(t, other, rolloutLinesNow("on", 1))
		eventually(t, "the end of the report", func() bool { return len(f.d.codexReport().HooksMissing) == 0 })
	})
}

// Only a line that Codex wrote since the daemon started says that a session
// goes on. A file that was touched, or copied here, has none.
func TestATouchedCodexFileIsNoActivity(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newCodexFixture(t, nil, nil)
		text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 2)
		path := f.write(t, rolloutName("10-00-00", codexThread), text)
		hourAgo := time.Now().Add(-time.Hour)
		if err := os.Chtimes(path, hourAgo, hourAgo); err != nil {
			t.Fatal(err)
		}
		f.d.codex.grace = 10 * time.Millisecond
		f.start()
		f.holds(t, codexThread, "", text)
		if err := os.Chtimes(path, time.Now(), time.Now()); err != nil {
			t.Fatal(err)
		}
		copied := strings.ReplaceAll(text, codexThread, codexChild)
		f.write(t, rolloutName("10-00-00", codexChild), copied)
		f.holds(t, codexChild, "", copied)
		time.Sleep(150 * time.Millisecond)
		if got := f.d.codexReport().HooksMissing; len(got) != 0 {
			t.Errorf("missing = %v", got)
		}
	})
}

func TestCodexTranscriptPathOutsideTheRootIsRefused(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newCodexFixture(t, nil, nil)
		name := rolloutName("10-00-00", codexThread)
		f.write(t, rolloutName("09-00-00", codexChild), rolloutText(codexChild, codexChild, "2026-12-23T09:00:00Z", "/work", 1))
		outside := filepath.Join(f.tmp, "codex", "sessions-evil", name)
		link := filepath.Join(f.root, "2026", name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(outside), 0o700),
			os.WriteFile(outside, []byte(rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 2)), 0o600),
			os.Symlink(outside, link)); err != nil {
			t.Fatal(err)
		}
		f.start()
		for _, path := range []string{f.root + "/../sessions-evil/" + name, outside, link, "relative/" + name} {
			f.sendDoc(t, codexHook("UserPromptSubmit", codexThread, path))
			eventually(t, "the warning", func() bool { return f.logs.String() != "" })
			f.expectWarn(t, "is not a rollout file in the Codex sessions folder")
		}
		// Only once for each path.
		f.sendDoc(t, codexHook("Stop", codexThread, outside))
		time.Sleep(100 * time.Millisecond)
		if n := len(originals(t, f.store, codexThread, "")); n != 0 {
			t.Errorf("%d lines are stored", n)
		}
	})
}

// lineSpy keeps the lines written to the store as they were sent.
type lineSpy struct {
	session.Store
	sent chan session.TranscriptLine
}

func (s lineSpy) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	for _, l := range lines {
		s.sent <- l
	}
	return s.Store.UpsertTranscriptLines(ctx, lines)
}

func TestClaudeCodeLinesStayAsTheyAreBesideCodex(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		spy := lineSpy{storeUnderTest, make(chan session.TranscriptLine, 9)}
		f := newCodexFixture(t, linestore.Wrap(spy), nil).start()
		path := filepath.Join(f.tmp, "projects", "-work", "s-claude.jsonl")
		text := `{"type":"user","uuid":"u1","sessionId":"s-claude","cwd":"/work","timestamp":"2026-12-23T10:00:00Z","message":{"role":"user","content":"hello"}}`
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text+"\n"), 0o600)); err != nil {
			t.Fatal(err)
		}
		f.sendDoc(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s-claude", "cwd": "/work", "transcript_path": path, "clued_agent": "claude-code"})
		select {
		case l := <-spy.sent:
			var want any
			if err := json.Unmarshal([]byte(text), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(l.Line, want) || l.Agent != "" || l.Original != "" || l.Cwd != "" || l.AgentLine == nil {
				t.Errorf("line = %+v", l)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no line")
		}
	})
}

// The recorded subagent, with a daemon that is there from the start, from the
// subagent's first hook on, and from its last hook on.
func TestACodexSubagentGoesUnderItsRoot(t *testing.T) {
	const parent, child = "01a29e9a-2fda-7690-8e3c-979d499c38ee", "01a29e9a-399d-74a1-ac0c-986c28ea9345"
	eachStore(t, func(t *testing.T) {
		hooks, err := filepath.Glob(filepath.Join("..", "agents", "codex", "testdata", "hooks", "d-subagent", "*.json"))
		if err != nil || len(hooks) != 22 {
			t.Fatalf("%d hooks, %v", len(hooks), err)
		}
		f := newCodexFixture(t, nil, nil)
		parentName, parentText := f.recorded(t, "d-subagent/rollout-2026-12-22T16-33-54-"+parent+".jsonl")
		_, childText := f.recorded(t, "d-subagent/rollout-2026-12-22T16-33-57-"+child+".jsonl")
		for i, from := range []int{0, 7, 16} {
			if i > 0 {
				if _, err := f.store.DeleteSessions(context.Background(), session.ForgetQuery{AccountID: testAccount, SessionIDs: []string{parent}}); err != nil {
					t.Fatal(err)
				}
				f = newCodexFixture(t, f.store, func(o *Options) { o.Config = f.d.opts.Config })
			}
			// The hooks alone lead to the files: nothing is swept yet.
			f.d.codex.sweep = time.Hour
			f.start()
			for _, hook := range hooks[from:] {
				raw, err := os.ReadFile(hook)
				if err != nil {
					t.Fatal(err)
				}
				var doc map[string]any
				if err := json.Unmarshal([]byte(strings.ReplaceAll(string(raw), "/home/user/.codex/sessions/2026/12/22", filepath.Join(f.root, "2026", "12", "23"))), &doc); err != nil {
					t.Fatal(err)
				}
				doc["clued_agent"] = "codex"
				f.sendDoc(t, doc)
			}
			f.holds(t, parent, "", parentText)
			f.holds(t, parent, child, childText)
			f.settle()
			if doc := sessionDoc(f.store, parent); filepath.Base(fmt.Sprint(doc["transcript_path"])) != parentName {
				t.Errorf("from hook %d: transcript_path = %v", from+1, doc["transcript_path"])
			}
			if sessionDoc(f.store, child) != nil {
				t.Error("the subagent is a session")
			}
			f.stop()
			f.d.shutdown()
		}
	})
}

func TestARewrittenCodexFileIsReported(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 5)
		for reason, change := range map[string]string{
			"rewritten": strings.Replace(text, `"payload":{`, `"payload":{"history_mode":"paginated",`, 1) + rolloutLines("new", 3),
			"shorter":   rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 2),
		} {
			f := newCodexFixture(t, nil, nil).start()
			path := f.write(t, rolloutName("10-00-00", codexThread), text)
			f.holds(t, codexThread, "", text)
			f.replace(t, path, change)
			eventually(t, "the report of "+reason, func() bool { return f.stopped(reason) != nil })
			time.Sleep(2 * codexRecheckIdle * f.d.codex.recheck) // it is tried again, and logged once
			if n := strings.Count(f.logs.String(), "level=WARN"); n != 1 {
				t.Errorf("%d warnings:\n%s", n, f.logs)
			}
			f.expectWarn(t, "reason="+reason)
			if s := f.stopped(reason); s == nil || s.SessionID != codexThread || s.ThreadID != codexThread || s.File != filepath.Join("2026", "12", "23", filepath.Base(path)) {
				t.Errorf("report = %+v", s)
			}
			f.holds(t, codexThread, "", text)

			// To forget the session is the way to have the file taken anew.
			if _, err := f.store.DeleteSessions(context.Background(), session.ForgetQuery{AccountID: testAccount, SessionIDs: []string{codexThread}}); err != nil {
				t.Fatal(err)
			}
			f.holds(t, codexThread, "", change)
			eventually(t, "the end of the report", func() bool { return f.stopped(reason) == nil })
			f.stop()
			if _, err := f.store.DeleteSessions(context.Background(), session.ForgetQuery{AccountID: testAccount, SessionIDs: []string{codexThread}}); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestExcludedCodexSessionsAreNotStored(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		real := t.TempDir()
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(real, link); err != nil {
			t.Fatal(err)
		}
		const linked, address, undecodable = "01a2b000-0000-7000-8000-000000000003", "01a2b000-0000-7000-8000-000000000004", "01a2b000-0000-7000-8000-000000000005"
		f := newCodexFixture(t, nil, func(o *Options) { o.Config.ExcludePaths = []string{"/secret", link} }).start()
		text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 2)
		moving := f.write(t, rolloutName("10-00-00", codexThread), text)
		f.holds(t, codexThread, "", text)
		f.write(t, rolloutName("10-00-01", codexChild), rolloutText(codexChild, codexChild, "2026-12-23T10:00:00Z", "/secret/x", 2))
		f.write(t, rolloutName("10-00-02", linked), rolloutText(linked, linked, "2026-12-23T10:00:00Z", filepath.Join(real, "x"), 2))
		f.write(t, rolloutName("10-00-03", address), rolloutText(address, address, "2026-12-23T10:00:00Z", "file://"+real+"/x", 2))
		f.write(t, rolloutName("10-00-04", undecodable), rolloutText(undecodable, undecodable, "2026-12-23T10:00:00Z", "file:///work/%zz", 2))
		appendText(t, moving, turnLine("/secret", "m")+rolloutLines("hidden", 2)+turnLine("/work", "m")+rolloutLines("back", 2))
		time.Sleep(200 * time.Millisecond)
		f.holds(t, codexThread, "", text)
		for _, id := range []string{codexChild, linked, address, undecodable} {
			if sessionDoc(f.store, id) != nil {
				t.Errorf("the excluded session %s is stored", id)
			}
		}
		if r := f.d.codexReport(); len(r.Stopped)+len(r.HooksMissing) != 0 {
			t.Errorf("report = %+v", r)
		}
		f.left(t, codexThread, codexChild, linked, address, undecodable)
	})
}

func TestEachWayToNameAnExcludedFolderEndsACodexSession(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newCodexFixture(t, nil, func(o *Options) { o.Config.ExcludePaths = []string{"/secret"} }).start()
		texts, paths := map[string]string{}, map[string]string{}
		for name := range codextest.SecretLines {
			id := fmt.Sprintf("01a2b000-0000-7000-8000-%012d", 100+len(texts))
			texts[id] = rolloutText(id, id, "2026-12-23T10:00:00Z", "/w", 1)
			paths[name] = f.write(t, rolloutName("10-00-00", id), texts[id])
		}
		for id, text := range texts {
			f.holds(t, id, "", text)
		}
		for name, secret := range codextest.SecretLines {
			appendText(t, paths[name], rolloutLines("before", 1)+secret)
		}
		time.Sleep(300 * time.Millisecond)
		for _, path := range paths {
			appendText(t, path, rolloutLines("the answer", 1))
		}
		time.Sleep(300 * time.Millisecond)
		for id, text := range texts {
			f.holds(t, id, "", text)
		}
		f.left(t, slices.Collect(maps.Keys(texts))...)
	})
}

// afterUpsert calls then once, after the first write of lines.
type afterUpsert struct {
	session.Store
	then func()
}

func (s *afterUpsert) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	err := s.Store.UpsertTranscriptLines(ctx, lines)
	if then := s.then; then != nil {
		s.then = nil
		then()
	}
	return err
}

// The folder is listed once in a step, and again for a file that changed since:
// what it says then can come from a file that was not there before.
func TestCodexSeesAnExcludedFileThatCameDuringTheStep(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		store := &afterUpsert{Store: linestore.Wrap(storeUnderTest)}
		f := newCodexFixture(t, store, func(o *Options) { o.Config.ExcludePaths = []string{"/secret"} })
		one, two := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 2), rolloutText(codexThread, codexThread, "2026-12-23T11:00:00Z", "/work", 2)
		second := rolloutName("11-00-00", codexThread+"_"+codexChild)
		f.write(t, rolloutName("10-00-00", codexThread), one)
		f.write(t, second, two)
		store.then = func() {
			f.write(t, rolloutName("12-00-00", codexChild), rolloutText(codexChild, codexThread, "2026-12-23T12:00:00Z", "/secret", 1))
			f.write(t, second, two+rolloutLines("the answer", 1))
		}
		f.start()
		eventually(t, "the end of the session", func() bool { return f.logs.String() != "" })
		time.Sleep(100 * time.Millisecond)
		f.holds(t, codexThread, "", one)
		f.left(t, codexThread)
	})
}

// left takes from the log that these sessions are not stored further, each once
// and without the folder.
func (f *codexFixture) left(t *testing.T, ids ...string) {
	t.Helper()
	f.logs.mu.Lock()
	defer f.logs.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(f.logs.buf.String()), "\n")
	f.logs.buf.Reset()
	slices.Sort(lines)
	n := 0
	for _, line := range lines {
		for _, id := range ids {
			if strings.Contains(line, "not stored further") && strings.Contains(line, "session_id="+id) && !strings.Contains(line, "secret") {
				n++
			}
		}
	}
	if len(lines) != len(ids) || n != len(ids) {
		t.Errorf("log = %q, want one line for each of %q", lines, ids)
	}
}

// Nothing of a session is stored any more once something says that it was in an
// excluded folder, its hook events included, also by a daemon that was just
// started and has read none of its files yet.
func TestNoEventOfAnExcludedCodexSessionIsStored(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		inner := storeUnderTest
		daemon := func(root string, capture bool) *codexFixture {
			cfg := session.Config{ExcludePaths: []string{"/secret"}}
			st, err := redact.FromConfig(linestore.Wrap(inner), cfg, redact.OnePerson())
			if err != nil {
				t.Fatal(err)
			}
			return newCodexFixture(t, agentstore.Wrap(st, adapters.Default()), func(o *Options) {
				o.Config.ExcludePaths, o.Config.CodexCapture = cfg.ExcludePaths, capture
				if root != "" {
					o.Config.CodexSessionsDir = root
				}
			})
		}
		post := func(f *codexFixture, id, path, cwd string, input map[string]any) (stored bool) {
			t.Helper()
			before := len(hookEvents(t, inner))
			ev := codexHook("PostToolUse", id, path)
			ev["cwd"], ev["tool_name"], ev["tool_input"], ev["tool_response"] = cwd, "Bash", input, "printed"
			f.sendDoc(t, ev)
			// The live state of an event is stored after its answer. It counts with
			// this event, not with the next one.
			f.settle()
			return len(hookEvents(t, inner)) > before
		}
		open := map[string]any{"command": "ls"}
		id := func(n int) string { return fmt.Sprintf("01a2b000-0000-7000-8000-%012d", 100+n) }
		file := func(f *codexFixture, n int, thread string) (path, text string) {
			text = rolloutText(thread, id(n), "2026-12-23T10:00:00Z", "/work", 1)
			return f.write(t, rolloutName("10-00-00", thread), text), text
		}
		workdir := codextest.SecretLines["workdir"]

		f := daemon("", true).start()
		root := f.root
		path, text := file(f, 1, id(1))
		if !post(f, id(1), path, "/work", open) {
			t.Error("the event before is not stored")
		}
		f.holds(t, id(1), "", text)
		appendText(t, path, workdir)
		for range 2 {
			if post(f, id(1), path, "/work", open) {
				t.Error("an event after its file said it is stored")
			}
		}
		path2, text2 := file(f, 2, id(2))
		f.holds(t, id(2), "", text2)
		if post(f, id(2), path2, "/work", map[string]any{"command": "cat x", "workdir": "../secret"}) || post(f, id(2), path2, "/work", open) {
			t.Error("the event of the command, or one after it, is stored")
		}
		path3, text3 := file(f, 3, id(3))
		f.holds(t, id(3), "", text3)
		if post(f, id(3), path3, "/secret", open) || post(f, id(3), path3, "/work", open) {
			t.Error("the event from the folder, or one after it, is stored")
		}
		for _, p := range []string{path, path2, path3} {
			appendText(t, p, rolloutLines("the answer", 1))
		}
		time.Sleep(200 * time.Millisecond)
		f.holds(t, id(1), "", text)
		f.holds(t, id(2), "", text2)
		f.holds(t, id(3), "", text3)
		f.settle()
		f.left(t, id(1), id(2), id(3))
		f.stop()
		f.stop = nil

		// Another one, before it has looked at a file.
		sub := f.write(t, rolloutName("10-00-04", codexChild), rolloutText(codexChild, id(4), "2026-12-23T10:00:00Z", "/work", 1)+workdir)
		f = daemon(root, true)
		path4, _ := file(f, 4, id(4))
		path5, _ := file(f, 5, id(5))
		waiting := codexHook("PostToolUse", id(1), path)
		waiting["created_at"] = "2026-12-23T10:00:00Z"
		if err := f.d.appendWAL(waiting); err != nil {
			t.Fatal(err)
		}
		before := len(hookEvents(t, inner))
		f.d.flushWAL(context.Background())
		if n := len(hookEvents(t, inner)); n != before {
			t.Error("an event that waited is stored")
		}
		if raw := readText(t, f.d.opts.Config.WalPath); raw != "" {
			t.Errorf("the write-ahead log keeps %q", raw)
		}
		if post(f, id(1), path, "/work", open) || post(f, id(4), path4, "/work", open) || post(f, id(4), sub, "/work", open) {
			t.Error("an event of an excluded session is stored after a restart")
		}
		if !post(f, id(5), path5, "/work", open) {
			t.Error("the event of another session is not stored")
		}
		f.settle()
		for _, n := range []int{4} {
			if sessionDoc(inner, id(n)) != nil {
				t.Errorf("the session %s is stored", id(n))
			}
		}
		f.left(t, id(1), id(4))

		// What cannot be told in time waits in the write-ahead log.
		f = daemon(root, true)
		f.d.codexGate.budget = 0
		if post(f, id(5), path5, "/work", open) || post(f, id(1), path, "/work", open) {
			t.Error("an event is stored of which it is not known where its session was")
		}
		f.waiting(t, id(5), id(1))
		f.d.codexGate.budget = time.Minute
		before = len(hookEvents(t, inner))
		f.d.flushWAL(context.Background())
		if evs := hookEvents(t, inner); len(evs) != before+1 || evs[len(evs)-1]["session_id"] != id(5) || evs[len(evs)-1]["account_id"] != testAccount {
			t.Errorf("%d events are stored later, want that of the open session", len(evs)-before)
		}
		f.settle()
		f.left(t, id(1))

		f = daemon(root, false)
		if post(f, id(6), "", "/work", map[string]any{"command": "cat x", "workdir": "/secret"}) || post(f, id(6), "", "/work", open) {
			t.Error("with codexCapture off the event of the command, or one after it, is stored")
		}
		f.settle()
		f.left(t, id(6))
	})
}

// One event looks through a large file for as long as it may, and another one
// waits behind it: each has its own second, and no more.
func TestAnEventWaitsNoLongerThanItsTime(t *testing.T) {
	f := newCodexFixture(t, linestore.Wrap(memsession.New()), func(o *Options) { o.Config.ExcludePaths = []string{"/secret"} })
	gate := f.d.codexGate
	gate.budget = 50 * time.Millisecond
	begun, goOn := make(chan bool), make(chan bool)
	once := sync.OnceFunc(func() { close(begun) })
	gate.look.Excluded.Judge = func(context.Context, string) (bool, error) { once(); <-goOn; return false, nil }
	event := func(id string) session.Doc {
		return session.Doc{"session_id": id, "clued_agent": "codex", "cwd": "/work"}
	}
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- gate.mayStore(context.Background(), event(codexThread)) }()
	<-begun
	go func() { second <- gate.mayStore(context.Background(), event(codexChild)) }()
	select {
	case err := <-second:
		if !errors.Is(err, errCodexUntold) {
			t.Errorf("err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("the second event waits for the first")
	}
	close(goOn)
	<-first
	f.waiting(t, codexChild)
}

// waiting takes from the log that events of these sessions wait, each session
// once.
func (f *codexFixture) waiting(t *testing.T, ids ...string) {
	t.Helper()
	f.logs.mu.Lock()
	defer f.logs.mu.Unlock()
	var kept []string
	n := map[string]int{}
	for _, line := range strings.SplitAfter(f.logs.buf.String(), "\n") {
		if _, rest, is := strings.Cut(line, "wait in the write-ahead log"); is {
			_, id, _ := strings.Cut(rest, "session_id=")
			n[strings.Fields(id)[0]]++
		} else {
			kept = append(kept, line)
		}
	}
	f.logs.buf.Reset()
	f.logs.buf.WriteString(strings.Join(kept, ""))
	want := map[string]int{}
	for _, id := range ids {
		want[id] = 1
	}
	if !maps.Equal(n, want) {
		t.Errorf("logged as waiting: %v, want each once of %q", n, ids)
	}
}

// What the store knows as excluded goes for an event that names no agent too.
func TestAnEventOfAnyAgentOfAnExcludedSessionIsNotStored(t *testing.T) {
	cfg := session.Config{ExcludePaths: []string{"/secret"}}
	st, err := redact.FromConfig(linestore.Wrap(memsession.New()), cfg, redact.OnePerson())
	if err != nil {
		t.Fatal(err)
	}
	f := newCodexFixture(t, st, func(o *Options) { o.Config.ExcludePaths = cfg.ExcludePaths })
	event := session.Doc{"session_id": codexThread, "hook_event_name": "ContextCollected", "cwd": "/work"}
	from := session.Doc{"session_id": codexThread, "hook_event_name": "Stop", "clued_agent": "codex", "cwd": "/secret"}
	if err := f.d.codexGate.mayStore(context.Background(), event); err != nil {
		t.Errorf("before: %v", err)
	}
	for what, ev := range map[string]session.Doc{"the event from the folder": from, "after": event} {
		_ = f.d.codexGate.mayStore(context.Background(), from)
		if err := f.d.codexGate.mayStore(context.Background(), ev); !errors.Is(err, codex.ErrExcluded) {
			t.Errorf("%s: %v", what, err)
		}
	}
	f.left(t, codexThread)
}

// traces is a collector, and an option that sends the traces there.
func traces(t *testing.T) (got chan string, to func(*Options)) {
	got = make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got <- string(raw)
	}))
	t.Cleanup(srv.Close)
	return got, func(o *Options) {
		o.OTel, o.OTelDelay = &otel.Exporter{Endpoint: srv.URL, StateDir: filepath.Join(t.TempDir(), "otel")}, 10*time.Millisecond
	}
}

// Of a Claude Code session only what comes from the excluded folder is left out,
// whether or not there is a gate for Codex: the folder it works in is kept warm,
// until its end, and its trace is sent. It is the same when the event from the
// folder comes before the record of the session is stored.
func TestAClaudeCodeSessionThatWasInAnExcludedFolder(t *testing.T) {
	for _, c := range []struct{ gate, atOnce bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		t.Run(fmt.Sprintf("gate %v, at once %v", c.gate, c.atOnce), func(t *testing.T) {
			cfg := session.Config{ExcludePaths: []string{"/secret"}}
			st, err := redact.FromConfig(linestore.Wrap(memsession.New()), cfg, redact.OnePerson())
			if err != nil {
				t.Fatal(err)
			}
			warm := newWarmRecorder(false)
			got, to := traces(t)
			f := newCodexFixture(t, st, func(o *Options) {
				o.Config.ExcludePaths, o.Warm = cfg.ExcludePaths, warm.warm
				to(o)
				// The record of the session is stored after the hook is answered.
				o.Git = func(context.Context, string) (string, string) {
					time.Sleep(20 * time.Millisecond)
					return "", ""
				}
			})
			if !c.gate {
				f.d.ingest.MayStore = nil
			}
			repo := t.TempDir()
			path := f.workIn(t, "s1", repo)
			post := func(kind, cwd string) {
				t.Helper()
				f.sendDoc(t, map[string]any{"hook_event_name": kind, "session_id": "s1", "cwd": cwd, "transcript_path": path, "tool_name": "Bash", "tool_use_id": "t1"})
			}
			post("PreToolUse", repo)
			if !c.atOnce {
				f.settle()
			}
			post("PostToolUse", "/secret/x")
			f.settle()
			if doc := sessionDoc(f.store, "s1"); doc == nil || doc["cwd"] != repo {
				t.Errorf("record = %v, want that of the first event", doc)
			}
			if evs := hookEvents(t, f.store); slices.ContainsFunc(evs, func(ev session.Doc) bool {
				return ev["cwd"] != repo && ev["hook_event_name"] != session.StateChangedEventName
			}) {
				t.Errorf("events = %v, want none from the folder", evs)
			}
			before := warm.count(repo)
			post("PostToolUse", repo)
			eventually(t, "the warm", func() bool { return warm.count(repo) == before+1 && f.warmRootCount() == 1 })
			post("SessionEnd", repo)
			select {
			case trace := <-got:
				if !strings.Contains(trace, `"execute_tool Bash"`) {
					t.Errorf("trace = %s", trace)
				}
			case <-time.After(5 * time.Second):
				t.Errorf("no trace is sent; the daemon logged:\n%s", f.logs.String())
			}
			if n := f.warmRootCount(); n != 0 {
				t.Errorf("%d folders are kept warm after the end", n)
			}
			f.settle()
			f.logs.mu.Lock()
			defer f.logs.mu.Unlock()
			f.logs.buf.Reset() // the trace is logged
		})
	}
}

// Of a Codex session nothing is stored once it is known as excluded, also not the
// record that its first event made and that was still to be stored.
func TestTheRecordOfACodexSessionIsNotStoredOnceItIsExcluded(t *testing.T) {
	for _, agent := range []string{"codex", ""} { // clued's own events name none
		t.Run("first event of "+agent, func(t *testing.T) {
			cfg := session.Config{ExcludePaths: []string{"/secret"}}
			st, err := redact.FromConfig(linestore.Wrap(memsession.New()), cfg, redact.OnePerson())
			if err != nil {
				t.Fatal(err)
			}
			held := make(chan struct{})
			f := newCodexFixture(t, st, func(o *Options) {
				o.Config.ExcludePaths = cfg.ExcludePaths
				o.Git = func(context.Context, string) (string, string) { <-held; return "", "" }
			})
			first := codexHook("SessionStart", codexThread, "")
			first["clued_agent"] = agent
			f.sendDoc(t, first)
			from := codexHook("PostToolUse", codexThread, "")
			from["cwd"] = "/secret"
			f.sendDoc(t, from)
			f.sendDoc(t, codexHook("Stop", codexThread, ""))
			close(held)
			f.settle()
			if doc := sessionDoc(st, codexThread); doc != nil {
				t.Errorf("record = %v", doc)
			}
			if evs := hookEvents(t, st); len(evs) != 1 || evs[0]["hook_event_name"] != "SessionStart" {
				t.Errorf("events = %v, want the first one only", evs)
			}
			f.left(t, codexThread)
		})
	}
}

// The end of a session can have to wait in the write-ahead log. Its trace goes out
// and its folder is no longer kept warm all the same, but no trace does once the
// session is known as excluded.
func TestAnEndThatWaitsIsAnEnd(t *testing.T) {
	for _, excluded := range []bool{false, true} {
		t.Run(fmt.Sprintf("excluded %v", excluded), func(t *testing.T) {
			warm := newWarmRecorder(false)
			got, to := traces(t)
			f := newCodexFixture(t, linestore.Wrap(memsession.New()), func(o *Options) {
				o.Config.ExcludePaths, o.Warm = []string{"/secret"}, warm.warm
				to(o)
				o.OTelDelay = 300 * time.Millisecond
			})
			repo := t.TempDir()
			path := f.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", repo, 1))
			f.sendDoc(t, codexDoc(t, "rec_pre_tool_use", codexThread, repo, path))
			f.sendDoc(t, codexDoc(t, "rec_user_prompt_submit", codexThread, repo, path))
			eventually(t, "the warm", func() bool { return f.warmRootCount() == 1 })
			f.d.codexGate.budget = 0
			f.sendDoc(t, codexDoc(t, "rec_session_end", codexThread, repo, path))
			f.waiting(t, codexThread)
			if n := f.warmRootCount(); n != 0 {
				t.Errorf("%d folders are kept warm after the end", n)
			}
			f.d.codexGate.budget = time.Minute
			if excluded {
				appendText(t, path, turnLine("/secret", "m"))
			}
			f.d.flushWAL(context.Background())
			f.settle()
			if n := len(got); n != 1 && !excluded || n != 0 && excluded {
				t.Errorf("%d traces are sent", n)
			}
			if excluded {
				f.left(t, codexThread)
			}
			f.logs.mu.Lock()
			defer f.logs.mu.Unlock()
			f.logs.buf.Reset() // the trace is logged
		})
	}
}

// closedFixture is a daemon that excludes /secret, and stores the end of a turn or
// not.
func closedFixture(t *testing.T) (f *codexFixture, stored func(path string) bool, waits func() int) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	inner := memsession.New()
	f = newCodexFixture(t, linestore.Wrap(inner), func(o *Options) { o.Config.ExcludePaths = []string{"/secret"} })
	stops := func() (n int) { // clued's own events come beside them
		for _, ev := range hookEvents(t, inner) {
			if ev["hook_event_name"] == "Stop" {
				n++
			}
		}
		return n
	}
	stored = func(path string) bool {
		t.Helper()
		before := stops()
		ev := codexHook("Stop", codexThread, path)
		ev["cwd"] = "/work"
		f.sendDoc(t, ev)
		return stops() > before
	}
	waits = func() int {
		raw, _ := os.ReadFile(f.d.opts.Config.WalPath)
		return strings.Count(string(raw), `"Stop"`)
	}
	return f, stored, waits
}

// An event names a rollout in a folder that cannot be read: it waits until that
// one says where the session was.
func TestAnEventThatNamesAFileInAnUnreadableFolder(t *testing.T) {
	for _, mode := range []os.FileMode{0, 0o400} {
		t.Run(mode.String(), func(t *testing.T) {
			f, stored, waits := closedFixture(t)
			path := f.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/secret", 1))
			day := filepath.Dir(path)
			if err := os.Chmod(day, mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(day, 0o700) })
			if stored(path) || waits() != 1 {
				t.Errorf("the event is stored, or gone: %d wait", waits())
			}
			f.waiting(t, codexThread)
			if err := os.Chmod(day, 0o700); err != nil {
				t.Fatal(err)
			}
			f.d.flushWAL(context.Background())
			if stored(path) || waits() != 0 {
				t.Errorf("an event of an excluded session is stored; %d wait", waits())
			}
			f.left(t, codexThread)
		})
	}
}

// An event is told though a folder cannot be read. That says nothing of the events
// that come once the session has a file.
func TestALookThatLeftAFolderOutIsNotWhole(t *testing.T) {
	f, stored, waits := closedFixture(t)
	hidden := f.write(t, rolloutName("10-00-05", codexChild), rolloutText(codexChild, codexThread, "2026-12-23T10:00:05Z", "/secret", 1))
	closed := filepath.Join(f.root, "2026", "12", "24")
	if err := errors.Join(os.Rename(filepath.Dir(hidden), closed), os.Chmod(closed, 0)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	if !stored("") {
		t.Error("the event of a session without a file waits")
	}
	own := f.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 1))
	if stored(own) || waits() != 1 {
		t.Errorf("the event of a session with a file is stored, or gone: %d wait", waits())
	}
	f.waiting(t, codexThread)
	if err := os.Chmod(closed, 0o700); err != nil {
		t.Fatal(err)
	}
	f.d.flushWAL(context.Background())
	if stored(own) || waits() != 0 {
		t.Errorf("an event of an excluded session is stored; %d wait", waits())
	}
	f.left(t, codexThread)
}

// The sessions folder can be away for now. An event that names a file in it waits,
// and one that names none does not.
func TestAnEventWhileTheSessionsFolderIsAway(t *testing.T) {
	f, stored, waits := closedFixture(t)
	path := f.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/secret", 1))
	if err := os.Rename(f.root, f.root+".away"); err != nil {
		t.Fatal(err)
	}
	if !stored("") {
		t.Error("the event that names no file waits")
	}
	if stored(path) || waits() != 1 {
		t.Errorf("the event is stored, or gone: %d wait", waits())
	}
	f.waiting(t, codexThread)
	if err := os.Rename(f.root+".away", f.root); err != nil {
		t.Fatal(err)
	}
	f.d.flushWAL(context.Background())
	if stored("") || waits() != 0 {
		t.Errorf("an event of an excluded session is stored; %d wait", waits())
	}
	f.left(t, codexThread)
}

// onSession calls then once, before a session is read.
type onSession struct {
	session.Store
	then func()
}

func (s *onSession) GetSession(ctx context.Context, account, id string) (session.Doc, error) {
	if then := s.then; then != nil {
		s.then = nil
		then()
	}
	return s.Store.GetSession(ctx, account, id)
}

// The sessions folder goes away while a file gets its place, and is back at the
// next look: the file did not change, and is stored then.
func TestACodexFolderThatIsAwayForAMoment(t *testing.T) {
	store := &onSession{Store: linestore.Wrap(memsession.New())}
	f := newCodexFixture(t, store, nil)
	text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 1)
	f.write(t, rolloutName("10-00-00", codexThread), text)
	store.then = func() { _ = os.Rename(f.root, f.root+".away") }
	f.d.codex.step(t.Context())
	if err := os.Rename(f.root+".away", f.root); err != nil {
		t.Fatal(err)
	}
	f.d.codex.nextSweep = time.Now().Add(time.Hour)
	f.d.codex.step(t.Context())
	f.holds(t, codexThread, "", text)
}

// A folder that cannot be read holds only the events of a session that has a
// file, or whose event names one.
func TestAnUnreadableFolderAndASessionWithoutAFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	eachStore(t, func(t *testing.T) {
		inner := storeUnderTest
		f := newCodexFixture(t, linestore.Wrap(inner), func(o *Options) { o.Config.ExcludePaths = []string{"/secret"} })
		own := f.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 1))
		const third = "01a2b000-0000-7000-8000-000000000003"
		f.write(t, rolloutName("10-00-03", codexChild), rolloutText(codexChild, third, "2026-12-23T10:00:00Z", "/secret", 1))
		closed := filepath.Join(f.root, "2025")
		if err := os.Mkdir(closed, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
		stops := func() (n int) { // clued's own events come beside them
			for _, ev := range hookEvents(t, inner) {
				if ev["hook_event_name"] == "Stop" {
					n++
				}
			}
			return n
		}
		stored := func(id, path string) bool {
			before := stops()
			ev := codexHook("Stop", id, path)
			ev["cwd"] = "/work"
			f.sendDoc(t, ev)
			return stops() > before
		}
		const without = "01a2b000-0000-7000-8000-000000000004"
		if !stored(without, "") {
			t.Error("the event of a session without a file waits")
		}
		if stored(third, "") {
			t.Error("an event is stored though a readable file names an excluded folder")
		}
		for range 2 {
			if stored(codexThread, own) || stored(codexThread, "") {
				t.Error("an event of a session with a file is stored though another one may not be readable")
			}
		}
		f.settle()
		f.waiting(t, codexThread)
		f.left(t, third)
		if err := os.Chmod(closed, 0o700); err != nil {
			t.Fatal(err)
		}
		before := stops()
		f.d.flushWAL(context.Background())
		if n := stops() - before; n != 4 {
			t.Errorf("%d events are stored later, want 4", n)
		}
		f.settle()
	})
}

func TestAFileThatIsNoRolloutIsReported(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newCodexFixture(t, nil, nil).start()
		f.write(t, rolloutName("10-00-00", codexThread), `{"type":"response_item","payload":{"text":"private words"}}`+"\n")
		f.write(t, "rollout-of-my-own.jsonl", `{"type":"response_item"}`+"\n")
		eventually(t, "the reports", func() bool { return f.stopped("not-a-rollout") != nil && f.stopped("unknown-name") != nil })
		if strings.Contains(f.logs.String(), "private words") {
			t.Error("content is logged")
		}
		f.expectWarn(t, "reason=not-a-rollout")
		if found, err := f.store.FindSessions(context.Background(), session.SessionQuery{AccountID: testAccount, Limit: 5}); err != nil || len(found) != 0 {
			t.Errorf("sessions = %v, %v", found, err)
		}
	})
}

func limitEvents(t *testing.T, st session.Store, id string) []session.Doc {
	t.Helper()
	docs, err := st.LimitSamples(context.Background(), session.LimitQuery{AccountID: testAccount, SessionIDs: []string{id}, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

func TestATokenCountGivesALimitsSample(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		now := time.Now()
		f := newCodexFixture(t, nil, nil)
		old := rolloutText(codexChild, codexChild, "2026-12-23T10:00:00Z", "/work", 0) + countLine(now.Add(-6*time.Minute), 100)
		f.write(t, rolloutName("09-00-00", codexChild), old)
		text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 0) + turnLine("/work", "gpt-a") +
			countLine(now.Add(-2*time.Minute), 100) + countLine(now.Add(-time.Second), 200)
		path := f.write(t, rolloutName("10-00-00", codexThread), text)
		f.start()
		eventually(t, "the sample", func() bool { return len(limitEvents(t, f.store, codexThread)) == 1 })
		ev := limitEvents(t, f.store, codexThread)[0]
		if ev.Map("context_window")["used_percentage"] != 20.0 || ev["cwd"] != "/work" || ev.Map("model")["id"] != "gpt-a" {
			t.Errorf("sample = %v", ev)
		}
		// Another so soon is not due.
		appendText(t, path, countLine(time.Now(), 900))
		f.holds(t, codexThread, "", readText(t, path))
		f.holds(t, codexChild, "", old)
		time.Sleep(50 * time.Millisecond)
		f.settle()
		if n, m := len(limitEvents(t, f.store, codexThread)), len(limitEvents(t, f.store, codexChild)); n != 1 || m != 0 {
			t.Errorf("%d and %d samples, want 1 and none", n, m)
		}
	})
}

// A line that is not in the store is read again by each new daemon: behind one
// that is too large, and every one without content. It gives no second sample,
// and the shortest gap between two samples holds across a restart.
func TestARestartGivesNoSecondLimitsSample(t *testing.T) {
	for name, wrap := range map[string]func(session.Store) session.Store{
		"behind a line that is too large": func(st session.Store) session.Store { return linestore.Wrap(sessiontest.WithLineLimit(st, 4096)) },
		"without content": func(st session.Store) session.Store {
			no := false
			st, err := redact.FromConfig(linestore.Wrap(st), session.Config{CaptureContent: &no})
			if err != nil {
				t.Fatal(err)
			}
			return st
		},
	} {
		t.Run(name, func(t *testing.T) {
			eachStore(t, func(t *testing.T) {
				f := newCodexFixture(t, wrap(storeUnderTest), nil)
				large := strings.Replace(rolloutLines("x", 1), `"x 0"`, `"`+strings.Repeat("x", 5000)+`"`, 1)
				path := f.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 0)+
					large+turnLine("/work", "gpt-a")+countLine(time.Now(), 400))
				for i := range 4 {
					f.start()
					eventually(t, "the sample", func() bool { return len(limitEvents(t, f.store, codexThread)) > 0 })
					time.Sleep(60 * time.Millisecond)
					if i == 2 {
						appendText(t, path, countLine(time.Now(), 900))
						time.Sleep(60 * time.Millisecond)
					}
					f.settle()
					if got := limitEvents(t, f.store, codexThread); len(got) != 1 || got[0].Map("context_window")["used_percentage"] != 40.0 {
						t.Fatalf("daemon %d: samples = %v, want the first alone", i+1, got)
					}
					f.logs.mu.Lock()
					f.logs.buf.Reset() // the line that is too large is named
					f.logs.mu.Unlock()
					f = f.again(t)
				}

				// The first token_count after the gap gives the next one.
				w := f.d.codex
				old := limits.Input{SessionID: codexThread, ContextWindow: map[string]any{"used_percentage": 70.0}}
				for _, tc := range []struct {
					at, now time.Duration
					want    int
				}{{-time.Hour, time.Minute, 1}, {time.Second, 10 * time.Second, 1}, {time.Second, 20 * time.Second, 2}} {
					clear(w.sampled)
					first := limitEvents(t, f.store, codexThread)[0]["created_at"].(time.Time)
					w.samples[codexThread] = codexSample{old, first.Add(tc.at)}
					w.sample(context.Background(), first.Add(tc.now))
					f.settle()
					if n := len(limitEvents(t, f.store, codexThread)); n != tc.want {
						t.Errorf("a count of %v after the sample, seen %v after it: %d samples, want %d", tc.at, tc.now, n, tc.want)
					}
				}
			})
		})
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// flaky fails the writes of lines while down is set.
type flaky struct {
	session.Store
	down atomic.Bool
}

func (s *flaky) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	if s.down.Load() {
		return errors.New("store down")
	}
	return s.Store.UpsertTranscriptLines(ctx, lines)
}

func TestAStoreThatIsDownIsTriedAgain(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		st := &flaky{Store: linestore.Wrap(storeUnderTest)}
		st.down.Store(true)
		f := newCodexFixture(t, st, nil).start()
		text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 3)
		f.write(t, rolloutName("10-00-00", codexThread), text)
		eventually(t, "the failure", func() bool { return f.logs.String() != "" })
		time.Sleep(150 * time.Millisecond)
		if n := strings.Count(f.logs.String(), "\n"); n != 1 {
			t.Errorf("%d log lines:\n%s", n, f.logs)
		}
		st.down.Store(false)
		f.holds(t, codexThread, "", text)
		f.logs.mu.Lock()
		f.logs.buf.Reset()
		f.logs.mu.Unlock()
	})
}

// A failure that lasts is said in the report, until the file is stored.
func TestAFileThatKeepsFailingIsReported(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		st := &flaky{Store: linestore.Wrap(storeUnderTest)}
		st.down.Store(true)
		f := newCodexFixture(t, st, nil)
		if f.d.codex.patience != codexPatience {
			t.Errorf("patience = %v", f.d.codex.patience)
		}
		f.d.codex.patience = 150 * time.Millisecond
		f.start()
		one, two := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 3), rolloutText(codexThread, codexThread, "2026-12-23T11:00:00Z", "/work", 2)
		first := f.write(t, rolloutName("10-00-00", codexThread), one)
		f.write(t, rolloutName("11-00-00", codexThread), two)
		eventually(t, "the failure", func() bool { return f.logs.String() != "" })
		if s := f.stopped("store-error"); s != nil {
			t.Errorf("reported at once: %+v", s)
		}
		eventually(t, "the reports", func() bool { return len(f.d.codexReport().Stopped) == 2 })
		if s := f.stopped("store-error"); s == nil || s.SessionID != codexThread || s.File != filepath.Join("2026", "12", "23", filepath.Base(first)) {
			t.Errorf("report = %+v", s)
		}
		time.Sleep(100 * time.Millisecond)
		if n := strings.Count(f.logs.String(), "\n"); n != 4 { // for each file the first failure and the report
			t.Errorf("%d log lines:\n%s", n, f.logs)
		}
		st.down.Store(false)
		f.holds(t, codexThread, "", one, two)
		eventually(t, "the end of the reports", func() bool { return len(f.d.codexReport().Stopped) == 0 })
		f.logs.mu.Lock()
		f.logs.buf.Reset()
		f.logs.mu.Unlock()
	})
}

func TestAFileThatCannotBeReadIsReported(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	for name, of := range map[string]func(string) string{
		"the file":   func(path string) string { return path },
		"its folder": filepath.Dir,
	} {
		t.Run(name, func(t *testing.T) {
			f := newCodexFixture(t, linestore.Wrap(memsession.New()), nil)
			f.d.codex.patience = 0
			path := f.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 1))
			f.start()
			f.holds(t, codexThread, "", readText(t, path))
			closed := of(path)
			info, err := os.Stat(closed)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(closed, info.Mode()) })
			appendText(t, path, rolloutLines("more", 1))
			text := readText(t, path)
			if err := os.Chmod(closed, 0); err != nil {
				t.Fatal(err)
			}
			// The watch can have read the line before the file was closed.
			later := time.Now().Add(time.Second)
			if name == "the file" {
				if err := os.Chtimes(path, later, later); err != nil {
					t.Fatal(err)
				}
			}
			eventually(t, "the report", func() bool { return f.stopped("unreadable") != nil })
			if s := f.stopped("unreadable"); s.ThreadID != codexThread {
				t.Errorf("report = %+v", s)
			}
			if err := os.Chmod(closed, info.Mode()); err != nil {
				t.Fatal(err)
			}
			f.holds(t, codexThread, "", text)
			eventually(t, "the end of the report", func() bool { return len(f.d.codexReport().Stopped) == 0 })
			f.logs.mu.Lock()
			defer f.logs.mu.Unlock()
			if n := strings.Count(f.logs.buf.String(), "could not be stored"); n != 1 {
				t.Errorf("the failure was logged %d times", n)
			}
			f.logs.buf.Reset()
		})
	}
}

// A backfill of the same folder, as another process, beside the daemon that
// follows files that grow: each line is stored once, and neither of the two
// reports a file.
func TestABackfillBesideTheDaemon(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		const threads = 4
		id := func(n int) string { return fmt.Sprintf("01a2b000-0000-7000-8000-1000000000%02d", n) }
		f := newCodexFixture(t, nil, nil)
		paths, texts := map[string]string{}, map[string]string{}
		for n := range threads {
			at := fmt.Sprintf("10-00-%02d", n)
			texts[id(n)] = rolloutText(id(n), id(n), "2026-12-23T10:00:00Z", "/work", 520)
			paths[id(n)] = f.write(t, rolloutName(at, id(n)), texts[id(n)])
			sub := id(n + 50)
			texts[sub] = rolloutText(sub, id(n), "2026-12-23T10:00:00Z", "/work", 3)
			paths[sub] = f.write(t, rolloutName(at, sub), texts[sub])
		}
		// The daemon does not follow this one, which is older than a day.
		old := f.write(t, rolloutName("09-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-20T10:00:00Z", "/work", 3))
		if past := time.Now().Add(-48 * time.Hour); os.Chtimes(old, past, past) != nil {
			t.Fatal("Chtimes failed")
		}
		f.start()
		for n := range threads {
			f.holds(t, id(n), "", texts[id(n)])
			f.holds(t, id(n), id(n+50), texts[id(n+50)])
		}
		for round := range 6 {
			for key, path := range paths {
				more := rolloutLinesNow(fmt.Sprint(key, round), 1+round%3)
				texts[key] += more
				appendText(t, path, more)
			}
			stats, err := backfill.RunCodex(context.Background(), &codex.Capture{Store: f.store, AccountID: testAccount, Root: codex.Root(f.root)}, nil)
			if err != nil || len(stats.Stopped) != 0 || stats.LeftOut != 0 || stats.Files != 2*threads+1 {
				t.Fatalf("round %d: %+v, %v", round, stats, err)
			}
		}
		for n := range threads {
			f.holds(t, id(n), "", texts[id(n)])
			f.holds(t, id(n), id(n+50), texts[id(n+50)])
		}
		f.holds(t, codexThread, "", readText(t, old))
		if s := f.d.codexReport().Stopped; len(s) != 0 {
			t.Errorf("the daemon stopped %+v", s)
		}
	})
}

// A folder can give way to a file of its name. What was in it is gone.
func TestAFileWhoseFolderIsGoneIsNotReported(t *testing.T) {
	f := newCodexFixture(t, linestore.Wrap(memsession.New()), nil)
	f.d.codex.patience = 0
	path := f.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 1))
	f.d.codex.step(t.Context())
	if len(f.d.codex.files) != 1 {
		t.Fatalf("%d files are followed, want 1", len(f.d.codex.files))
	}
	day := filepath.Dir(path)
	if err := errors.Join(os.Rename(day, day+"-old"), os.WriteFile(day, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	f.d.codex.nextSweep = time.Now().Add(time.Hour)
	f.d.codex.step(t.Context())
	if s := f.d.codexReport().Stopped; len(s) != 0 || len(f.d.codex.files) != 0 {
		t.Errorf("reported %+v, %d files are followed; want none", s, len(f.d.codex.files))
	}
}

func TestIdleCodexFilesAreNotOpened(t *testing.T) {
	f := newCodexFixture(t, linestore.Wrap(memsession.New()), nil)
	old := time.Now().Add(-48 * time.Hour)
	for i := range 2000 {
		id := fmt.Sprintf("01a2b000-0000-7000-8000-%012d", 100+i)
		path := f.write(t, rolloutName("10-00-00", id), rolloutText(id, id, "2026-12-21T10:00:00Z", "/work", 1))
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 1)
	f.write(t, rolloutName("11-00-00", codexThread), text)
	opened := watchOpens(t, f.root)
	f.start()
	f.holds(t, codexThread, "", text)
	time.Sleep(100 * time.Millisecond)
	for name := range opened() {
		if !strings.Contains(name, codexThread) && strings.HasSuffix(name, ".jsonl") {
			t.Fatalf("%s was opened", name)
		}
	}
	time.Sleep(200 * time.Millisecond) // many ticks and sweeps with no change
	for name := range opened() {
		if strings.HasSuffix(name, ".jsonl") {
			t.Errorf("%s was opened again", name)
		}
	}
	// An old session that goes on is taken up, and so is an old file that
	// comes to the folder.
	const resumed = "01a2b000-0000-7000-8000-000000000107"
	path := filepath.Join(f.root, "2026", "12", "23", rolloutName("10-00-00", resumed))
	appendText(t, path, rolloutLines("resumed", 1))
	f.holds(t, resumed, "", readText(t, path))
	tmp := filepath.Join(f.tmp, "copied.jsonl")
	const copied = "01a2b000-0000-7000-8000-00000000ffff"
	if err := errors.Join(os.WriteFile(tmp, []byte(rolloutText(copied, copied, "2026-12-21T10:00:00Z", "/work", 1)), 0o600), os.Chtimes(tmp, old, old),
		os.Rename(tmp, filepath.Join(filepath.Dir(path), rolloutName("10-00-00", copied)))); err != nil {
		t.Fatal(err)
	}
	f.holds(t, copied, "", rolloutText(copied, copied, "2026-12-21T10:00:00Z", "/work", 1))
}

func TestStatusRoute(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newCodexFixture(t, nil, nil)
		var got daemonsock.Report
		code, body := f.get(t, daemonsock.PathStatus)
		if err := json.Unmarshal([]byte(body), &got); code != http.StatusOK || err != nil {
			t.Fatalf("%d %s, %v", code, body, err)
		}
		if !got.Codex.Capture || got.Codex.SessionsDir != f.root || got.Codex.HooksMissing == nil || got.Codex.Stopped == nil {
			t.Errorf("report = %s", body)
		}
		// With a socket the route is there and not on the port.
		opts := f.d.opts
		opts.Socket = "/nowhere/daemon.sock"
		d := New(opts)
		defer d.shutdown()
		for socket, want := range map[bool]int{true: http.StatusOK, false: http.StatusForbidden} {
			rec := httptest.NewRecorder()
			d.handler(socket).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, daemonsock.PathStatus, nil))
			if rec.Code != want {
				t.Errorf("socket %v: %d, want %d", socket, rec.Code, want)
			}
		}
	})
}

// Without a socket (Windows) the port answers, but not to a web page whose name
// leads to this machine, nor to another machine.
func TestStatusOnThePortIsForThisMachine(t *testing.T) {
	f := newCodexFixture(t, linestore.Wrap(memsession.New()), nil)
	for _, c := range []struct {
		remote, host string
		want         int
	}{
		{"127.0.0.1:5000", "127.0.0.1:7685", http.StatusOK},
		{"127.0.0.1:5000", "LocalHost:7685", http.StatusOK},
		{"[::1]:5000", "[::1]:7685", http.StatusOK},
		{"[::1]:5000", "[::1]", http.StatusOK},
		{"127.0.0.1:5000", "127.0.0.1", http.StatusOK},
		{"127.0.0.1:5000", "pages.example:7685", http.StatusForbidden},
		{"127.0.0.1:5000", "127.0.0.1.pages.example:7685", http.StatusForbidden},
		{"127.0.0.1:5000", "", http.StatusForbidden},
		{"192.0.2.7:5000", "127.0.0.1:7685", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodGet, daemonsock.PathStatus, nil)
		req.RemoteAddr, req.Host = c.remote, c.host
		rec := httptest.NewRecorder()
		f.d.Handler().ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("from %s for host %q: %d, want %d", c.remote, c.host, rec.Code, c.want)
		}
		if c.want != http.StatusOK && strings.Contains(rec.Body.String(), "sessions_dir") {
			t.Errorf("from %s for host %q: %s", c.remote, c.host, rec.Body)
		}
	}
}

func TestRunWatchesTheCodexRoot(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newCodexFixture(t, nil, nil)
		text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 2)
		f.write(t, rolloutName("10-00-00", codexThread), text)
		addr := freeAddr(t)
		stop, done := startRun(t, f.d, addr)
		waitHealthy(t, addr)
		f.holds(t, codexThread, "", text)
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func TestWarmReadsTheFolderOfARollout(t *testing.T) {
	r := newWarmRecorder(false)
	f := newCodexFixture(t, linestore.Wrap(memsession.New()), func(o *Options) { o.Warm = r.warm })
	old, new, named := t.TempDir(), t.TempDir(), t.TempDir()
	path := f.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", old, 1)+turnLine(old, "m")+turnLine(new, "m")+rolloutLines("x", 2))
	ev := codexHook("UserPromptSubmit", codexThread, path)
	ev["cwd"] = named
	f.sendDoc(t, ev)
	eventually(t, "the warm", func() bool { return r.count(new) == 1 })
	// A rollout of another session says nothing about this one.
	ev = codexHook("UserPromptSubmit", codexChild, path)
	ev["cwd"] = named
	f.sendDoc(t, ev)
	eventually(t, "the warm of the event's folder", func() bool { return r.count(named) == 1 })
	if r.count(old) != 0 {
		t.Error("the first folder was warmed")
	}
}

// session restore writes below a daemon that watches. The files come with their
// bytes, or with the marks of redaction, for a file that is gone since long or
// that the daemon still follows: nothing is stored twice or reported, the
// session stays as old as it is, and what Codex adds is stored.
func TestARestoredCodexFileIsNoNews(t *testing.T) {
	const secret = "sk-abcdefghijklmnopqrstuvwx"
	eachStore(t, func(t *testing.T) {
		for name, folder := range map[string]string{"as written": "/work", "masked": "/work/" + secret} {
			for _, followed := range []bool{false, true} {
				t.Run(fmt.Sprint(name, ", followed ", followed), func(t *testing.T) {
					masks, _ := redact.New(nil)
					store := redact.Wrap(linestore.Wrap(storeUnderTest), masks, nil)
					f := newCodexFixture(t, store, nil).start()
					text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", folder, 5)
					stored := strings.ReplaceAll(text, secret, "[REDACTED:api-key]")
					path := f.write(t, rolloutName("10-00-00", codexThread), text)
					f.holds(t, codexThread, "", stored)
					// The daemon stores the lines, and then when the session was last seen.
					eventually(t, "last_seen of the file", func() bool {
						d := sessionDoc(f.store, codexThread)
						return !reflect.DeepEqual(d["last_seen"], d["started_at"])
					})
					if !followed {
						f = f.again(t).start()
						time.Sleep(50 * time.Millisecond) // it has listed the folder
					}
					before := sessionDoc(f.store, codexThread)
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
					if !followed {
						time.Sleep(50 * time.Millisecond)
					}
					res, err := restore.Session(context.Background(), f.store, testAccount, restore.Args{SessionID: codexThread, CodexSessionsDir: f.root}, "")
					if err != nil || res.FilesWritten != 1 {
						t.Fatalf("%+v, %v", res, err)
					}
					time.Sleep(150 * time.Millisecond)
					if r := f.d.codexReport(); len(r.Stopped)+len(r.HooksMissing) != 0 {
						t.Errorf("report = %+v", r)
					}
					f.holds(t, codexThread, "", stored)
					after := sessionDoc(f.store, codexThread)
					for _, key := range []string{"last_seen", "rollout_files", "transcript_path", "cwd"} {
						if !reflect.DeepEqual(before[key], after[key]) {
							t.Errorf("%s = %v, was %v", key, after[key], before[key])
						}
					}
					more := rolloutLinesNow("resumed", 2)
					appendText(t, path, more)
					f.holds(t, codexThread, "", stored, more)
					if r := f.d.codexReport(); len(r.Stopped) != 0 {
						t.Errorf("report = %+v", r)
					}
					f.stop()
					if _, err := f.store.DeleteSessions(context.Background(), session.ForgetQuery{AccountID: testAccount, SessionIDs: []string{codexThread}}); err != nil {
						t.Fatal(err)
					}
				})
			}
		}
	})
}
