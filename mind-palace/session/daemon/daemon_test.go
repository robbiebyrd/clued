package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/otel"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

const testAccount = "test-account-uuid"

// storeUnderTest is the store of the running eachStore subtest, nil
// outside one.
var storeUnderTest session.Store

// eachStore runs fn against every store the environment provides.
func eachStore(t *testing.T, fn func(t *testing.T)) {
	t.Helper()
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		storeUnderTest = st
		defer func() { storeUnderTest = nil }()
		fn(t)
	})
}

// syncBuffer is a log sink safe for concurrent writers.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// failingInserts is a real store whose hook-event inserts fail.
type failingInserts struct{ session.Store }

func (failingInserts) InsertHookEvent(context.Context, session.Doc) error {
	return errors.New("store down")
}

// fakeGit reports an origin for directories named "repo" only.
func fakeGit(_ context.Context, dir string) (string, string) {
	if filepath.Base(dir) == "repo" {
		return "https://github.com/test/repo.git", "main"
	}
	return "", ""
}

type fixture struct {
	d      *Daemon
	store  session.Store
	srv    *httptest.Server
	logs   *syncBuffer
	tmp    string
	walDir string
}

func newOptions(t *testing.T, store session.Store, logs *syncBuffer) (Options, string) {
	t.Helper()
	tmp := t.TempDir()
	return Options{
		Config: session.Config{
			WalPath:        filepath.Join(tmp, "wal", "events.wal"),
			ProjectsDir:    filepath.Join(tmp, "projects"),
			FileHistoryDir: filepath.Join(tmp, "file-history"),
		},
		Store:            store,
		AccountID:        testAccount,
		Host:             session.HostInfo{Hostname: "test-host"},
		Git:              fakeGit,
		Logger:           slog.New(slog.NewTextHandler(logs, nil)),
		Tail:             tail.Options{Interval: 10 * time.Millisecond, WaitInterval: 10 * time.Millisecond, Logger: slog.New(slog.NewTextHandler(logs, nil))},
		EnrichInterval:   20 * time.Millisecond,
		WALFlushInterval: 20 * time.Millisecond,
	}, tmp
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	logs := &syncBuffer{}
	store := storeUnderTest
	if store == nil {
		t.Fatal("newFixture runs inside eachStore: outside it the last subtest's store is already closed")
	}
	opts, tmp := newOptions(t, store, logs)
	d := New(opts)
	srv := httptest.NewServer(d.Handler())
	t.Cleanup(func() {
		srv.Close()
		d.shutdown()
		if out := logs.String(); out != "" {
			t.Errorf("unexpected daemon log output:\n%s", out)
		}
	})
	return &fixture{d: d, store: store, srv: srv, logs: logs, tmp: tmp}
}

func (f *fixture) post(t *testing.T, body string) (int, string) {
	t.Helper()
	res, err := http.Post(f.srv.URL+"/event", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func (f *fixture) get(t *testing.T, path string) (int, string) {
	t.Helper()
	res, err := http.Get(f.srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// hostname reads host.hostname whether the store returns the struct it was
// given (memsession) or a nested document (mongosession).
func hostname(ev session.Doc) string {
	if h, ok := ev["host"].(session.HostInfo); ok {
		return h.Hostname
	}
	name, _ := ev.Map("host").String("hostname")
	return name
}

func hookEvents(t *testing.T, s session.Store) []session.Doc {
	t.Helper()
	docs, err := s.Unenriched(context.Background(), "hook_events", "none", 1000)
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

func sessionDoc(s session.Store, id string) session.Doc {
	d, err := s.GetSession(context.Background(), testAccount, id)
	if err != nil {
		return nil
	}
	return d
}

func TestHealth(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		code, body := f.get(t, "/health")
		if code != 200 || body != "ok" {
			t.Fatalf("got %d %q", code, body)
		}
	})
}

func TestUnknownRoutesReturn404(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		if code, _ := f.get(t, "/unknown"); code != 404 {
			t.Fatalf("GET /unknown: %d", code)
		}
		if code, _ := f.get(t, "/event"); code != 404 {
			t.Fatalf("GET /event: %d", code)
		}
		res, err := http.Post(f.srv.URL+"/health", "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 404 {
			t.Fatalf("POST /health: %d", res.StatusCode)
		}
	})
}

func TestEventIsStoredWithAccountHostAndTimestamp(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		before := time.Now().Truncate(time.Millisecond) // stores keep milliseconds
		code, body := f.post(t, `{"session_id":"s1","type":"PreToolUse","tool_name":"Bash"}`)
		if code != 200 || body != "ok" {
			t.Fatalf("got %d %q", code, body)
		}
		evs := hookEvents(t, f.store)
		if len(evs) != 1 {
			t.Fatalf("want 1 event, got %d", len(evs))
		}
		ev := evs[0]
		if ev["tool_name"] != "Bash" || ev["account_id"] != testAccount {
			t.Fatalf("event: %v", ev)
		}
		if hostname(ev) != "test-host" {
			t.Fatalf("host: %v", ev["host"])
		}
		if at, ok := ev["created_at"].(time.Time); !ok || at.Before(before) {
			t.Fatalf("created_at: %v", ev["created_at"])
		}
	})
}

func TestMalformedJSONReturns400(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		for _, body := range []string{`{not json`, `null`, `[1]`} {
			code, msg := f.post(t, body)
			if code != 400 || msg == "" {
				t.Errorf("%q: got %d %q", body, code, msg)
			}
		}
		if n := len(hookEvents(t, f.store)); n != 0 {
			t.Fatalf("bad bodies stored %d events", n)
		}
	})
}

func TestSessionCreatedAndTranscriptTailed(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		transcript := filepath.Join(f.tmp, "projects", "sess-2.jsonl")
		if err := os.MkdirAll(filepath.Dir(transcript), 0o755); err != nil {
			t.Fatal(err)
		}
		content := `{"type":"user","message":{"role":"user","content":"hello"}}` + "\nnot json\n"
		if err := os.WriteFile(transcript, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		body := fmt.Sprintf(`{"session_id":"sess-2","transcript_path":%q,"cwd":"/tmp"}`, transcript)
		if code, _ := f.post(t, body); code != 200 {
			t.Fatalf("status %d", code)
		}
		eventually(t, "session doc", func() bool { return sessionDoc(f.store, "sess-2") != nil })
		sd := sessionDoc(f.store, "sess-2")
		if sd["transcript_path"] != transcript || sd["account_id"] != testAccount {
			t.Fatalf("session: %v", sd)
		}
		eventually(t, "transcript lines", func() bool {
			n, _ := f.store.CountTranscriptLines(context.Background(), testAccount, "sess-2")
			return n == 2
		})
		lines, err := f.store.TranscriptLines(context.Background(), session.LineQuery{AccountID: testAccount, SessionID: "sess-2"})
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(lines[0]["seq"]) != "0" || fmt.Sprint(lines[1]["seq"]) != "1" {
			t.Fatalf("seq: %v %v", lines[0]["seq"], lines[1]["seq"])
		}
		if raw := lines[1].Line()["raw"]; raw != "not json" {
			t.Fatalf("non-JSON line: %v", lines[1])
		}
		if lines[0].Message()["role"] != "user" {
			t.Fatalf("parsed line: %v", lines[0])
		}
	})
}

// slowSessions takes a while to store a session, as after a slow look for its
// repository.
type slowSessions struct{ session.Store }

func (s slowSessions) UpsertSession(ctx context.Context, in session.Session) error {
	time.Sleep(100 * time.Millisecond)
	return s.Store.UpsertSession(ctx, in)
}

// A title is written once, often before the daemon knows the session. The
// session must be there to take it.
func TestATitleReadBeforeItsSessionIsStoredIsKept(t *testing.T) {
	inner, logs := memsession.New(), &syncBuffer{}
	opts, tmp := newOptions(t, linestore.Wrap(slowSessions{inner}), logs)
	d := New(opts)
	srv := httptest.NewServer(d.Handler())
	t.Cleanup(func() { srv.Close(); d.shutdown() })
	f := &fixture{d: d, store: inner, srv: srv, logs: logs, tmp: tmp}
	transcript := filepath.Join(tmp, "projects", "sess-title.jsonl")
	text := `{"type":"custom-title","customTitle":"the title"}` + "\n" + `{"type":"user","message":{"role":"user","content":"hello"}}` + "\n"
	if err := errors.Join(os.MkdirAll(filepath.Dir(transcript), 0o755), os.WriteFile(transcript, []byte(text), 0o644)); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.post(t, fmt.Sprintf(`{"session_id":"sess-title","transcript_path":%q,"cwd":"/tmp"}`, transcript)); code != 200 {
		t.Fatalf("status %d", code)
	}
	eventually(t, "the title", func() bool { return sessionDoc(inner, "sess-title")["title"] == "the title" })
	eventually(t, "both lines", func() bool {
		n, _ := inner.CountTranscriptLines(context.Background(), testAccount, "sess-title")
		return n == 2
	})
	if out := logs.String(); out != "" {
		t.Errorf("log = %q, want none", out)
	}
}

// A line too large to store is named in the log, without its content, and the
// tailing goes on: also what the line says of the session is kept.
func TestALineTooLargeToStoreIsLoggedAndPassed(t *testing.T) {
	inner, logs := memsession.New(), &syncBuffer{}
	opts, tmp := newOptions(t, linestore.Wrap(sessiontest.WithLineLimit(inner, 4096)), logs)
	d := New(opts)
	srv := httptest.NewServer(d.Handler())
	t.Cleanup(func() { srv.Close(); d.shutdown() })
	f := &fixture{d: d, store: inner, srv: srv, logs: logs, tmp: tmp}
	transcript := filepath.Join(tmp, "projects", "sess-big.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o755); err != nil {
		t.Fatal(err)
	}
	const small = `{"type":"user","message":{"role":"user","content":"hello"}}` + "\n"
	big := fmt.Sprintf(`{"type":"custom-title","customTitle":"the title","text":%q}`, strings.Repeat("secret words ", 500)) + "\n"
	if err := os.WriteFile(transcript, []byte(small+big+small), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.post(t, fmt.Sprintf(`{"session_id":"sess-big","transcript_path":%q,"cwd":"/tmp"}`, transcript)); code != 200 {
		t.Fatalf("status %d", code)
	}
	eventually(t, "the other lines", func() bool {
		n, _ := inner.CountTranscriptLines(context.Background(), testAccount, "sess-big")
		return n == 2
	})
	lines, err := inner.TranscriptLines(context.Background(), session.LineQuery{AccountID: testAccount, SessionID: "sess-big"})
	if err != nil || len(lines) != 2 || fmt.Sprint(lines[0]["seq"], lines[1]["seq"]) != "0 2" {
		t.Errorf("stored: %v, %v; want the lines 0 and 2", lines, err)
	}
	if got := sessionDoc(inner, "sess-big")["title"]; got != "the title" {
		t.Errorf("title = %v, want the one the large line gives", got)
	}
	out := logs.String()
	for _, want := range []string{"level=WARN", "too large", "session_id=sess-big", "seq=1"} {
		if !strings.Contains(out, want) {
			t.Errorf("the log lacks %s: %q", want, out)
		}
	}
	if strings.Count(out, "\n") != 1 || strings.Contains(out, "secret") || strings.Contains(out, "the title") {
		t.Errorf("log = %q, want one line without the content", out)
	}
}

func TestArtifactDirsAreWatched(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		projDir := filepath.Join(f.tmp, "projects")
		transcript := filepath.Join(projDir, "sess-art.jsonl")
		resultDir := filepath.Join(projDir, "sess-art", "tool-results")
		if err := os.MkdirAll(resultDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(resultDir, "result.txt"), []byte("daemon wired output"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.post(t, fmt.Sprintf(`{"session_id":"sess-art","transcript_path":%q}`, transcript))
		eventually(t, "tool-result blob", func() bool {
			blobs, _ := f.store.Blobs(context.Background(), testAccount, "sess-art")
			return len(blobs) == 1 && blobs[0]["content"] == "daemon wired output"
		})
	})
}

func TestTheAgentsOfWorkflowsAreWatched(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		projDir := filepath.Join(f.tmp, "projects")
		if err := os.MkdirAll(filepath.Join(projDir, "sess-wf", "subagents"), 0o755); err != nil {
			t.Fatal(err)
		}
		f.post(t, fmt.Sprintf(`{"session_id":"sess-wf","transcript_path":%q}`, filepath.Join(projDir, "sess-wf.jsonl")))
		for _, run := range []string{"wf_1", "wf_2"} {
			dir := filepath.Join(projDir, "sess-wf", "subagents", "workflows", run)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			appendLines(t, filepath.Join(dir, "agent-a.jsonl"), map[string]any{"type": "user", "run": run})
			eventually(t, "the agent of "+run, func() bool {
				docs, _ := f.store.SubagentLines(context.Background(), testAccount, "sess-wf", run+".agent-a")
				return len(docs) == 1 && docs[0]["line"].(map[string]any)["run"] == run
			})
		}
	})
}

func TestGitOriginSetAtCreation(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		repo := filepath.Join(f.tmp, "repo")
		f.post(t, fmt.Sprintf(`{"session_id":"git-now","cwd":%q}`, repo))
		eventually(t, "git origin", func() bool {
			d := sessionDoc(f.store, "git-now")
			return d != nil && d["git_origin"] == "https://github.com/test/repo.git" && d["git_branch"] == "main"
		})
	})
}

func TestNoGitOriginForNonGitCwd(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		f.post(t, `{"session_id":"git-never","cwd":"/tmp"}`)
		eventually(t, "session doc", func() bool { return sessionDoc(f.store, "git-never") != nil })
		if _, ok := sessionDoc(f.store, "git-never")["git_origin"]; ok {
			t.Fatal("git_origin must be absent")
		}
	})
}

func TestGitOriginFilledByLaterEvent(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		f.post(t, `{"session_id":"git-late","transcript_path":"`+filepath.Join(f.tmp, "projects", "late.jsonl")+`"}`)
		eventually(t, "session doc", func() bool { return sessionDoc(f.store, "git-late") != nil })
		if _, ok := sessionDoc(f.store, "git-late")["git_origin"]; ok {
			t.Fatal("git_origin should not be set yet")
		}
		f.post(t, fmt.Sprintf(`{"session_id":"git-late","cwd":%q}`, filepath.Join(f.tmp, "repo")))
		eventually(t, "git origin", func() bool {
			d := sessionDoc(f.store, "git-late")
			return d["git_origin"] == "https://github.com/test/repo.git" && d["git_branch"] == "main"
		})
	})
}

func TestEventTouchesLastSeen(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		f.post(t, `{"session_id":"touch"}`)
		eventually(t, "session doc", func() bool { return sessionDoc(f.store, "touch") != nil })
		first, _ := sessionDoc(f.store, "touch")["last_seen"].(time.Time)
		time.Sleep(20 * time.Millisecond)
		f.post(t, `{"session_id":"touch"}`)
		eventually(t, "last_seen advance", func() bool {
			at, _ := sessionDoc(f.store, "touch")["last_seen"].(time.Time)
			return at.After(first)
		})
	})
}

func TestInsertFailureFallsBackToWAL(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		logs := &syncBuffer{}
		store := failingInserts{storeUnderTest}
		opts, _ := newOptions(t, store, logs)
		d := New(opts)
		srv := httptest.NewServer(d.Handler())
		defer srv.Close()
		defer d.shutdown()

		res, err := http.Post(srv.URL+"/event", "application/json", strings.NewReader(`{"session_id":"wal-1","tool_name":"Bash"}`))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || string(b) != "ok" {
			t.Fatalf("got %d %q", res.StatusCode, b)
		}
		data, err := os.ReadFile(opts.Config.WalPath)
		if err != nil {
			t.Fatal(err)
		}
		line := string(data)
		for _, want := range []string{`"session_id":"wal-1"`, `"account_id":"` + testAccount + `"`, `"hostname":"test-host"`, `"created_at":"20`} {
			if !strings.Contains(line, want) {
				t.Errorf("WAL line missing %s: %s", want, line)
			}
		}
		if strings.Count(line, "\n") != 1 {
			t.Errorf("want one WAL line: %q", line)
		}
		if out := logs.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "hook event insert failed; appending to WAL") || !strings.Contains(out, "store down") {
			t.Errorf("expected WAL fallback warning, got logs:\n%s", out)
		}
	})
}

func startRun(t *testing.T, d *Daemon, addr string) (cancel func(), done chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done = make(chan error, 1)
	go func() { done <- d.Run(ctx, addr) }()
	return cancel, done
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func waitHealthy(t *testing.T, addr string) {
	t.Helper()
	eventually(t, "health endpoint", func() bool {
		res, err := http.Get("http://" + addr + "/health")
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == 200
	})
}

func TestRunCleansStoredOriginsInTheBackground(t *testing.T) {
	run := func(clean func(context.Context) error) (addr string, stop func() string) {
		logs := &syncBuffer{}
		opts, _ := newOptions(t, memsession.New(), logs)
		opts.CleanOrigins = clean
		addr = freeAddr(t)
		cancel, done := startRun(t, New(opts), addr)
		waitHealthy(t, addr)
		return addr, func() string {
			cancel()
			if err := <-done; err != nil {
				t.Error(err)
			}
			return logs.String()
		}
	}

	// The daemon serves while the job goes on, and the job ends with it.
	started, ended := make(chan struct{}), false
	_, stop := run(func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond)
		ended = true
		return ctx.Err()
	})
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the job did not start")
	}
	if out := stop(); !ended || strings.Contains(out, "addresses") {
		t.Errorf("the job ended: %v; the log: %s", ended, out)
	}

	// A failure is logged and does not end the daemon.
	failed := make(chan struct{})
	addr, stop := run(func(context.Context) error { defer close(failed); return errors.New("no luck") })
	<-failed
	waitHealthy(t, addr)
	if out := stop(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "no luck") {
		t.Errorf("the failure is not in the log: %s", out)
	}
}

func TestRunFlushesWALIntoStoreOnStart(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		logs := &syncBuffer{}
		store := storeUnderTest
		opts, _ := newOptions(t, store, logs)
		opts.WALFlushInterval = time.Hour
		wal := `{"session_id":"wal-flush-1","tool_name":"Bash","created_at":"2026-01-02T03:04:05Z"}` + "\n" +
			`{"session_id":"wal-flush-2","tool_name":"Read"}` + "\n"
		if err := os.MkdirAll(filepath.Dir(opts.Config.WalPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(opts.Config.WalPath, []byte(wal), 0o600); err != nil {
			t.Fatal(err)
		}
		d := New(opts)
		addr := freeAddr(t)
		cancel, done := startRun(t, d, addr)
		waitHealthy(t, addr)
		eventually(t, "flushed events", func() bool { return len(hookEvents(t, store)) == 2 })
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		evs := hookEvents(t, store)
		byID := map[string]session.Doc{}
		for _, ev := range evs {
			id, _ := ev.String("session_id")
			byID[id] = ev
		}
		if byID["wal-flush-1"]["tool_name"] != "Bash" || byID["wal-flush-2"]["tool_name"] != "Read" {
			t.Fatalf("events: %v", evs)
		}
		if at, ok := byID["wal-flush-1"]["created_at"].(time.Time); !ok || !at.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
			t.Fatalf("created_at: %v", byID["wal-flush-1"]["created_at"])
		}
		if data, _ := os.ReadFile(opts.Config.WalPath); strings.TrimSpace(string(data)) != "" {
			t.Fatalf("WAL not drained: %q", data)
		}
		if out := logs.String(); out != "" {
			t.Fatalf("unexpected logs: %s", out)
		}
	})
}

// waitingInserts is a store that holds back the event of the session
// "waiting" until it is released.
type waitingInserts struct {
	session.Store
	begun, release chan struct{}
}

func (w waitingInserts) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	if ev["session_id"] == "waiting" {
		close(w.begun)
		<-w.release
	}
	return w.Store.InsertHookEvent(ctx, ev)
}

// The daemon takes hooks while its first replay runs: a hook gives up after
// two seconds, and what it then buffers is stored twice.
func TestRunServesDuringTheFirstReplay(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		store := waitingInserts{storeUnderTest, make(chan struct{}), make(chan struct{})}
		opts, _ := newOptions(t, store, &syncBuffer{})
		opts.WALFlushInterval = time.Hour
		d := New(opts)
		if err := d.appendWAL(session.Doc{"session_id": "waiting"}); err != nil {
			t.Fatal(err)
		}
		addr := freeAddr(t)
		cancel, done := startRun(t, d, addr)
		released := sync.OnceFunc(func() { close(store.release) })
		defer func() {
			released()
			cancel()
			if err := <-done; err != nil {
				t.Error(err)
			}
		}()
		<-store.begun
		client := &http.Client{Timeout: 2 * time.Second}
		res, err := client.Post("http://"+addr+"/event", "application/json", strings.NewReader(`{"session_id":"live"}`))
		if err != nil {
			t.Fatalf("a hook during the first replay: %v", err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK || len(hookEvents(t, store)) != 1 {
			t.Errorf("status %d, %d events stored; want the hook's", res.StatusCode, len(hookEvents(t, store)))
		}
		released()
		eventually(t, "the waiting event", func() bool { return len(hookEvents(t, store)) == 2 })
	})
}

func TestRunFlushesWALPeriodically(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		logs := &syncBuffer{}
		store := storeUnderTest
		opts, _ := newOptions(t, store, logs)
		d := New(opts)
		addr := freeAddr(t)
		cancel, done := startRun(t, d, addr)
		waitHealthy(t, addr)
		// An entry that appears after start is picked up by the ticker.
		if err := d.appendWAL(session.Doc{"session_id": "late-wal"}); err != nil {
			t.Fatal(err)
		}
		eventually(t, "ticker flush", func() bool { return len(hookEvents(t, store)) == 1 })
		cancel()
		<-done
	})
}

func TestRunReturnsErrAddrInUse(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		logs := &syncBuffer{}
		opts, _ := newOptions(t, storeUnderTest, logs)
		err = New(opts).Run(context.Background(), ln.Addr().String())
		if !errors.Is(err, ErrAddrInUse) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestRunStopsCleanlyOnCancel(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		logs := &syncBuffer{}
		store := storeUnderTest
		opts, tmp := newOptions(t, store, logs)
		d := New(opts)
		addr := freeAddr(t)
		cancel, done := startRun(t, d, addr)
		waitHealthy(t, addr)
		transcript := filepath.Join(tmp, "projects", "run.jsonl")
		body := fmt.Sprintf(`{"session_id":"run-1","transcript_path":%q}`, transcript)
		res, err := http.Post("http://"+addr+"/event", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Run did not return after cancel")
		}
		if _, err := http.Get("http://" + addr + "/health"); err == nil {
			t.Fatal("server still listening")
		}
		// A tailer stopped by shutdown no longer delivers lines.
		if err := os.MkdirAll(filepath.Dir(transcript), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(transcript, []byte(`{"a":1}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
		if n, _ := store.CountTranscriptLines(context.Background(), testAccount, "run-1"); n != 0 {
			t.Fatalf("tailer still running: %d lines", n)
		}
		if out := logs.String(); out != "" {
			t.Fatalf("unexpected logs: %s", out)
		}
	})
}

func (f *fixture) expectWarn(t *testing.T, want string) {
	t.Helper()
	out := f.logs.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, want) {
		t.Fatalf("expected warning containing %q, got:\n%s", want, out)
	}
	f.logs.mu.Lock()
	f.logs.buf.Reset()
	f.logs.mu.Unlock()
}

func (f *fixture) trackedCount() int {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	return len(f.d.tracked)
}

func TestUnsafeSessionIDIsStoredButNotTracked(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		transcript := filepath.Join(f.tmp, "projects", "x.jsonl")
		for _, id := range []string{"../evil", "a/b", "..", "/abs"} {
			body := fmt.Sprintf(`{"session_id":%q,"transcript_path":%q}`, id, transcript)
			if code, _ := f.post(t, body); code != 200 {
				t.Fatalf("%q: status %d", id, code)
			}
			f.expectWarn(t, "session_id is not a single safe path element")
		}
		if n := len(hookEvents(t, f.store)); n != 4 {
			t.Fatalf("want 4 stored events, got %d", n)
		}
		if n := f.trackedCount(); n != 0 || len(f.d.stops) != 0 {
			t.Fatalf("unsafe sessions tracked: %d", n)
		}
	})
}

func TestTranscriptOutsideProjectsDirIsNotTailed(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		outside := filepath.Join(f.tmp, "elsewhere", "s.jsonl")
		if err := os.MkdirAll(filepath.Dir(outside), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outside, []byte(`{"a":1}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{outside, "relative/s.jsonl", filepath.Join(f.tmp, "projects", "..", "elsewhere", "s.jsonl"), filepath.Join(f.tmp, "projects-evil", "s.jsonl")} {
			if code, _ := f.post(t, fmt.Sprintf(`{"session_id":"out","transcript_path":%q}`, p)); code != 200 {
				t.Fatalf("%q: status %d", p, code)
			}
			f.d.mu.Lock()
			delete(f.d.tracked, "out")
			f.d.mu.Unlock()
			f.expectWarn(t, "transcript_path is outside the projects directory")
		}
		time.Sleep(100 * time.Millisecond)
		if n, _ := f.store.CountTranscriptLines(context.Background(), testAccount, "out"); n != 0 {
			t.Fatalf("outside transcript tailed: %d lines", n)
		}
		f.d.mu.Lock()
		defer f.d.mu.Unlock()
		if len(f.d.stops) != 0 {
			t.Fatalf("tailers started: %d", len(f.d.stops))
		}
	})
}

func TestOriginHeaderIsRejected(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		for _, tc := range []struct{ method, path string }{{"POST", "/event"}, {"GET", "/health"}} {
			req, _ := http.NewRequest(tc.method, f.srv.URL+tc.path, strings.NewReader(`{"session_id":"o"}`))
			req.Header.Set("Origin", "https://evil.example")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != 403 {
				t.Fatalf("%s %s: %d", tc.method, tc.path, res.StatusCode)
			}
		}
		if n := len(hookEvents(t, f.store)); n != 0 {
			t.Fatalf("cross-origin event stored: %d", n)
		}
	})
}

func TestOversizeBodyReturns413(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		big := `{"x":"` + strings.Repeat("a", maxBodyBytes) + `"}`
		code, _ := f.post(t, big)
		if code != 413 {
			t.Fatalf("got %d", code)
		}
		if n := len(hookEvents(t, f.store)); n != 0 {
			t.Fatalf("oversize event stored: %d", n)
		}
	})
}

// slowStore blocks SetGitInfoIfMissing and TouchSession until released.
type slowStore struct {
	session.Store
	release chan struct{}
}

func (s slowStore) SetGitInfoIfMissing(ctx context.Context, acc, id, o, b string) error {
	<-s.release
	return s.Store.SetGitInfoIfMissing(ctx, acc, id, o, b)
}

func (s slowStore) TouchSession(ctx context.Context, a, id string, at time.Time) error {
	<-s.release
	return s.Store.TouchSession(ctx, a, id, at)
}

func TestSlowStoreDoesNotStallHooks(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		logs := &syncBuffer{}
		store := slowStore{storeUnderTest, make(chan struct{})}
		opts, tmp := newOptions(t, store, logs)
		d := New(opts)
		srv := httptest.NewServer(d.Handler())
		defer srv.Close()
		defer d.shutdown()
		defer close(store.release)

		post := func(body string) {
			done := make(chan struct{})
			go func() {
				res, err := http.Post(srv.URL+"/event", "application/json", strings.NewReader(body))
				if err == nil {
					res.Body.Close()
				}
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("hook stalled behind a slow store")
			}
		}
		post(`{"session_id":"slow"}`)
		eventually(t, "session doc", func() bool { return sessionDoc(store, "slow") != nil })
		// Late git lookup parks in the store; further hooks must still be served.
		post(fmt.Sprintf(`{"session_id":"slow","cwd":%q}`, filepath.Join(tmp, "repo")))
		post(`{"session_id":"slow"}`)
		post(`{"session_id":"other"}`)
	})
}

// hangingInserts is a real store whose hook-event inserts block until their context ends.
type hangingInserts struct{ session.Store }

func (hangingInserts) InsertHookEvent(ctx context.Context, _ session.Doc) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestWALFlushDuringStoreOutageDoesNotBlockEvents(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		logs := &syncBuffer{}
		opts, _ := newOptions(t, hangingInserts{storeUnderTest}, logs)
		opts.StoreTimeout = 100 * time.Millisecond
		wal := `{"session_id":"w1"}` + "\n" + `{"session_id":"w2"}` + "\n" + `{"session_id":"w3"}` + "\n"
		if err := os.MkdirAll(filepath.Dir(opts.Config.WalPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(opts.Config.WalPath, []byte(wal), 0o600); err != nil {
			t.Fatal(err)
		}
		d := New(opts)
		srv := httptest.NewServer(d.Handler())
		defer srv.Close()
		defer d.shutdown()

		flushed := make(chan struct{})
		go func() {
			d.flushWAL(context.Background())
			close(flushed)
		}()
		time.Sleep(20 * time.Millisecond) // let the flush take the WAL lock

		posted := make(chan int, 1)
		go func() {
			res, err := http.Post(srv.URL+"/event", "application/json", strings.NewReader(`{"session_id":"live"}`))
			if err != nil {
				posted <- 0
				return
			}
			res.Body.Close()
			posted <- res.StatusCode
		}()
		select {
		case code := <-posted:
			if code != 200 {
				t.Errorf("event status = %d, want 200", code)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("event blocked behind a WAL flush during a store outage")
		}
		select {
		case <-flushed:
		case <-time.After(3 * time.Second):
			t.Fatal("WAL flush did not give up on a hung store")
		}

		data, err := os.ReadFile(opts.Config.WalPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"w1", "w2", "w3", "live"} {
			if !strings.Contains(string(data), `"session_id":"`+id+`"`) {
				t.Errorf("WAL lost %s: %s", id, data)
			}
		}
		// Flush and the event's own insert fail on the hung store and are logged.
		if out := logs.String(); !strings.Contains(out, "WAL flush failed") && !strings.Contains(out, "hook event insert failed") {
			t.Errorf("expected outage warnings, got:\n%s", out)
		}
	})
}

func TestSessionEndSendsTheTrace(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		got := make(chan []byte, 4)
		collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			got <- raw
		}))
		defer collector.Close()
		logs := &syncBuffer{}
		opts, tmp := newOptions(t, storeUnderTest, logs)
		opts.OTel = &otel.Exporter{Endpoint: collector.URL, StateDir: filepath.Join(tmp, "otel")}
		opts.OTelDelay = 10 * time.Millisecond
		d := New(opts)
		srv := httptest.NewServer(d.Handler())
		defer func() { srv.Close(); d.shutdown() }()
		post := func(body string) {
			res, err := http.Post(srv.URL+"/event", "application/json", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
		}
		post(`{"session_id":"s-otel","hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"t1","cwd":"/repo"}`)
		select {
		case <-got:
			t.Fatal("a trace was sent before the session ended")
		case <-time.After(50 * time.Millisecond):
		}
		post(`{"session_id":"s-otel","hook_event_name":"SessionEnd","cwd":"/repo"}`)
		select {
		case raw := <-got:
			if !strings.Contains(string(raw), `"execute_tool Bash"`) {
				t.Errorf("the trace lacks the tool span: %s", raw)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no trace reached the collector; log:\n%s", logs.String())
		}
	})
}

// codexDoc is a recorded Codex payload with the session's id and directory
// set, as the hook posts it.
func codexDoc(t *testing.T, name, sessionID, cwd, transcript string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("../../agenthook/codex/testdata/payloads/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["session_id"], doc["cwd"], doc["clued_agent"] = sessionID, cwd, "codex"
	if transcript != "" {
		doc["transcript_path"] = transcript
	}
	return doc
}

func TestACodexSessionEndSendsTheTrace(t *testing.T) {
	got := make(chan []byte, 4)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got <- raw
	}))
	defer collector.Close()
	logs := &syncBuffer{}
	opts, tmp := newOptions(t, memsession.New(), logs)
	opts.OTel = &otel.Exporter{Endpoint: collector.URL, StateDir: filepath.Join(tmp, "otel")}
	opts.OTelDelay = 10 * time.Millisecond
	d := New(opts)
	srv := httptest.NewServer(d.Handler())
	defer func() { srv.Close(); d.shutdown() }()
	post := func(doc map[string]any) {
		body, _ := json.Marshal(doc)
		res, err := http.Post(srv.URL+"/event", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	}
	post(codexDoc(t, "rec_pre_tool_use", "s-codex", "/repo", ""))
	select {
	case <-got:
		t.Fatal("a trace was sent before the session ended")
	case <-time.After(50 * time.Millisecond):
	}
	post(codexDoc(t, "rec_session_end", "s-codex", "/repo", ""))
	select {
	case raw := <-got:
		if !strings.Contains(string(raw), `"execute_tool Bash"`) {
			t.Errorf("the trace lacks the tool span: %s", raw)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no trace reached the collector; log:\n%s", logs.String())
	}
}

func TestDaemonServesOTLPLogsForItsSessions(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		f.post(t, `{"session_id":"otel-1","hook_event_name":"UserPromptSubmit","cwd":"/tmp"}`)
		eventually(t, "session doc", func() bool { return sessionDoc(f.store, "otel-1") != nil })
		export := `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"eventName":"claude_code.api_request","timeUnixNano":"1760436000000000000","attributes":[` +
			`{"key":"session.id","value":{"stringValue":"otel-1"}},{"key":"model","value":{"stringValue":"claude-opus-5-5"}},{"key":"input_tokens","value":{"stringValue":"10"}}]}]}]}]}`
		res, err := http.Post(f.srv.URL+"/v1/logs", "application/json", strings.NewReader(export))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("POST /v1/logs: %d", res.StatusCode)
		}
		events, err := f.store.OtelEvents(context.Background(), session.OtelQuery{AccountID: testAccount, SessionIDs: []string{"otel-1"}})
		if err != nil || len(events) != 1 {
			t.Fatalf("stored %d events (%v), want 1 under the daemon's account", len(events), err)
		}
		req, _ := http.NewRequest(http.MethodPost, f.srv.URL+"/v1/logs", strings.NewReader(export))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://evil.example")
		if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != http.StatusForbidden {
			t.Fatalf("a browser's POST: %v %v", res, err)
		}
	})
}

// warmRecorder is a Warm function that notes each call's root and, when
// block is set, holds the call until release is closed or its context ends.
type warmRecorder struct {
	mu      sync.Mutex
	calls   []string
	ends    []error // ctx.Err() of each blocked call as it returned
	block   bool
	release chan struct{}
}

func newWarmRecorder(block bool) *warmRecorder {
	return &warmRecorder{block: block, release: make(chan struct{})}
}

func (r *warmRecorder) warm(ctx context.Context, root string) {
	r.mu.Lock()
	r.calls = append(r.calls, root)
	r.mu.Unlock()
	if !r.block {
		return
	}
	select {
	case <-r.release:
	case <-ctx.Done():
	}
	r.mu.Lock()
	r.ends = append(r.ends, ctx.Err())
	r.mu.Unlock()
}

func (r *warmRecorder) count(root string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, c := range r.calls {
		if c == root {
			n++
		}
	}
	return n
}

func (r *warmRecorder) returned() []error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]error(nil), r.ends...)
}

// warmFixture is a daemon over a memory store with the given Warm, served
// without the periodic loops.
func warmFixture(t *testing.T, warm func(context.Context, string)) *fixture {
	t.Helper()
	logs := &syncBuffer{}
	store := memsession.New()
	opts, tmp := newOptions(t, store, logs)
	opts.Warm = warm
	d := New(opts)
	srv := httptest.NewServer(d.Handler())
	t.Cleanup(func() {
		srv.Close()
		d.shutdown()
	})
	return &fixture{d: d, store: store, srv: srv, logs: logs, tmp: tmp}
}

// transcript creates the session's transcript under the projects directory
// unless it exists.
func (f *fixture) transcript(t *testing.T, sessionID string) string {
	t.Helper()
	path := filepath.Join(f.tmp, "projects", "p", sessionID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	return path
}

// appendLines appends transcript lines, as Claude Code writes them, to the
// file at path.
func appendLines(t *testing.T, path string, lines ...map[string]any) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	enc := json.NewEncoder(file)
	for _, line := range lines {
		if err := enc.Encode(line); err != nil {
			t.Fatal(err)
		}
	}
}

// workIn records in the session's transcript that it works in cwd.
func (f *fixture) workIn(t *testing.T, sessionID, cwd string) string {
	t.Helper()
	path := f.transcript(t, sessionID)
	appendLines(t, path, map[string]any{"type": "user", "sessionId": sessionID, "cwd": cwd})
	return path
}

// send records cwd in the session's transcript and posts the event.
func (f *fixture) send(t *testing.T, event, sessionID, cwd string) {
	t.Helper()
	f.sendDoc(t, map[string]any{"hook_event_name": event, "session_id": sessionID, "cwd": cwd, "transcript_path": f.workIn(t, sessionID, cwd)})
}

func (f *fixture) sendDoc(t *testing.T, doc map[string]any) {
	t.Helper()
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if code, b := f.post(t, string(body)); code != http.StatusOK {
		t.Fatalf("%v: %d %s", doc["hook_event_name"], code, b)
	}
}

// settle waits for every background goroutine started so far, warmings
// included.
func (f *fixture) settle() { f.d.bg.Wait() }

func (f *fixture) warmRootCount() int {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	return len(f.d.warmRoots)
}

func TestWarmEventAnswersBeforeABlockedWarm(t *testing.T) {
	r := newWarmRecorder(true)
	f := warmFixture(t, r.warm)
	root := t.TempDir()

	// send returns only once the hook is answered, with Warm still held.
	f.send(t, "UserPromptSubmit", "s1", root)

	eventually(t, "the warm", func() bool { return r.count(root) == 1 })
	if ended := r.returned(); len(ended) != 0 {
		t.Fatalf("Warm had already returned: %v", ended)
	}
	close(r.release)
}

func TestWarmRunsOncePerRootAtATime(t *testing.T) {
	r := newWarmRecorder(true)
	f := warmFixture(t, r.warm)
	one, two := t.TempDir(), t.TempDir()

	for range 4 {
		f.send(t, "PostToolUse", "s1", one)
	}
	f.send(t, "PostToolUse", "s2", two)
	eventually(t, "both roots", func() bool { return r.count(one) == 1 && r.count(two) == 1 })
	time.Sleep(50 * time.Millisecond)
	if n := r.count(one); n != 1 {
		t.Fatalf("%d warms of one root ran at once", n)
	}

	close(r.release)
	f.settle()
	f.send(t, "Stop", "s1", one)
	eventually(t, "the next warm", func() bool { return r.count(one) == 2 })
}

func TestWarmContextIsBounded(t *testing.T) {
	left := make(chan time.Duration, 1)
	f := warmFixture(t, func(ctx context.Context, _ string) {
		d, ok := ctx.Deadline()
		if !ok {
			left <- -1
			return
		}
		left <- time.Until(d)
	})
	f.send(t, "SessionStart", "s1", t.TempDir())
	select {
	case d := <-left:
		if d <= 0 || d > 2*time.Second {
			t.Fatalf("time left for a warm = %v, want at most 2s", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no warm")
	}
}

func TestWarmFollowsACodexPrompt(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	root := t.TempDir()
	// The recorded payload names a Codex rollout under ~/.codex, not a
	// Claude Code transcript under the projects directory.
	f.sendDoc(t, codexDoc(t, "rec_user_prompt_submit", "s-codex", root, ""))
	eventually(t, "the warm", func() bool { return r.count(root) == 1 })
}

func TestWarmSkipsEventsAndDirectoriesThatWarmNothing(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	f.send(t, "SessionEnd", "s1", root)
	f.send(t, "PreToolUse", "s1", root)
	f.send(t, "Stop", "s1", "relative/dir")
	f.send(t, "Stop", "s1", filepath.Join(root, "gone"))
	f.send(t, "Stop", "s1", file)
	f.settle()

	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) != 0 {
		t.Fatalf("warmed %v", r.calls)
	}
}

func TestWarmFollowsANewDirectory(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	root := t.TempDir()
	f.sendDoc(t, map[string]any{
		"hook_event_name": "CwdChanged", "session_id": "s1", "cwd": t.TempDir(), "new_cwd": root,
		"transcript_path": f.workIn(t, "s1", root+"/sub/.."),
	})
	eventually(t, "the cleaned new directory", func() bool { return r.count(root) == 1 })
}

// TestWarmTakesTheDirectoryFromTheTranscript pins that the directory warmed
// is the cwd the session's transcript names last, never one the event's
// body names: /event is unauthenticated.
func TestWarmTakesTheDirectoryFromTheTranscript(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	first, last, named := t.TempDir(), t.TempDir(), t.TempDir()
	path := f.transcript(t, "s1")
	appendLines(t, path,
		map[string]any{"type": "user", "sessionId": "s1", "cwd": first},
		map[string]any{"type": "assistant", "sessionId": "s1", "cwd": last},
		map[string]any{"type": "summary", "summary": "no cwd here"},
	)
	// A line still being written is not read.
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"type":"user","cwd":"` + named); err != nil {
		t.Fatal(err)
	}
	file.Close()
	// Each event settles before the next: one that comes while the
	// session's check is still waiting replaces it, and a warm of a
	// directory still being warmed is skipped, so two events sent back to
	// back may warm once.
	for _, event := range []string{"UserPromptSubmit", "CwdChanged"} {
		f.sendDoc(t, map[string]any{
			"hook_event_name": event, "session_id": "s1", "cwd": named, "new_cwd": named, "transcript_path": path,
		})
		f.settle()
	}
	if r.count(last) != 2 || r.count(named) != 0 || r.count(first) != 0 {
		t.Errorf("warmed %v, want only the transcript's last cwd", r.calls)
	}
	if got, want := f.tracked(), (map[string][]string{last: {"s1"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("tracked = %v, want %v", got, want)
	}
}

func TestWarmNeedsACwdInTheTranscript(t *testing.T) {
	for name, lines := range map[string][]map[string]any{
		"empty":    nil,
		"no cwd":   {{"type": "summary", "summary": "s"}},
		"relative": {{"type": "user", "cwd": "relative/dir"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newWarmRecorder(false)
			f := warmFixture(t, r.warm)
			path := f.transcript(t, "s1")
			appendLines(t, path, lines...)
			f.sendDoc(t, map[string]any{"hook_event_name": "Stop", "session_id": "s1", "cwd": t.TempDir(), "transcript_path": path})
			f.expectNothingWarmed(t, r)
		})
	}
}

// TestWarmReadsTheEndOfALongTranscript pins that the cwd is read from the
// transcript's end, however long the file.
func TestWarmReadsTheEndOfALongTranscript(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	old, root := t.TempDir(), t.TempDir()
	path := f.transcript(t, "s1")
	filler := strings.Repeat("x", 64<<10)
	for range 40 {
		appendLines(t, path, map[string]any{"type": "assistant", "cwd": old, "text": filler})
	}
	appendLines(t, path, map[string]any{"type": "user", "cwd": root})
	f.sendDoc(t, map[string]any{"hook_event_name": "Stop", "session_id": "s1", "transcript_path": path})
	f.settle()
	if r.count(root) != 1 || r.count(old) != 0 {
		t.Errorf("warmed %v", r.calls)
	}
}

// TestWarmSessionLeavesTheDirectoryItsTranscriptLeft pins that a session is
// warmed in one directory, the one its transcript names last: one that
// still names the old directory after a CwdChanged keeps it until the next
// event finds the new one.
func TestWarmSessionLeavesTheDirectoryItsTranscriptLeft(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	old, next := t.TempDir(), t.TempDir()
	f.send(t, "Stop", "s1", old)
	f.settle()
	f.sendDoc(t, map[string]any{
		"hook_event_name": "CwdChanged", "session_id": "s1", "cwd": old, "new_cwd": next, "transcript_path": f.transcript(t, "s1"),
	})
	f.settle()
	if got, want := f.tracked(), (map[string][]string{old: {"s1"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("before the transcript moved: tracked = %v, want %v", got, want)
	}
	f.send(t, "PostToolUse", "s1", next)
	f.settle()
	if got, want := f.tracked(), (map[string][]string{next: {"s1"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("after: tracked = %v, want %v", got, want)
	}
}

// runWarmDaemon runs a daemon with its periodic loops, a 10 ms warm timer
// and a clock the returned function moves forward.
func runWarmDaemon(t *testing.T, warm func(context.Context, string)) (*fixture, func(time.Duration)) {
	t.Helper()
	return runWarmDaemonWith(t, warm, func(*Daemon) {})
}

// runWarmDaemonWith is runWarmDaemon with the daemon set up before it runs.
func runWarmDaemonWith(t *testing.T, warm func(context.Context, string), set func(*Daemon)) (*fixture, func(time.Duration)) {
	t.Helper()
	logs := &syncBuffer{}
	store := memsession.New()
	opts, tmp := newOptions(t, store, logs)
	opts.Warm = warm
	opts.WarmInterval = 10 * time.Millisecond
	d := New(opts)
	set(d)
	var skew atomic.Int64
	d.now = func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }
	addr := freeAddr(t)
	cancel, done := startRun(t, d, addr)
	waitHealthy(t, addr)
	t.Cleanup(func() {
		cancel()
		<-done
	})
	f := &fixture{d: d, store: store, srv: &httptest.Server{URL: "http://" + addr}, logs: logs, tmp: tmp}
	return f, func(by time.Duration) { skew.Add(int64(by)) }
}

// stops fails the test when root is still warmed after the warms under way
// have had time to finish.
func (r *warmRecorder) stops(t *testing.T, root string) {
	t.Helper()
	time.Sleep(50 * time.Millisecond)
	before := r.count(root)
	time.Sleep(100 * time.Millisecond)
	if after := r.count(root); after != before {
		t.Fatalf("the timer still warms: %d warms became %d", before, after)
	}
}

func TestWarmTimerStopsAfterThirtyIdleMinutes(t *testing.T) {
	r := newWarmRecorder(false)
	f, advance := runWarmDaemon(t, r.warm)
	root := t.TempDir()

	f.send(t, "UserPromptSubmit", "s1", root)
	eventually(t, "warms from the timer", func() bool { return r.count(root) >= 3 })
	advance(29 * time.Minute)
	n := r.count(root)
	eventually(t, "warms within 30 minutes", func() bool { return r.count(root) >= n+3 })
	advance(2 * time.Minute)
	r.stops(t, root)
	if got := f.warmRootCount(); got != 0 {
		t.Errorf("%d idle roots are still tracked", got)
	}
}

func TestWarmTimerStopsAtSessionEnd(t *testing.T) {
	r := newWarmRecorder(false)
	f, _ := runWarmDaemon(t, r.warm)
	root := t.TempDir()

	f.send(t, "UserPromptSubmit", "s1", root)
	f.send(t, "UserPromptSubmit", "s2", root)
	f.send(t, "SessionEnd", "s1", root)
	n := r.count(root)
	eventually(t, "warms for the session still open", func() bool { return r.count(root) >= n+3 })
	f.send(t, "SessionEnd", "s2", root)
	r.stops(t, root)
	if got := f.warmRootCount(); got != 0 {
		t.Errorf("%d ended roots are still tracked", got)
	}
}

func TestWarmTrackedRootsAreBounded(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	base := t.TempDir()
	var last string
	for i := range maxWarmRoots + 10 {
		last = filepath.Join(base, fmt.Sprintf("p%d", i))
		if err := os.Mkdir(last, 0o700); err != nil {
			t.Fatal(err)
		}
		f.send(t, "Stop", fmt.Sprintf("s%d", i), last)
	}
	f.settle()
	if got := f.warmRootCount(); got != maxWarmRoots {
		t.Errorf("tracked roots = %d, want %d", got, maxWarmRoots)
	}
	f.d.mu.Lock()
	_, kept := f.d.warmRoots[last]
	f.d.mu.Unlock()
	if !kept {
		t.Error("the newest root was not kept")
	}
}

func TestShutdownCancelsARunningWarm(t *testing.T) {
	r := newWarmRecorder(true)
	f := warmFixture(t, r.warm)
	root := t.TempDir()
	f.send(t, "UserPromptSubmit", "s1", root)
	eventually(t, "the warm", func() bool { return r.count(root) == 1 })

	f.d.shutdown() // returns only once the warm's goroutine has

	ended := r.returned()
	if len(ended) != 1 || !errors.Is(ended[0], context.Canceled) {
		t.Fatalf("warm ended with %v, want cancelled", ended)
	}
}

func TestWarmPanicDoesNotStopTheDaemon(t *testing.T) {
	var calls atomic.Int32
	f := warmFixture(t, func(context.Context, string) {
		calls.Add(1)
		panic("secret-value")
	})
	root := t.TempDir()
	f.send(t, "Stop", "s1", root)
	f.settle()
	f.send(t, "Stop", "s1", root)
	f.settle()

	if n := calls.Load(); n != 2 {
		t.Errorf("calls = %d, want 2", n)
	}
	out := f.logs.String()
	if strings.Count(out, "panic in context warm") != 2 || strings.Contains(out, "secret-value") {
		t.Errorf("log = %q, want one content-free line per panic", out)
	}
}

func TestNilWarmTracksNothing(t *testing.T) {
	f := warmFixture(t, nil)
	f.send(t, "UserPromptSubmit", "s1", t.TempDir())
	f.settle()
	if got := f.warmRootCount(); got != 0 {
		t.Errorf("tracked roots = %d, want 0", got)
	}
	if out := f.logs.String(); out != "" {
		t.Errorf("logs = %q", out)
	}
}

// tracked returns the sessions the warm timer holds for each directory.
func (f *fixture) tracked() map[string][]string {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	out := map[string][]string{}
	for root, sessions := range f.d.warmRoots {
		out[root] = slices.Sorted(maps.Keys(sessions))
	}
	return out
}

// expectNothingWarmed settles the daemon and fails when anything was warmed
// or tracked.
func (f *fixture) expectNothingWarmed(t *testing.T, r *warmRecorder) {
	t.Helper()
	f.settle()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) != 0 {
		t.Errorf("warmed %v", r.calls)
	}
	if got := f.tracked(); len(got) != 0 {
		t.Errorf("tracked %v", got)
	}
}

func TestWarmSkipsADirectoryOfAnotherUser(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	f.d.ownedByUser = func(os.FileInfo) bool { return false }

	f.send(t, "UserPromptSubmit", "s1", t.TempDir())

	f.expectNothingWarmed(t, r)
}

func TestWarmNeedsATranscriptUnderTheProjectsDirectory(t *testing.T) {
	// The file outside names a usable directory: only its place refuses it.
	outside := filepath.Join(t.TempDir(), "s1.jsonl")
	appendLines(t, outside, map[string]any{"type": "user", "cwd": t.TempDir()})
	for name, transcript := range map[string]func(projects string) string{
		"none":     func(string) string { return "" },
		"relative": func(string) string { return "projects/p/s1.jsonl" },
		"missing":  func(projects string) string { return filepath.Join(projects, "gone", "s1.jsonl") },
		"directory": func(projects string) string {
			dir := filepath.Join(projects, "d", "s1.jsonl")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			return dir
		},
		"outside": func(string) string { return outside },
		"dot dot": func(projects string) string {
			rel, err := filepath.Rel(projects, outside)
			if err != nil {
				t.Fatal(err)
			}
			return projects + string(filepath.Separator) + rel
		},
		"symlink out": func(projects string) string {
			link := filepath.Join(projects, "s1.jsonl")
			if err := os.Symlink(outside, link); err != nil {
				t.Skip("no symlinks:", err)
			}
			return link
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newWarmRecorder(false)
			f := warmFixture(t, r.warm)
			f.transcript(t, "other") // makes the projects directory
			f.sendDoc(t, map[string]any{
				"hook_event_name": "UserPromptSubmit", "session_id": "s1", "cwd": t.TempDir(),
				"transcript_path": transcript(filepath.Join(f.tmp, "projects")),
			})
			f.expectNothingWarmed(t, r)
		})
	}
}

func TestWarmAcceptsASymlinkedProjectsDirectory(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	real := t.TempDir()
	if err := os.Symlink(real, filepath.Join(f.tmp, "projects")); err != nil {
		t.Skip("no symlinks:", err)
	}
	root := t.TempDir()

	f.send(t, "UserPromptSubmit", "s1", root)
	f.settle()
	resolved := filepath.Join(real, "p", "s1.jsonl")
	f.sendDoc(t, map[string]any{"hook_event_name": "Stop", "session_id": "s1", "cwd": root, "transcript_path": resolved})
	f.settle()

	if n := r.count(root); n != 2 {
		t.Errorf("warms = %d, want 2", n)
	}
}

func TestWarmUnusableDirectoryTakesNoSlot(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	base := t.TempDir()
	for i := range maxWarmRoots {
		dir := filepath.Join(base, fmt.Sprintf("p%d", i))
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		f.send(t, "Stop", fmt.Sprintf("s%d", i), dir)
	}
	f.settle()
	before := f.tracked()
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	f.send(t, "Stop", "late1", filepath.Join(base, "gone"))
	f.send(t, "Stop", "late2", file)
	f.settle()

	if got := f.tracked(); !reflect.DeepEqual(got, before) {
		t.Errorf("tracked changed to %v", got)
	}
}

func TestWarmCwdChangeLeavesTheOldDirectory(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	old, next := t.TempDir(), t.TempDir()
	move := func(sessionID, to string) {
		f.sendDoc(t, map[string]any{
			"hook_event_name": "CwdChanged", "session_id": sessionID, "cwd": old, "new_cwd": to,
			"transcript_path": f.workIn(t, sessionID, to),
		})
		f.settle()
	}
	f.send(t, "Stop", "s1", old)
	f.send(t, "Stop", "s2", old)
	f.settle()

	move("s1", next)
	if got, want := f.tracked(), (map[string][]string{old: {"s2"}, next: {"s1"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("tracked = %v, want %v", got, want)
	}
	move("s2", filepath.Join(next, "gone"))
	if got, want := f.tracked(), (map[string][]string{next: {"s1"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("tracked = %v, want %v", got, want)
	}
}

// An event still being checked when its session ends or changes directory
// must not be tracked afterwards; the hooks are answered meanwhile.
func TestWarmEventOvertakenWhileBeingChecked(t *testing.T) {
	for _, name := range []string{"SessionEnd", "CwdChanged"} {
		t.Run(name, func(t *testing.T) {
			r := newWarmRecorder(false)
			f := warmFixture(t, r.warm)
			slow, next := t.TempDir(), t.TempDir()
			release, held := make(chan struct{}), make(chan struct{})
			var once sync.Once
			f.d.ownedByUser = func(info os.FileInfo) bool {
				if slowInfo, err := os.Stat(slow); err == nil && os.SameFile(info, slowInfo) {
					once.Do(func() { close(held) })
					<-release
				}
				return true
			}

			f.send(t, "Stop", "s1", slow)
			<-held
			f.sendDoc(t, map[string]any{
				"hook_event_name": name, "session_id": "s1", "cwd": slow, "new_cwd": next,
				"transcript_path": f.workIn(t, "s1", next),
			})
			close(release)
			f.settle()

			if sessions, ok := f.tracked()[slow]; ok {
				t.Errorf("the overtaken directory is tracked for %v", sessions)
			}
			if n := r.count(slow); n != 0 {
				t.Errorf("warms of the overtaken directory = %d", n)
			}
		})
	}
}

func TestWarmIgnoresLateEventsOfAnEndedSession(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	root := t.TempDir()
	f.send(t, "SessionEnd", "s1", root)

	f.send(t, "PostToolUse", "s1", root)
	f.send(t, "Stop", "s1", root)
	f.expectNothingWarmed(t, r)

	// A resumed session keeps its id.
	f.send(t, "UserPromptSubmit", "s1", root)
	f.settle()
	f.send(t, "Stop", "s1", root)
	f.settle()
	if n := r.count(root); n != 2 {
		t.Errorf("warms after the session resumed = %d, want 2", n)
	}
}

func TestWarmEndedSessionsAreBounded(t *testing.T) {
	f := warmFixture(t, newWarmRecorder(false).warm)
	for i := range maxEndedSessions + 5 {
		f.d.noteEvent(&agenthook.Event{Kind: agenthook.KindSessionEnd, NativeName: "SessionEnd", Session: agenthook.Session{ID: fmt.Sprintf("s%d", i)}})
	}
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	if n := len(f.d.ended); n != maxEndedSessions {
		t.Errorf("ended sessions kept = %d, want %d", n, maxEndedSessions)
	}
	if !slices.Contains(f.d.ended, fmt.Sprintf("s%d", maxEndedSessions+4)) {
		t.Error("the newest ended session was not kept")
	}
}

func TestWarmNeedsATranscriptNamedForTheSession(t *testing.T) {
	for name, ids := range map[string]struct{ session, file string }{
		"another session's": {"s1", "s2"},
		"no session id":     {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := newWarmRecorder(false)
			f := warmFixture(t, r.warm)
			dir := t.TempDir()
			f.sendDoc(t, map[string]any{
				"hook_event_name": "UserPromptSubmit", "session_id": ids.session, "cwd": dir,
				"transcript_path": f.workIn(t, ids.file, dir),
			})
			f.expectNothingWarmed(t, r)
		})
	}
}

// linkedRoot makes a directory reached through two symlinks, the second
// inside the first one's target, and returns the unresolved path.
func linkedRoot(t *testing.T) (root string, inner string) {
	t.Helper()
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "real", "project"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, link := range [][2]string{{"real", "inner"}, {filepath.Join("inner", "project"), "outer"}} {
		if err := os.Symlink(link[0], filepath.Join(base, link[1])); err != nil {
			t.Skip("no symlinks:", err)
		}
	}
	return filepath.Join(base, "outer"), "inner"
}

func TestWarmFollowsTrustedSymlinksAndKeepsThePath(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	root, _ := linkedRoot(t)

	f.send(t, "Stop", "s1", root)
	f.settle()

	if n := r.count(root); n != 1 {
		t.Errorf("warms of the unresolved path = %d, want 1 (calls %v)", n, r.calls)
	}
}

func TestWarmRefusesADirectoryBehindAnUntrustedSymlink(t *testing.T) {
	for _, which := range []string{"outer", "inner"} {
		t.Run(which, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("symlink owners are not checked")
			}
			r := newWarmRecorder(false)
			f := warmFixture(t, r.warm)
			root, _ := linkedRoot(t)
			f.d.trustedLink = func(info os.FileInfo) bool { return info.Name() != which }

			f.send(t, "Stop", "s1", root)

			f.expectNothingWarmed(t, r)
		})
	}
}

func TestWarmTimerRechecksSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink owners are not checked")
	}
	r := newWarmRecorder(false)
	var swapped atomic.Bool
	root, _ := linkedRoot(t)
	f, _ := runWarmDaemonWith(t, r.warm, func(d *Daemon) {
		d.trustedLink = func(os.FileInfo) bool { return !swapped.Load() }
	})

	f.send(t, "Stop", "s1", root)
	eventually(t, "warms from the timer", func() bool { return r.count(root) >= 3 })
	swapped.Store(true)
	r.stops(t, root)
}

// TestWarmBoundsTheTranscriptChecks pins that a burst of events checks at
// most one transcript per session at a time, then once more for the latest
// event that came meanwhile, and at most maxTranscriptChecks across
// sessions.
func TestWarmBoundsTheTranscriptChecks(t *testing.T) {
	r := newWarmRecorder(false)
	f := warmFixture(t, r.warm)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll) // runs before the fixture's shutdown
	var mu sync.Mutex
	inside, peak, calls := 0, 0, map[string]int{}
	f.d.ownedByUser = func(info os.FileInfo) bool {
		mu.Lock()
		inside++
		peak = max(peak, inside)
		calls[info.Name()]++
		mu.Unlock()
		<-release
		mu.Lock()
		inside--
		mu.Unlock()
		return true
	}
	base := t.TempDir()
	dir := func(i int) string {
		d := filepath.Join(base, fmt.Sprintf("p%d", i))
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		return d
	}
	burst := dir(0)
	for range 20 {
		f.send(t, "PostToolUse", "s0", burst)
	}
	for i := 1; i <= 3*maxTranscriptChecks; i++ {
		f.send(t, "PostToolUse", fmt.Sprintf("s%d", i), dir(i))
	}
	eventually(t, "checks under way", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return inside >= maxTranscriptChecks
	})
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	if peak > maxTranscriptChecks || calls["p0"] > 1 {
		t.Errorf("%d checks at once (at most %d), %d of one session", peak, maxTranscriptChecks, calls["p0"])
	}
	mu.Unlock()
	releaseAll()
	f.settle()
	mu.Lock()
	defer mu.Unlock()
	// Two checks of the burst's session, each followed by a warm, which
	// checks the directory again.
	if calls["p0"] > 4 {
		t.Errorf("the burst of 20 events made %d checks", calls["p0"])
	}
	if got := f.tracked(); len(got) != 3*maxTranscriptChecks+1 {
		t.Errorf("tracked %d directories, want every session's", len(got))
	}
}

// The local capture path: the hook posts the event with clued_agent to
// /event, and ingest records the agent on the session.
func TestACodexEventRecordsTheSessionAsCodex(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		f.sendDoc(t, codexDoc(t, "rec_user_prompt_submit", "s-codex", "/work/codex-app", ""))
		eventually(t, "the Codex session", func() bool { return sessionDoc(f.store, "s-codex") != nil })
		sd := sessionDoc(f.store, "s-codex")
		if sd["agent"] != "codex" || sd["project_path"] != "/work/codex/app" {
			t.Errorf("session = agent %v, project_path %v", sd["agent"], sd["project_path"])
		}
		// The rollout path of the recorded payload is not tailed.
		f.expectWarn(t, "transcript_path is outside the projects directory")

		f.sendDoc(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s-claude", "cwd": "/work/alpha", "clued_agent": "claude-code"})
		eventually(t, "the Claude Code session", func() bool { return sessionDoc(f.store, "s-claude") != nil })
		sd = sessionDoc(f.store, "s-claude")
		if _, has := sd["agent"]; has {
			t.Errorf("a Claude Code session has an agent key: %v", sd["agent"])
		}
		if _, has := sd["project_path"]; has {
			t.Errorf("a Claude Code session got a project_path from its hook: %v", sd["project_path"])
		}
	})
}
