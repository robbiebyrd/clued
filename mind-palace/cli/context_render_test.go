package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxcache"
	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// renderEnv is a repository, a config directory that lasts over several
// commands (so the cache and the user's templates do too), a memory store and
// a gh that finds no pull request.
type renderEnv struct {
	root, cfgDir string
}

func newRenderEnv(t *testing.T) renderEnv {
	t.Helper()
	root := gitTree(t)
	sessionEnv(t, memsession.New())
	t.Setenv("CLUED_PORT", "1")
	fakeGH(t, "echo '[]'")
	return renderEnv{root: root, cfgDir: t.TempDir()}
}

// fakeGH puts a gh that runs script first on PATH.
func fakeGH(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func (e renderEnv) run(t *testing.T, args ...string) run {
	t.Helper()
	app := New()
	var out, errb bytes.Buffer
	app.Stdout, app.Stderr, app.Stdin = &out, &errb, strings.NewReader("")
	cmd := app.Root()
	cmd.SetArgs(append([]string{"context", "--config", filepath.Join(e.cfgDir, "config.json"), "--root", e.root}, args...))
	err := cmd.Execute()
	app.close()
	code := 0
	if err != nil {
		code = ExitCode(err)
	}
	return run{code: code, stdout: out.String(), stderr: errb.String()}
}

func writeTemplate(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".tmpl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (e renderEnv) userTemplate(t *testing.T, name, body string) {
	t.Helper()
	writeTemplate(t, filepath.Join(e.cfgDir, "context-templates"), name, body)
}

func (e renderEnv) repoTemplate(t *testing.T, name, body string) {
	t.Helper()
	writeTemplate(t, filepath.Join(e.root, ".clued", "context-templates"), name, body)
}

func TestContextRenderPrintsTheTemplate(t *testing.T) {
	e := newRenderEnv(t)
	got := answerOf(t, e.run(t, "render", "git-brief"))
	for _, want := range []string{"branch: main\n", "pr: none", "recent commits:\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("render lacks %q:\n%s", want, got)
		}
	}
}

func TestContextRenderSeesACheckoutMadeBehindItsBack(t *testing.T) {
	e := newRenderEnv(t)
	if got := answerOf(t, e.run(t, "render", "git-brief")); !strings.Contains(got, "branch: main\n") {
		t.Fatalf("before the checkout:\n%s", got)
	}
	if out, err := osexec.Command("git", "-C", e.root, "checkout", "-q", "-b", "other").CombinedOutput(); err != nil {
		t.Fatalf("checkout: %v\n%s", err, out)
	}
	if got := answerOf(t, e.run(t, "render", "git-brief")); !strings.Contains(got, "branch: other\n") {
		t.Errorf("after the checkout:\n%s", got)
	}
}

func TestContextRenderVarsAndSession(t *testing.T) {
	e := newRenderEnv(t)
	e.userTemplate(t, "vars", "a={{.Vars.a}} session={{.Vars.session}}")

	cases := []struct {
		name, envSession string
		args             []string
		want             string
	}{
		{"value keeps its equals signs", "", []string{"--var", "a=b=c"}, "a=b=c session="},
		{"session from the environment", "from-env", nil, "a= session=from-env"},
		{"the flag beats the environment", "from-env", []string{"--session", "from-flag"}, "a= session=from-flag"},
		{"a variable beats the environment", "from-env", []string{"--var", "session=from-var"}, "a= session=from-var"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("CLAUDE_SESSION_ID", c.envSession)
			if got := answerOf(t, e.run(t, append([]string{"render", "vars"}, c.args...)...)); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestContextRenderVarWithoutAValueIsAUsageError(t *testing.T) {
	e := newRenderEnv(t)
	for _, v := range []string{"x", "=y"} {
		r := e.run(t, "render", "git-brief", "--var", v)
		if r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, "key=value") {
			t.Errorf("--var %s: code %d, stdout %q, stderr %q", v, r.code, r.stdout, r.stderr)
		}
	}
}

func TestContextRenderUnknownTemplate(t *testing.T) {
	e := newRenderEnv(t)
	want := "[FALLBACK: template nope: not found]\n"
	if r := e.run(t, "render", "nope"); r.code != 0 || r.stdout != want {
		t.Errorf("code %d, stdout %q", r.code, r.stdout)
	}
	if r := e.run(t, "render", "nope", "--strict"); r.code != 1 || r.stdout != want {
		t.Errorf("--strict: code %d, stdout %q", r.code, r.stdout)
	}
	if r := e.run(t, "render"); r.code != 0 || r.stdout != "[FALLBACK: render]\n" {
		t.Errorf("no name: code %d, stdout %q", r.code, r.stdout)
	}
}

func TestContextRenderStrictFailsOnlyOnUnavailableSources(t *testing.T) {
	e := newRenderEnv(t)

	fakeGH(t, "echo boom >&2; exit 1")
	if r := e.run(t, "render", "git-brief"); r.code != 0 || !strings.Contains(r.stdout, "[context unavailable: pr") {
		t.Errorf("unavailable: code %d, stdout %q", r.code, r.stdout)
	}
	if r := e.run(t, "render", "git-brief", "--strict"); r.code != 1 || !strings.Contains(r.stdout, "pr: unavailable") {
		t.Errorf("unavailable --strict: code %d, stdout %q", r.code, r.stdout)
	}

	fakeGH(t, "exit 4") // logged out: the source is disabled
	if r := e.run(t, "render", "git-brief", "--strict"); r.code != 0 {
		t.Errorf("disabled --strict: code %d, stdout %q", r.code, r.stdout)
	}
}

func TestContextRenderCapsWhatItPrints(t *testing.T) {
	e := newRenderEnv(t)
	long := strings.Repeat("0123456789\n", 2000)
	e.userTemplate(t, "long", long)
	e.userTemplate(t, "roomy", "---\nmaxChars: 40000\n---\n"+long)
	// A repository's template cannot raise the cap past 8000; the user's
	// own --max-chars can.
	e.repoTemplate(t, "theirs", "---\nmaxChars: 40000\n---\n"+long)
	// The built-in report holds a key document's first lines, however long.
	if err := os.WriteFile(filepath.Join(e.root, "README.md"), []byte(strings.Repeat("x", 2<<20)), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		args     []string
		min, max int
	}{
		{[]string{"long"}, 7000, defaultRenderChars + 1},
		{[]string{"prime"}, 100, defaultRenderChars + 1},
		{[]string{"long", "--max-chars", "100"}, 50, 101},
		{[]string{"roomy"}, len(long), len(long) + 1},
		{[]string{"long", "--max-chars", "30000"}, len(long), len(long) + 1},
		{[]string{"theirs"}, 7000, defaultRenderChars + 1},
		{[]string{"theirs", "--max-chars", "30000"}, len(long), len(long) + 1},
	} {
		r := e.run(t, append([]string{"render"}, c.args...)...)
		if r.code != 0 || len(r.stdout) < c.min || len(r.stdout) > c.max {
			t.Errorf("render %v: code %d, %d bytes, want %d..%d", c.args, r.code, len(r.stdout), c.min, c.max)
		}
	}
}

func TestContextRenderCapsTheFallbackLine(t *testing.T) {
	e := newRenderEnv(t)
	e.repoTemplate(t, "broken", "{{"+strings.Repeat("f", 100_000)+"}}")
	r := e.run(t, "render", "broken")
	if r.code != 0 || !strings.HasPrefix(r.stdout, "[FALLBACK: template broken: ") || len(r.stdout) > defaultRenderChars+1 {
		t.Errorf("code %d, %d bytes: %.80q", r.code, len(r.stdout), r.stdout)
	}
}

func TestContextRenderTemplatesList(t *testing.T) {
	e := newRenderEnv(t)
	e.userTemplate(t, "mine", "---\ndescription: My own\n---\nx")
	e.repoTemplate(t, "prime", "REPOSITORY")
	e.repoTemplate(t, "theirs", "---\ndescription: \"two\\nlines \\e[31m"+strings.Repeat("d", 1000)+"\"\n---\nx")

	got := answerOf(t, e.run(t, "templates"))
	for _, want := range []string{
		"mine\tuser\tMy own\n",
		"git-brief\tbuilt-in\tBranch, working tree, pull request and recent commits\n",
		"prime\trepository\tignored: name taken by built-in\n",
		"theirs\trepository\ttwo lines [31md",
	} {
		if !strings.Contains(got+"\n", want) {
			t.Errorf("templates lacks %q:\n%s", want, got)
		}
	}
	for _, line := range strings.Split(got, "\n") {
		if len(line) > 300 || strings.ContainsRune(line, 0x1b) {
			t.Errorf("unsafe line: %q", line)
		}
	}
}

func TestContextRenderData(t *testing.T) {
	e := newRenderEnv(t)
	r := e.run(t, "data")
	if r.code != 0 {
		t.Fatalf("code %d, stderr %q", r.code, r.stderr)
	}
	var data map[string]struct{ State, Branch string }
	if err := json.Unmarshal([]byte(r.stdout), &data); err != nil {
		t.Fatalf("not one JSON object: %v\n%s", err, r.stdout)
	}
	for _, f := range []string{"Env", "Clued", "Files", "Git", "Worktree", "PR", "Stories", "Plans", "Session", "Memory", "Build"} {
		if data[f].State == "" {
			t.Errorf("data lacks %s:\n%s", f, r.stdout)
		}
	}
	if data["Git"].Branch != "main" {
		t.Errorf("Git.Branch = %q", data["Git"].Branch)
	}
}

func TestContextRenderRefreshWritesTheCache(t *testing.T) {
	e := newRenderEnv(t)
	if got := answerOf(t, e.run(t, "refresh")); got != "refreshed" {
		t.Errorf("refresh = %q", got)
	}
	cache := ctxcache.Load(ctxcache.PathFor(e.cfgDir, e.root))
	for _, name := range []string{"git", "files", "build"} {
		if _, ok := cache.Entries[name]; !ok {
			t.Errorf("the cache lacks %s: %v", name, cache.Entries)
		}
	}
}

// TestContextRenderRefreshReplacesAWrongCachedValue plants a value under a
// fingerprint that still holds: render serves it, refresh collects again.
func TestContextRenderRefreshReplacesAWrongCachedValue(t *testing.T) {
	e := newRenderEnv(t)
	e.run(t, "refresh")
	path := ctxcache.PathFor(e.cfgDir, e.root)
	err := ctxcache.Update(path, func(f *ctxcache.File) {
		en := f.Entries["git"]
		var v map[string]any
		if err := json.Unmarshal(en.Data, &v); err != nil {
			t.Fatal(err)
		}
		v["Branch"] = "wrong"
		en.Data, _ = json.Marshal(v)
		f.Entries["git"] = en
	})
	if err != nil {
		t.Fatal(err)
	}
	branch := func() string {
		var data map[string]struct{ Branch string }
		if err := json.Unmarshal([]byte(e.run(t, "data").stdout), &data); err != nil {
			t.Fatal(err)
		}
		return data["Git"].Branch
	}
	if got := branch(); got != "wrong" {
		t.Fatalf("the planted value is not served: Branch = %q", got)
	}
	if got := answerOf(t, e.run(t, "refresh")); got != "refreshed" {
		t.Errorf("refresh = %q", got)
	}
	if got := branch(); got != "main" {
		t.Errorf("after refresh Branch = %q, want main", got)
	}
}

func TestContextConfigPathIsMadeAbsolute(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	app := New()
	app.sess.configPath = "clued.json"
	c, closeAll := app.primeCollector(context.Background(), t.TempDir(), prime.Options{NoStore: true, NoDocs: true})
	defer closeAll()
	if c.ConfigDir != dir {
		t.Errorf("ConfigDir = %q, want %q", c.ConfigDir, dir)
	}
	if got := app.sessionTools().ConfigPath; got != filepath.Join(dir, "clued.json") {
		t.Errorf("session tools ConfigPath = %q", got)
	}
}

// The impact source's graph is wired in remote mode only.
func TestContextCollectorWiresTheGraphInRemoteMode(t *testing.T) {
	t.Setenv("CLUED_SERVER_URL", "")
	t.Setenv("CLUED_SERVER_TOKEN", "")
	app := New()
	app.sess.configPath = filepath.Join(t.TempDir(), "clued.json")
	c, closeAll := app.primeCollector(context.Background(), t.TempDir(), prime.Options{NoStore: true, NoDocs: true})
	closeAll()
	if c.Graph != nil {
		t.Errorf("local mode Graph = %v, want nil", c.Graph)
	}
	t.Setenv("CLUED_SERVER_URL", "https://clued.example")
	t.Setenv("CLUED_SERVER_TOKEN", "t")
	app = New()
	app.sess.configPath = filepath.Join(t.TempDir(), "clued.json")
	c, closeAll = app.primeCollector(context.Background(), t.TempDir(), prime.Options{NoStore: true, NoDocs: true})
	closeAll()
	if c.Graph == nil {
		t.Error("remote mode Graph = nil")
	}
}

// TestContextRenderWorkSeesEveryStoryAndPlanChange pins that stories and
// plans are read on every render: a file added, edited, moved out of an
// active status or removed shows on the next one.
func TestContextRenderWorkSeesEveryStoryAndPlanChange(t *testing.T) {
	e := newRenderEnv(t)
	stories, plans := filepath.Join(e.root, "docs", "stories"), filepath.Join(e.root, "docs", "plans")
	for _, dir := range []string{stories, plans} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	doc := func(dir, name, id, typ, status, title string) string {
		path := filepath.Join(dir, name)
		text := "---\nid: " + id + "\ntitle: " + title + "\ntype: " + typ + "\nstatus: " + status + "\npriority: \"1\"\n---\n\n# " + title + "\n"
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	render := func() string { return answerOf(t, e.run(t, "render", "work")) }
	expect := func(step string, has, lacks []string) {
		t.Helper()
		got := render()
		for _, s := range has {
			if !strings.Contains(got, s) {
				t.Errorf("%s: lacks %q:\n%s", step, s, got)
			}
		}
		for _, s := range lacks {
			if strings.Contains(got, s) {
				t.Errorf("%s: still has %q:\n%s", step, s, got)
			}
		}
	}
	expect("empty", nil, []string{"stories:", "plans:"})
	story := doc(stories, "0001-abc-feat-one.md", "0001-abc", "feat", "pending", "First story")
	expect("story added", []string{"0001-abc First story [pending]"}, nil)
	doc(stories, "0001-abc-feat-one.md", "0001-abc", "feat", "ready", "Renamed story")
	expect("story edited", []string{"0001-abc Renamed story [ready]"}, []string{"First story"})
	plan := doc(plans, "0001-xyz-impl-one.md", "0001-xyz", "impl", "in_progress", "A plan")
	expect("plan added", []string{"0001-xyz A plan [in_progress]"}, nil)
	doc(stories, "0001-abc-feat-one.md", "0001-abc", "feat", "blocked", "Renamed story")
	expect("story blocked", []string{"0001-xyz A plan"}, []string{"Renamed story"})
	doc(stories, "0001-abc-feat-one.md", "0001-abc", "feat", "in_progress", "Renamed story")
	expect("story back", []string{"0001-abc Renamed story [in_progress]"}, nil)
	for _, p := range []string{story, plan} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	expect("both removed", nil, []string{"Renamed story", "A plan"})
}
