package plugin_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/porttest"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/server/sessionapi"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// The remote-mode tests run the real hooks against a clued server started
// in the test and the mind-palace binary built from this module, which the
// shim finds on PATH because the release download is switched off.

const (
	remoteToken   = "plugin-test-token"
	remoteAccount = "acct-plugin"
)

// builtBinary is a mind-palace binary built at most once per test run.
type builtBinary struct {
	tags    string
	once    sync.Once
	dir     string
	skip    string
	failure string
}

var (
	patientBinary  = builtBinary{tags: timescale.Tag}
	releasedBinary builtBinary
)

func TestMain(m *testing.M) {
	code := m.Run()
	for _, b := range []*builtBinary{&patientBinary, &releasedBinary} {
		if b.dir != "" {
			os.RemoveAll(b.dir)
		}
	}
	os.Exit(code)
}

// binaryDir returns a directory holding `mind-palace` built from this
// module, building it on first use. It skips the test when go is missing.
//
// The time budgets of its hook runs are timescale.Factor times those of a
// release, so that a slow machine fails no test. A test of what happens when a
// budget is spent takes releasedBinaryDir.
func binaryDir(t *testing.T) string {
	t.Helper()
	return patientBinary.build(t)
}

// releasedBinaryDir is binaryDir with the budgets of a release.
func releasedBinaryDir(t *testing.T) string {
	t.Helper()
	return releasedBinary.build(t)
}

func (b *builtBinary) build(t *testing.T) string {
	t.Helper()
	b.once.Do(func() {
		goBin, err := exec.LookPath("go")
		if err != nil {
			b.skip = "go not installed"
			return
		}
		dir, err := os.MkdirTemp("", "clued-plugin-bin-")
		if err != nil {
			b.failure = err.Error()
			return
		}
		cmd := exec.Command(goBin, "build", "-tags", b.tags, "-o", filepath.Join(dir, "mind-palace"), "./cmd/mind-palace")
		cmd.Dir = filepath.Join(repoRoot(t), "mind-palace")
		if out, err := cmd.CombinedOutput(); err != nil {
			os.RemoveAll(dir)
			b.failure = fmt.Sprintf("go build ./cmd/mind-palace: %v\n%s", err, out)
			return
		}
		b.dir = dir
	})
	if b.skip != "" {
		t.Skip(b.skip)
	}
	if b.failure != "" {
		t.Fatal(b.failure)
	}
	return b.dir
}

// stubTokens resolves one bearer token to a principal with the given projects.
type stubTokens struct {
	token, account string
	projects       []string
}

func (s stubTokens) Lookup(raw string) (auth.Principal, bool) {
	if raw != s.token {
		return auth.Principal{}, false
	}
	return auth.Principal{Name: "plugin-test", AccountID: s.account, Projects: s.projects}, true
}

// remoteServer is a clued server for the hook tests: the session API and
// the whoami route over an in-memory store, behind remoteToken, counting
// the requests it serves per method and path.
type remoteServer struct {
	store    *memsession.Store
	srv      *httptest.Server
	mu       sync.Mutex
	requests map[string]int
}

func newRemoteServer(t *testing.T, tokenProjects ...string) *remoteServer {
	t.Helper()
	s := &remoteServer{store: memsession.New(), requests: map[string]int{}}
	mux := http.NewServeMux()
	mux.Handle("/api/v1/whoami", auth.WhoamiHandler("test"))
	mux.Handle(sessionapi.Prefix+"/", sessionapi.Handler(s.store, sessionapi.Options{Account: func(r *http.Request) (string, bool) {
		p, ok := auth.FromContext(r.Context())
		return p.AccountID, ok
	}, TranscriptLines: true}))
	h := auth.Middleware(stubTokens{token: remoteToken, account: remoteAccount, projects: tokenProjects})(mux)
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests[r.Method+" "+r.URL.Path]++
		s.mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *remoteServer) URL() string { return s.srv.URL }

func (s *remoteServer) count(method, path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[method+" "+path]
}

// tracked reports whether the server holds session id under the token's account.
func (s *remoteServer) tracked(id string) bool {
	_, err := s.store.GetSession(context.Background(), remoteAccount, id)
	return err == nil
}

// remoteHome returns a HOME whose config.json names serverURL and token
// (local mode when serverURL is empty) and keeps the Claude data under it.
func remoteHome(t *testing.T, serverURL, token string) string {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, ".claude/plugins/data/clued")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{
		"port":                1,
		"projectsDir":         filepath.Join(home, ".claude/projects"),
		"fileHistoryDir":      filepath.Join(home, ".claude/file-history"),
		"claudeAppConfigPath": filepath.Join(home, "claude.json"),
	}
	if serverURL != "" {
		cfg["serverUrl"] = serverURL
		cfg["serverToken"] = token
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func dataPath(home, name string) string {
	return filepath.Join(home, ".claude/plugins/data/clued", name)
}

// remoteEnv is the environment of a hook run against the built binary:
// no release download, the binary on PATH, the daemon port closed.
func remoteEnv(t *testing.T, home, port string, extra ...string) []string {
	t.Helper()
	env := []string{
		"HOME=" + home,
		"PATH=" + binaryDir(t) + ":/usr/bin:/bin",
		"CLAUDE_PLUGIN_ROOT=" + repoRoot(t),
		"CLUED_PORT=" + port,
		"CLUED_RELEASE_URL=off",
	}
	return append(env, extra...)
}

func hook(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(repoRoot(t), "hooks", name)
}

func mustNotExist(t *testing.T, path, what string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("%s exists at %s (stat err = %v)", what, path, err)
	}
}

func TestEventRelayRoutesToTheServerInRemoteMode(t *testing.T) {
	requireJq(t)
	body := `{"session_id":"s-remote","hook_event_name":"PostToolUse","cwd":"/work/alpha","tool_name":"Bash","tool_input":{"command":"ls"}}`
	cases := map[string]func(t *testing.T, srv *remoteServer) (home string, extra []string){
		"from config.json": func(t *testing.T, srv *remoteServer) (string, []string) {
			return remoteHome(t, srv.URL(), remoteToken), nil
		},
		"from the environment": func(t *testing.T, srv *remoteServer) (string, []string) {
			return remoteHome(t, "", ""), []string{"CLUED_SERVER_URL=" + srv.URL(), "CLUED_SERVER_TOKEN=" + remoteToken}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			srv := newRemoteServer(t, "*")
			home, extra := setup(t, srv)
			walPath := filepath.Join(t.TempDir(), "events.wal")
			env := remoteEnv(t, home, closedPort(t), append(extra, "CLUED_WAL_PATH="+walPath)...)

			r := runScript(t, hook(t, "event-relay"), body, env)
			if r.code != 0 || r.stdout != "" {
				t.Fatalf("got %+v, want exit 0 and no output", r)
			}
			// The event, then the SessionStateChanged event it caused.
			if n := srv.count("POST", sessionapi.Prefix+"/hook-events"); n != 2 {
				t.Errorf("hook-events requests = %d, want 2", n)
			}
			if !srv.tracked("s-remote") {
				t.Error("the event's session was not tracked on the server")
			}
			// The bash fallback would have appended the body to the WAL after
			// the loopback POST failed; the Go relay writes it only when the
			// server refused the event, which it also notes in hook.log.
			mustNotBuffer(t, walPath)
			mustNotBuffer(t, dataPath(home, "events.wal"))
			if log, err := os.ReadFile(dataPath(home, "hook.log")); err == nil {
				t.Errorf("hook.log reports a failure:\n%s", log)
			}
		})
	}
}

// The hook of Codex sends the lines of its rollout files: the thread's first
// file, the second one after it, and a limits sample. Without codexCapture it
// sends the event alone.
func TestCodexHookSendsRolloutLinesInRemoteMode(t *testing.T) {
	const thread = "01a2b000-0000-7000-8000-000000000001"
	srv := newRemoteServer(t, "*")
	home := remoteHome(t, srv.URL(), remoteToken)
	dir := filepath.Join(home, ".codex/sessions/2026/12/23")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	text := func(at, says string) string {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		return fmt.Sprintf(`{"timestamp":%[1]q,"type":"session_meta","payload":{"id":%[2]q,"session_id":%[2]q,"timestamp":%[1]q,"cwd":"/work/alpha"}}
{"timestamp":%[1]q,"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":%[3]q}]}}
{"timestamp":%[4]q,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":100},"model_context_window":1000}}}
`, at, thread, says, now)
	}
	run := func(path string, extra ...string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"session_id": thread, "hook_event_name": "PostToolUse", "cwd": "/work/alpha",
			"transcript_path": path, "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}})
		env := remoteEnv(t, home, closedPort(t), append(extra, "CLUED_WAL_PATH="+filepath.Join(home, "events.wal"))...)
		cmd := exec.Command(filepath.Join(repoRoot(t), "scripts/clued"), "hook", "run", "--agent", "codex", "--background")
		cmd.Stdin, cmd.Env = strings.NewReader(string(body)), env
		if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
			t.Fatalf("the hook gave %v and %q, want exit 0 and no output", err, out)
		}
	}
	stored := func() (out string) {
		t.Helper()
		lines, err := srv.store.OriginalLines(context.Background(), session.OriginalQuery{AccountID: remoteAccount, SessionID: thread})
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range lines {
			out += l.Original + "\n"
		}
		return out
	}
	one, two := text("2026-12-23T10:00:00Z", "one"), text("2026-12-23T11:00:00Z", "two")
	first := filepath.Join(dir, "rollout-2026-12-23T10-00-00-"+thread+".jsonl")
	if err := os.WriteFile(first, []byte(one), 0o600); err != nil {
		t.Fatal(err)
	}
	run(first)
	if got := stored(); got != "" || !srv.tracked(thread) {
		t.Fatalf("with codexCapture off %q is stored, and the event's session is known: %v", got, srv.tracked(thread))
	}
	run(first, "CLUED_CODEX_CAPTURE=true")
	if got := stored(); got != one {
		t.Fatalf("stored = %q, want %q", got, one)
	}
	second := filepath.Join(dir, "rollout-2026-12-23T11-00-00-"+thread+"_01a2b000-0000-7000-8000-000000000009.jsonl")
	if err := os.WriteFile(second, []byte(two), 0o600); err != nil {
		t.Fatal(err)
	}
	run(second, "CLUED_CODEX_CAPTURE=true")
	if got := stored(); got != one+two {
		t.Errorf("stored = %q, want both files", got)
	}
	samples, err := srv.store.LimitSamples(context.Background(), session.LimitQuery{AccountID: remoteAccount, SessionIDs: []string{thread}})
	if err != nil || len(samples) != 1 {
		t.Errorf("%d limits samples, %v; want one", len(samples), err)
	}
	mustNotExist(t, dataPath(home, "hook.log"), "a log of problems")
}

func TestEventRelayKeepsTheLoopbackPathWithoutAServer(t *testing.T) {
	requireJq(t)
	home := remoteHome(t, "", "")
	walPath := filepath.Join(t.TempDir(), "events.wal")
	env := remoteEnv(t, home, closedPort(t), "CLUED_WAL_PATH="+walPath)
	body := `{"session_id":"s-local","hook_event_name":"PostToolUse"}`
	r := runScript(t, hook(t, "event-relay"), body, env)
	if r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	data, err := os.ReadFile(walPath)
	if err != nil {
		t.Fatalf("local mode should buffer in the WAL when no daemon answers: %v", err)
	}
	if strings.Count(string(data), "\n") != 1 || !strings.Contains(string(data), "s-local") {
		t.Errorf("WAL = %q, want the event as one line", data)
	}
}

func TestSessionStartStartsNoDaemonInRemoteMode(t *testing.T) {
	requireJq(t)
	srv := newRemoteServer(t, "*")
	home := remoteHome(t, srv.URL(), remoteToken)
	port := closedPort(t)
	env := remoteEnv(t, home, port)
	body := `{"session_id":"s-start","hook_event_name":"SessionStart","source":"startup","cwd":"/work/alpha"}`

	r, wait := runScriptBackground(t, "", hook(t, "session-start"), body, env)
	if r.code != 0 || r.stdout != "" {
		t.Fatalf("got %+v, want exit 0 and no output", r)
	}
	if strings.Contains(r.stderr, "daemon") {
		t.Errorf("stderr mentions the daemon: %q", r.stderr)
	}
	mustNotExist(t, dataPath(home, "daemon.log"), "daemon.log")
	mustNotExist(t, dataPath(home, "daemon.binary"), "daemon.binary")

	// The relay and register-hooks go on after the hook returned.
	wait()
	if !srv.tracked("s-start") {
		t.Error("the starting session never reached the server")
	}
	if n := srv.count("POST", sessionapi.Prefix+"/hook-events"); n != 1 {
		t.Errorf("hook-events requests = %d, want 1 (the SessionStart event)", n)
	}
	if porttest.Kept { // elsewhere another process may have got the port
		if conn, err := net.DialTimeout("tcp", "127.0.0.1:"+port, time.Second); err == nil {
			conn.Close()
			t.Errorf("something listens on the daemon port %s", port)
		}
	}
	// Hooks stay registered whichever mode is in use.
	if _, err := os.Stat(filepath.Join(home, ".claude/settings.json")); err != nil {
		t.Errorf("register-hooks did not write settings.json: %v", err)
	}
}

// gitRepoWithOrigin returns a fresh repository whose origin is origin (no
// origin at all when it is empty).
func gitRepoWithOrigin(t *testing.T, origin string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	gitHome := t.TempDir()
	commands := [][]string{{"init", "-q"}}
	if origin != "" {
		commands = append(commands, []string{"remote", "add", "origin", origin})
	}
	for _, args := range commands {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "HOME="+gitHome, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func runCheckSetupIn(t *testing.T, dir, home string) result {
	t.Helper()
	return runScriptIn(t, dir, hook(t, "check-setup"), "", remoteEnv(t, home, closedPort(t)))
}

func TestCheckSetupReportsARejectedToken(t *testing.T) {
	requireJq(t)
	srv := newRemoteServer(t, "*")
	home := remoteHome(t, srv.URL(), "not-the-token")
	r := runCheckSetupIn(t, t.TempDir(), home)
	msg := systemMessage(t, r)
	if !strings.Contains(msg, srv.URL()) || !strings.Contains(msg, "rejected the token") {
		t.Errorf("message should name the server and the rejected token: %s", msg)
	}
	if n := srv.count("GET", "/api/v1/whoami"); n != 1 {
		t.Errorf("whoami requests = %d, want 1", n)
	}
}

func TestCheckSetupReportsAnUnreachableServer(t *testing.T) {
	requireJq(t)
	url := "http://127.0.0.1:" + closedPort(t)
	home := remoteHome(t, url, remoteToken)
	r := runCheckSetupIn(t, t.TempDir(), home)
	msg := systemMessage(t, r)
	if !strings.Contains(msg, url) || !strings.Contains(msg, "unreachable") {
		t.Errorf("message should name the server as unreachable: %s", msg)
	}
	if strings.Contains(msg, checkSetupInstallCmd) || strings.Contains(msg, "/clued-setup to finish") {
		t.Errorf("binary and config are present, so no other problem expected: %s", msg)
	}
}

func TestCheckSetupSilentWhenTheServerAcceptsTheToken(t *testing.T) {
	requireJq(t)
	srv := newRemoteServer(t, "*")
	home := remoteHome(t, srv.URL(), remoteToken)
	for name, dir := range map[string]string{
		"in a repository":   gitRepoWithOrigin(t, "git@github.com:Owner/Repo.git"),
		"outside git":       t.TempDir(),
		"without an origin": gitRepoWithOrigin(t, ""),
	} {
		t.Run(name, func(t *testing.T) {
			r := runCheckSetupIn(t, dir, home)
			if r.stdout != "" || r.code != 0 {
				t.Errorf("got %+v, want silence", r)
			}
		})
	}
}

func TestCheckSetupWarnsWhenTheTokenDoesNotCoverThisProject(t *testing.T) {
	requireJq(t)
	srv := newRemoteServer(t, "github.com__other__repo")
	home := remoteHome(t, srv.URL(), remoteToken)
	repo := gitRepoWithOrigin(t, "git@github.com:Owner/Repo.git")
	msg := systemMessage(t, runCheckSetupIn(t, repo, home))
	for _, want := range []string{srv.URL(), "does not cover", "github.com__owner__repo", "github.com__other__repo"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q: %s", want, msg)
		}
	}

	// A token with no project at all covers nothing either.
	none := newRemoteServer(t)
	msg = systemMessage(t, runCheckSetupIn(t, repo, remoteHome(t, none.URL(), remoteToken)))
	if !strings.Contains(msg, "does not cover") {
		t.Errorf("empty project list should not cover the project: %s", msg)
	}
}

// Git sets GIT_DIR for its hooks, and some tools export it: the project the
// warning names is the folder's own, the one clientcfg.ResolveProject finds.
func TestCheckSetupIgnoresTheRepositoryInTheEnvironment(t *testing.T) {
	requireJq(t)
	srv := newRemoteServer(t, "github.com__other__repo")
	home := remoteHome(t, srv.URL(), remoteToken)
	repo := gitRepoWithOrigin(t, "git@github.com:Owner/Repo.git")
	other := gitRepoWithOrigin(t, "git@github.com:Other/Repo.git")
	gitDir := filepath.Join(other, ".git")
	for name, env := range map[string][]string{
		"GIT_DIR":        {"GIT_DIR=" + gitDir},
		"GIT_COMMON_DIR": {"GIT_COMMON_DIR=" + gitDir},
		"all of a hook":  {"GIT_DIR=" + gitDir, "GIT_WORK_TREE=" + other, "GIT_INDEX_FILE=" + filepath.Join(gitDir, "index")},
	} {
		t.Run(name, func(t *testing.T) {
			r := runScriptIn(t, repo, hook(t, "check-setup"), "", remoteEnv(t, home, closedPort(t), env...))
			if !strings.Contains(r.stdout, "does not cover this project (github.com__owner__repo)") {
				t.Errorf("want a warning about the folder's project, got %+v", r)
			}
		})
	}
	// The other way round: the token covers the folder's project.
	r := runScriptIn(t, other, hook(t, "check-setup"), "", remoteEnv(t, home, closedPort(t), "GIT_DIR="+filepath.Join(repo, ".git")))
	if r.stdout != "" {
		t.Errorf("the token covers the folder's project, yet: %s", r.stdout)
	}
}

// writeRepoConfig sets remote.project in the mind-palace.config.yaml of dir.
func writeRepoConfig(t *testing.T, dir, project string) {
	t.Helper()
	body := fmt.Sprintf("remote:\n  project: %q\n", project)
	if err := os.WriteFile(filepath.Join(dir, "mind-palace.config.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// gitIn runs git in dir with a home folder of its own.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// With remote.project set, the check follows it, as the tools do, whatever
// the origin says: in the repository, a folder below it and a linked worktree.
func TestCheckSetupFollowsTheProjectOfTheConfiguration(t *testing.T) {
	requireJq(t)
	const fromOrigin = "github.com__owner__repo"
	set := `Team/"Wid'gets" $(id) & \ Co`
	fromConfig := projects.Slug(set)

	// The repository is in the home folder: outside it a configuration is
	// not looked for in the parent folders.
	folders := func(t *testing.T, home string) map[string]string {
		repo, linked := filepath.Join(home, "repo"), filepath.Join(home, "linked")
		sub := filepath.Join(repo, "a", "b")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		writeRepoConfig(t, repo, set)
		gitIn(t, repo, "init", "-q")
		gitIn(t, repo, "remote", "add", "origin", "git@github.com:Owner/Repo.git")
		gitIn(t, repo, "add", "mind-palace.config.yaml")
		gitIn(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", "config")
		gitIn(t, repo, "worktree", "add", "-q", linked)
		return map[string]string{"repository": repo, "subfolder": sub, "linked worktree": linked}
	}

	t.Run("token covers the project of the origin", func(t *testing.T) {
		home := remoteHome(t, newRemoteServer(t, fromOrigin).URL(), remoteToken)
		for name, dir := range folders(t, home) {
			r := runCheckSetupIn(t, dir, home)
			if !strings.Contains(r.stdout, "does not cover this project ("+fromConfig+"); it covers: "+fromOrigin) {
				t.Errorf("%s: want a warning about %s, got %+v", name, fromConfig, r)
			}
			if strings.Contains(r.stdout+r.stderr, remoteToken) {
				t.Errorf("%s: the token is printed: %+v", name, r)
			}
		}
	})
	t.Run("token covers the project set", func(t *testing.T) {
		home := remoteHome(t, newRemoteServer(t, fromConfig).URL(), remoteToken)
		for name, dir := range folders(t, home) {
			if r := runCheckSetupIn(t, dir, home); r.stdout != "" || r.code != 0 {
				t.Errorf("%s: got %+v, want silence", name, r)
			}
		}
	})
	t.Run("local mode", func(t *testing.T) {
		home := remoteHome(t, "", "")
		if r := runCheckSetupIn(t, folders(t, home)["repository"], home); r.stdout != "" {
			t.Errorf("no server, yet: %s", r.stdout)
		}
	})
}

// Without an origin the tools use the name of the folder, in a repository or
// not, so the check does too.
func TestCheckSetupFallsBackToTheNameOfTheFolder(t *testing.T) {
	requireJq(t)
	other := remoteHome(t, newRemoteServer(t, "github.com__other__repo").URL(), remoteToken)
	covering := remoteHome(t, newRemoteServer(t, "scratch-pad").URL(), remoteToken)
	for name, repository := range map[string]bool{"repository without an origin": true, "no repository": false} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "Scratch Pad")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if repository {
				gitIn(t, dir, "init", "-q")
			}
			if r := runCheckSetupIn(t, dir, other); !strings.Contains(r.stdout, "does not cover this project (scratch-pad)") {
				t.Errorf("want a warning about scratch-pad, got %+v", r)
			}
			if r := runCheckSetupIn(t, dir, covering); r.stdout != "" {
				t.Errorf("the token covers scratch-pad, yet: %s", r.stdout)
			}
		})
	}
}

// A binary from before `session whoami` named the project, or one that cannot
// tell it because the configuration does not load or git does not answer, gives
// no warning: the check has no second opinion of its own.
func TestCheckSetupIsSilentWhenTheBinaryNamesNoProject(t *testing.T) {
	requireJq(t)
	srv := newRemoteServer(t, "github.com__other__repo")
	home := remoteHome(t, srv.URL(), remoteToken)
	repo := gitRepoWithOrigin(t, "git@github.com:Owner/Repo.git")

	t.Run("older binary", func(t *testing.T) {
		bin := t.TempDir()
		writeExecutable(t, bin, "mind-palace", `#!/bin/sh
case "$*" in
  *"session whoami"*) echo '{"ok":true,"result":{"name":"laptop","account_id":"a","projects":["github.com__other__repo"],"version":"1.2.0","server":"http://127.0.0.1:1"}}' ;;
  *) echo "unknown command" >&2; exit 2 ;;
esac
`)
		env := append(remoteEnv(t, home, closedPort(t)), "PATH="+bin+":/usr/bin:/bin")
		if r := runScriptIn(t, repo, hook(t, "check-setup"), "", env); r.stdout != "" || r.code != 0 {
			t.Errorf("got %+v, want silence", r)
		}
	})
	t.Run("git does not answer in time", func(t *testing.T) {
		bin := t.TempDir()
		writeExecutable(t, bin, "git", "#!/bin/sh\nexec sleep 30\n")
		env := append(remoteEnv(t, home, closedPort(t)), "PATH="+bin+":"+releasedBinaryDir(t)+":/usr/bin:/bin")
		if r := runScriptIn(t, repo, hook(t, "check-setup"), "", env); r.stdout != "" || r.code != 0 {
			t.Errorf("got %+v, want silence", r)
		}
	})
	t.Run("broken configuration", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(repo, "mind-palace.config.yaml"), []byte("remote: ["), 0o644); err != nil {
			t.Fatal(err)
		}
		if r := runCheckSetupIn(t, repo, home); r.stdout != "" || r.code != 0 {
			t.Errorf("got %+v, want silence", r)
		}
	})
}

// TestCheckSetupDerivesTheProjectLikeTheServer holds the project the check
// names to projects.Slug: a token listing exactly the server's slug for the
// origin keeps check-setup silent.
func TestCheckSetupDerivesTheProjectLikeTheServer(t *testing.T) {
	requireJq(t)
	origins := []string{
		"git@github.com:Owner/Repo.git",
		"https://GitHub.com/Owner/Repo.git",
		"ssh://git@github.com:2222/owner/repo",
		"git://example.org/some.dir/sub-repo.git",
		"/srv/git/My Repo.git",
		"file:///tmp/x.git",
		// Runs of dots collapse to one.
		"https://example.org/team/a...b..c.git",
	}
	for _, origin := range origins {
		t.Run(origin, func(t *testing.T) {
			slug := projects.Slug(origin)
			srv := newRemoteServer(t, slug)
			home := remoteHome(t, srv.URL(), remoteToken)
			repo := gitRepoWithOrigin(t, origin)
			r := runCheckSetupIn(t, repo, home)
			if r.stdout != "" {
				t.Errorf("token covers %q, yet: %s", slug, r.stdout)
			}
			other := newRemoteServer(t, "github.com__someone__else")
			msg := systemMessage(t, runCheckSetupIn(t, repo, remoteHome(t, other.URL(), remoteToken)))
			if !strings.Contains(msg, "("+slug+")") {
				t.Errorf("message should name the project %q: %s", slug, msg)
			}
		})
	}
}
