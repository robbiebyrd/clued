package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxcache"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/sessionapi"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

const relayToken = "relay-test-token"

// relayServer is a clued server for the relay tests: the session API and
// the whoami route over a store, behind a bearer token for testAccount,
// counting the requests it serves per method and path.
type relayServer struct {
	srv      *httptest.Server
	mu       sync.Mutex
	requests map[string]int
	order    []string // the requests, as they arrived
	// answer, when set, takes a request before the server.
	answer func(w http.ResponseWriter, r *http.Request) bool
}

func newRelayServer(t *testing.T, store session.Store) *relayServer {
	t.Helper()
	return newRelayServerFor(t, store, relayToken)
}

// newRelayServerFor takes token alone. A test that waits for a whoami request needs one of its
// own (rand.Text): the process remembers who answered it, by address and token
// (ctxsource.ServerPrincipal), and an earlier server can have had the same port.
func newRelayServerFor(t *testing.T, store session.Store, token string) *relayServer {
	t.Helper()
	s := &relayServer{requests: map[string]int{}}
	mux := http.NewServeMux()
	mux.Handle("/api/v1/whoami", auth.WhoamiHandlerWith("test", func(_ context.Context, p auth.Principal) string { return "clued:" + p.AccountID }))
	mux.Handle(sessionapi.Prefix+"/", sessionapi.Handler(store, sessionapi.Options{Account: func(r *http.Request) (string, bool) {
		p, ok := auth.FromContext(r.Context())
		return p.AccountID, ok
	}}))
	h := auth.Middleware(stubTokenSource{token: token, account: testAccount})(mux)
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests[r.Method+" "+r.URL.Path]++
		s.order = append(s.order, r.Method+" "+r.URL.Path)
		answer := s.answer
		s.mu.Unlock()
		if answer != nil && answer(w, r) {
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *relayServer) count(method, path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[method+" "+path]
}

// relayConfig writes a config.json under a fresh config directory pointing
// at serverURL with token (local mode when serverURL is empty) and at a
// projects tree, and returns the config path and the projects directory.
// The MongoDB store fails the test if it is opened.
func relayConfig(t *testing.T, serverURL, token string) (configPath, projectsDir string) {
	t.Helper()
	dir := t.TempDir()
	configDir := filepath.Join(dir, "config")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	projectsDir = filepath.Join(dir, "projects")
	appConfig := filepath.Join(dir, "claude.json")
	if err := os.WriteFile(appConfig, []byte(`{"lastKnownAccountUuid":"`+testAccount+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{
		"projectsDir":         projectsDir,
		"fileHistoryDir":      filepath.Join(dir, "history"),
		"claudeAppConfigPath": appConfig,
		"port":                1,
	}
	if serverURL != "" {
		cfg["serverUrl"] = serverURL
		cfg["serverToken"] = token
	}
	raw, _ := json.Marshal(cfg)
	configPath = filepath.Join(configDir, "config.json")
	if err := os.WriteFile(configPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	prev := openMongoSessionStore
	openMongoSessionStore = func(context.Context, session.Config) (session.Store, error) {
		t.Error("the MongoDB store was opened")
		return nil, errors.New("mongo must not be reached")
	}
	t.Cleanup(func() { openMongoSessionStore = prev })
	return configPath, projectsDir
}

// transcript writes lines to <projectsDir>/<project>/<sid>.jsonl and
// returns the file's path.
func transcript(t *testing.T, projectsDir, sid string, lines ...string) string {
	t.Helper()
	dir := filepath.Join(projectsDir, "-work-alpha")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, sid+".jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func appendLine(t *testing.T, path, line string) {
	t.Helper()
	appendText(t, path, line+"\n")
}

func appendText(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

// hookEvent is the JSON of a hook input; sid and transcriptPath are left
// out when empty.
func hookEvent(event, sid, transcriptPath string) string {
	ev := map[string]any{"hook_event_name": event, "cwd": "/work/alpha", "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}}
	if sid != "" {
		ev["session_id"] = sid
	}
	if transcriptPath != "" {
		ev["transcript_path"] = transcriptPath
	}
	raw, _ := json.Marshal(ev)
	return string(raw)
}

// runRelay runs hook run --background with stdin and fails the test unless it exited 0
// without printing anything.
func runRelay(t *testing.T, configPath, stdin string) run {
	t.Helper()
	r := execStdin(t, stdin, "hook", "run", "--agent", "claude-code", "--background", "--config", configPath)
	if r.code != 0 || r.stdout != "" {
		t.Fatalf("relay must exit 0 and print nothing: %+v", r)
	}
	return r
}

// fileLines returns the non-empty lines of path, or nil when it is absent.
func fileLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(raw)) == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
}

func TestHookRelayStoresTheEventAndPushesTheTranscript(t *testing.T) {
	backing := memsession.New()
	srv := newRelayServer(t, backing)
	configPath, projectsDir := relayConfig(t, srv.srv.URL, relayToken)
	tp := transcript(t, projectsDir, "sid-1", `{"type":"user","n":1}`, `{"type":"assistant","n":2}`)

	runRelay(t, configPath, hookEvent("PostToolUse", "sid-1", tp))

	ctx := context.Background()
	full, err := backing.FullSession(ctx, testAccount, "sid-1")
	if err != nil {
		t.Fatalf("session is not stored under the token's account: %v", err)
	}
	if full["cwd"] != "/work/alpha" || full["transcript_path"] != tp {
		t.Errorf("session = cwd %v transcript %v", full["cwd"], full["transcript_path"])
	}
	events := full["hook_events"].([]session.Doc)
	if len(events) != 2 || events[0]["hook_event_name"] != "PostToolUse" || events[0]["tool_name"] != "Bash" || events[1]["hook_event_name"] != session.StateChangedEventName || events[1]["to"] != "working" {
		t.Errorf("hook_events = %v, want the event and the state change it caused", events)
	}
	lines := full["transcript_lines"].([]session.Doc)
	if len(lines) != 2 || lines[1].Map("line")["n"] != float64(2) {
		t.Errorf("transcript_lines = %v", lines)
	}
	if n := srv.count("PUT", sessionapi.Prefix+"/transcript-lines"); n != 1 {
		t.Errorf("transcript pushes = %d, want 1", n)
	}
	configDir := filepath.Dir(configPath)
	if _, err := os.Stat(filepath.Join(configDir, "hook.log")); err == nil {
		t.Error("hook.log written although nothing failed")
	}
	if _, err := os.Stat(filepath.Join(configDir, "catchup", "sid-1.json")); err != nil {
		t.Errorf("catch-up state not kept under <config dir>/catchup: %v", err)
	}

	// Nothing new in the transcript: the event is stored, no lines are pushed.
	runRelay(t, configPath, hookEvent("PostToolUse", "sid-1", tp))
	if n := srv.count("PUT", sessionapi.Prefix+"/transcript-lines"); n != 1 {
		t.Errorf("a relay without new lines pushed the transcript (%d pushes)", n)
	}
	// Three posts: the first event, its state change, and the second event
	// (the state did not change again).
	if n := srv.count("POST", sessionapi.Prefix+"/hook-events"); n != 3 {
		t.Errorf("hook event posts = %d, want 3", n)
	}

	// Stop runs the catch-up as well and delivers the line written since.
	appendLine(t, tp, `{"type":"assistant","n":3}`)
	runRelay(t, configPath, hookEvent("Stop", "sid-1", tp))
	if count, err := backing.CountTranscriptLines(ctx, testAccount, "sid-1"); err != nil || count != 3 {
		t.Errorf("transcript lines after Stop = %d (%v), want 3", count, err)
	}
}

func TestHookRelayDropsAnEventWithoutAUsableSession(t *testing.T) {
	srv := newRelayServer(t, memsession.New())
	configPath, _ := relayConfig(t, srv.srv.URL, relayToken)
	configDir := filepath.Dir(configPath)

	// The server would refuse these for good; buffering them would replay
	// that refusal on every hook, so they are logged and dropped.
	runRelay(t, configPath, hookEvent("Notification", "", ""))
	runRelay(t, configPath, hookEvent("PostToolUse", "../etc", ""))

	if n := srv.count("POST", sessionapi.Prefix+"/hook-events"); n != 0 {
		t.Errorf("hook event posts = %d, want none", n)
	}
	if n := srv.count("PUT", sessionapi.Prefix+"/transcript-lines"); n != 0 {
		t.Errorf("an event without a session ran a catch-up (%d pushes)", n)
	}
	if _, err := os.Stat(filepath.Join(configDir, "events.wal")); err == nil {
		t.Error("a dropped event was buffered in the WAL")
	}
	logLines := fileLines(t, filepath.Join(configDir, "hook.log"))
	if len(logLines) != 2 || !strings.Contains(logLines[0], "Notification") || !strings.Contains(logLines[1], `"../etc"`) {
		t.Errorf("hook.log = %q, want one line per dropped event", logLines)
	}
}

func TestHookRelaySkipsTheCatchUpWithoutATranscriptPath(t *testing.T) {
	backing := memsession.New()
	srv := newRelayServer(t, backing)
	configPath, _ := relayConfig(t, srv.srv.URL, relayToken)

	runRelay(t, configPath, hookEvent("SessionStart", "sid-5", ""))

	if n := srv.count("POST", sessionapi.Prefix+"/hook-events"); n != 1 {
		t.Errorf("hook event posts = %d, want 1", n)
	}
	if n := srv.count("PUT", sessionapi.Prefix+"/transcript-lines"); n != 0 {
		t.Errorf("an event without a transcript path ran a catch-up (%d pushes)", n)
	}
	if _, err := backing.GetSession(context.Background(), testAccount, "sid-5"); err != nil {
		t.Errorf("session not tracked: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(configPath), "hook.log")); err == nil {
		t.Error("hook.log written although nothing failed")
	}
}

func TestHookRelayBuffersWhenTheServerIsDown(t *testing.T) {
	url := "http://" + freeAddr(t) // nothing answers
	configPath, projectsDir := relayConfig(t, url, relayToken)
	tp := transcript(t, projectsDir, "sid-2", `{"n":1}`)

	started := time.Now()
	r := runRelay(t, configPath, hookEvent("PostToolUse", "sid-2", tp))
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Errorf("relay took %s, over the 5 s budget", elapsed)
	}
	if r.stderr != "" {
		t.Errorf("stderr = %q, want nothing (failures go to hook.log)", r.stderr)
	}

	configDir := filepath.Dir(configPath)
	wal := fileLines(t, filepath.Join(configDir, "events.wal"))
	if len(wal) != 1 || !strings.Contains(wal[0], `"session_id":"sid-2"`) || !strings.Contains(wal[0], `"account_id":"`+testAccount+`"`) {
		t.Errorf("events.wal = %q, want the stamped event", wal)
	}
	logLines := fileLines(t, filepath.Join(configDir, "hook.log"))
	if len(logLines) != 1 || !strings.Contains(logLines[0], "sid-2") || !strings.Contains(logLines[0], "PostToolUse") {
		t.Fatalf("hook.log = %q, want one line naming the event", logLines)
	}
	if _, err := time.Parse(time.RFC3339, strings.Fields(logLines[0])[0]); err != nil {
		t.Errorf("hook.log line does not start with a timestamp: %q", logLines[0])
	}
	if info, err := os.Stat(filepath.Join(configDir, "hook.log")); err == nil && info.Mode().Perm() != 0o600 {
		t.Errorf("hook.log mode = %o, want 0600", info.Mode().Perm())
	}

	// A second failure appends a second line; the WAL keeps both events.
	runRelay(t, configPath, hookEvent("Stop", "sid-2", tp))
	if n := len(fileLines(t, filepath.Join(configDir, "hook.log"))); n != 2 {
		t.Errorf("hook.log has %d lines after two failed relays, want 2", n)
	}
	if n := len(fileLines(t, filepath.Join(configDir, "events.wal"))); n != 2 {
		t.Errorf("events.wal has %d events after two failed relays, want 2", n)
	}
}

func TestHookRelayFlushesTheWALOnceTheServerIsBack(t *testing.T) {
	backing := memsession.New()
	srv := newRelayServer(t, backing)
	configPath, projectsDir := relayConfig(t, srv.srv.URL, relayToken)
	tp := transcript(t, projectsDir, "sid-3", `{"n":1}`)
	walPath := filepath.Join(filepath.Dir(configPath), "events.wal")
	buffered := `{"hook_event_name":"PreToolUse","session_id":"sid-3","account_id":"` + testAccount + `","created_at":"2026-01-02T03:04:05Z"}` + "\n"
	if err := os.WriteFile(walPath, []byte(buffered), 0o600); err != nil {
		t.Fatal(err)
	}

	runRelay(t, configPath, hookEvent("PostToolUse", "sid-3", tp))

	if left := fileLines(t, walPath); len(left) != 0 {
		t.Errorf("events.wal still holds %q after a successful relay", left)
	}
	full, err := backing.FullSession(context.Background(), testAccount, "sid-3")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, ev := range full["hook_events"].([]session.Doc) {
		names = append(names, ev["hook_event_name"].(string))
	}
	if strings.Join(names, ",") != "PreToolUse,PostToolUse,SessionStateChanged" {
		t.Errorf("hook events = %v, want the buffered one replayed before the new one", names)
	}
}

func TestHookRelayLogsUnparsableInput(t *testing.T) {
	srv := newRelayServer(t, memsession.New())
	configPath, _ := relayConfig(t, srv.srv.URL, relayToken)

	runRelay(t, configPath, "not json")

	logLines := fileLines(t, filepath.Join(filepath.Dir(configPath), "hook.log"))
	if len(logLines) != 1 || !strings.Contains(logLines[0], "decoding payload") {
		t.Errorf("hook.log = %q, want one decode failure", logLines)
	}
	if n := srv.count("POST", sessionapi.Prefix+"/hook-events"); n != 0 {
		t.Errorf("hook event posts = %d, want none", n)
	}
}

func runWhoami(t *testing.T, configPath string) run {
	t.Helper()
	return execStdin(t, "", "session", "--config", configPath, "whoami")
}

func TestSessionWhoamiPrintsThePrincipal(t *testing.T) {
	srv := newRelayServer(t, memsession.New())
	configPath, _ := relayConfig(t, srv.srv.URL, relayToken)

	res := sessionResult(t, runWhoami(t, configPath)).(map[string]any)
	if res["name"] != "test" || res["account_id"] != testAccount || res["version"] != "test" || res["server"] != srv.srv.URL {
		t.Errorf("whoami = %v", res)
	}
	if res["assignee"] != "clued:"+testAccount {
		t.Errorf("assignee = %v, want the server's suggestion", res["assignee"])
	}
	if _, ok := res["projects"].([]any); !ok {
		t.Errorf("projects = %v, want a list", res["projects"])
	}
}

// The project is the one the plan and story tools use in the working
// directory; hooks/check-setup compares the token's projects with it.
func TestSessionWhoamiNamesTheProjectOfTheWorkingDirectory(t *testing.T) {
	srv := newRelayServer(t, memsession.New())
	configPath, _ := relayConfig(t, srv.srv.URL, relayToken)
	dir := filepath.Join(t.TempDir(), "Scratch Pad")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	startIn(t, dir)
	t.Setenv("MIND_PALACE_CONFIG", "")
	t.Setenv("PLAN_CONFIG", "")

	if res := sessionResult(t, runWhoami(t, configPath)).(map[string]any); res["project"] != "scratch-pad" {
		t.Errorf("project = %v, want the name of the folder", res["project"])
	}

	file := filepath.Join(dir, "mind-palace.config.yaml")
	if err := os.WriteFile(file, []byte("remote:\n  project: Team/Thing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := sessionResult(t, runWhoami(t, configPath)).(map[string]any); res["project"] != "team__thing" {
		t.Errorf("project = %v, want remote.project", res["project"])
	}

	// The tools open no project with a configuration that does not load, so
	// whoami names none; the token's answer still comes.
	if err := os.WriteFile(file, []byte("remote: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	r := runWhoami(t, configPath)
	if r.code != 0 || !strings.Contains(r.stdout, `"name": "test"`) || strings.Contains(r.stdout, `"project":`) {
		t.Errorf("whoami = %+v, want the principal and no project", r)
	}
	if !strings.Contains(r.stderr, "mind-palace.config.yaml") || strings.Contains(r.stderr, relayToken) {
		t.Errorf("stderr = %q, want the file that does not load", r.stderr)
	}
}

// A git that does not answer in time leaves the origin unknown, and the tools,
// started later, may well get it: the name of the folder would be a guess. A
// git that answers with a failure gives the tools the name of the folder too.
func TestSessionWhoamiNamesNoProjectWhenGitDoesNotAnswer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the git of this test is a shell script")
	}
	srv := newRelayServer(t, memsession.New())
	configPath, _ := relayConfig(t, srv.srv.URL, relayToken)
	dir := filepath.Join(t.TempDir(), "Scratch Pad")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	startIn(t, dir)
	t.Setenv("MIND_PALACE_CONFIG", "")
	t.Setenv("PLAN_CONFIG", "")
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	git := func(script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	git("exec sleep 30")
	r := runWhoami(t, configPath)
	if r.code != 0 || !strings.Contains(r.stdout, `"name": "test"`) || strings.Contains(r.stdout, `"project":`) {
		t.Errorf("whoami = %+v, want the principal and no project", r)
	}
	if !strings.Contains(r.stderr, "whoami names no project: git remote") {
		t.Errorf("stderr = %q, want the git command that did not answer", r.stderr)
	}

	if err := os.WriteFile(filepath.Join(dir, "mind-palace.config.yaml"), []byte("remote:\n  project: Team/Thing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := sessionResult(t, runWhoami(t, configPath)).(map[string]any); res["project"] != "team__thing" {
		t.Errorf("project = %v, want remote.project, which needs no git", res["project"])
	}
	if err := os.Remove(filepath.Join(dir, "mind-palace.config.yaml")); err != nil {
		t.Fatal(err)
	}

	git("echo 'fatal: detected dubious ownership' >&2; exit 128")
	if res := sessionResult(t, runWhoami(t, configPath)).(map[string]any); res["project"] != "scratch-pad" {
		t.Errorf("project = %v, want the name of the folder, as the tools use it", res["project"])
	}
}

func TestSessionWhoamiFailsOnARejectedToken(t *testing.T) {
	srv := newRelayServer(t, memsession.New())
	configPath, _ := relayConfig(t, srv.srv.URL, "wrong-token")

	r := runWhoami(t, configPath)
	if r.code != exitCodes[service.KindStorage] || r.stdout != "" || !strings.Contains(r.stderr, "unauthorized") {
		t.Errorf("whoami with a rejected token = %+v, want a storage failure naming 401", r)
	}
}

func TestSessionWhoamiFailsWhenTheServerIsDown(t *testing.T) {
	url := "http://" + freeAddr(t) // nothing answers
	configPath, _ := relayConfig(t, url, relayToken)

	r := runWhoami(t, configPath)
	if r.code != exitCodes[service.KindStorage] || r.stdout != "" || !strings.Contains(r.stderr, "whoami") {
		t.Errorf("whoami with the server down = %+v, want a storage failure", r)
	}
}

func TestSessionWhoamiFailsWithoutAServer(t *testing.T) {
	configPath, _ := relayConfig(t, "", "")

	r := runWhoami(t, configPath)
	if r.code != exitCodes[service.KindBadRequest] || r.stdout != "" || !strings.Contains(r.stderr, "no server configured") {
		t.Errorf("whoami without a server = %+v, want BadRequest", r)
	}
}

// withConfig merges keys into the relay's config file.
func withConfig(t *testing.T, configPath string, keys map[string]any) {
	t.Helper()
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	for k, v := range keys {
		cfg[k] = v
	}
	raw, _ = json.Marshal(cfg)
	if err := os.WriteFile(configPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHookRelayRedactsBeforeSending(t *testing.T) {
	const secret = "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123"
	backing := memsession.New()
	srv := newRelayServer(t, backing)
	configPath, projectsDir := relayConfig(t, srv.srv.URL, relayToken)
	withConfig(t, configPath, map[string]any{"redactAtCapture": true})
	tp := transcript(t, projectsDir, "sid-r", `{"type":"user","cwd":"/work/alpha","message":{"role":"user","content":"key `+secret+`"}}`)
	ev := map[string]any{"hook_event_name": "PreToolUse", "session_id": "sid-r", "cwd": "/work/alpha", "transcript_path": tp,
		"tool_name": "Bash", "tool_input": map[string]any{"command": "export ANTHROPIC_API_KEY=" + secret}}
	raw, _ := json.Marshal(ev)
	runRelay(t, configPath, string(raw))

	full, err := backing.FullSession(context.Background(), testAccount, "sid-r")
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := json.Marshal(session.JSONTimes(full))
	if strings.Contains(string(stored), secret) {
		t.Errorf("the server received the secret: %s", stored)
	}
	if !strings.Contains(string(stored), "[REDACTED:api-key]") || len(full["transcript_lines"].([]session.Doc)) != 1 {
		t.Errorf("the masked event and line did not arrive: %s", stored)
	}
}

func TestHookRelayDropsAnExcludedSession(t *testing.T) {
	backing := memsession.New()
	srv := newRelayServer(t, backing)
	configPath, projectsDir := relayConfig(t, srv.srv.URL, relayToken)
	withConfig(t, configPath, map[string]any{"excludePaths": []string{"/work/alpha"}})
	tp := transcript(t, projectsDir, "sid-x", `{"type":"user","cwd":"/work/alpha","n":1}`)
	runRelay(t, configPath, hookEvent("PostToolUse", "sid-x", tp))

	if _, err := backing.FullSession(context.Background(), testAccount, "sid-x"); err == nil {
		t.Error("an excluded session was stored")
	}
	for _, route := range []string{"/hook-events", "/transcript-lines", "/sessions"} {
		method := map[string]string{"/hook-events": "POST", "/transcript-lines": "PUT", "/sessions": "PUT"}[route]
		if n := srv.count(method, sessionapi.Prefix+route); n != 0 {
			t.Errorf("%s %s was called %d times for an excluded session", method, route, n)
		}
	}
}

func TestHookRelaySendsTheTraceAtSessionEnd(t *testing.T) {
	var got []map[string]any
	var auth string
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		got, auth = append(got, body), r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer collector.Close()
	backing := memsession.New()
	srv := newRelayServer(t, backing)
	configPath, projectsDir := relayConfig(t, srv.srv.URL, relayToken)
	withConfig(t, configPath, map[string]any{"otelEndpoint": collector.URL, "otelHeaders": map[string]string{"Authorization": "Bearer otlp-token"}})
	tp := transcript(t, projectsDir, "sid-o", `{"type":"user","n":1}`)

	runRelay(t, configPath, hookEvent("PostToolUse", "sid-o", tp))
	if len(got) != 0 {
		t.Fatalf("a trace was sent before the session ended")
	}
	runRelay(t, configPath, hookEvent("SessionEnd", "sid-o", tp))
	if len(got) != 1 || auth != "Bearer otlp-token" {
		t.Fatalf("collector requests = %d, Authorization %q", len(got), auth)
	}
	raw, _ := json.Marshal(got[0])
	if !strings.Contains(string(raw), `"invoke_agent claude-code"`) || !strings.Contains(string(raw), `"sid-o"`) {
		t.Errorf("the trace does not describe the session: %s", raw)
	}
	if log, _ := os.ReadFile(filepath.Join(filepath.Dir(configPath), "hook.log")); strings.Contains(string(log), "otlp-token") {
		t.Error("the OTLP header reached the log")
	}
}

// warmProject is a project directory with a key document, and the cache
// file the relay keeps for it.
func warmProject(t *testing.T, configPath string) (root, cachePath string) {
	t.Helper()
	root = t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, ctxcache.PathFor(filepath.Dir(configPath), root)
}

func warmEvent(event, sid, cwd string) string {
	raw, _ := json.Marshal(map[string]any{"hook_event_name": event, "session_id": sid, "cwd": cwd})
	return string(raw)
}

func TestHookRelayWarmsTheContextCache(t *testing.T) {
	srv := newRelayServer(t, memsession.New())
	configPath, _ := relayConfig(t, srv.srv.URL, relayToken)
	root, cachePath := warmProject(t, configPath)

	runRelay(t, configPath, warmEvent("UserPromptSubmit", "sid-w", root))

	cache := ctxcache.Load(cachePath)
	for _, name := range []string{"clued", "files", "memory", "build"} {
		if _, ok := cache.Entries[name]; !ok {
			t.Errorf("%s is not cached", name)
		}
	}
	for _, name := range []string{"env", "session", "pr", "stories", "plans", "worktree"} {
		if _, ok := cache.Entries[name]; ok {
			t.Errorf("%s was cached by warming", name)
		}
	}
	if cache.WarmedAt.IsZero() {
		t.Error("WarmedAt is not set")
	}
	if lines := fileLines(t, filepath.Join(filepath.Dir(configPath), "hook.log")); lines != nil {
		t.Errorf("hook.log = %v", lines)
	}
}

func TestHookRelayDoesNotWarmForOtherEventsOrMissingDirectories(t *testing.T) {
	srv := newRelayServer(t, memsession.New())
	configPath, _ := relayConfig(t, srv.srv.URL, relayToken)
	root, cachePath := warmProject(t, configPath)
	gone := filepath.Join(root, "gone")

	runRelay(t, configPath, warmEvent("SessionEnd", "sid-w", root))
	runRelay(t, configPath, warmEvent("Stop", "sid-w", gone))

	for _, path := range []string{cachePath, ctxcache.PathFor(filepath.Dir(configPath), gone)} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("a cache file was written: %s", path)
		}
	}
}

func TestHookRelayWarmsAfterCodeSync(t *testing.T) {
	token := rand.Text()
	srv := newRelayServerFor(t, memsession.New(), token)
	configPath, _ := relayConfig(t, srv.srv.URL, token)
	withConfig(t, configPath, map[string]any{"codeSync": true})
	root, _ := warmProject(t, configPath)
	for _, args := range [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", "https://github.com/example/alpha.git"},
		{"add", "-A"},
		{"-c", "user.email=a@example.com", "-c", "user.name=a", "commit", "-qm", "one"},
	} {
		if out, err := osexec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	runRelay(t, configPath, warmEvent("SessionStart", "sid-w", root))

	sync, warm := -1, -1
	for i, r := range srv.order {
		if strings.Contains(r, "/code/") {
			sync = i
		}
		if warm < 0 && strings.HasSuffix(r, "/api/v1/whoami") {
			warm = i
		}
	}
	if sync < 0 || warm < 0 || warm < sync {
		t.Errorf("requests = %v, want the warm's health check after code sync", srv.order)
	}
}

func TestRelayWarmIsSkippedWhenTheBudgetIsSpent(t *testing.T) {
	configPath, _ := relayConfig(t, "http://127.0.0.1:1", relayToken)
	root, cachePath := warmProject(t, configPath)
	app := New()
	app.sess.configPath = configPath
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	problems := &problems{}

	app.relayWarm(ctx, &agenthook.Event{Kind: agenthook.KindAgentStop, Session: agenthook.Session{CWD: root}}, problems)

	if _, err := os.Stat(cachePath); err == nil {
		t.Error("warmed with no budget left")
	}
	if msg := problems.String(); msg != "" {
		t.Errorf("problems = %q", msg)
	}
}

func TestHookRelayLogsAWarmingFailure(t *testing.T) {
	srv := newRelayServer(t, memsession.New())
	configPath, _ := relayConfig(t, srv.srv.URL, relayToken)
	root, _ := warmProject(t, configPath)
	// A file where the cache directory belongs: the cache cannot be written.
	if err := os.WriteFile(filepath.Join(filepath.Dir(configPath), "context"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	runRelay(t, configPath, warmEvent("Stop", "sid-w", root))

	lines := fileLines(t, filepath.Join(filepath.Dir(configPath), "hook.log"))
	if len(lines) != 1 || !strings.Contains(lines[0], "context warm: ") {
		t.Fatalf("hook.log = %v, want one warming line", lines)
	}
	if strings.Contains(lines[0], relayToken) || strings.Contains(lines[0], "# alpha") {
		t.Errorf("hook.log holds a token or cached content: %s", lines[0])
	}
}

// panicReader is a hook input whose read panics.
type panicReader struct{}

func (panicReader) Read([]byte) (int, error) { panic("PLAN BODY sk-secret") }

func TestHookRelaySurvivesAPanic(t *testing.T) {
	configPath, _ := relayConfig(t, "http://127.0.0.1:1", relayToken)
	app := New()
	var out, errb bytes.Buffer
	app.Stdout, app.Stderr, app.Stdin = &out, &errb, panicReader{}
	root := app.Root()
	root.SetArgs([]string{"hook", "run", "--agent", "claude-code", "--background", "--config", configPath})

	err := root.Execute()
	app.close()

	if err != nil || out.Len() != 0 || errb.Len() != 0 {
		t.Fatalf("relay must exit 0 and print nothing: %v %q %q", err, out.String(), errb.String())
	}
	lines := fileLines(t, filepath.Join(filepath.Dir(configPath), "hook.log"))
	if len(lines) != 1 || !strings.HasSuffix(lines[0], " claude-code: panic in dispatcher") || strings.Contains(lines[0], "PLAN BODY") {
		t.Fatalf("hook.log = %v, want one content-free line", lines)
	}
}

// A waiting event that the server refuses for its session id leaves the log
// with one line in hook.log, as such an event does that has just come.
func TestHookRelayDropsAWaitingEventWithAnUnsafeSessionID(t *testing.T) {
	backing := memsession.New()
	srv := newRelayServer(t, backing)
	configPath, projectsDir := relayConfig(t, srv.srv.URL, relayToken)
	tp := transcript(t, projectsDir, "sid-4", `{"n":1}`)
	dir := filepath.Dir(configPath)
	walPath := filepath.Join(dir, "events.wal")
	if err := os.WriteFile(walPath, []byte(`{"hook_event_name":"Stop","session_id":"../x"}`+"\n"+`{"hook_event_name":"Stop"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runRelay(t, configPath, hookEvent("PostToolUse", "sid-4", tp))
	runRelay(t, configPath, hookEvent("PostToolUse", "sid-4", tp))
	if left := fileLines(t, walPath); len(left) != 0 {
		t.Errorf("events.wal still holds %q", left)
	}
	log := strings.Join(fileLines(t, filepath.Join(dir, "hook.log")), "\n")
	for _, want := range []string{`Stop: session_id "../x" is not a single safe path element; event not stored`, `Stop: session_id "" is not a single safe path element; event not stored`} {
		if n := strings.Count(log, want); n != 1 {
			t.Errorf("%d lines %q in hook.log, want 1:\n%s", n, want, log)
		}
	}
}

// The relay drops an event by the server's own rule for session ids, so that
// none is buffered that the server refuses at every replay.
func TestHookRelayHasTheServersRuleForSessionIDs(t *testing.T) {
	srv := newRelayServer(t, memsession.New())
	configPath, projectsDir := relayConfig(t, srv.srv.URL, relayToken)
	tp := transcript(t, projectsDir, "sid-5", `{"n":1}`)
	for _, id := range []string{".", `a\b`} {
		runRelay(t, configPath, hookEvent("Stop", id, tp))
	}
	log := strings.Join(fileLines(t, filepath.Join(filepath.Dir(configPath), "hook.log")), "\n")
	if n := strings.Count(log, "is not a single safe path element; event not stored"); n != 2 || strings.Contains(log, "HTTP 400") {
		t.Errorf("hook.log = %s; want each event dropped before it is sent", log)
	}
}
