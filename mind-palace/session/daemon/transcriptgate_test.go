package daemon

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// gateFixture is a daemon that excludes /secret, over a store that outlives it.
type gateFixture struct {
	*codexFixture
	inner session.Store // without the exclusion
}

func newGateFixture(t *testing.T, inner session.Store, change func(*Options)) *gateFixture {
	t.Helper()
	cfg := session.Config{ExcludePaths: []string{"/secret"}}
	st, err := redact.FromConfig(inner, cfg, redact.OnePerson())
	if err != nil {
		t.Fatal(err)
	}
	f := newCodexFixture(t, st, func(o *Options) {
		o.Config.ExcludePaths = cfg.ExcludePaths
		if change != nil {
			change(o)
		}
	})
	return &gateFixture{f, inner}
}

// restarted is a new daemon over the same store, transcripts and log.
func (f *gateFixture) restarted(t *testing.T, change func(*Options)) *gateFixture {
	t.Helper()
	f.d.shutdown()
	next := newGateFixture(t, f.inner, func(o *Options) {
		o.Config = f.d.opts.Config
		if change != nil {
			change(o)
		}
	})
	next.tmp = f.tmp
	return next
}

func prompt(cwd, path, text string) map[string]any {
	ev := map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "prompt": text}
	if cwd != "" {
		ev["cwd"] = cwd
	}
	if path != "" {
		ev["transcript_path"] = path
	}
	return ev
}

// prompts are the stored ones; any other event of a hook counts too.
func (f *gateFixture) prompts(t *testing.T) []string {
	t.Helper()
	out := []string{}
	for _, ev := range hookEvents(t, f.inner) {
		if ev["hook_event_name"] != session.StateChangedEventName {
			text, _ := ev.String("prompt")
			out = append(out, text)
		}
	}
	return out
}

func (f *gateFixture) stores(t *testing.T, want ...string) {
	t.Helper()
	f.settle()
	if got := f.prompts(t); !slices.Equal(got, want) {
		t.Errorf("stored prompts = %q, want %q", got, want)
	}
}

func (f *gateFixture) inLog(t *testing.T) int {
	t.Helper()
	raw, _ := os.ReadFile(f.d.opts.Config.WalPath)
	return strings.Count(string(raw), `"UserPromptSubmit"`)
}

func writeLines(t *testing.T, path string, lines ...map[string]any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	appendLines(t, path, lines...)
}

func in(cwd string) map[string]any {
	return map[string]any{"type": "user", "sessionId": "s1", "cwd": cwd}
}

// A daemon that was just started keeps nothing of a session whose files name an
// excluded folder, also when its first event comes from another one.
func TestAnExcludedSessionStaysSoAfterARestart(t *testing.T) {
	long := make([]map[string]any, 3000) // more than one part, on several workers
	for i := range long {
		long[i] = in("/work")
		long[i]["message"] = map[string]any{"role": "user", "content": strings.Repeat("x", 300)}
	}
	long[1700] = in("/secret/x")
	for name, c := range map[string]struct {
		main      []map[string]any
		subagent  string // a file below the session's folder that names the excluded one
		path      func(main string) string
		elsewhere bool // the event names a file that is not there
	}{
		"it began there":              {main: []map[string]any{in("/secret/x"), in("/work")}},
		"it was there later":          {main: long},
		"a subagent was":              {main: []map[string]any{in("/work")}, subagent: "subagents/agent-a.jsonl"},
		"an agent of a workflow was":  {main: []map[string]any{in("/work")}, subagent: "subagents/workflows/wf_1/agent-a.jsonl"},
		"the event names no file":     {main: []map[string]any{in("/secret/x")}, path: func(string) string { return "" }},
		"the event names another one": {main: []map[string]any{in("/secret/x")}, path: func(main string) string { return filepath.Join(filepath.Dir(main), "..", "q", "s1.jsonl") }},
		"the event names one outside": {main: []map[string]any{in("/secret/x")}, path: func(string) string { return "/elsewhere/s1.jsonl" }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGateFixture(t, linestore.Wrap(memsession.New()), nil)
			main := filepath.Join(f.tmp, "projects", "p", "s1.jsonl")
			writeLines(t, main, c.main...)
			if c.subagent != "" {
				writeLines(t, filepath.Join(f.tmp, "projects", "p", "s1", c.subagent), in("/secret/x"))
			}
			path := main
			if c.path != nil {
				path = c.path(main)
			}
			for _, cwd := range []string{"/work", "", "/work"} {
				f.sendDoc(t, prompt(cwd, path, "outside"))
			}
			f.stores(t)
			if doc := sessionDoc(f.inner, "s1"); doc != nil {
				t.Errorf("record = %v", doc)
			}
			if n := len(originals(t, f.inner, "s1", "")); n != 0 || f.inLog(t) != 0 {
				t.Errorf("%d lines are stored, %d events wait", n, f.inLog(t))
			}
			f.d.shutdown()
			if out := f.logs.String(); strings.Count(out, "not stored further") != 1 || strings.Contains(out, "secret") {
				t.Errorf("log = %s", out)
			}
			f.forgetLog()
		})
	}
}

func (f *gateFixture) forgetLog() {
	f.logs.mu.Lock()
	defer f.logs.mu.Unlock()
	f.logs.buf.Reset()
}

// The same with two daemons: what the first stored before the folder stays, and
// the second adds nothing, neither an event of its own nor one that waited, nor
// telemetry.
func TestWhatWasStoredBeforeTheFolderStaysAfterARestart(t *testing.T) {
	f := newGateFixture(t, linestore.Wrap(memsession.New()), nil)
	path := f.workIn(t, "s1", "/work")
	f.sendDoc(t, prompt("/work", path, "before"))
	f.settle()
	eventually(t, "the first line", func() bool {
		n, _ := f.inner.CountTranscriptLines(context.Background(), testAccount, "s1")
		return n == 1
	})
	appendLines(t, path, in("/secret/x"), in("/work"))
	f.sendDoc(t, prompt("/secret/x", path, "inside"))
	f.stores(t, "before")
	was := fmt.Sprint(sessionDoc(f.inner, "s1"))

	for _, first := range []string{"event", "log", "telemetry"} {
		f = f.restarted(t, nil)
		switch first {
		case "log":
			if err := f.d.appendWAL(prompt("/work", path, "waited")); err != nil {
				t.Fatal(err)
			}
			f.d.flushWAL(context.Background())
		case "telemetry":
			body := `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"eventName":"claude_code.api_request","timeUnixNano":"1760436000000000000","attributes":[{"key":"session.id","value":{"stringValue":"s1"}}]}]}]}]}`
			res, err := http.Post(f.srv.URL+"/v1/logs", "application/json", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			got, err := f.inner.OtelEvents(context.Background(), session.OtelQuery{AccountID: testAccount, SessionIDs: []string{"s1"}})
			if res.StatusCode != http.StatusOK || len(got) != 0 || err != nil {
				t.Errorf("status %d, telemetry %v, %v", res.StatusCode, got, err)
			}
		}
		f.sendDoc(t, prompt("/work", path, "after"))
		f.stores(t, "before")
		if n := f.inLog(t); n != 0 {
			t.Errorf("%s: %d events wait", first, n)
		}
		if doc := fmt.Sprint(sessionDoc(f.inner, "s1")); doc != was {
			t.Errorf("%s: the record is %v, was %v", first, doc, was)
		}
		f.d.shutdown()
		f.forgetLog()
	}
	if n, _ := f.inner.CountTranscriptLines(context.Background(), testAccount, "s1"); n != 1 {
		t.Errorf("%d lines are stored, want the first", n)
	}
}

// What needs no look, or finds nothing to look at, is stored at once.
func TestEventsThatAreStoredWithoutWaiting(t *testing.T) {
	for name, path := range map[string]func(projects string) string{
		"no file is named":          func(string) string { return "" },
		"the file is not there yet": func(p string) string { return filepath.Join(p, "p", "s1.jsonl") },
		"it is outside":             func(p string) string { return filepath.Join(p, "..", "s1.jsonl") },
		"no path":                   func(string) string { return "s1.jsonl" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newGateFixture(t, linestore.Wrap(memsession.New()), nil)
			outside := filepath.Join(f.tmp, "s1.jsonl") // it would exclude the session, but is not read
			writeLines(t, outside, in("/secret"))
			f.sendDoc(t, prompt("/work", path(filepath.Join(f.tmp, "projects")), "first"))
			f.stores(t, "first")
			if sessionDoc(f.inner, "s1") == nil {
				t.Error("the session has no record")
			}
			f.forgetLog() // that a path outside is not tailed
		})
	}
}

// A session is looked through once in a run.
func TestASessionIsLookedThroughOnce(t *testing.T) {
	f := newGateFixture(t, linestore.Wrap(memsession.New()), nil)
	path := f.workIn(t, "s1", "/work")
	ask := func() error { return f.d.ingest.MayStore(context.Background(), prompt("/work", path, "")) }
	if err := ask(); err != nil {
		t.Fatal(err)
	}
	appendLines(t, path, in("/secret"))
	if err := ask(); err != nil || f.d.transcripts.store.SessionExcluded(testAccount, "s1") {
		t.Errorf("the file was read again: %v", err)
	}
	if n, looks := len(f.d.transcripts.told), len(f.d.transcripts.looks); n != 1 || looks != 0 {
		t.Errorf("%d sessions and %d looks are kept", n, looks)
	}
}

// Without excluded folders nothing is asked, so no file is read.
func TestNoGateWithoutExcludedFolders(t *testing.T) {
	on := true
	st, err := redact.FromConfig(memsession.New(), session.Config{RedactAtCapture: &on}, redact.OnePerson())
	if err != nil {
		t.Fatal(err)
	}
	f := newCodexFixture(t, st, nil)
	if f.d.ingest.MayStore != nil || f.d.transcripts != nil {
		t.Error("there is a gate")
	}
}

// A file that cannot be read can name the folder: the event waits in the log, and
// no line is stored, until it can be.
func TestAnEventWaitsForAFileThatCannotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	for _, closed := range []string{"s1.jsonl", "s1/subagents", "s1/subagents/agent-a.jsonl", "."} {
		for _, excluded := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s excluded %v", closed, excluded), func(t *testing.T) {
				f := newGateFixture(t, linestore.Wrap(memsession.New()), nil)
				path := f.workIn(t, "s1", "/work")
				dir := filepath.Dir(path)
				cwd := "/work"
				if excluded {
					cwd = "/secret/x"
				}
				writeLines(t, filepath.Join(dir, "s1", "subagents", "agent-a.jsonl"), in(cwd))
				at := filepath.Join(dir, closed)
				info, err := os.Stat(at)
				if err != nil {
					t.Fatal(err)
				}
				open := func() { _ = os.Chmod(at, info.Mode().Perm()) }
				t.Cleanup(open)
				if err := os.Chmod(at, 0); err != nil {
					t.Fatal(err)
				}
				f.sendDoc(t, prompt("/work", path, "first"))
				f.sendDoc(t, prompt("/work", path, "second"))
				f.d.flushWAL(context.Background())
				f.stores(t)
				if n := f.inLog(t); n != 2 {
					t.Fatalf("%d events wait, want 2", n)
				}
				f.d.mu.Lock()
				tailed := len(f.d.stops)
				f.d.mu.Unlock()
				if tailed != 0 {
					t.Error("the transcript is tailed before the session is told")
				}
				f.waiting(t, "s1")

				open()
				f.d.flushWAL(context.Background())
				if n := f.inLog(t); n != 0 {
					t.Errorf("%d events still wait", n)
				}
				if excluded {
					f.stores(t)
					f.d.shutdown()
					f.left(t, "s1")
					return
				}
				f.stores(t, "first", "second")
				eventually(t, "the line", func() bool {
					n, _ := f.inner.CountTranscriptLines(context.Background(), testAccount, "s1")
					return n == 1
				})
			})
		}
	}
}

// heldRecord is a store whose session records cannot be read until release.
type heldRecord struct {
	session.Store
	held chan struct{}
}

func (s heldRecord) Unwrap() session.Store { return s.Store }

func (s heldRecord) GetSession(ctx context.Context, account, id string) (session.Doc, error) {
	select {
	case <-s.held:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return s.Store.GetSession(ctx, account, id)
}

// The hook is answered when the time is over, and the look goes on: the next one
// that asks finds it done.
func TestALookThatTakesLong(t *testing.T) {
	held := make(chan struct{})
	f := newGateFixture(t, linestore.Wrap(memsession.New()), func(o *Options) { o.Store = heldRecord{o.Store, held} })
	f.d.transcripts.budget = 20 * time.Millisecond
	path := f.workIn(t, "s1", "/work")
	f.sendDoc(t, prompt("", path, "first")) // without a folder the record is asked for
	f.sendDoc(t, prompt("/work", path, "second"))
	if got, n := f.prompts(t), f.inLog(t); len(got) != 0 || n != 2 {
		t.Fatalf("%q are stored, %d events wait", got, n)
	}
	telemetry := gatedTelemetry{f.inner, f.d.transcripts}
	if n, err := telemetry.InsertOtelEvents(context.Background(), []session.OtelEvent{{AccountID: testAccount, SessionID: "s1", Name: "api_request", Timestamp: time.Now()}}); n != 1 || err != nil {
		t.Errorf("telemetry has no log to wait in: %d are stored, %v", n, err)
	}
	f.waiting(t, "s1")
	close(held)
	f.settle()
	f.d.transcripts.budget = time.Minute
	f.d.flushWAL(context.Background())
	f.stores(t, "first", "second")
	if n := f.inLog(t); n != 0 {
		t.Errorf("%d events still wait", n)
	}
}

// The first event is stored before there is a file. When the next one finds the
// folder in it, the record that the first one made is still stored.
func TestALookKeepsTheRecordThatWasAnnounced(t *testing.T) {
	held := make(chan struct{})
	f := newGateFixture(t, linestore.Wrap(memsession.New()), func(o *Options) {
		o.Git = func(context.Context, string) (string, string) { <-held; return "", "" }
	})
	f.d.transcripts.budget = time.Minute
	f.sendDoc(t, prompt("/work", "", "first"))
	path := f.workIn(t, "s1", "/secret/x")
	time.AfterFunc(50*time.Millisecond, func() { close(held) })
	f.sendDoc(t, prompt("/work", path, "second"))
	f.stores(t, "first")
	if doc := sessionDoc(f.inner, "s1"); doc == nil || doc["cwd"] != "/work" {
		t.Errorf("record = %v, want that of the first event", doc)
	}
	f.d.shutdown()
	f.left(t, "s1")
}
