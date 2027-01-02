package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxcache"
	"github.com/robbiebyrd/clued/mind-palace/porttest"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/sessionapi"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/backfill"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

const testAccount = "acct-1"

var sessionT0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// sessionEnv points the session config at a temp tree, installs store as the
// session store, and returns the projects and file-history directories.
func sessionEnv(t *testing.T, store session.Store) (projectsDir, historyDir string) {
	t.Helper()
	dir := t.TempDir()
	projectsDir, historyDir = filepath.Join(dir, "projects"), filepath.Join(dir, "history")
	appConfig := filepath.Join(dir, "claude.json")
	if err := os.WriteFile(appConfig, []byte(`{"lastKnownAccountUuid":"`+testAccount+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLUED_PROJECTS_DIR", projectsDir)
	t.Setenv("CLUED_FILE_HISTORY_DIR", historyDir)
	t.Setenv("CLUED_CLAUDE_APP_CONFIG_PATH", appConfig)
	t.Setenv("CLUED_WAL_PATH", filepath.Join(dir, "events.wal"))
	// A daemon a test starts never takes the real OTLP port.
	_, otlpPort, _ := net.SplitHostPort(freeAddr(t))
	t.Setenv("CLUED_OTLP_PORT", otlpPort)

	prev := openSessionStore
	openSessionStore = func(context.Context, session.Config) (session.Store, error) { return store, nil }
	t.Cleanup(func() { openSessionStore = prev })
	return projectsDir, historyDir
}

// seedSessions stores two sessions: s1 (alpha, 30 lines, two commands) and
// s2 (beta, a different repository, one command).
func seedSessions(t *testing.T) session.Store {
	t.Helper()
	ctx := context.Background()
	st := memsession.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: testAccount, ProjectPath: "/work/alpha", Cwd: "/work/alpha", GitOrigin: "git@example.com:org/alpha.git", TranscriptPath: "/p/-work-alpha/s1.jsonl", LastSeen: sessionT0.Add(time.Hour)}))
	must(st.UpsertSession(ctx, session.Session{SessionID: "s2", AccountID: testAccount, ProjectPath: "/work/beta", Cwd: "/work/beta", GitOrigin: "git@example.com:org/beta.git", TranscriptPath: "/p/-work-beta/s2.jsonl", LastSeen: sessionT0}))
	var lines []session.TranscriptLine
	for i := range 30 {
		lines = append(lines, session.TranscriptLine{SessionID: "s1", Seq: i, AccountID: testAccount, Line: map[string]any{"n": i}})
	}
	must(st.UpsertTranscriptLines(ctx, lines))
	for i, m := range []struct{ session, kind, text string }{{"s1", "entry", "## 09:15 | main\nFixed the daemon restart"}, {"s2", "handoff", "Next: wire the listener"}} {
		must(st.InsertHookEvent(ctx, session.Doc{
			"session_id": m.session, "account_id": testAccount, "hook_event_name": session.MemoryEventName, "cwd": "/work/" + m.session, "created_at": sessionT0.Add(time.Duration(i) * time.Minute),
			"memory": map[string]any{"kind": m.kind, "file": "now.md", "text": m.text, "hash": "h-" + m.text},
		}))
	}
	for i, c := range []struct{ session, command string }{{"s1", "go test ./..."}, {"s1", "ls -la"}, {"s2", "go build"}} {
		must(st.InsertHookEvent(ctx, session.Doc{
			"session_id": c.session, "account_id": testAccount, "tool_name": "Bash",
			"tool_input": map[string]any{"command": c.command}, "agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.pre", "tool": map[string]any{"name": "Bash", "kind": "shell", "command": c.command}}, "created_at": sessionT0.Add(time.Duration(i) * time.Minute),
		}))
	}
	return st
}

func runSession(t *testing.T, args ...string) run {
	t.Helper()
	return runSessionConfig(t, filepath.Join(t.TempDir(), "none.json"), args...)
}

// runSessionConfig is runSession with the given session config path.
func runSessionConfig(t *testing.T, config string, args ...string) run {
	t.Helper()
	app := New()
	var out, errb bytes.Buffer
	app.Stdout, app.Stderr, app.Stdin = &out, &errb, strings.NewReader("")
	root := app.Root()
	root.SetArgs(append([]string{"session", "--config", config}, args...))
	err := root.Execute()
	app.close()
	code := 0
	if err != nil {
		code = ExitCode(err)
	}
	return run{code: code, stdout: out.String(), stderr: errb.String()}
}

// sessionResult decodes the success envelope's result.
func sessionResult(t *testing.T, r run) any {
	t.Helper()
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("unexpected failure: %+v", r)
	}
	var env struct {
		OK     bool `json:"ok"`
		Result any  `json:"result"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil || !env.OK {
		t.Fatalf("not an ok envelope: %q (%v)", r.stdout, err)
	}
	return env.Result
}

func sessionIDs(t *testing.T, result any) []string {
	t.Helper()
	var ids []string
	for _, d := range result.([]any) {
		ids = append(ids, d.(map[string]any)["session_id"].(string))
	}
	return ids
}

func TestSessionFind(t *testing.T) {
	sessionEnv(t, seedSessions(t))

	res := sessionResult(t, runSession(t, "find"))
	if got := sessionIDs(t, res); !reflect.DeepEqual(got, []string{"s1", "s2"}) {
		t.Errorf("find ids = %v, want newest first [s1 s2]", got)
	}
	if n := res.([]any)[0].(map[string]any)["event_count"]; n != float64(30) {
		t.Errorf("event_count = %v, want 30", n)
	}
	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{"find", "--project-path", "ALPHA"}, []string{"s1"}},
		{[]string{"find", "--git-origin", "org/beta"}, []string{"s2"}},
		{[]string{"find", "--query", "/work/b"}, []string{"s2"}},
		{[]string{"find", "--limit", "1"}, []string{"s1"}},
	} {
		if got := sessionIDs(t, sessionResult(t, runSession(t, c.args...))); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v = %v, want %v", c.args, got, c.want)
		}
	}
}

func TestSessionFindAgent(t *testing.T) {
	st := seedSessions(t)
	if err := st.UpsertSession(context.Background(), session.Session{SessionID: "s3", AccountID: testAccount, Agent: session.AgentCodex, ProjectPath: "/work/gamma", LastSeen: sessionT0.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	sessionEnv(t, st)

	res := sessionResult(t, runSession(t, "find", "--agent", "codex"))
	if got := sessionIDs(t, res); !reflect.DeepEqual(got, []string{"s3"}) {
		t.Errorf("--agent codex = %v, want [s3]", got)
	}
	if a := res.([]any)[0].(map[string]any)["agent"]; a != "codex" {
		t.Errorf("agent = %v", a)
	}
	res = sessionResult(t, runSession(t, "find", "--agent", "claude-code"))
	if got := sessionIDs(t, res); !reflect.DeepEqual(got, []string{"s1", "s2"}) {
		t.Errorf("--agent claude-code = %v, want [s1 s2]", got)
	}
	if a := res.([]any)[0].(map[string]any)["agent"]; a != "claude-code" {
		t.Errorf("agent = %v", a)
	}
	if r := runSession(t, "find", "--agent", "cursor"); r.code != 2 || !strings.Contains(r.stderr, "BadRequest") || !strings.Contains(r.stderr, "claude-code, codex") {
		t.Errorf("--agent cursor: %+v", r)
	}
}

func TestSessionSearchCommands(t *testing.T) {
	sessionEnv(t, seedSessions(t))

	commands := func(args ...string) []string {
		var out []string
		for _, h := range sessionResult(t, runSession(t, args...)).([]any) {
			out = append(out, h.(map[string]any)["command"].(string))
		}
		return out
	}
	if got := commands("search-commands", "^go "); !reflect.DeepEqual(got, []string{"go build", "go test ./..."}) {
		t.Errorf("all sessions = %v", got)
	}
	if got := commands("search-commands", "^go ", "--session", "s1"); !reflect.DeepEqual(got, []string{"go test ./..."}) {
		t.Errorf("--session = %v", got)
	}
	if got := commands("search-commands", ".", "--git-origin", "org/beta"); !reflect.DeepEqual(got, []string{"go build"}) {
		t.Errorf("--git-origin = %v", got)
	}
	if got := commands("search-commands", ".", "--limit", "1"); !reflect.DeepEqual(got, []string{"go build"}) {
		t.Errorf("--limit = %v", got)
	}
	hit := sessionResult(t, runSession(t, "search-commands", "build")).([]any)[0].(map[string]any)
	if hit["session_id"] != "s2" || hit["project_path"] != "/work/beta" || hit["git_origin"] != "git@example.com:org/beta.git" {
		t.Errorf("hit = %v", hit)
	}
}

func TestSessionContext(t *testing.T) {
	sessionEnv(t, seedSessions(t))

	res := sessionResult(t, runSession(t, "context", "s1")).(map[string]any)
	if res["session"].(map[string]any)["session_id"] != "s1" {
		t.Errorf("session = %v", res["session"])
	}
	if !reflect.DeepEqual(res["top_commands"], []any{"ls -la", "go test ./..."}) {
		t.Errorf("top_commands = %v", res["top_commands"])
	}
	if len(res["first_lines"].([]any)) != 20 || len(res["last_lines"].([]any)) != 20 {
		t.Errorf("first/last lines = %d/%d, want 20/20", len(res["first_lines"].([]any)), len(res["last_lines"].([]any)))
	}
}

func TestSessionContextShowsTheAgent(t *testing.T) {
	st := seedSessions(t)
	if err := st.UpsertSession(context.Background(), session.Session{SessionID: "s3", AccountID: testAccount, Agent: session.AgentCodex, ProjectPath: "/work/gamma", LastSeen: sessionT0.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	sessionEnv(t, st)

	for id, want := range map[string]string{"s1": "claude-code", "s3": "codex"} {
		res := sessionResult(t, runSession(t, "context", id)).(map[string]any)
		if got := res["session"].(map[string]any)["agent"]; got != want {
			t.Errorf("context %s: agent = %v, want %s", id, got, want)
		}
	}
}

func TestSessionFull(t *testing.T) {
	sessionEnv(t, seedSessions(t))

	res := sessionResult(t, runSession(t, "full", "s1")).(map[string]any)
	if res["session_id"] != "s1" || len(res["transcript_lines"].([]any)) != 30 {
		t.Errorf("full = session %v, %d transcript lines", res["session_id"], len(res["transcript_lines"].([]any)))
	}
}

func TestSessionTranscript(t *testing.T) {
	sessionEnv(t, seedSessions(t))

	lines := sessionResult(t, runSession(t, "transcript", "s1", "--offset", "5", "--limit", "3")).([]any)
	var got []float64
	for _, l := range lines {
		got = append(got, l.(map[string]any)["line"].(map[string]any)["n"].(float64))
	}
	if !reflect.DeepEqual(got, []float64{5, 6, 7}) {
		t.Errorf("lines = %v, want n = 5 6 7", got)
	}
}

func TestSessionRestore(t *testing.T) {
	st := seedSessions(t)
	sessionEnv(t, st)
	target := t.TempDir()

	res := sessionResult(t, runSession(t, "restore", "s1", "--projects-dir", target)).(map[string]any)
	if res["files_written"] != float64(1) {
		t.Errorf("result = %v, want one file written", res)
	}
	data, err := os.ReadFile(filepath.Join(target, "-work-alpha", "s1.jsonl"))
	if err != nil || strings.Count(string(data), "\n") != 30 {
		t.Errorf("restored transcript: %d lines, err %v", strings.Count(string(data), "\n"), err)
	}

	override := t.TempDir()
	sessionResult(t, runSession(t, "restore", "s1", "--projects-dir", override, "--project-path", "/other/place"))
	if _, err := os.Stat(filepath.Join(override, "-other-place", "s1.jsonl")); err != nil {
		t.Errorf("--project-path not honoured: %v", err)
	}
}

func TestSessionRestoreDefaultsToConfiguredProjectsDir(t *testing.T) {
	projectsDir, _ := sessionEnv(t, seedSessions(t))

	sessionResult(t, runSession(t, "restore", "s1"))
	if _, err := os.Stat(filepath.Join(projectsDir, "-work-alpha", "s1.jsonl")); err != nil {
		t.Errorf("not restored into the configured projects dir: %v", err)
	}
}

func TestSessionBackfill(t *testing.T) {
	st := memsession.New()
	projectsDir, _ := sessionEnv(t, st)
	proj := filepath.Join(projectsDir, "-nonexistent-gamma")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	for id, body := range map[string]string{"b1": "{\"a\":1}\n{\"a\":2}\n", "b2": "{\"a\":3}\n"} {
		if err := os.WriteFile(filepath.Join(proj, id+".jsonl"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	res := sessionResult(t, runSession(t, "backfill")).(map[string]any)
	if want := map[string]any{"sessions": 2.0, "lines": 3.0, "left_out": 0.0}; !reflect.DeepEqual(res, want) {
		t.Errorf("result = %v, want %v", res, want)
	}
	if n, err := st.CountTranscriptLines(context.Background(), testAccount, "b1"); err != nil || n != 2 {
		t.Errorf("stored lines for b1 = %d, %v", n, err)
	}
}

// A line too large for the store is counted, and the command does not fail.
func TestSessionBackfillCountsALargeLine(t *testing.T) {
	st := memsession.New()
	projectsDir, _ := sessionEnv(t, sessiontest.WithLineLimit(st, 4096))
	proj := filepath.Join(projectsDir, "-nonexistent-gamma")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("{\"a\":1}\n{\"a\":%q}\n{\"a\":2}\n", strings.Repeat("x", 5000))
	if err := os.WriteFile(filepath.Join(proj, "b1.jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	res := sessionResult(t, runSession(t, "backfill"))
	if want := (map[string]any{"sessions": 1.0, "lines": 2.0, "left_out": 0.0, "too_large": 1.0}); !reflect.DeepEqual(res, any(want)) {
		t.Errorf("result = %v, want %v", res, want)
	}
	if n, err := st.CountTranscriptLines(context.Background(), testAccount, "b1"); err != nil || n != 2 {
		t.Errorf("stored lines = %d, %v; want 2", n, err)
	}
}

// codexFolder is a Codex sessions folder with one session of three lines and a
// compressed file, and CLUED_CODEX_SESSIONS_DIR naming it.
func codexFolder(t *testing.T) (dir, id string) {
	t.Helper()
	dir, id = filepath.Join(t.TempDir(), "sessions"), "01a2b000-0000-7000-8000-000000000001"
	t.Setenv("CLUED_CODEX_SESSIONS_DIR", dir)
	day := filepath.Join(dir, "2026", "12", "20")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"timestamp":"2026-12-20T10:00:00Z","type":"response_item","payload":{}}` + "\n"
	for name, body := range map[string]string{
		"rollout-2026-12-20T10-00-00-" + id + ".jsonl":     fmt.Sprintf(`{"timestamp":"2026-12-20T10:00:00Z","type":"session_meta","payload":{"id":%q,"timestamp":"2026-12-20T10:00:00Z","cwd":"/nonexistent/gamma"}}`, id) + "\n" + line + line,
		"rollout-2026-12-20T09-00-00-" + id + ".jsonl.zst": "x",
	} {
		if err := os.WriteFile(filepath.Join(day, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, id
}

// --codex imports the Codex folder alone, whatever codexCapture says; without
// it nothing of Codex is looked at.
func TestSessionBackfillCodex(t *testing.T) {
	st := memsession.New()
	projectsDir, _ := sessionEnv(t, st)
	dir, id := codexFolder(t)
	proj := filepath.Join(projectsDir, "-nonexistent-gamma")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "b1.jsonl"), []byte("{\"a\":1}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, lines := range []float64{3, 0} {
		res := sessionResult(t, runSession(t, "backfill", "--codex"))
		if want := map[string]any{"sessions_dir": dir, "files": 1.0, "sessions": 1.0, "lines": lines, "subagent_lines": 0.0, "left_out": 0.0, "compressed": 1.0, "stopped": []any{}}; !reflect.DeepEqual(res, any(want)) {
			t.Errorf("result = %v, want %v", res, want)
		}
	}
	for session, want := range map[string]int{id: 3, "b1": 0} {
		if n, err := st.CountTranscriptLines(context.Background(), testAccount, session); err != nil || n != want {
			t.Errorf("stored lines of %s = %d, %v; want %d", session, n, err, want)
		}
	}

	config := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(config, []byte(`{"excludePaths":["/nonexistent/gamma"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runSessionConfig(t, config, "backfill", "--codex")
	if r.code != 0 || !strings.Contains(r.stdout, `"left_out": 1`) || !strings.Contains(r.stderr, "left out") {
		t.Errorf("with the folder excluded: %+v", r)
	}

	// A folder that cannot be listed shows whether the command looks at it.
	t.Setenv("CLUED_CODEX_SESSIONS_DIR", filepath.Join(proj, "b1.jsonl", "sessions"))
	if r := runSession(t, "backfill", "--codex"); r.code == 0 || !strings.Contains(r.stderr, "Codex sessions folder cannot be read") {
		t.Errorf("a folder that cannot be read: %+v", r)
	}
	res := sessionResult(t, runSession(t, "backfill"))
	if want := map[string]any{"sessions": 1.0, "lines": 1.0, "left_out": 0.0}; !reflect.DeepEqual(res, any(want)) {
		t.Errorf("without the flag = %v, want %v", res, want)
	}
}

// A server that does not keep Codex's lines is asked for its capabilities and
// then sent nothing.
func TestSessionBackfillCodexNeedsTheCapability(t *testing.T) {
	startIn(t, t.TempDir()) // in a repository its settings are asked for first
	open := openSessionStore
	for _, keeps := range []bool{false, true} {
		sessionEnv(t, nil)
		openSessionStore = open
		_, id := codexFolder(t)
		st := memsession.New()
		var mu sync.Mutex
		var seen []string
		api := auth.Middleware(stubTokenSource{token: relayToken, account: testAccount})(sessionapi.Handler(linestore.Wrap(st), sessionapi.Options{
			TranscriptLines: keeps, Version: "1.2.3",
			Account: func(r *http.Request) (string, bool) {
				p, ok := auth.FromContext(r.Context())
				return p.AccountID, ok
			}}))
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen = append(seen, r.Method+" "+strings.TrimPrefix(r.URL.Path, sessionapi.Prefix))
			mu.Unlock()
			api.ServeHTTP(w, r)
		}))
		defer srv.Close()
		t.Setenv("CLUED_SERVER_URL", srv.URL)
		t.Setenv("CLUED_SERVER_TOKEN", relayToken)

		r := runSession(t, "backfill", "--codex")
		n, err := st.CountTranscriptLines(context.Background(), testAccount, id)
		if err != nil {
			t.Fatal(err)
		}
		if keeps {
			if sessionResult(t, r); n != 3 {
				t.Errorf("%d lines are stored, want 3", n)
			}
			continue
		}
		if r.code == 0 || r.stdout != "" || !strings.Contains(r.stderr, "importing Codex sessions needs a server from release") || strings.Contains(r.stderr, relayToken) {
			t.Errorf("an older server: %+v", r)
		}
		if n != 0 || !reflect.DeepEqual(seen, []string{"GET /capabilities"}) {
			t.Errorf("%d lines are stored after the requests %v", n, seen)
		}
	}
}

// restore writes a Codex session into codexSessionsDir, or the folder it is
// given, whatever codexCapture says.
func TestSessionRestoreCodex(t *testing.T) {
	projectsDir, _ := sessionEnv(t, linestore.Wrap(memsession.New()))
	dir, id := codexFolder(t)
	name := filepath.Join("2026", "12", "20", "rollout-2026-12-20T10-00-00-"+id+".jsonl")
	want, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	sessionResult(t, runSession(t, "backfill", "--codex"))
	if err := os.Remove(filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "sessions")
	for _, c := range []struct {
		dir  string
		args []string
	}{{dir, nil}, {other, []string{"--codex-sessions-dir", other}}} {
		res := sessionResult(t, runSession(t, append([]string{"restore", id}, c.args...)...)).(map[string]any)
		path := filepath.Join(c.dir, name)
		if res["resume_command"] != "codex resume "+id || !reflect.DeepEqual(res["files"], []any{map[string]any{"path": path, "thread_id": id}}) {
			t.Errorf("result = %v", res)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Errorf("restored %q, %v", got, err)
		}
	}
	for _, args := range [][]string{{"--projects-dir", other}, {"--project-path", "/x"}} {
		if r := runSession(t, append([]string{"restore", id}, args...)...); r.code == 0 || !strings.Contains(r.stderr, "Claude Code") {
			t.Errorf("%v: %+v", args, r)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := runSession(t, "restore", id); r.code != 10 || !strings.Contains(r.stderr, "is there already with other content") {
		t.Errorf("over another file: %+v", r)
	}
	if _, err := os.Stat(projectsDir); !os.IsNotExist(err) {
		t.Errorf("it wrote below the projects folder: %v", err)
	}
}

// A server that does not keep Codex's lines is named as the reason.
func TestSessionRestoreCodexNeedsTheCapability(t *testing.T) {
	open := openSessionStore
	for _, keeps := range []bool{false, true} {
		sessionEnv(t, nil)
		openSessionStore = open
		dir, id := codexFolder(t)
		st := linestore.Wrap(memsession.New())
		if _, err := backfill.RunCodex(context.Background(), &codex.Capture{Store: st, AccountID: testAccount, Root: codex.Root(dir)}, nil); err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(auth.Middleware(stubTokenSource{token: relayToken, account: testAccount})(sessionapi.Handler(st, sessionapi.Options{
			TranscriptLines: keeps, Version: "1.2.3",
			Account: func(r *http.Request) (string, bool) {
				p, ok := auth.FromContext(r.Context())
				return p.AccountID, ok
			}})))
		defer srv.Close()
		t.Setenv("CLUED_SERVER_URL", srv.URL)
		t.Setenv("CLUED_SERVER_TOKEN", relayToken)
		to := filepath.Join(t.TempDir(), "sessions")
		r := runSession(t, "restore", id, "--codex-sessions-dir", to)
		if keeps {
			if res := sessionResult(t, r).(map[string]any); res["files_written"] != 1.0 {
				t.Errorf("result = %v", res)
			}
			continue
		}
		if r.code != 10 || !strings.Contains(r.stderr, "1.2.3") || !strings.Contains(r.stderr, "upgrade the server") || strings.Contains(r.stderr, relayToken) {
			t.Errorf("an older server: %+v", r)
		}
		if _, err := os.Stat(to); !os.IsNotExist(err) {
			t.Errorf("the folder was made: %v", err)
		}
	}
}

func TestSessionUnknownSessionExitsNotFound(t *testing.T) {
	sessionEnv(t, seedSessions(t))

	for _, cmd := range []string{"context", "full", "transcript", "restore"} {
		r := runSession(t, cmd, "missing")
		var env struct {
			OK    bool `json:"ok"`
			Error struct {
				Kind string `json:"kind"`
			} `json:"error"`
		}
		if r.code != 4 || r.stdout != "" || json.Unmarshal([]byte(r.stderr), &env) != nil || env.OK || env.Error.Kind != "NotFound" {
			t.Errorf("%s: %+v", cmd, r)
		}
	}
}

func TestSessionBadInputExitsBadRequest(t *testing.T) {
	sessionEnv(t, seedSessions(t))

	for _, args := range [][]string{
		{"find", "--query", "("},
		{"find", "--project-path", "["},
		{"search-commands", "("},
		{"find", "--limit", "-1"},
		{"transcript", "s1", "--offset", "-1"},
	} {
		if r := runSession(t, args...); r.code != 2 || !strings.Contains(r.stderr, "BadRequest") {
			t.Errorf("%v: %+v", args, r)
		}
	}
}

func TestRootGainsOnlySessionGroup(t *testing.T) {
	groups := map[string][]string{}
	var top []string
	for _, c := range New().Root().Commands() {
		top = append(top, c.Name())
		for _, sub := range c.Commands() {
			groups[c.Name()] = append(groups[c.Name()], sub.Name())
		}
	}
	wantTop := []string{"agent-guide", "call", "config", "context", "events", "hook", "mcp", "ops", "plan", "review", "schema", "serve", "server", "session", "stores", "story", "sync"}
	if !reflect.DeepEqual(top, wantTop) {
		t.Errorf("top-level commands = %v, want %v", top, wantTop)
	}
	wantPlan := []string{"add-spec", "add-tag", "clear-effort", "clear-repo", "create", "delete", "dependencies", "get", "link", "link-story", "list", "ops", "patch", "progress", "progress-story", "progress-unstory", "ready", "remove-progress", "remove-spec", "remove-tag", "remove-web", "review", "review-key", "reviewers", "schema", "set-checkbox", "set-due-date", "set-effort", "set-milestone", "set-order", "set-planned", "set-priority", "set-progress", "set-repo", "set-status", "set-tags", "set-title", "set-type", "set-web", "template", "transitions", "unlink", "unlink-story", "update", "validate"}
	wantStory := []string{"add-criterion", "add-file", "add-spec", "add-tag", "check", "claim", "clear-effort", "clear-repo", "create", "criteria", "delete", "dependencies", "get", "link", "link-plan", "list", "log", "ops", "patch", "plan-sections", "progress", "ready", "remove-criterion", "remove-file", "remove-progress", "remove-spec", "remove-tag", "remove-web", "schema", "set-assignee", "set-checkbox", "set-due-date", "set-effort", "set-milestone", "set-order", "set-planned", "set-priority", "set-progress", "set-purpose", "set-repo", "set-status", "set-tags", "set-title", "set-type", "set-web", "template", "transitions", "unlink", "unlink-plan", "update", "validate"}
	if !reflect.DeepEqual(groups["plan"], wantPlan) {
		t.Errorf("plan group = %v", groups["plan"])
	}
	if !reflect.DeepEqual(groups["story"], wantStory) {
		t.Errorf("story group = %v", groups["story"])
	}
	wantSession := []string{"activities", "backfill", "code-sync", "config-pull", "context", "daemon", "digest", "export", "find", "forget", "full", "import", "limits", "links", "login", "logout", "mcp", "memory", "memory-ingest", "migrate", "otel-export", "otlp-env", "otlp-trust", "repo-settings", "report", "restore", "search", "search-commands", "search-memory", "status", "transcript", "usage", "whoami"}
	if !reflect.DeepEqual(groups["session"], wantSession) {
		t.Errorf("session group = %v, want %v", groups["session"], wantSession)
	}
}

// syncBuffer is a bytes.Buffer that commands running in a goroutine can write
// while the test polls it.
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

// runningCommand is a command executing in a goroutine under a cancellable context.
type runningCommand struct {
	stderr *syncBuffer
	cancel context.CancelFunc
	done   chan struct{}
	code   int // valid once done is closed
}

// startCommand runs args on a fresh App in the background.
func startCommand(t *testing.T, args ...string) *runningCommand {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	rc := &runningCommand{stderr: &syncBuffer{}, cancel: cancel, done: make(chan struct{})}
	app := New()
	app.Stdout, app.Stderr, app.Stdin = &syncBuffer{}, rc.stderr, strings.NewReader("")
	root := app.Root()
	root.SetArgs(args)
	go func() {
		err := root.ExecuteContext(ctx)
		app.close()
		rc.code = ExitCode(err)
		close(rc.done)
	}()
	t.Cleanup(func() { cancel(); <-rc.done })
	return rc
}

// privateDir is a temporary folder only the user can open: a --config
// folder the daemon's socket may live in (it never tightens one).
func privateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// wait returns the command's exit code once it has exited on its own.
func (rc *runningCommand) wait(t *testing.T) int {
	t.Helper()
	select {
	case <-rc.done:
		return rc.code
	case <-time.After(10 * time.Second):
		t.Fatal("command did not exit")
		return -1
	}
}

// stop cancels the command and returns its exit code.
func (rc *runningCommand) stop(t *testing.T) int {
	t.Helper()
	rc.cancel()
	return rc.wait(t)
}

// waitFor polls cond until it holds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// freeAddr returns a loopback address nothing is listening on: the test's own
// until it ends, where porttest.Kept.
func freeAddr(t *testing.T) string {
	t.Helper()
	return porttest.Addr(t)
}

func healthy(addr string) bool {
	resp, err := http.Get("http://" + addr + "/health")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func TestSessionDaemonServesHealthAndStopsOnCancel(t *testing.T) {
	sessionEnv(t, memsession.New())
	addr := freeAddr(t)
	dir := privateDir(t)
	rc := startCommand(t, "session", "--config", filepath.Join(dir, "none.json"), "daemon", "--addr", addr)

	waitFor(t, "daemon health", func() bool { return healthy(addr) })
	if want := "clued daemon listening on http://" + addr; !strings.Contains(rc.stderr.String(), want) {
		t.Errorf("stderr = %q, want it to contain %q", rc.stderr.String(), want)
	}
	sock := filepath.Join(dir, daemonsock.FileName)
	if daemonsock.Supported() {
		// Capture data goes to the socket next to the config, never to TCP.
		ep := daemonsock.Endpoint{Socket: sock}
		waitFor(t, "socket health", func() bool { return ep.Healthy(context.Background()) })
		if !strings.Contains(rc.stderr.String(), sock) {
			t.Errorf("stderr = %q, want it to name the socket", rc.stderr.String())
		}
		res, err := http.Post("http://"+addr+"/event", "application/json", strings.NewReader(`{"session_id":"tcp"}`))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("POST /event on TCP = %d, want 403", res.StatusCode)
		}
	}
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if porttest.Kept && healthy(addr) {
		t.Error("daemon still answers after cancel")
	}
	if _, err := os.Lstat(sock); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the socket outlived the daemon: %v", err)
	}
}

// The daemon says at its end which types of lines it could not fully read.
func TestSessionDaemonLogsNotedLinesAtItsEnd(t *testing.T) {
	sessionEnv(t, memsession.New())
	st := capturing(memsession.New(), session.Config{}, nil)
	if err := st.UpsertTranscriptLines(context.Background(), []session.TranscriptLine{
		{SessionID: "s1", Line: map[string]any{"type": "daemon-end-test", "text": "private words"}}}); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr(t)
	rc := startCommand(t, "session", "--config", filepath.Join(privateDir(t), "none.json"), "daemon", "--addr", addr)
	waitFor(t, "daemon health", func() bool { return healthy(addr) })
	if strings.Contains(rc.stderr.String(), "daemon-end-test") {
		t.Errorf("logged before the end: %s", rc.stderr.String())
	}
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if got := rc.stderr.String(); !strings.Contains(got, "daemon-end-test") || strings.Contains(got, "private") {
		t.Errorf("stderr = %q, want the type and nothing of the line", got)
	}
}

// A second daemon of the same config exits 0 with an already-running note:
// the first holds the lock next to the socket.
func TestSessionDaemonExitsZeroWhenAlreadyRunning(t *testing.T) {
	if !daemonsock.Supported() {
		t.Skip("no daemon socket on this system")
	}
	sessionEnv(t, memsession.New())
	dir := privateDir(t)
	cfg := filepath.Join(dir, "none.json")
	first := startCommand(t, "session", "--config", cfg, "daemon", "--addr", freeAddr(t))
	ep := daemonsock.Endpoint{Socket: filepath.Join(dir, daemonsock.FileName)}
	waitFor(t, "first daemon", func() bool { return ep.Healthy(context.Background()) })

	rc := startCommand(t, "session", "--config", cfg, "daemon", "--addr", freeAddr(t))
	if code := rc.wait(t); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if got := rc.stderr.String(); !strings.Contains(got, "clued daemon already running (another clued daemon holds ") || !strings.Contains(got, "daemon.lock (pid ") {
		t.Errorf("stderr = %q, want an already-running note", got)
	}
	if !ep.Healthy(context.Background()) {
		t.Error("the first daemon's socket stopped answering")
	}
	if code := first.stop(t); code != 0 {
		t.Errorf("first daemon exit code = %d", code)
	}
}

// A process holding the daemon's TCP port does not stop capture: the
// daemon warns, serves its socket alone and says so on /health and in
// daemon-status.
func TestSessionDaemonKeepsTheSocketWhenThePortIsTaken(t *testing.T) {
	if !daemonsock.Supported() {
		t.Skip("no daemon socket on this system")
	}
	sessionEnv(t, memsession.New())
	sq := newSquatter(t)
	addr := "127.0.0.1:" + sq.portString()
	dir := privateDir(t)
	cfg := filepath.Join(dir, "none.json")
	rc := startCommand(t, "session", "--config", cfg, "daemon", "--addr", addr)
	ep := daemonsock.Endpoint{Socket: filepath.Join(dir, daemonsock.FileName), Port: sq.port}
	waitFor(t, "socket health", func() bool { return ep.Healthy(context.Background()) })
	if ok, tcp := ep.Health(context.Background()); !ok || tcp != daemonsock.TCPUnavailable {
		t.Errorf("health = %v %q, want the TCP port reported unavailable", ok, tcp)
	}
	if got := daemonStatus(context.Background(), ep, 0); !strings.Contains(got, "unavailable") || !strings.HasPrefix(got, "healthy (socket ") {
		t.Errorf("daemon-status = %q", got)
	}
	if got := rc.stderr.String(); !strings.Contains(got, "capture continues on the socket") {
		t.Errorf("stderr = %q, want the warning", got)
	}
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if got := sq.hits(); len(got) != 0 {
		t.Errorf("the process on the port received %v", got)
	}
}

func TestSessionDaemonConnectFailureExitsOne(t *testing.T) {
	sessionEnv(t, memsession.New())
	openSessionStore = func(context.Context, session.Config) (session.Store, error) {
		return nil, errors.New("mongo down")
	}
	rc := startCommand(t, "session", "--config", filepath.Join(t.TempDir(), "none.json"), "daemon", "--addr", freeAddr(t))

	if code := rc.wait(t); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if got := rc.stderr.String(); !strings.Contains(got, `"ok": false`) || !strings.Contains(got, "mongo down") {
		t.Errorf("stderr = %q, want the error envelope", got)
	}
}

// startStdioCommand runs args with the stdio transport replaced by an
// in-memory pair and returns the command and a client connected to it.
func startStdioCommand(t *testing.T, args ...string) (*runningCommand, *mcp.ClientSession, context.Context) {
	t.Helper()
	serverEnd, clientEnd := mcp.NewInMemoryTransports()
	prev := stdioTransport
	stdioTransport = func() mcp.Transport { return serverEnd }
	t.Cleanup(func() { stdioTransport = prev })
	rc := startCommand(t, args...)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, clientEnd, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return rc, cs, ctx
}

func toolNames(t *testing.T, ctx context.Context, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

var sessionToolNames = []string{"find_sessions", "get_session_context", "get_full_session", "search_commands", "search_memory", "search_transcripts", "usage", "file_history", "find_errors", "get_limits", "get_activities", "get_digest", "read_transcript", "get_lines", "restore_session", "export_session", "forget_session", "prime_context", "render_context", "list_context_templates", "remember", "forget_memory", "session_links"}

func TestSessionMCPListsTheSixteenTools(t *testing.T) {
	sessionEnv(t, seedSessions(t))
	rc, cs, ctx := startStdioCommand(t, "session", "--config", filepath.Join(t.TempDir(), "none.json"), "mcp")

	names := toolNames(t, ctx, cs)
	if len(names) != len(sessionToolNames) {
		t.Errorf("tools = %v, want exactly %v", names, sessionToolNames)
	}
	for _, want := range sessionToolNames {
		if !contains(names, want) {
			t.Errorf("tool %s missing from %v", want, names)
		}
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "find_sessions", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("find_sessions: %v %+v", err, res)
	}
	if text := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, `"s1"`) {
		t.Errorf("find_sessions = %s, want the seeded session", text)
	}
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestSessionOutputTimestampsHaveExactlyThreeFractionalDigits(t *testing.T) {
	st := seedSessions(t)
	at := time.Date(2026, 10, 11, 17, 29, 21, 760_000_000, time.UTC)
	if err := st.UpsertSession(context.Background(), session.Session{SessionID: "s3", AccountID: testAccount, ProjectPath: "/work/ms", LastSeen: at}); err != nil {
		t.Fatal(err)
	}
	sessionEnv(t, st)

	r := runSession(t, "find", "--project-path", "/work/ms")

	if r.code != 0 || !strings.Contains(r.stdout, `"2026-10-11T17:29:21.760Z"`) {
		t.Fatalf("stdout = %q (code %d, stderr %q)", r.stdout, r.code, r.stderr)
	}
}

func TestSessionSearchMemory(t *testing.T) {
	sessionEnv(t, seedSessions(t))
	texts := func(args ...string) []string {
		var out []string
		for _, h := range sessionResult(t, runSession(t, args...)).([]any) {
			out = append(out, h.(map[string]any)["text"].(string))
		}
		return out
	}
	if got := texts("search-memory"); !reflect.DeepEqual(got, []string{"Next: wire the listener", "## 09:15 | main\nFixed the daemon restart"}) {
		t.Errorf("all records newest first = %v", got)
	}
	if got := texts("search-memory", "daemon"); !reflect.DeepEqual(got, []string{"## 09:15 | main\nFixed the daemon restart"}) {
		t.Errorf("pattern = %v", got)
	}
	if got := texts("search-memory", "--kind", "handoff"); !reflect.DeepEqual(got, []string{"Next: wire the listener"}) {
		t.Errorf("kind = %v", got)
	}
	if got := texts("search-memory", "--git-origin", "org/alpha"); !reflect.DeepEqual(got, []string{"## 09:15 | main\nFixed the daemon restart"}) {
		t.Errorf("git origin = %v", got)
	}
	hit := sessionResult(t, runSession(t, "search-memory", "--session", "s2")).([]any)[0].(map[string]any)
	if hit["project_path"] != "/work/beta" || hit["kind"] != "handoff" || hit["cwd"] != "/work/s2" || hit["file"] != "now.md" {
		t.Errorf("hit = %v", hit)
	}
	if r := runSession(t, "search-memory", "("); r.code == 0 {
		t.Errorf("invalid regex accepted: %+v", r)
	}
}

func TestSessionMemoryIngestIsAHiddenNoOp(t *testing.T) {
	sessionEnv(t, seedSessions(t))
	var posted int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { posted++ }))
	defer srv.Close()
	t.Setenv("CLUED_PORT", strings.TrimPrefix(srv.URL, "http://127.0.0.1:"))
	store := t.TempDir()
	if err := os.WriteFile(filepath.Join(store, "now.md"), []byte("## 10:00 | main\nShipped the ingest.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// What an old claude-remember listener runs: it must still exit 0.
	r := runSession(t, "memory-ingest", "--dir", store, "--cwd", "/work/alpha", "--quiet")
	if r.code != 0 || r.stdout != "" || r.stderr != "" || posted != 0 {
		t.Errorf("memory-ingest = %+v, posted %d", r, posted)
	}
	if r := runSession(t, "memory-ingest", "--unknown-flag"); r.code != 0 {
		t.Errorf("memory-ingest with any flag = %+v", r)
	}
	if r := runSession(t, "--help"); strings.Contains(r.stdout, "memory-ingest") {
		t.Error("memory-ingest is listed in the help")
	}
}

// remoteEnv points the session config at a temp tree like sessionEnv, but
// keeps the real openSessionStore: it configures a server instead, serving
// store behind a bearer token, and makes the MongoDB constructor fail the
// test if it is reached. It returns the number of requests the server saw.
func remoteEnv(t *testing.T, store session.Store) (requests func() int32) {
	t.Helper()
	sessionEnv(t, nil)
	openSessionStore = openSessionStoreReal
	prev := openMongoSessionStore
	openMongoSessionStore = func(context.Context, session.Config) (session.Store, error) {
		t.Error("the MongoDB store was opened in remote mode")
		return nil, errors.New("mongo must not be reached")
	}
	t.Cleanup(func() { openMongoSessionStore = prev })

	const token = "remote-test-token"
	source := stubTokenSource{token: token, account: testAccount}
	h := auth.Middleware(source)(sessionapi.Handler(store, sessionapi.Options{Account: func(r *http.Request) (string, bool) {
		p, ok := auth.FromContext(r.Context())
		return p.AccountID, ok
	}}))
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("CLUED_SERVER_URL", srv.URL)
	t.Setenv("CLUED_SERVER_TOKEN", token)
	return n.Load
}

// openSessionStoreReal is the production openSessionStore, captured before
// any test replaces it.
var openSessionStoreReal = openSessionStore

type stubTokenSource struct{ token, account string }

func (s stubTokenSource) Lookup(raw string) (auth.Principal, bool) {
	if raw != s.token {
		return auth.Principal{}, false
	}
	return auth.Principal{Name: "test", AccountID: s.account}, true
}

func TestSessionFindUsesTheRemoteStoreWhenAServerIsConfigured(t *testing.T) {
	requests := remoteEnv(t, seedSessions(t))

	res := sessionResult(t, runSession(t, "find"))
	if got := sessionIDs(t, res); !reflect.DeepEqual(got, []string{"s1", "s2"}) {
		t.Errorf("find ids = %v, want [s1 s2]", got)
	}
	if n := res.([]any)[0].(map[string]any)["event_count"]; n != float64(30) {
		t.Errorf("event_count = %v, want 30", n)
	}
	if requests() == 0 {
		t.Error("the server saw no requests")
	}
	full := sessionResult(t, runSession(t, "full", "s1")).(map[string]any)
	if full["session_id"] != "s1" || len(full["transcript_lines"].([]any)) != 30 {
		t.Errorf("full = session %v, %d transcript lines", full["session_id"], len(full["transcript_lines"].([]any)))
	}
	lines := sessionResult(t, runSession(t, "transcript", "s1", "--offset", "5", "--limit", "3")).([]any)
	if len(lines) != 3 || lines[0].(map[string]any)["line"].(map[string]any)["n"] != float64(5) {
		t.Errorf("transcript = %v, want n = 5 6 7", lines)
	}
	r := runSession(t, "context", "missing")
	if r.code != 4 || !strings.Contains(r.stderr, "NotFound") {
		t.Errorf("context missing: %+v, want NotFound", r)
	}
}

func TestSessionRemoteRefusesPlainHTTPOffLoopback(t *testing.T) {
	remoteEnv(t, memsession.New())
	t.Setenv("CLUED_SERVER_URL", "http://clued.example.com:8080")

	r := runSession(t, "find")
	if r.code == 0 || r.stdout != "" || !strings.Contains(r.stderr, remote.ErrInsecureURL.Error()) {
		t.Errorf("find = %+v, want a failure naming ErrInsecureURL", r)
	}
}

func TestSessionMemoryIsStoredOnTheServerInRemoteMode(t *testing.T) {
	backing := memsession.New()
	requests := remoteEnv(t, backing)
	t.Setenv("CLUED_PORT", "1") // no daemon listens here, and none must be needed
	res := sessionResult(t, runSession(t, "memory", "remember", "--project", "github.com/o/r", "--kind", "handoff", "Stored on the server.")).(map[string]any)
	if res["kind"] != "memory-handoff" || requests() == 0 {
		t.Fatalf("remember = %v, requests %d", res, requests())
	}
	if data, err := os.ReadFile(os.Getenv("CLUED_WAL_PATH")); err == nil && len(data) != 0 {
		t.Errorf("the record went to the WAL instead of the server: %s", data)
	}
	hits := sessionResult(t, runSession(t, "search-memory", "server", "--project", "github.com/o/r")).([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["kind"] != "memory-handoff" {
		t.Errorf("search-memory over the server = %v", hits)
	}
	// The server stamps the token's account, and forget deletes only it.
	events, _ := backing.MemoryEvents(context.Background(), session.MemoryQuery{AccountID: testAccount})
	if len(events) != 1 {
		t.Fatalf("server records = %v", events)
	}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	foreign := session.Doc{"hook_event_name": session.MemoryEventName, "account_id": "someone-else", "created_at": time.Now(), "memory": events[0].Map("memory")}
	must(backing.InsertHookEvent(context.Background(), foreign))
	gone := sessionResult(t, runSession(t, "memory", "forget", "--project", "github.com/o/r", "--pattern", "server", "--yes")).(map[string]any)
	if len(gone["records"].([]any)) != 1 {
		t.Errorf("forget = %v", gone)
	}
	if left, _ := backing.MemoryEvents(context.Background(), session.MemoryQuery{AccountID: "someone-else"}); len(left) != 1 {
		t.Errorf("another account's record with the same hash went: %v", left)
	}
	if mine, _ := backing.MemoryEvents(context.Background(), session.MemoryQuery{AccountID: testAccount}); len(mine) != 0 {
		t.Errorf("the caller's record is still there: %v", mine)
	}
}

func TestSessionDaemonWarmsTheContextCache(t *testing.T) {
	projects, _ := sessionEnv(t, memsession.New())
	addr := freeAddr(t)
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projects, 0o700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(privateDir(t), "config.json")
	if err := os.WriteFile(configPath, []byte(`{"port":`+port+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	root, cachePath := warmProject(t, configPath)
	// The daemon warms the directory the transcript names.
	transcript := filepath.Join(projects, "sid-w.jsonl")
	line := `{"type":"user","sessionId":"sid-w","cwd":` + strconv.Quote(root) + "}\n"
	if err := os.WriteFile(transcript, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	rc := startCommand(t, "session", "--config", configPath, "daemon", "--addr", addr)
	waitFor(t, "daemon health", func() bool { return healthy(addr) })

	// Hook events go to the daemon's socket next to the config.
	sock := daemonsock.Endpoint{Socket: filepath.Join(filepath.Dir(configPath), daemonsock.FileName)}
	waitFor(t, "socket health", func() bool { return sock.Healthy(context.Background()) })
	client, base, err := sock.Client(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Post(base+"/event", "application/json", strings.NewReader(
		`{"hook_event_name":"UserPromptSubmit","session_id":"sid-w","cwd":`+strconv.Quote(root)+`,"transcript_path":`+strconv.Quote(transcript)+`}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()

	waitFor(t, "the warmed cache", func() bool {
		_, ok := ctxcache.Load(cachePath).Entries["files"]
		return ok
	})
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if got := rc.stderr.String(); strings.Contains(got, "context warm") {
		t.Errorf("stderr = %q", got)
	}
}

// brokenFor is a store that refuses the lines of one session, or, when it is
// down, answers nothing.
type brokenFor struct {
	session.Store
	id    string
	down  bool
	calls atomic.Int32
}

func (s *brokenFor) GetSession(ctx context.Context, accountID, id string) (session.Doc, error) {
	s.calls.Add(1)
	if s.down {
		return nil, errors.New("no reachable servers")
	}
	return s.Store.GetSession(ctx, accountID, id)
}

func (s *brokenFor) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	if lines[0].SessionID == s.id {
		return errors.New("the store refuses it")
	}
	return s.Store.UpsertTranscriptLines(ctx, lines)
}

// importZip writes a zip with the sessions a to e, of which b is not JSON.
func importZip(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "export.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		w, err := zw.Create(id + "/session.json")
		if err != nil {
			t.Fatal(err)
		}
		content := `{"format":"clued-session/1","session":{"session_id":"` + id + `","project_path":"/repo","cwd":"/repo"},"transcript_lines":[{"seq":0,"line":{"type":"user"}}]}`
		if id == "b" {
			content = "{not json"
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(zw.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	return path
}

// importOutcome is what the command printed: the result on stdout and the
// error on stderr, each with "ok": false.
func importOutcome(t *testing.T, r run) (result export.Imported, message string) {
	t.Helper()
	out := struct {
		OK     bool
		Result *export.Imported
	}{OK: true}
	fail := struct {
		OK    bool
		Error struct{ Kind, Message string }
	}{OK: true}
	if err := errors.Join(json.Unmarshal([]byte(r.stdout), &out), json.Unmarshal([]byte(r.stderr), &fail)); err != nil || out.Result == nil {
		t.Fatalf("not a result on stdout and an error on stderr: %+v (%v)", r, err)
	}
	if r.code != 10 || out.OK || fail.OK || fail.Error.Kind != "StorageError" {
		t.Errorf("code %d, stdout ok %v, stderr %+v; want 10 and StorageError", r.code, out.OK, fail)
	}
	return *out.Result, fail.Error.Message
}

func TestSessionImportGoesOnAfterABadSession(t *testing.T) {
	for mode, env := range map[string]func(*testing.T, session.Store){
		"local":  func(t *testing.T, st session.Store) { sessionEnv(t, st) },
		"remote": func(t *testing.T, st session.Store) { remoteEnv(t, st) },
	} {
		t.Run(mode, func(t *testing.T) {
			st := &brokenFor{Store: memsession.New(), id: "d"}
			env(t, st)
			got, message := importOutcome(t, runSession(t, "import", importZip(t)))
			if !reflect.DeepEqual(got.Sessions, []string{"a", "c", "e"}) || got.Lines != 3 || got.NotTried != 0 {
				t.Errorf("result = %+v", got)
			}
			if len(got.Failed) != 2 || got.Failed[0].File != "b/session.json" || !strings.Contains(got.Failed[0].Reason, "invalid character") ||
				got.Failed[1].SessionID != "d" || !strings.Contains(got.Failed[1].Reason, "refuses it") {
				t.Errorf("failed = %+v", got.Failed)
			}
			if !strings.Contains(message, "2 of 5 sessions") {
				t.Errorf("message = %q", message)
			}
			for _, id := range got.Sessions {
				if lines, err := st.TranscriptLines(context.Background(), session.LineQuery{AccountID: testAccount, SessionID: id}); err != nil || len(lines) != 1 {
					t.Errorf("%s: %d lines are stored, %v", id, len(lines), err)
				}
			}
		})
	}
}

func TestSessionImportStopsWhenEverySessionWouldFail(t *testing.T) {
	check := func(t *testing.T, reason string) {
		t.Helper()
		got, message := importOutcome(t, runSession(t, "import", importZip(t)))
		if len(got.Sessions) != 0 || got.NotTried != 4 || len(got.Failed) != 1 || got.Failed[0].File != "a/session.json" || !strings.Contains(message, reason) {
			t.Errorf("result = %+v, %q", got, message)
		}
	}
	t.Run("local", func(t *testing.T) {
		st := &brokenFor{Store: memsession.New(), down: true}
		sessionEnv(t, st)
		check(t, "no reachable servers")
		if n := st.calls.Load(); n > 2 { // the session, and whether the store answers
			t.Errorf("the store was asked %d times", n)
		}
	})
	t.Run("the server's store", func(t *testing.T) {
		remoteEnv(t, &brokenFor{Store: memsession.New(), down: true})
		check(t, "no reachable servers")
	})
	t.Run("no server", func(t *testing.T) {
		remoteEnv(t, memsession.New())
		t.Setenv("CLUED_SERVER_URL", "http://"+freeAddr(t))
		check(t, "refused")
	})
	t.Run("a refused token", func(t *testing.T) {
		startIn(t, t.TempDir()) // in a repository its settings are asked for first
		requests := remoteEnv(t, memsession.New())
		t.Setenv("CLUED_SERVER_TOKEN", "revoked")
		check(t, "unauthorized")
		if n := requests(); n != 1 {
			t.Errorf("the server got %d requests, want 1", n)
		}
	})
}

// A file that holds no sessions to go on with is an error alone.
func TestSessionImportOfAnUnreadableFilePrintsOnlyTheError(t *testing.T) {
	sessionEnv(t, memsession.New())
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"session_meta","payload":{"id":"t1"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := runSession(t, "import", path); r.code != 10 || r.stdout != "" || !strings.Contains(r.stderr, "Codex rollout") {
		t.Errorf("import = %+v", r)
	}
}
