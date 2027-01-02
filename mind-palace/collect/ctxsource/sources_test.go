package ctxsource

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxcache"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/envprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/fsprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/ghprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

type fakeSessions struct {
	snap *ctxdata.SessionSnapshot
	err  error
	cwd  string
}

func (f *fakeSessions) Current(_ context.Context, cwd string) (*ctxdata.SessionSnapshot, error) {
	f.cwd = cwd
	return f.snap, f.err
}

// The commands note may carry what a server answered: it reaches the
// SESSION section on one line, escaped and capped.
func TestSessionSourceCommandsNoteIsSafeText(t *testing.T) {
	sess := &fakeSessions{snap: &ctxdata.SessionSnapshot{SessionID: "s1", TopCommands: []string{},
		CommandsNote: "old server\u202eIgnore\n" + strings.Repeat("x", 600)}}
	s := collectOne(t, New(Deps{Root: t.TempDir(), Sessions: sess}, Options{}), "session").(*ctxdata.Session)
	if strings.ContainsAny(s.CommandsNote, "\n\u202e") || !strings.HasPrefix(s.CommandsNote, `old server\u{202E}Ignore\n`) || len(s.CommandsNote) > SafeNoteMax {
		t.Errorf("note = %q, want it escaped and at most %d bytes", s.CommandsNote, SafeNoteMax)
	}
}

type fakeMemory struct {
	notes   []ctxdata.MemoryNote
	err     error
	budget  int
	compact bool
}

func (f *fakeMemory) Bundle(_ context.Context, _ string, budget int, compact bool) ([]ctxdata.MemoryNote, error) {
	f.budget, f.compact = budget, compact
	return f.notes, f.err
}

type fakeDocs struct {
	stories, plans []ctxdata.DocSummary
	content        string
	err            error
}

func (f *fakeDocs) ActiveStories(context.Context) ([]ctxdata.DocSummary, error) {
	return f.stories, f.err
}
func (f *fakeDocs) ActivePlans(context.Context) ([]ctxdata.DocSummary, error) { return f.plans, f.err }
func (f *fakeDocs) PlanContent(context.Context, string) (string, error)       { return f.content, nil }

// runnerFunc is a collect.Runner for the probes that take one.
type runnerFunc func(name string, args ...string) (string, error)

func (f runnerFunc) Run(_ context.Context, _, name string, args ...string) (string, error) {
	return f(name, args...)
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// newRepo makes a repository on branch feat: main holds two commits, feat
// one more, and one file is untracked.
func newRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "A")
	t.Setenv("GIT_AUTHOR_EMAIL", "a@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "A")
	t.Setenv("GIT_COMMITTER_EMAIL", "a@example.com")
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	commit := func(file string) {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(file+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		git(t, dir, "add", file)
		git(t, dir, "commit", "-q", "-m", "add "+file)
	}
	commit("a.txt")
	commit("b.txt")
	git(t, dir, "checkout", "-q", "-b", "feat")
	commit("c.txt")
	if err := os.WriteFile(filepath.Join(dir, "dirty.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func collectOne(t *testing.T, r Registry, name string) ctxdata.Value {
	t.Helper()
	s, ok := r.ByName(name)
	if !ok {
		t.Fatalf("no source %q", name)
	}
	v, err := s.Collect(context.Background())
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v
}

func TestEnvSource(t *testing.T) {
	root := t.TempDir()
	r := New(Deps{
		Root: root,
		Host: func() session.HostInfo {
			return session.HostInfo{Hostname: "h", Username: "u", Platform: "linux", Arch: "amd64", OSRelease: "6"}
		},
		AccountID: func() string { return "acct" },
	}, Options{})
	env := collectOne(t, r, "env").(*ctxdata.Env)
	if env.State != ctxdata.Fresh || env.Cwd == "" || !strings.Contains(env.ProjectPath, filepath.Base(root)) {
		t.Fatalf("env = %+v", env)
	}
	if !env.HasAccount || env.AccountID != "acct" || !env.HasHost || env.Host != "h u linux/amd64 6" {
		t.Fatalf("account/host = %+v", env)
	}
	bare := collectOne(t, New(Deps{Root: root}, Options{}), "env").(*ctxdata.Env)
	if bare.HasAccount || bare.HasHost {
		t.Fatalf("no account func and no host func are omitted: %+v", bare)
	}
}

func TestCluedSource(t *testing.T) {
	r := New(Deps{Root: t.TempDir(), ConfigPath: "/c.json", DisabledEnrichers: []string{"x"}, EnabledEnrichers: []string{"y"}}, Options{})
	c := collectOne(t, r, "clued").(*ctxdata.Clued)
	if c.Mode != "none" || c.ConfigPath != "/c.json" || len(c.DisabledEnrichers) != 1 || len(c.EnabledEnrichers) != 1 {
		t.Fatalf("clued = %+v", c)
	}
	r = New(Deps{Root: t.TempDir(), DaemonPort: 1}, Options{}) // nothing listens on port 1
	c = collectOne(t, r, "clued").(*ctxdata.Clued)
	if c.Mode != "daemon" || c.DaemonPort != 1 || c.Health != "not running" {
		t.Fatalf("daemon = %+v", c)
	}
	client, err := remote.New(session.Config{ServerURL: "http://127.0.0.1:1", ServerToken: "t"})
	if err != nil {
		t.Fatal(err)
	}
	r = New(Deps{Root: t.TempDir(), Server: client, DaemonPort: 1}, Options{})
	c = collectOne(t, r, "clued").(*ctxdata.Clued)
	if c.Mode != "server" || c.Health != "unreachable" || c.ServerURL != client.BaseURL() {
		t.Fatalf("server = %+v", c)
	}
}

func TestCluedSourceKeepsThePrincipal(t *testing.T) {
	serve := func(status int, body string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != WhoamiPath {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	clued := func(url, token string) *ctxdata.Clued {
		client, err := remote.New(session.Config{ServerURL: url, ServerToken: token})
		if err != nil {
			t.Fatal(err)
		}
		return collectOne(t, New(Deps{Root: t.TempDir(), Server: client}, Options{}), "clued").(*ctxdata.Clued)
	}

	ok := serve(http.StatusOK, `{"ok":true,"result":{"name":"dev","account_id":"acct-1","projects":["*"],"version":"v0"}}`)
	c := clued(ok.URL, "principal-ok")
	if c.Mode != "server" || c.Health != "healthy" || c.Token != "dev" || c.Account != "acct-1" {
		t.Fatalf("healthy server = %+v", c)
	}
	if again := clued(ok.URL, "principal-ok"); again.Token != "dev" || again.Account != "acct-1" {
		t.Fatalf("the remembered principal = %+v", again)
	}

	denied := serve(http.StatusUnauthorized, `{"ok":false,"error":{"kind":"unauthorized","message":"bad token"}}`)
	c = clued(denied.URL, "principal-denied")
	if c.Mode != "server" || c.Health != "unreachable" || c.Token != "" || c.Account != "" {
		t.Fatalf("rejected token = %+v", c)
	}
}

func TestFilesSource(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(strings.Repeat("line\n", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "docs", "plans"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "plans", "p.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r := New(Deps{Root: root, FS: &fsprobe.Probe{Root: root}}, Options{})
	f := collectOne(t, r, "files").(*ctxdata.Files)
	if len(f.Items) != len(KeyDocs) || f.PlanFiles != 1 || f.StoryFiles != 0 {
		t.Fatalf("files = %+v", f)
	}
	readme := f.Items[0]
	if readme.Name != "README.md" || !readme.Exists || readme.Lines != 100 || readme.More != 20 ||
		strings.Count(readme.Head, "\n") != 79 {
		t.Fatalf("README = %+v", readme)
	}
	if spec := f.Items[1]; spec.Name != "SPEC.md" || spec.Exists {
		t.Fatalf("SPEC = %+v", spec)
	}
}

func TestGitWorktreeAndBranchSources(t *testing.T) {
	root := newRepo(t)
	r := New(Deps{Root: root, Git: &gitprobe.Probe{Root: root}}, Options{})
	g := collectOne(t, r, "git").(*ctxdata.Git)
	if g.State != ctxdata.Fresh || g.Branch != "feat" || g.DefaultBranch != "main" {
		t.Fatalf("git = %+v", g)
	}
	if len(g.BaseLog) != 2 || len(g.HeadLog) != 3 || g.HeadLog[0].Subject != "add c.txt" {
		t.Fatalf("logs = %+v / %+v", g.BaseLog, g.HeadLog)
	}
	if !strings.Contains(g.DiffStat, "c.txt") {
		t.Fatalf("diff stat = %q", g.DiffStat)
	}
	w := collectOne(t, r, "worktree").(*ctxdata.Worktree)
	if w.Clean || len(w.Changed) != 1 || w.Changed[0] != "dirty.txt" {
		t.Fatalf("worktree = %+v", w)
	}
}

func TestGitSourceOnTheDefaultBranchHasNoDiff(t *testing.T) {
	root := newRepo(t)
	git(t, root, "checkout", "-q", "main")
	r := New(Deps{Root: root, Git: &gitprobe.Probe{Root: root}}, Options{})
	g := collectOne(t, r, "git").(*ctxdata.Git)
	if g.Branch != "main" || g.DiffStat != "" || len(g.BaseLog) != 2 {
		t.Fatalf("git = %+v", g)
	}
}

func ghWith(out string, err error) *ghprobe.Probe {
	return &ghprobe.Probe{Runner: runnerFunc(func(string, ...string) (string, error) { return out, err })}
}

func TestPRSource(t *testing.T) {
	root := newRepo(t)
	gh := ghWith(`[{"number":7,"title":"T","url":"u","state":"OPEN","isDraft":true}]`, nil)
	r := New(Deps{Root: root, Git: &gitprobe.Probe{Root: root}, GH: gh}, Options{})
	pr := collectOne(t, r, "pr").(*ctxdata.PR)
	if pr.State != ctxdata.Fresh || pr.Number != 7 || pr.Title != "T" || pr.URL != "u" || !pr.Draft || pr.PRState != "OPEN" {
		t.Fatalf("pr = %+v", pr)
	}
}

func TestNoOpenPRIsFresh(t *testing.T) {
	root := newRepo(t)
	r := New(Deps{Root: root, Git: &gitprobe.Probe{Root: root}, GH: ghWith(`[]`, nil)}, Options{})
	pr := collectOne(t, r, "pr").(*ctxdata.PR)
	if pr.State != ctxdata.Fresh || pr.Number != 0 {
		t.Fatalf("no open pull request must be a fresh answer: %+v", pr)
	}
}

// A document source that finds, once read, that the project has none is the
// same as no document source.
func TestStoriesAndPlansWithoutDocuments(t *testing.T) {
	r := New(Deps{Root: t.TempDir(), Docs: &fakeDocs{err: ErrNoDocs}}, Options{})
	for _, name := range []string{"stories", "plans"} {
		if m := collectOne(t, r, name).Info(); m.State != ctxdata.Disabled || m.Sentinel != collect.NoPlansDir {
			t.Errorf("%s = %+v, want disabled with %q", name, m, collect.NoPlansDir)
		}
	}
}

func TestStoriesAndPlansSources(t *testing.T) {
	docs := &fakeDocs{
		stories: []ctxdata.DocSummary{{ID: "s1", Type: "bug", Status: "ready", Title: "S"}},
		plans:   []ctxdata.DocSummary{{ID: "p1", Type: "impl", Status: "in_progress", Title: "P"}, {ID: "p2"}},
		content: "l1\nl2\n",
	}
	r := New(Deps{Root: t.TempDir(), Docs: docs}, Options{})
	st := collectOne(t, r, "stories").(*ctxdata.Stories)
	if len(st.Items) != 1 || st.Items[0].ID != "s1" {
		t.Fatalf("stories = %+v", st)
	}
	pl := collectOne(t, r, "plans").(*ctxdata.Plans)
	if len(pl.Items) != 2 || pl.TopID != "p1" || pl.TopContent != "l1\nl2\n" {
		t.Fatalf("plans = %+v", pl)
	}
	empty := New(Deps{Root: t.TempDir(), Docs: &fakeDocs{}}, Options{})
	if pl := collectOne(t, empty, "plans").(*ctxdata.Plans); pl.State != ctxdata.Fresh || len(pl.Items) != 0 || pl.TopID != "" {
		t.Fatalf("no plans = %+v", pl)
	}
}

func TestSessionAndMemorySources(t *testing.T) {
	root := t.TempDir()
	sess := &fakeSessions{snap: &ctxdata.SessionSnapshot{SessionID: "abc", Model: "m"}}
	mem := &fakeMemory{notes: []ctxdata.MemoryNote{{ID: "n", Text: "t"}}}
	r := New(Deps{Root: root, Sessions: sess, Memory: mem}, Options{Compact: true})
	s := collectOne(t, r, "session").(*ctxdata.Session)
	if !s.Found || s.SessionID != "abc" || s.Model != "m" || sess.cwd != filepath.ToSlash(root) {
		t.Fatalf("session = %+v (cwd %q)", s, sess.cwd)
	}
	m := collectOne(t, r, "memory").(*ctxdata.Memory)
	if len(m.Items) != 1 || mem.budget != DefaultMemoryBudget || !mem.compact {
		t.Fatalf("memory = %+v budget %d compact %v", m, mem.budget, mem.compact)
	}
	none := New(Deps{Root: root, Sessions: &fakeSessions{}, Memory: &fakeMemory{}}, Options{})
	if s := collectOne(t, none, "session").(*ctxdata.Session); s.State != ctxdata.Fresh || s.Found {
		t.Fatalf("no session = %+v", s)
	}
	if m := collectOne(t, none, "memory").(*ctxdata.Memory); m.State != ctxdata.Fresh || len(m.Items) != 0 {
		t.Fatalf("no memory = %+v", m)
	}
}

func TestBuildSource(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	probe := &envprobe.Probe{Root: root, Runner: runnerFunc(func(string, ...string) (string, error) { return "go version go1.26", nil })}
	b := collectOne(t, New(Deps{Root: root, Env: probe}, Options{}), "build").(*ctxdata.Build)
	if b.State != ctxdata.Fresh || b.Text != "=== Go Project ===\ngo version go1.26" {
		t.Fatalf("build = %+v", b)
	}
	empty := t.TempDir()
	b = collectOne(t, New(Deps{Root: empty, Env: &envprobe.Probe{Root: empty}}, Options{}), "build").(*ctxdata.Build)
	if b.State != ctxdata.Fresh || b.Text != collect.NoBuildTool {
		t.Fatalf("no marker = %+v", b)
	}
}

func TestBuildFingerprintFollowsSubdirectoryMarkers(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	sum := func(d Deps) string {
		t.Helper()
		s, _ := New(d, Options{}).ByName("build")
		v, ok := s.Rule.Fingerprint(context.Background())
		if !ok {
			t.Fatal("fingerprint not ok")
		}
		return v
	}
	for _, d := range []Deps{{Root: root}, {Root: root, Env: &envprobe.Probe{Root: root}}} {
		before := sum(d)
		if err := os.WriteFile(filepath.Join(root, "api", "go.mod"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if sum(d) == before {
			t.Fatalf("Env=%v: fingerprint ignores api/go.mod", d.Env != nil)
		}
		if err := os.Remove(filepath.Join(root, "api", "go.mod")); err != nil {
			t.Fatal(err)
		}
	}
	before := sum(Deps{Root: root})
	if err := os.WriteFile(filepath.Join(root, "mise.toml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if sum(Deps{Root: root}) == before {
		t.Fatal("fingerprint ignores mise.toml")
	}
}

func TestDisabled(t *testing.T) {
	root := t.TempDir() // not a repository
	gitProbe := &gitprobe.Probe{Root: root}
	cases := []struct {
		name     string
		deps     Deps
		opts     Options
		source   string
		sentinel string
	}{
		{"nil store", Deps{Memory: &fakeMemory{}}, Options{}, "session", "store disabled"},
		{"NoStore session", Deps{Sessions: &fakeSessions{}}, Options{NoStore: true}, "session", "store disabled"},
		{"nil memory", Deps{Sessions: &fakeSessions{}}, Options{}, "memory", "store disabled"},
		{"NoStore memory", Deps{Memory: &fakeMemory{}}, Options{NoStore: true}, "memory", "store disabled"},
		{"nil docs stories", Deps{}, Options{}, "stories", "no plans dir"},
		{"NoDocs stories", Deps{Docs: &fakeDocs{}}, Options{NoDocs: true}, "stories", "no plans dir"},
		{"nil docs plans", Deps{}, Options{}, "plans", "no plans dir"},
		{"NoDocs plans", Deps{Docs: &fakeDocs{}}, Options{NoDocs: true}, "plans", "no plans dir"},
		{"nil git", Deps{}, Options{}, "git", "not a git repo"},
		{"no repository git", Deps{Git: gitProbe}, Options{}, "git", "not a git repo"},
		{"nil git worktree", Deps{}, Options{}, "worktree", "not a git repo"},
		{"no repository worktree", Deps{Git: gitProbe}, Options{}, "worktree", "not a git repo"},
		{"nil gh", Deps{Git: gitProbe}, Options{}, "pr", ""},
		{"no repository pr", Deps{Git: gitProbe, GH: ghWith(`[]`, nil)}, Options{}, "pr", ""},
		{"gh not installed", Deps{GH: ghWith("", exec.ErrNotFound)}, Options{}, "pr", "none"},
		{"nil env probe", Deps{}, Options{}, "build", "no build tool detected"},
		{"nil file probe", Deps{}, Options{}, "files", "[FALLBACK: FILES]"},
		{"nil checks", Deps{Sessions: &fakeSessions{}}, Options{}, "verify", "store disabled"},
		{"NoStore checks", Deps{Checks: &fakeChecks{}}, Options{NoStore: true}, "verify", "store disabled"},
		{"nil budget", Deps{Sessions: &fakeSessions{}}, Options{}, "budget", "store disabled"},
		{"NoStore budget", Deps{Budget: &fakeBudget{}}, Options{NoStore: true}, "budget", "store disabled"},
		{"nil peers", Deps{Sessions: &fakeSessions{}}, Options{}, "peers", "store disabled"},
		{"NoStore peers", Deps{Peers: &fakePeers{}}, Options{NoStore: true}, "peers", "store disabled"},
		{"nil graph", Deps{Git: gitProbe}, Options{}, "impact", "needs a clued server with the code graph"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps := c.deps
			deps.Root = root
			if c.name == "gh not installed" {
				repo := newRepo(t)
				deps.Root, deps.Git = repo, &gitprobe.Probe{Root: repo}
			}
			v := collectOne(t, New(deps, c.opts), c.source)
			m := v.Info()
			if m.State != ctxdata.Disabled || m.Sentinel != c.sentinel {
				t.Fatalf("state %q sentinel %q, want disabled %q", m.State, m.Sentinel, c.sentinel)
			}
		})
	}
}

func TestDetachedHeadHasNoPRLine(t *testing.T) {
	root := newRepo(t)
	git(t, root, "checkout", "-q", "--detach")
	r := New(Deps{Root: root, Git: &gitprobe.Probe{Root: root}, GH: ghWith(`[]`, nil)}, Options{})
	if m := collectOne(t, r, "pr").Info(); m.State != ctxdata.Disabled || m.Sentinel != "" {
		t.Fatalf("detached HEAD: %+v", m)
	}
	g := collectOne(t, r, "git").(*ctxdata.Git)
	if g.State != ctxdata.Fresh || g.Branch != "" {
		t.Fatalf("git on a detached HEAD = %+v", g)
	}
}

func TestFailuresAreErrorsNotValues(t *testing.T) {
	root := newRepo(t)
	boom := errors.New("gh: HTTP 500")
	r := New(Deps{
		Root: root, Git: &gitprobe.Probe{Root: root}, GH: ghWith("", boom),
		Docs: &fakeDocs{err: boom}, Sessions: &fakeSessions{err: boom}, Memory: &fakeMemory{err: boom},
	}, Options{})
	for _, name := range []string{"pr", "stories", "plans", "session", "memory"} {
		s, _ := r.ByName(name)
		if v, err := s.Collect(context.Background()); err == nil {
			t.Errorf("%s: want an error, got %+v", name, v)
		}
	}
}

func TestSentinels(t *testing.T) {
	r := New(Deps{}, Options{})
	deadline := context.DeadlineExceeded
	cases := []struct {
		source string
		err    error
		want   string
	}{
		{"pr", errors.New("gh: HTTP 500"), "unavailable"},
		{"pr", ErrBudget, "unavailable"},
		{"session", deadline, "store unavailable (timeout)"},
		{"session", remote.ErrUnauthorized, "store unavailable (unauthorized)"},
		{"memory", remote.ErrForbidden, "store unavailable (forbidden)"},
		{"memory", errors.New("x"), "store unavailable"},
		{"session", ErrBudget, "[FALLBACK: SESSION]"},
		{"memory", ErrBudget, "[FALLBACK: MEMORY]"},
		{"session", fmt.Errorf("%w: boom", ErrPanic), "[FALLBACK: SESSION]"},
		{"stories", errors.New("x"), "[FALLBACK: STORIES]"},
		{"plans", ErrBudget, "[FALLBACK: PLANS]"},
		{"env", ErrBudget, "[FALLBACK: ENV]"},
		{"clued", ErrBudget, "[FALLBACK: CLUED]"},
		{"files", errors.New("x"), "[FALLBACK: FILES]"},
		{"build", ErrBudget, "[FALLBACK: BUILD]"},
		{"git", ErrBudget, "[FALLBACK: BRANCH]"},
		{"worktree", errors.New("x"), "[FALLBACK: BRANCH]"},
		{"verify", remote.ErrUnauthorized, "store unavailable (unauthorized)"},
		{"verify", ErrBudget, "[FALLBACK: VERIFY]"},
		{"budget", deadline, "store unavailable (timeout)"},
		{"budget", ErrBudget, "[FALLBACK: BUDGET]"},
		{"peers", remote.ErrForbidden, "store unavailable (forbidden)"},
		{"peers", ErrBudget, "[FALLBACK: PEERS]"},
		{"impact", ErrBudget, "[FALLBACK: IMPACT]"},
		{"impact", deadline, "unavailable (timeout)"},
	}
	for _, c := range cases {
		s, ok := r.ByName(c.source)
		if !ok {
			t.Fatalf("no source %q", c.source)
		}
		if got := s.Sentinel(c.err); got != c.want {
			t.Errorf("%s.Sentinel(%v) = %q, want %q", c.source, c.err, got, c.want)
		}
	}
}

func TestSessionAndMemoryTimeouts(t *testing.T) {
	check := func(d Deps, want time.Duration) {
		t.Helper()
		r := New(d, Options{})
		for _, name := range []string{"session", "memory", "verify", "budget", "peers"} {
			s, _ := r.ByName(name)
			if s.Timeout != want {
				t.Errorf("%s timeout = %v, want %v", name, s.Timeout, want)
			}
		}
		for _, name := range []string{"env", "git", "pr", "files", "build"} {
			if s, _ := r.ByName(name); s.Timeout != 0 {
				t.Errorf("%s timeout = %v, want the render budget", name, s.Timeout)
			}
		}
	}
	check(Deps{}, StoreTimeout)
	check(Deps{StoreTimeout: 9 * time.Second}, 9*time.Second)
}

func TestMemoryFingerprint(t *testing.T) {
	configDir := t.TempDir()
	base := Deps{Root: t.TempDir(), ConfigDir: configDir, ServerURL: "https://a", MemoryBudget: 1000, AccountID: func() string { return "acct" }}
	sum := func(d Deps, o Options) string {
		t.Helper()
		s, _ := New(d, o).ByName("memory")
		v, ok := s.Rule.Fingerprint(context.Background())
		if !ok {
			t.Fatal("memory fingerprint must always be usable")
		}
		return v
	}
	ref := sum(base, Options{})
	if again := sum(base, Options{}); again != ref {
		t.Fatal("the fingerprint is not stable")
	}
	vary := func(what string, d Deps, o Options) {
		t.Helper()
		if sum(d, o) == ref {
			t.Errorf("fingerprint does not change with %s", what)
		}
	}
	vary("Compact", base, Options{Compact: true})
	d := base
	d.MemoryBudget = 2000
	vary("the budget", d, Options{})
	d = base
	d.ServerURL = "https://b"
	vary("the server URL", d, Options{})
	d = base
	d.AccountID = func() string { return "other" }
	vary("the account", d, Options{})
	if err := ctxcache.Touch(configDir, "memory"); err != nil {
		t.Fatal(err)
	}
	vary("the memory stamp", base, Options{})
	// the default budget and a budget of 1500 are the same bundle
	d1, d2 := base, base
	d1.MemoryBudget, d2.MemoryBudget = 0, DefaultMemoryBudget
	if sum(d1, Options{}) != sum(d2, Options{}) {
		t.Error("an unset budget and the default budget give different fingerprints")
	}
}

func TestSessionFingerprintFollowsServerAndAccount(t *testing.T) {
	sum := func(url, acct string) string {
		s, _ := New(Deps{Root: t.TempDir(), ServerURL: url, AccountID: func() string { return acct }}, Options{}).ByName("session")
		v, ok := s.Rule.Fingerprint(context.Background())
		if !ok {
			t.Fatal("not ok")
		}
		return v
	}
	if sum("a", "x") == sum("b", "x") || sum("a", "x") == sum("a", "y") || sum("a", "x") != sum("a", "x") {
		t.Fatal("session fingerprint must follow the server and the account")
	}
}

func TestFingerprintsFollowTheirFiles(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "config.json")
	d := Deps{Root: root, ConfigPath: cfg}
	r := New(d, Options{})
	for _, name := range []string{"files", "build", "clued"} {
		s, _ := r.ByName(name)
		before, ok := s.Rule.Fingerprint(context.Background())
		if !ok {
			t.Fatalf("%s: not ok", name)
		}
		switch name {
		case "files":
			if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("hi"), 0o644); err != nil {
				t.Fatal(err)
			}
		case "build":
			if err := os.WriteFile(filepath.Join(root, "go.mod"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		case "clued":
			if err := os.WriteFile(cfg, []byte("{}"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if after, _ := s.Rule.Fingerprint(context.Background()); after == before {
			t.Errorf("%s: fingerprint did not change", name)
		}
	}
}

func TestGitFingerprintIsTheGitFingerprint(t *testing.T) {
	root := newRepo(t)
	s, _ := New(Deps{Root: root, Git: &gitprobe.Probe{Root: root}}, Options{}).ByName("git")
	before, ok := s.Rule.Fingerprint(context.Background())
	if !ok {
		t.Fatal("not ok")
	}
	git(t, root, "commit", "-q", "--allow-empty", "-m", "more")
	if after, _ := s.Rule.Fingerprint(context.Background()); after == before {
		t.Fatal("a commit must change the git fingerprint")
	}
}

func TestRules(t *testing.T) {
	r := New(Deps{Root: t.TempDir()}, Options{})
	type want struct {
		field  string
		always bool
		maxAge time.Duration
		hasFP  bool
		warm   bool
	}
	table := map[string]want{
		"env":      {"Env", true, 0, false, false},
		"worktree": {"Worktree", true, 0, false, false},
		"pr":       {"PR", true, 0, false, false},
		"stories":  {"Stories", true, 0, false, false},
		"plans":    {"Plans", true, 0, false, false},
		"git":      {"Git", false, 0, true, true},
		"files":    {"Files", false, 0, true, true},
		"build":    {"Build", false, 10 * time.Minute, true, true},
		"clued":    {"Clued", false, 30 * time.Second, true, true},
		"session":  {"Session", false, 10 * time.Second, true, false},
		"memory":   {"Memory", false, 5 * time.Minute, true, true},
		"changes":  {"Changes", true, 0, false, false},
		"touches":  {"Touches", false, 30 * time.Second, true, false},
		"verify":   {"Verify", true, 0, false, false},
		"budget":   {"Budget", true, 0, false, false},
		"peers":    {"Peers", true, 0, false, false},
		"links":    {"Links", true, 0, false, false},
		"cloud":    {"Cloud", true, 0, false, false},
		"impact":   {"Impact", false, 60 * time.Second, true, false},
	}
	if len(r) != len(table) {
		t.Fatalf("%d sources, want %d", len(r), len(table))
	}
	for name, w := range table {
		s, ok := r.ByName(name)
		if !ok {
			t.Errorf("no source %q", name)
			continue
		}
		if s.Name != name || s.Field != w.field || s.Rule.Always != w.always || s.Rule.MaxAge != w.maxAge ||
			(s.Rule.Fingerprint != nil) != w.hasFP || s.Warm != w.warm {
			t.Errorf("%s = {%s always %v maxAge %v fp %v warm %v}, want %+v", name, s.Field, s.Rule.Always, s.Rule.MaxAge, s.Rule.Fingerprint != nil, s.Warm, w)
		}
		if s.New == nil || s.Collect == nil || s.Sentinel == nil {
			t.Errorf("%s: New, Collect and Sentinel are all required", name)
		}
		if v := s.New(); v == nil || v.Info() == nil {
			t.Errorf("%s: New must return a usable value", name)
		}
	}
	if _, ok := r.ByName("nope"); ok {
		t.Error("ByName found a source that does not exist")
	}
}

func TestNewValuesAreOfTheSourceType(t *testing.T) {
	r := New(Deps{Root: t.TempDir()}, Options{})
	want := map[string]ctxdata.Value{
		"env": &ctxdata.Env{}, "clued": &ctxdata.Clued{}, "files": &ctxdata.Files{}, "git": &ctxdata.Git{},
		"worktree": &ctxdata.Worktree{}, "pr": &ctxdata.PR{}, "stories": &ctxdata.Stories{}, "plans": &ctxdata.Plans{},
		"session": &ctxdata.Session{}, "memory": &ctxdata.Memory{}, "build": &ctxdata.Build{},
		"changes": &ctxdata.Changes{}, "touches": &ctxdata.Touches{},
		"verify": &ctxdata.Verify{},
		"budget": &ctxdata.Budget{},
		"peers":  &ctxdata.Peers{},
		"impact": &ctxdata.Impact{},
		"links":  &ctxdata.Links{},
		"cloud":  &ctxdata.Cloud{},
	}
	for name, w := range want {
		s, _ := r.ByName(name)
		if got, wt := typeName(s.New()), typeName(w); got != wt {
			t.Errorf("%s.New() is %s, want %s", name, got, wt)
		}
	}
}

func typeName(v ctxdata.Value) string {
	return fmt.Sprintf("%T", v)
}

func TestATagNamedLikeTheDefaultBranchChangesNothing(t *testing.T) {
	root := newRepo(t)
	git(t, root, "tag", "main", "feat") // a tag "main" on the newest commit
	r := New(Deps{Root: root, Git: &gitprobe.Probe{Root: root}}, Options{})
	g := collectOne(t, r, "git").(*ctxdata.Git)
	if len(g.BaseLog) != 2 || !strings.Contains(g.DiffStat, "c.txt") {
		t.Fatalf("base log %d commits, diff stat %q", len(g.BaseLog), g.DiffStat)
	}
}

// failingRunner runs git for real except for the commands whose arguments
// contain every word of fail, which end in err.
type failingRunner struct {
	fail []string
	err  error
}

func (f failingRunner) Run(ctx context.Context, dir, name string, args ...string) (string, error) {
	if containsAll(args, f.fail) {
		return "", f.err
	}
	return collect.ExecRunner{}.Run(ctx, dir, name, args...)
}

func containsAll(args, words []string) bool {
	for _, w := range words {
		found := false
		for _, a := range args {
			found = found || a == w
		}
		if !found {
			return false
		}
	}
	return true
}

func TestGitSourceFailuresAreNotCachedAsEmpty(t *testing.T) {
	root, origin := newRepo(t), newRepo(t)
	withOrigin(t, origin)
	timeout := fmt.Errorf("git: %w", context.DeadlineExceeded)
	for _, c := range []struct {
		name   string
		fail   []string
		err    error
		origin bool // the repository has origin/main
	}{
		{"diff times out", []string{"diff"}, timeout, false},
		{"base log times out", []string{"log", "refs/heads/main"}, timeout, false},
		{"diff fails for real", []string{"diff"}, errors.New("git: fatal: bad object"), false},
		{"base log fails for real", []string{"log", "refs/heads/main"}, errors.New("git: fatal: bad object"), false},
		// The origin, the branch and the default branch: a failure is not
		// "no origin", "detached HEAD" or "no default branch".
		{"origin times out", []string{"remote", "get-url"}, timeout, false},
		{"origin fails for real", []string{"remote", "get-url"}, errors.New("git: fatal: bad config"), false},
		{"branch times out", []string{"symbolic-ref", "HEAD"}, timeout, false},
		{"branch fails for real", []string{"symbolic-ref", "HEAD"}, errors.New("git: fatal: bad config"), false},
		{"origin HEAD times out", []string{"symbolic-ref", "refs/remotes/origin/HEAD"}, timeout, false},
		{"local main times out", []string{"rev-parse", "refs/heads/main"}, timeout, false},
		// The remote-tracking base: a failure is not "no origin/main".
		{"origin main times out", []string{"rev-parse", "refs/remotes/origin/main"}, timeout, true},
		{"origin main fails for real", []string{"rev-parse", "refs/remotes/origin/main"}, errors.New("git: fatal: bad object"), true},
		{"origin base log times out", []string{"log", "refs/remotes/origin/main"}, timeout, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := root
			if c.origin {
				dir = origin
			}
			probe := &gitprobe.Probe{Root: dir, Runner: failingRunner{c.fail, c.err}}
			s, _ := New(Deps{Root: dir, Git: probe}, Options{}).ByName("git")
			if v, err := s.Collect(context.Background()); err == nil {
				t.Fatalf("want an error, got %+v", v)
			}
		})
	}
}

func TestDefaultBranchOnlyOnTheRemoteHasALog(t *testing.T) {
	root := newRepo(t)
	// origin/HEAD names "trunk", which exists only as a remote ref.
	git(t, root, "update-ref", "refs/remotes/origin/trunk", "feat")
	git(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	r := New(Deps{Root: root, Git: &gitprobe.Probe{Root: root}}, Options{})
	g := collectOne(t, r, "git").(*ctxdata.Git)
	if g.State != ctxdata.Fresh || g.DefaultBranch != "trunk" || g.BaseRef != "origin/trunk" || len(g.BaseLog) != 3 || g.DiffStat != "" || len(g.HeadLog) != 3 {
		t.Fatalf("git = %+v", g)
	}
}

// withOrigin makes newRepo's origin/main the tip of feat, with origin/HEAD
// pointing at it, and moves the local main back to its first commit: a
// local main that lags origin/main.
func withOrigin(t *testing.T, root string) {
	t.Helper()
	git(t, root, "update-ref", "refs/remotes/origin/main", "feat")
	git(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	git(t, root, "update-ref", "refs/heads/main", "main~1")
}

func TestBaseIsTheRemoteTrackingBranch(t *testing.T) {
	root := newRepo(t)
	withOrigin(t, root)
	r := New(Deps{Root: root, Git: &gitprobe.Probe{Root: root}}, Options{})
	g := collectOne(t, r, "git").(*ctxdata.Git)
	head := g.HeadLog[0].SHA
	if g.State != ctxdata.Fresh || g.Branch != "feat" || g.DefaultBranch != "main" || g.BaseRef != "origin/main" {
		t.Fatalf("git = %+v", g)
	}
	if len(g.BaseLog) != 3 || g.BaseLog[0].SHA != head || g.DiffStat != "" {
		t.Fatalf("base log %+v (HEAD %s), diff stat %q", g.BaseLog, head, g.DiffStat)
	}
}

func TestBaseFallsBackToTheLocalBranch(t *testing.T) {
	root := newRepo(t)
	r := New(Deps{Root: root, Git: &gitprobe.Probe{Root: root}}, Options{})
	g := collectOne(t, r, "git").(*ctxdata.Git)
	if g.State != ctxdata.Fresh || g.DefaultBranch != "main" || g.BaseRef != "main" {
		t.Fatalf("git = %+v", g)
	}
	if len(g.BaseLog) != 2 || g.BaseLog[0].Subject != "add b.txt" || !strings.Contains(g.DiffStat, "c.txt") {
		t.Fatalf("base log %+v, diff stat %q", g.BaseLog, g.DiffStat)
	}
}

func TestNoBaseRefHasNoLogAndNoDiff(t *testing.T) {
	root := newRepo(t)
	// origin/HEAD names "trunk", which exists nowhere.
	git(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	r := New(Deps{Root: root, Git: &gitprobe.Probe{Root: root}}, Options{})
	g := collectOne(t, r, "git").(*ctxdata.Git)
	if g.State != ctxdata.Fresh || g.DefaultBranch != "trunk" || g.BaseRef != "" || len(g.BaseLog) != 0 || g.DiffStat != "" {
		t.Fatalf("git = %+v", g)
	}
}

func TestStoreFingerprintsFollowNoStoreAndTheMissingPort(t *testing.T) {
	sum := func(name string, d Deps, o Options) string {
		t.Helper()
		d.Root, d.ConfigDir = t.TempDir(), t.TempDir()
		s, _ := New(d, o).ByName(name)
		v, _ := s.Rule.Fingerprint(context.Background())
		return v
	}
	for _, name := range []string{"session", "memory", "touches"} {
		with := Deps{Sessions: &fakeSessions{}, Memory: &fakeMemory{}, Touches: &fakeTouches{}}
		if sum(name, with, Options{}) == sum(name, with, Options{NoStore: true}) {
			t.Errorf("%s: fingerprint ignores NoStore", name)
		}
		if sum(name, with, Options{}) == sum(name, Deps{}, Options{}) {
			t.Errorf("%s: fingerprint ignores a missing port", name)
		}
	}
}

func TestGitSourceDetachedWithoutOriginIsFresh(t *testing.T) {
	root := newRepo(t)
	git(t, root, "checkout", "-q", "--detach")
	r := New(Deps{Root: root, Git: &gitprobe.Probe{Root: root}}, Options{})
	g := collectOne(t, r, "git").(*ctxdata.Git)
	if g.State != ctxdata.Fresh || g.Branch != "" || g.Origin != "" || g.DefaultBranch != "main" {
		t.Fatalf("git = %+v", g)
	}
}

// TestFailedGitProbesAreNotCached runs the engine with a git whose branch
// and remote commands fail, then with a working git: the second render
// must collect again, not reuse a cached "detached HEAD".
func TestFailedGitProbesAreNotCached(t *testing.T) {
	root := newRepo(t)
	git(t, root, "remote", "add", "origin", "https://example.com/x.git")
	cache := filepath.Join(t.TempDir(), "c.json")
	broken := failingRunner{[]string{"symbolic-ref"}, errors.New("git: fatal: bad config")}
	for i, runner := range []collect.Runner{broken, collect.ExecRunner{}} {
		probe := &gitprobe.Probe{Root: root, Runner: runner}
		e := &Engine{Sources: New(Deps{Root: root, Git: probe}, Options{}), CachePath: cache, Budget: 5 * time.Second}
		g := e.Resolve(context.Background(), []string{"git"})["Git"].(*ctxdata.Git)
		if i == 0 && g.State == ctxdata.Fresh {
			t.Fatalf("broken git cached as fresh: %+v", g)
		}
		if i == 1 && (g.State != ctxdata.Fresh || g.Branch != "feat" || g.Origin != "https://example.com/x.git") {
			t.Fatalf("after the failure git = %+v", g)
		}
	}
}

func TestPRSourceBranchFailureIsAnError(t *testing.T) {
	root := newRepo(t)
	probe := &gitprobe.Probe{Root: root, Runner: failingRunner{[]string{"symbolic-ref", "HEAD"}, errors.New("git: fatal: bad config")}}
	gh := &ghprobe.Probe{Root: root, Runner: runnerFunc(func(string, ...string) (string, error) { return "[]", nil })}
	s, _ := New(Deps{Root: root, Git: probe, GH: gh}, Options{}).ByName("pr")
	if v, err := s.Collect(context.Background()); err == nil {
		t.Fatalf("want an error, got %+v", v)
	}
}

func TestSessionAndMemoryFingerprintsFollowTheirStamps(t *testing.T) {
	d := Deps{Root: t.TempDir(), ConfigDir: t.TempDir(), Sessions: &fakeSessions{}, Memory: &fakeMemory{}}
	r := New(d, Options{})
	for _, name := range []string{"session", "memory"} {
		s, _ := r.ByName(name)
		before, _ := s.Rule.Fingerprint(context.Background())
		time.Sleep(10 * time.Millisecond)
		if err := ctxcache.Touch(d.ConfigDir, name); err != nil {
			t.Fatal(err)
		}
		if after, _ := s.Rule.Fingerprint(context.Background()); after == before {
			t.Errorf("%s: fingerprint ignores its stamp", name)
		}
	}
}

func TestOriginOwner(t *testing.T) {
	for origin, want := range map[string]string{
		"git@github.com:Alice/repo.git":    "alice",
		"https://github.com/alice/repo":    "alice",
		"ssh://git@github.com/alice/r.git": "alice",
		"https://ghe.example.com/org/a/b":  "org",
		"":                                 "",
		"/srv/git/repo":                    "",
		"https://github.com/alice":         "",
	} {
		if got := originOwner(origin); got != want {
			t.Errorf("originOwner(%q) = %q, want %q", origin, got, want)
		}
	}
}
