package prime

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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxtmpl"
	"github.com/robbiebyrd/clued/mind-palace/collect/envprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/ghprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// reportDiff names the first difference between two reports, section by
// section; "" when they are byte for byte the same.
func reportDiff(old, cur collect.Report) string {
	for i := 0; i < max(len(old.Sections), len(cur.Sections)); i++ {
		if i >= len(old.Sections) || i >= len(cur.Sections) {
			return fmt.Sprintf("%d sections, want %d", len(cur.Sections), len(old.Sections))
		}
		o, c := old.Sections[i], cur.Sections[i]
		if o.Name != c.Name {
			return fmt.Sprintf("section %d is %q, want %q", i, c.Name, o.Name)
		}
		if o.Body != c.Body {
			return fmt.Sprintf("%s body\n got %q\nwant %q", o.Name, c.Body, o.Body)
		}
	}
	return ""
}

// sameAsOld collects with the old section functions and with the template,
// and fails on any difference in the report or the session id.
func sameAsOld(t *testing.T, c *Collector, opts Options) Result {
	t.Helper()
	old := (&legacyCollector{c}).CollectResult(context.Background(), opts)
	cur := c.CollectResult(context.Background(), opts)
	if d := reportDiff(old.Report, cur.Report); d != "" {
		t.Errorf("the template's report differs from the old one: %s", d)
	}
	if old.SessionID != cur.SessionID {
		t.Errorf("SessionID = %q, want %q", cur.SessionID, old.SessionID)
	}
	return cur
}

// errRunner fails the commands whose arguments include match, with err,
// and runs every other command with git.
type errRunner struct {
	match string
	err   error
}

func (r errRunner) Run(ctx context.Context, dir, name string, args ...string) (string, error) {
	if slices.Contains(args, r.match) {
		return "", r.err
	}
	return collect.ExecRunner{Timeout: 2 * time.Second}.Run(ctx, dir, name, args...)
}

// blockRunner waits for the context to end on the commands whose arguments
// include match, and runs every other command with git.
type blockRunner struct{ match string }

func (r blockRunner) Run(ctx context.Context, dir, name string, args ...string) (string, error) {
	if slices.Contains(args, r.match) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return collect.ExecRunner{Timeout: 2 * time.Second}.Run(ctx, dir, name, args...)
}

type spaceRunner struct{}

func (spaceRunner) Run(_ context.Context, _ string, name string, _ ...string) (string, error) {
	return "  " + name + " v1 \t", nil
}

func TestTemplateMatchesTheOldReport(t *testing.T) {
	requireGit(t)
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T) (*Collector, Options)
	}{
		{"every section filled", func(t *testing.T) (*Collector, Options) {
			c, _ := fullCollector(t)
			return c, Options{}
		}},
		{"clean main", func(t *testing.T) (*Collector, Options) { return collector(t, repo(t)), Options{} }},
		{"no store and no docs", func(t *testing.T) (*Collector, Options) {
			c, _ := fullCollector(t)
			return c, Options{NoStore: true, NoDocs: true}
		}},
		{"compact memory", func(t *testing.T) (*Collector, Options) {
			c, _ := fullCollector(t)
			return c, Options{Compact: true}
		}},
		{"no ports", func(t *testing.T) (*Collector, Options) {
			c := collector(t, repo(t))
			c.Sessions, c.Memory, c.Docs = nil, nil, nil
			return c, Options{}
		}},
		{"no probes", func(t *testing.T) (*Collector, Options) { return &Collector{Root: t.TempDir()}, Options{} }},
		{"not a repo", func(t *testing.T) (*Collector, Options) { return collector(t, t.TempDir()), Options{} }},
		{"detached HEAD without a default branch", func(t *testing.T) (*Collector, Options) {
			root := t.TempDir()
			writeFile(t, root, "a.txt", "a\n")
			runGit(t, root, "init", "-q", "-b", "trunk")
			runGit(t, root, "add", ".")
			runGit(t, root, "commit", "-q", "-m", "one")
			runGit(t, root, "checkout", "-q", "--detach")
			c := collector(t, root)
			c.GH = &ghprobe.Probe{Root: root, Runner: ghRunner{out: `[]`}}
			return c, Options{}
		}},
		{"no commits yet", func(t *testing.T) (*Collector, Options) {
			root := t.TempDir()
			writeFile(t, root, "a.txt", "a\n")
			runGit(t, root, "init", "-q", "-b", "main")
			return collector(t, root), Options{}
		}},
		{"default branch only on the remote", func(t *testing.T) (*Collector, Options) {
			root := repo(t)
			runGit(t, root, "update-ref", "refs/remotes/origin/trunk", "HEAD")
			runGit(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
			return collector(t, root), Options{}
		}},
		{"local main lags origin/main", func(t *testing.T) (*Collector, Options) {
			root := repo(t)
			runGit(t, root, "checkout", "-q", "-b", "feature")
			runGit(t, root, "commit", "-q", "--allow-empty", "-m", "second")
			runGit(t, root, "update-ref", "refs/remotes/origin/main", "HEAD")
			runGit(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
			return collector(t, root), Options{}
		}},
		{"origin HEAD names a branch that exists nowhere", func(t *testing.T) (*Collector, Options) {
			root := repo(t)
			runGit(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
			return collector(t, root), Options{}
		}},
		{"several changes and a rename", func(t *testing.T) (*Collector, Options) {
			root := repo(t)
			runGit(t, root, "mv", "AGENTS.md", "AGENTS2.md")
			writeFile(t, root, "x.txt", "x\n")
			writeFile(t, root, "go.mod", "module example.com/y\n")
			return collector(t, root), Options{}
		}},
		{"README holding a section line", func(t *testing.T) (*Collector, Options) {
			root := repo(t)
			writeFile(t, root, "README.md", "intro\n=== PLANS ===\nnot a section\n")
			writeFile(t, root, "AGENTS.md", "")
			return collector(t, root), Options{}
		}},
		{"failing stores and docs", func(t *testing.T) (*Collector, Options) {
			c := collector(t, repo(t))
			c.Sessions = &fakeSessions{err: errors.New("mongo down")}
			c.Memory = &fakeMemory{err: fmt.Errorf("GET: %w", remote.ErrUnauthorized)}
			c.Docs = &fakeDocs{err: errors.New("boom")}
			return c, Options{}
		}},
		{"forbidden session store", func(t *testing.T) (*Collector, Options) {
			c := collector(t, repo(t))
			c.Sessions = &fakeSessions{err: fmt.Errorf("GET: %w", remote.ErrForbidden)}
			return c, Options{}
		}},
		{"empty stores and docs", func(t *testing.T) (*Collector, Options) {
			c := collector(t, repo(t))
			c.Sessions, c.Memory, c.Docs = &fakeSessions{}, &fakeMemory{}, &fakeDocs{}
			return c, Options{}
		}},
		{"bare session and legacy memory", func(t *testing.T) (*Collector, Options) {
			c := collector(t, repo(t))
			c.Sessions = &fakeSessions{snap: &SessionSnapshot{SessionID: "s"}}
			c.Memory = &fakeMemory{notes: []MemoryNote{
				{Kind: "entry", Day: "2026-03-03", Time: "09:15", Branch: "feat/x", Text: "Fixed the daemon restart", Legacy: true},
				{Text: "bare\nsecond line\n\n"},
				{Kind: "memory-recent", CreatedAt: t0, Text: ""},
			}}
			return c, Options{}
		}},
		{"gh not set up", func(t *testing.T) (*Collector, Options) {
			root := repo(t)
			c := collector(t, root)
			c.GH = &ghprobe.Probe{Root: root, Runner: ghRunner{err: fmt.Errorf("gh: %w", exec.ErrNotFound)}}
			return c, Options{}
		}},
		{"no open pull request", func(t *testing.T) (*Collector, Options) {
			root := repo(t)
			c := collector(t, root)
			c.GH = &ghprobe.Probe{Root: root, Runner: ghRunner{out: `[]`}}
			return c, Options{}
		}},
		{"plan content without a block", func(t *testing.T) (*Collector, Options) {
			c := collector(t, repo(t))
			c.Docs.(*fakeDocs).content = nil
			return c, Options{}
		}},
		{"build output with spaces", func(t *testing.T) (*Collector, Options) {
			root := repo(t)
			c := collector(t, root)
			c.Env = &envprobe.Probe{Root: root, Runner: spaceRunner{}}
			return c, Options{}
		}},
		{"server mode", func(t *testing.T) (*Collector, Options) {
			srv, _ := whoamiServer(t, "tok")
			client, err := remote.New(session.Config{ServerURL: srv.URL, ServerToken: "tok"})
			if err != nil {
				t.Fatal(err)
			}
			c := collector(t, repo(t))
			c.Server = client
			return c, Options{}
		}},
		{"unreachable server", func(t *testing.T) (*Collector, Options) {
			client, err := remote.New(session.Config{ServerURL: "http://127.0.0.1:1", ServerToken: "tok"})
			if err != nil {
				t.Fatal(err)
			}
			c := collector(t, repo(t))
			c.Server = client
			return c, Options{}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, opts := tc.setup(t)
			sameAsOld(t, c, opts)
		})
	}
}

func TestPlanContentMatchesTheOldReport(t *testing.T) {
	root := repo(t)
	blank99 := lines(98, "plan") + "\n\n" + lines(20, "more")
	for name, content := range map[string]string{
		"120 lines":                     lines(120, "plan"),
		"exactly 100 lines":             lines(100, "plan"),
		"101 lines":                     lines(101, "plan"),
		"blank 99th and 100th lines":    blank99,
		"trailing blank lines":          lines(3, "plan") + "\n\n\n",
		"no final line break":           strings.TrimSuffix(lines(3, "plan"), "\n"),
		"only line breaks":              "\n\n",
		"blank lines past the 100th":    lines(99, "plan") + strings.Repeat("\n", 10),
		"carriage returns":              "a\r\nb\r\n",
		"a line holding a section mark": "=== SESSION ===\nx\n",
	} {
		t.Run(name, func(t *testing.T) {
			c := collector(t, root)
			c.Docs.(*fakeDocs).content = map[string]string{"0005-15r": content}
			sameAsOld(t, c, Options{})
		})
	}
}

func TestFilesMatchTheOldReport(t *testing.T) {
	root := repo(t)
	writeFile(t, root, "SPEC.md", lines(200, "spec"))
	writeFile(t, root, "CHANGELOG.md", "no final line break")
	writeFile(t, root, "CLAUDE.md", "\n\n")
	writeFile(t, root, "docs/stories/0001-x.md", "x\n")
	sameAsOld(t, collector(t, root), Options{})
}

// TestGhFailureSaysUnavailable pins the one deliberate change: gh failing
// for a reason other than not being set up prints "pr: unavailable" where
// the old report printed "pr: none".
func TestGhFailureSaysUnavailable(t *testing.T) {
	root := repo(t)
	c := collector(t, root)
	c.GH = &ghprobe.Probe{Root: root, Runner: ghRunner{err: errors.New("gh: HTTP 502")}}
	old := (&legacyCollector{c}).CollectResult(context.Background(), Options{}).Report
	cur := c.CollectResult(context.Background(), Options{}).Report
	for i := range old.Sections {
		if old.Sections[i].Name == "BRANCH" {
			old.Sections[i].Body = strings.Replace(old.Sections[i].Body, "pr: none", "pr: unavailable", 1)
		}
	}
	if d := reportDiff(old, cur); d != "" {
		t.Errorf("only the pr line may change: %s", d)
	}
	if got := sectionMap(t, cur)["BRANCH"]; got != "main (clean)\npr: unavailable" {
		t.Errorf("BRANCH = %q", got)
	}
}

func TestSlowGhKeepsTheBranch(t *testing.T) {
	for name, gh := range map[string]ghRunner{
		"gh's own timeout":       {err: fmt.Errorf("gh: %w", context.DeadlineExceeded)},
		"the budget running out": {block: true},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t)
			c := collector(t, root)
			c.Budget = time.Second
			c.GH = &ghprobe.Probe{Root: root, Runner: gh}
			m := sectionMap(t, c.Collect(context.Background(), Options{}))
			if m["BRANCH"] != "main (clean)\npr: unavailable" {
				t.Errorf("BRANCH = %q", m["BRANCH"])
			}
			if !strings.HasSuffix(m["LOG:main"], " first") || m["SESSION"] == "[FALLBACK: SESSION]" {
				t.Errorf("the other sections must render: LOG:main=%q SESSION=%q", m["LOG:main"], m["SESSION"])
			}
		})
	}
}

func TestNoPRSaysNone(t *testing.T) {
	root := repo(t)
	c := collector(t, root)
	c.GH = &ghprobe.Probe{Root: root, Runner: ghRunner{out: `[]`}}
	if got := sectionMap(t, c.Collect(context.Background(), Options{}))["BRANCH"]; got != "main (clean)\npr: none" {
		t.Errorf("BRANCH = %q", got)
	}
	c.GH = &ghprobe.Probe{Root: root, Runner: ghRunner{err: fmt.Errorf("gh: %w", exec.ErrNotFound)}}
	if got := sectionMap(t, c.Collect(context.Background(), Options{}))["BRANCH"]; got != "main (clean)\npr: none" {
		t.Errorf("gh missing: BRANCH = %q", got)
	}
}

// TestClosedPRFollowsNone: a branch with no open pull request names its
// latest merged or closed one after "none"; an open one renders as before.
func TestClosedPRFollowsNone(t *testing.T) {
	root := repo(t)
	for name, tc := range map[string]struct{ out, branch, brief string }{
		"merged": {
			out:    `[{"number":71,"title":"First try","state":"CLOSED"},{"number":83,"title":"Security alerts","state":"MERGED"}]`,
			branch: "main (clean)\npr: none (#83 merged: Security alerts)",
			brief:  "pr: none (#83 merged: Security alerts)\n",
		},
		"closed": {
			out:    `[{"number":71,"title":"First try","state":"CLOSED"}]`,
			branch: "main (clean)\npr: none (#71 closed: First try)",
			brief:  "pr: none (#71 closed: First try)\n",
		},
		"open": {
			out:    `[{"number":83,"title":"Old","state":"MERGED"},{"number":90,"title":"New","state":"OPEN"}]`,
			branch: "main (clean)\npr: #90: New",
			brief:  "pr: #90 New\n",
		},
		"none": {
			out:    `[]`,
			branch: "main (clean)\npr: none",
			brief:  "pr: none\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := collector(t, root)
			c.GH = &ghprobe.Probe{Root: root, Runner: ghRunner{out: tc.out}}
			if got := sectionMap(t, c.Collect(context.Background(), Options{}))["BRANCH"]; got != tc.branch {
				t.Errorf("BRANCH = %q, want %q", got, tc.branch)
			}
			r, err := c.Render(context.Background(), "git-brief", RenderOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(r.Text, "\n"+tc.brief) {
				t.Errorf("git-brief = %q, want line %q", r.Text, tc.brief)
			}
		})
	}
}

// TestBudgetEndPrintsTheSectionFallbacks: a git source the budget cut short
// prints the fallback of each section it feeds; the others still render.
func TestBudgetEndPrintsTheSectionFallbacks(t *testing.T) {
	root := repo(t)
	c := collector(t, root)
	c.Budget = 500 * time.Millisecond
	c.Git = &gitprobe.Probe{Root: root, Runner: blockRunner{match: "log"}}
	start := time.Now()
	r := c.CollectResult(context.Background(), Options{})
	if time.Since(start) > 3*time.Second {
		t.Fatal("the budget did not end the collection")
	}
	m := sectionMap(t, r.Report)
	for name, want := range map[string]string{
		"BRANCH":    "[FALLBACK: BRANCH]",
		"LOG:base":  "[FALLBACK: LOG:base]",
		"LOG:HEAD":  "[FALLBACK: LOG:HEAD]",
		"DIFF-STAT": "[FALLBACK: DIFF-STAT]",
	} {
		if m[name] != want {
			t.Errorf("%s = %q, want %q", name, m[name], want)
		}
	}
	if len(r.Report.Sections) != 13 || !strings.HasPrefix(m["STORIES"], "0001-fvi") || r.SessionID != "sess-9" {
		t.Errorf("the other sections must render: %v", m)
	}
}

// TestGitStatusFailureIsNotNotARepo: git status failing in a repository is
// the BRANCH section's fallback, not "not a git repo", and the logs still
// render.
func TestGitStatusFailureIsNotNotARepo(t *testing.T) {
	root := repo(t)
	c := collector(t, root)
	c.Git = &gitprobe.Probe{Root: root, Runner: errRunner{match: "status", err: errors.New("index corrupt")}}
	m := sectionMap(t, c.Collect(context.Background(), Options{}))
	if m["BRANCH"] != "[FALLBACK: BRANCH]" {
		t.Errorf("BRANCH = %q", m["BRANCH"])
	}
	if !strings.HasSuffix(m["LOG:main"], " first") || m["DIFF-STAT"] != "no diff against main" {
		t.Errorf("logs: LOG:main=%q DIFF-STAT=%q", m["LOG:main"], m["DIFF-STAT"])
	}
}

// TestRenderFailureFallsBack: a report far over 1 MiB (a key document or
// the top plan with a 2 MiB line) still renders every section, as the old
// collector did, and what the hook and prime_context print after Capped is
// the same as before.
func TestRenderFailureFallsBack(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, root string, c *Collector){
		"README line of 2 MiB": func(t *testing.T, root string, _ *Collector) {
			writeFile(t, root, "README.md", "intro\n"+strings.Repeat("x", 2<<20)+"\nend\n")
		},
		"top plan line of 2 MiB": func(_ *testing.T, _ string, c *Collector) {
			c.Docs.(*fakeDocs).content = map[string]string{"0005-15r": "plan\n" + strings.Repeat("p", 2<<20) + "\n" + lines(150, "plan")}
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t)
			c := collector(t, root)
			setup(t, root, c)
			r := sameAsOld(t, c, Options{})
			old := (&legacyCollector{c}).CollectResult(context.Background(), Options{}).Report
			if got, want := r.Report.Capped(8000), old.Capped(8000); got != want {
				t.Errorf("capped report differs from the old one:\n got %q\nwant %q", got, want)
			}
			m := sectionMap(t, r.Report)
			if !strings.HasPrefix(m["BRANCH"], "main (") || !strings.HasPrefix(m["SESSION"], "session: sess-9") || !strings.HasPrefix(m["PLANS"], "0005-15r") {
				t.Errorf("sections lost: BRANCH=%q SESSION=%.40q PLANS=%.40q", m["BRANCH"], m["SESSION"], m["PLANS"])
			}
			if r.SessionID != "sess-9" {
				t.Errorf("SessionID = %q", r.SessionID)
			}
		})
	}
}

// TestUnrenderablePrimeFallsBack: a prime template that fails to execute
// prints every section's fallback, deterministically, instead of failing.
func TestUnrenderablePrimeFallsBack(t *testing.T) {
	saved := builtinPrime
	t.Cleanup(func() { builtinPrime = saved })
	builtinPrime = func() (*ctxtmpl.Template, error) {
		return &ctxtmpl.Template{Name: "prime", Layer: ctxtmpl.LayerBuiltIn, Body: `{{section "ENV"}}{{template "missing"}}`}, nil
	}
	r := collector(t, repo(t)).CollectResult(context.Background(), Options{})
	want := []string{"ENV", "CLUED", "FILES", "BRANCH", "LOG:base", "LOG:HEAD", "DIFF-STAT", "STORIES", "PLANS", "SESSION", "LINKS", "MEMORY", "BUILD"}
	if len(r.Report.Sections) != len(want) {
		t.Fatalf("sections = %d", len(r.Report.Sections))
	}
	for i, s := range r.Report.Sections {
		if s.Name != want[i] || s.Body != collect.Fallback(want[i], nil) {
			t.Errorf("section %d = %q %q", i, s.Name, s.Body)
		}
	}
}

// TestUnavailableGitIsNotNone: when the git source fails, ENV says its origin
// and branch are unavailable instead of claiming there are none.
func TestUnavailableGitIsNotNone(t *testing.T) {
	root := repo(t)
	runGit(t, root, "remote", "add", "origin", "https://example.com/x.git")
	c := collector(t, root)
	c.Git = &gitprobe.Probe{Root: root, Runner: errRunner{match: "log", err: fmt.Errorf("git: %w", context.DeadlineExceeded)}}
	env := sectionMap(t, c.Collect(context.Background(), Options{}))["ENV"]
	if !strings.Contains(env, "git_origin: unavailable\ngit_branch: unavailable\n") {
		t.Errorf("ENV = %q", env)
	}
	c = &Collector{Root: t.TempDir()}
	env = sectionMap(t, c.Collect(context.Background(), Options{}))["ENV"]
	if !strings.Contains(env, "git_origin: none\ngit_branch: none") {
		t.Errorf("no repository: ENV = %q", env)
	}
}

// countingSessions, countingMemory and countingDocs count their lookups.
type countingSessions struct{ n atomic.Int32 }

func (c *countingSessions) Current(context.Context, string) (*SessionSnapshot, error) {
	c.n.Add(1)
	return nil, nil
}

type countingMemory struct{ n atomic.Int32 }

func (c *countingMemory) Bundle(context.Context, string, int, bool) ([]MemoryNote, error) {
	c.n.Add(1)
	return nil, nil
}

type countingDocs struct{ n atomic.Int32 }

func (c *countingDocs) ActiveStories(context.Context) ([]DocSummary, error) {
	c.n.Add(1)
	return nil, nil
}
func (c *countingDocs) ActivePlans(context.Context) ([]DocSummary, error) {
	c.n.Add(1)
	return nil, nil
}
func (c *countingDocs) PlanContent(context.Context, string) (string, error) {
	c.n.Add(1)
	return "", nil
}

func TestRenderNamedTemplate(t *testing.T) {
	root := repo(t)
	c := collector(t, root)
	s, m, d := &countingSessions{}, &countingMemory{}, &countingDocs{}
	c.Sessions, c.Memory, c.Docs = s, m, d
	r, err := c.Render(context.Background(), "git-brief", RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Text, "branch: main") || !strings.Contains(r.Text, "working tree: clean") {
		t.Errorf("text = %q", r.Text)
	}
	if n := s.n.Load() + m.n.Load() + d.n.Load(); n != 0 {
		t.Errorf("git-brief ran %d session, memory or document lookups", n)
	}
}

func TestUnusableTemplateFallsBack(t *testing.T) {
	c := collector(t, repo(t))
	r, err := c.Render(context.Background(), "nope", RenderOptions{})
	if err == nil || !errors.Is(err, ctxtmpl.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	if r.Text != "[FALLBACK: template nope: not found]" {
		t.Errorf("text = %q", r.Text)
	}
	dir := t.TempDir()
	writeFile(t, dir, "context-templates/broken.tmpl", "{{if}}")
	c.ConfigDir = dir
	r, err = c.Render(context.Background(), "broken", RenderOptions{})
	if err == nil || !strings.HasPrefix(r.Text, "[FALLBACK: template broken: ") {
		t.Errorf("broken template: text %q, err %v", r.Text, err)
	}
}

func TestRenderPrimeIsTheCappedReport(t *testing.T) {
	c, _ := fullCollector(t)
	c.Memory = &fakeMemory{notes: []MemoryNote{{Kind: "memory-pinned", Text: strings.Repeat("é ü 日本 ", 200)}}}
	rep := c.Collect(context.Background(), Options{})
	full, err := c.Render(context.Background(), "prime", RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if full.Text != rep.String() {
		t.Errorf("uncapped render differs from the report")
	}
	for _, n := range []int{500, 1999, 2000, 4001, 8000} {
		r, err := c.Render(context.Background(), "prime", RenderOptions{MaxChars: n})
		if err != nil {
			t.Fatal(err)
		}
		if r.Text != rep.Capped(n) {
			t.Errorf("MaxChars %d: text differs from Report.Capped", n)
		}
		if len(r.Text) > n || !utf8.ValidString(r.Text) {
			t.Errorf("MaxChars %d: %d bytes, valid UTF-8 %v", n, len(r.Text), utf8.ValidString(r.Text))
		}
	}
}

func TestCollectAlwaysRendersTheBuiltInPrime(t *testing.T) {
	root := repo(t)
	c := collector(t, root)
	c.ConfigDir = t.TempDir()
	writeFile(t, c.ConfigDir, "context-templates/prime.tmpl", "{{section \"MINE\"}}\nmine\n")
	writeFile(t, root, ".clued/context-templates/prime.tmpl", "{{section \"REPO\"}}\nrepo\n")
	if got := c.Collect(context.Background(), Options{}).Sections[0].Name; got != "ENV" {
		t.Errorf("Collect rendered a template other than the built-in prime: %q", got)
	}
	r, err := c.Render(context.Background(), "prime", RenderOptions{})
	if err != nil || r.Text != "=== MINE ===\nmine" {
		t.Errorf("Render(prime) must use the user's template: %q, %v", r.Text, err)
	}
	if _, err := os.Stat(filepath.Join(c.ConfigDir, "context")); err != nil {
		t.Errorf("no cache written under the config dir: %v", err)
	}
}

func TestTemplatesAndData(t *testing.T) {
	root := repo(t)
	c := collector(t, root)
	writeFile(t, root, ".clued/context-templates/mine.tmpl", "x")
	var names []string
	for _, in := range c.Templates() {
		names = append(names, in.Name+"/"+in.Layer)
	}
	for _, want := range []string{"prime/built-in", "git-brief/built-in", "mine/repository"} {
		if !slices.Contains(names, want) {
			t.Errorf("Templates() = %v, lacks %s", names, want)
		}
	}
	data := c.Data(context.Background(), Options{})
	for _, f := range []string{"Env", "Clued", "Files", "Git", "Worktree", "PR", "Stories", "Plans", "Session", "Memory", "Build"} {
		v, ok := data[f]
		if !ok || v.Info().State == "" {
			t.Errorf("Data lacks %s: %v", f, v)
		}
	}
	if g := data["Git"].(*ctxdata.Git); g.State != ctxdata.Fresh || g.Branch != "main" {
		t.Errorf("Git = %+v", g)
	}
}

func writeUserTemplate(t *testing.T, c *Collector, name, body string) {
	t.Helper()
	dir := filepath.Join(c.ConfigDir, "context-templates")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".tmpl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCollectChosenKeepsTheCompactBundleAndIgnoresTheRepository(t *testing.T) {
	root := repo(t)
	c := collector(t, root)
	mem := &fakeMemory{notes: []MemoryNote{{Kind: "memory-pinned", Text: "pinned"}}}
	c.Memory = mem
	c.ConfigDir = t.TempDir()
	repoDir := filepath.Join(root, ".clued", "context-templates")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"prime", "onlyhere"} {
		if err := os.WriteFile(filepath.Join(repoDir, n+".tmpl"), []byte("REPOSITORY"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := c.CollectChosen(context.Background(), "work", Options{Compact: true})
	if got.Note != "" || !strings.Contains(got.Result.Text, "branch: ") {
		t.Fatalf("work: %+v", got)
	}
	if !mem.compact {
		t.Error("a compacted session must ask for the compact bundle with any template")
	}
	got = c.CollectChosen(context.Background(), "prime", Options{})
	if got.Note != "" || strings.Contains(got.Result.Text, "REPOSITORY") || !strings.Contains(got.Result.Text, "=== BRANCH ===") {
		t.Errorf("prime: %+v", got)
	}
	got = c.CollectChosen(context.Background(), "onlyhere", Options{})
	if !strings.Contains(got.Note, "(not-found)") || strings.Contains(got.Result.Text, "REPOSITORY") {
		t.Errorf("a repository-only template must not be rendered: %+v", got)
	}
}

func TestCollectChosenFallbackNamesTheClass(t *testing.T) {
	root := repo(t)
	c := collector(t, root)
	c.ConfigDir = t.TempDir()
	writeUserTemplate(t, c, "broken", "{{if}}")
	writeUserTemplate(t, c, "badfront", "---\nmaxChars: -1\n---\nx")
	writeUserTemplate(t, c, "failing", "{{.Git.Branch.Nope}}")
	writeUserTemplate(t, c, "blank", "  \n ")
	want := c.CollectResult(context.Background(), Options{}).Report.String()
	for name, class := range map[string]string{
		"nothere": NotFound, "broken": ParseError, "badfront": ParseError, "failing": RenderError, "blank": Empty,
	} {
		got := c.CollectChosen(context.Background(), name, Options{})
		wantNote := `note: template "` + name + `" not used (` + class + `); showing the built-in report`
		if got.Note != wantNote {
			t.Errorf("%s: note %q, want %q", name, got.Note, wantNote)
		}
		if got.Result.Text != want {
			t.Errorf("%s: not the built-in report:\n%s", name, got.Result.Text)
		}
	}
}

// slowTemplate spins without printing until the render gives it up.
const slowTemplate = "{{.Git.Branch}}{{range 300000000}}{{end}}"

// A template that outlives the budget gives the built-in report over what
// was collected within it: a source that did not make it keeps its own
// sentinel and is not collected again.
func TestCollectChosenTimeoutKeepsTheSentinelsOfTheBudget(t *testing.T) {
	root := repo(t)
	full := collector(t, root).CollectResult(context.Background(), Options{}).Report.String()
	c := collector(t, root)
	c.ConfigDir = t.TempDir()
	writeUserTemplate(t, c, "slow", slowTemplate)
	c.Budget = time.Nanosecond
	ctx, cancel := context.WithTimeout(context.Background(), c.Budget)
	defer cancel()
	got := c.CollectChosen(ctx, "slow", Options{})
	if !strings.Contains(got.Note, "(timeout)") {
		t.Errorf("note = %q", got.Note)
	}
	m := sectionMap(t, got.Result.Report)
	for _, name := range primeSections {
		if name != "LOG:base" && m[name] == "" {
			t.Errorf("section %s is missing: %q", name, got.Result.Text)
		}
	}
	if m["BRANCH"] != "[FALLBACK: BRANCH]" || got.Result.Text == full {
		t.Errorf("sources were collected again after the budget: %q", got.Result.Text)
	}
}

// The hook's budget bounds the whole report, also when a source hangs and
// the chosen template then fails slowly.
func TestCollectChosenWallTimeIsBoundedByTheBudget(t *testing.T) {
	root := repo(t)
	c := collector(t, root)
	c.ConfigDir = t.TempDir()
	writeUserTemplate(t, c, "slow", slowTemplate)
	c.Budget = 4 * time.Second
	c.Git = &gitprobe.Probe{Root: root, Runner: slowRunner{Runner: collect.ExecRunner{Timeout: 30 * time.Second}, delay: 30 * time.Second}}
	ctx, cancel := context.WithTimeout(context.Background(), c.Budget)
	defer cancel()
	start := time.Now()
	got := c.CollectChosen(ctx, "slow", Options{})
	// B + B/2 is the margin for a loaded machine; a second budget for the
	// render or the fallback would pass it.
	if d, max := time.Since(start), c.Budget+c.Budget/2+renderFloor; d >= max {
		t.Errorf("took %v, want under %v", d, max)
	}
	if !strings.Contains(got.Note, "(timeout)") || !strings.Contains(got.Result.Text, "=== BRANCH ===") {
		t.Errorf("got %q: %q", got.Note, got.Result.Text)
	}
}

type countingRunner struct {
	mu    sync.Mutex
	calls map[string]int
}

func (r *countingRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls[name+" "+strings.Join(args, " ")]++
	return "", errors.New("gh is down")
}

type failingMemory struct{ calls atomic.Int32 }

func (m *failingMemory) Bundle(context.Context, string, int, bool) ([]MemoryNote, error) {
	m.calls.Add(1)
	return nil, errors.New("store is down")
}

// However the chosen template ends, each source is collected once: an
// unavailable one is not retried for the built-in report.
func TestCollectChosenCollectsEachSourceOnce(t *testing.T) {
	root := repo(t)
	for name, body := range map[string]string{
		"fails":   "{{.PR.Meta.State}}{{len .Memory.Items}}{{.Git.Branch.Nope}}",
		"nothere": "",
		"empty":   "---\nhandlesUnavailable: true\n---\n{{if false}}{{.PR.Meta.State}}{{len .Memory.Items}}{{end}}",
	} {
		t.Run(name, func(t *testing.T) {
			c := collector(t, root)
			c.ConfigDir = t.TempDir()
			if body != "" {
				writeUserTemplate(t, c, name, body)
			}
			gh, mem := &countingRunner{calls: map[string]int{}}, &failingMemory{}
			c.GH = &ghprobe.Probe{Root: root, Runner: gh}
			c.Memory = mem
			if got := c.CollectChosen(context.Background(), name, Options{}); got.Note == "" {
				t.Fatalf("no fallback: %q", got.Result.Text)
			}
			if n := mem.calls.Load(); n != 1 {
				t.Errorf("memory was asked %d times", n)
			}
			if len(gh.calls) == 0 {
				t.Error("gh was never asked")
			}
			for call, n := range gh.calls {
				if n != 1 {
					t.Errorf("%q ran %d times", call, n)
				}
			}
		})
	}
}

type slowRunner struct {
	collect.Runner
	delay time.Duration
}

func (r slowRunner) Run(ctx context.Context, dir, name string, args ...string) (string, error) {
	if slices.Contains(args, "log") {
		select {
		case <-time.After(r.delay):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return r.Runner.Run(ctx, dir, name, args...)
}

// A template that cannot be loaded has collected nothing, so the built-in
// report still has the whole budget, not the short one of a late failure.
func TestCollectChosenLoadFailureKeepsTheWholeBudget(t *testing.T) {
	root := repo(t)
	c := collector(t, root)
	c.ConfigDir = t.TempDir()
	c.Budget = 10 * time.Second
	c.Git = &gitprobe.Probe{Root: root, Runner: slowRunner{Runner: collect.ExecRunner{Timeout: 5 * time.Second}, delay: FallbackBound + 300*time.Millisecond}}
	got := c.CollectChosen(context.Background(), "nothere", Options{})
	if log := sectionMap(t, got.Result.Report)["LOG:HEAD"]; !strings.HasSuffix(log, " first") {
		t.Errorf("LOG:HEAD = %q", log)
	}
}

// sectionBody is the body of the named section of a report ("" when absent).
func sectionBody(r collect.Report, name string) string {
	for _, s := range r.Sections {
		if s.Name == name {
			return s.Body
		}
	}
	return ""
}

func TestServerModeShowsTheTokenAndAccount(t *testing.T) {
	requireGit(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/whoami" || r.Header.Get("Authorization") != "Bearer render-principal" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"result":{"name":"dev","account_id":"acct-1","projects":["*"],"version":"v0"}}`)
	}))
	t.Cleanup(srv.Close)
	report := func(t *testing.T, url, token string) collect.Report {
		t.Helper()
		c := collector(t, repo(t))
		c.AccountID = func() string { return "unknown" }
		if url != "" {
			c.Server = client(t, url, token)
		}
		return c.Collect(context.Background(), Options{})
	}

	t.Run("healthy", func(t *testing.T) {
		r := report(t, srv.URL, "render-principal")
		if env := sectionBody(r, "ENV"); !strings.Contains(env, "\naccount_id: acct-1\n") {
			t.Errorf("ENV = %q, want account_id: acct-1", env)
		}
		want := "server: healthy (" + srv.URL + ") token dev, account acct-1\n"
		if cl := sectionBody(r, "CLUED"); !strings.Contains(cl, "\n"+want) {
			t.Errorf("CLUED = %q, want %q", cl, want)
		}
	})
	t.Run("unreachable", func(t *testing.T) {
		r := report(t, srv.URL, "render-rejected")
		if env := sectionBody(r, "ENV"); !strings.Contains(env, "\naccount_id: unknown\n") {
			t.Errorf("ENV = %q, want account_id: unknown", env)
		}
		want := "server: unreachable (" + srv.URL + ")\n"
		if cl := sectionBody(r, "CLUED"); !strings.Contains(cl, "\n"+want) {
			t.Errorf("CLUED = %q, want %q", cl, want)
		}
	})
	t.Run("daemon", func(t *testing.T) {
		r := report(t, "", "")
		if env := sectionBody(r, "ENV"); !strings.Contains(env, "\naccount_id: unknown\n") {
			t.Errorf("ENV = %q, want account_id: unknown", env)
		}
		if cl := sectionBody(r, "CLUED"); !strings.Contains(cl, "\ndaemon: not running (port 1)\n") {
			t.Errorf("CLUED = %q", cl)
		}
	})
}
