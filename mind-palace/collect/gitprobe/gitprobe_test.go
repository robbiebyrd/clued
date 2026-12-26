package gitprobe

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

// requireGit skips the test when git is absent and isolates it from the
// user's and the system's git configuration.
func requireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func commit(t *testing.T, dir, msg string) {
	t.Helper()
	runGit(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com",
		"commit", "-q", "--allow-empty", "-m", msg)
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newRepo builds a repository on branch "main" with one commit of README.md.
func newRepo(t *testing.T) string {
	t.Helper()
	return newRepoOn(t, "main")
}

func newRepoOn(t *testing.T, branch string) string {
	t.Helper()
	requireGit(t)
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", branch)
	writeFile(t, dir, "README.md", "hello\n")
	runGit(t, dir, "add", "README.md")
	commit(t, dir, "init")
	return dir
}

// recordingRunner remembers every call and answers with a fixed script.
type recordingRunner struct {
	calls [][]string
	out   string
	err   error
}

func (r *recordingRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	return r.out, r.err
}

func TestAllowed(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		// shape
		{nil, false},
		{[]string{}, false},
		{[]string{"--version"}, false},
		{[]string{"-p", "log"}, false},
		// plain read-only subcommands
		{[]string{"log"}, true},
		{[]string{"log", "--oneline", "-n", "5"}, true},
		{[]string{"status", "--porcelain"}, true},
		{[]string{"diff", "main...HEAD", "--stat"}, true},
		{[]string{"show", "HEAD"}, true},
		{[]string{"rev-parse", "--verify", "--quiet", "refs/heads/main"}, true},
		{[]string{"describe", "--tags", "--abbrev=0"}, true},
		{[]string{"ls-files"}, true},
		{[]string{"blame", "README.md"}, true},
		{[]string{"shortlog", "-sn"}, true},
		{[]string{"rev-list", "--count", "HEAD"}, true},
		{[]string{"ls-tree", "HEAD"}, true},
		{[]string{"cat-file", "-p", "HEAD"}, true},
		{[]string{"name-rev", "HEAD"}, true},
		{[]string{"for-each-ref", "refs/heads"}, true},
		{[]string{"grep", "TODO"}, true},
		// reflog
		{[]string{"reflog"}, true},
		{[]string{"reflog", "show", "HEAD"}, true},
		{[]string{"reflog", "expire", "--all"}, false},
		{[]string{"reflog", "delete", "HEAD@{1}"}, false},
		// branch
		{[]string{"branch"}, true},
		{[]string{"branch", "--show-current"}, true},
		{[]string{"branch", "-a", "--list"}, true},
		{[]string{"branch", "-d", "feature"}, false},
		{[]string{"branch", "-D", "feature"}, false},
		{[]string{"branch", "-m", "old", "new"}, false},
		{[]string{"branch", "-M", "main"}, false},
		{[]string{"branch", "-c", "a", "b"}, false},
		{[]string{"branch", "-C", "a", "b"}, false},
		{[]string{"branch", "-u", "origin/main"}, false},
		{[]string{"branch", "-f", "main", "HEAD~1"}, false},
		{[]string{"branch", "--delete", "feature"}, false},
		{[]string{"branch", "--move", "a", "b"}, false},
		{[]string{"branch", "--copy", "a", "b"}, false},
		{[]string{"branch", "--force", "main"}, false},
		{[]string{"branch", "--set-upstream-to", "origin/main"}, false},
		{[]string{"branch", "--set-upstream-to=origin/main"}, false},
		{[]string{"branch", "--unset-upstream"}, false},
		{[]string{"branch", "--edit-description"}, false},
		{[]string{"branch", "--track", "x", "origin/x"}, false},
		{[]string{"branch", "--no-track", "x"}, false},
		{[]string{"branch", "--create-reflog", "x"}, false},
		// tag
		{[]string{"tag"}, true},
		{[]string{"tag", "-l"}, true},
		{[]string{"tag", "--list"}, true},
		{[]string{"tag", "-n"}, true},
		{[]string{"tag", "-n3"}, true},
		{[]string{"tag", "--sort=-creatordate"}, true},
		{[]string{"tag", "--contains=HEAD"}, true},
		{[]string{"tag", "--no-contains=HEAD"}, true},
		{[]string{"tag", "--points-at=HEAD"}, true},
		{[]string{"tag", "--merged=main", "--no-merged=dev"}, true},
		{[]string{"tag", "--format=%(refname)"}, true},
		{[]string{"tag", "--column", "--no-column"}, true},
		{[]string{"tag", "-i", "--ignore-case"}, true},
		{[]string{"tag", "v1.0.0"}, false},
		{[]string{"tag", "-a", "v1", "-m", "msg"}, false},
		{[]string{"tag", "-d", "v1"}, false},
		{[]string{"tag", "-l", "v1*"}, false},
		{[]string{"tag", "-f", "v1"}, false},
		// remote
		{[]string{"remote"}, true},
		{[]string{"remote", "-v"}, true},
		{[]string{"remote", "--verbose"}, true},
		{[]string{"remote", "show", "origin"}, true},
		{[]string{"remote", "get-url", "origin"}, true},
		{[]string{"remote", "add", "origin", "x"}, false},
		{[]string{"remote", "set-url", "origin", "x"}, false},
		{[]string{"remote", "remove", "origin"}, false},
		{[]string{"remote", "prune", "origin"}, false},
		// stash
		{[]string{"stash", "list"}, true},
		{[]string{"stash", "show", "-p", "stash@{0}"}, true},
		{[]string{"stash"}, false},
		{[]string{"stash", "push"}, false},
		{[]string{"stash", "pop"}, false},
		{[]string{"stash", "drop"}, false},
		// config
		{[]string{"config", "--get", "user.name"}, true},
		{[]string{"config", "--get-all", "remote.origin.fetch"}, true},
		{[]string{"config", "--get-regexp", "^remote"}, true},
		{[]string{"config", "--list"}, true},
		{[]string{"config", "-l"}, true},
		{[]string{"config"}, false},
		{[]string{"config", "user.name"}, false},
		{[]string{"config", "user.name", "x"}, false},
		{[]string{"config", "--unset", "user.name"}, false},
		{[]string{"config", "--global", "--get", "user.name"}, false},
		// symbolic-ref
		{[]string{"symbolic-ref", "HEAD"}, true},
		{[]string{"symbolic-ref", "--short", "refs/remotes/origin/HEAD"}, true},
		{[]string{"symbolic-ref", "-q", "--short", "HEAD"}, true},
		{[]string{"symbolic-ref", "HEAD", "refs/heads/main"}, false},
		{[]string{"symbolic-ref", "--delete", "HEAD"}, false},
		{[]string{"symbolic-ref", "-d", "HEAD"}, false},
		// never
		{[]string{"push"}, false},
		{[]string{"push", "--dry-run"}, false},
		{[]string{"pull"}, false},
		{[]string{"fetch"}, false},
		{[]string{"commit", "-m", "x"}, false},
		{[]string{"reset", "--hard"}, false},
		{[]string{"checkout", "main"}, false},
		{[]string{"switch", "main"}, false},
		{[]string{"merge", "x"}, false},
		{[]string{"rebase", "x"}, false},
		{[]string{"clean", "-n"}, false},
		{[]string{"rm", "x"}, false},
		{[]string{"mv", "a", "b"}, false},
		{[]string{"add", "."}, false},
		{[]string{"restore", "x"}, false},
		{[]string{"worktree", "list"}, false},
		{[]string{"submodule", "status"}, false},
		{[]string{"gc"}, false},
		{[]string{"prune"}, false},
		{[]string{"filter-branch"}, false},
		{[]string{"update-ref", "HEAD", "x"}, false},
		{[]string{"notes", "list"}, false},
		{[]string{"am"}, false},
		{[]string{"apply", "x.patch"}, false},
		{[]string{"cherry-pick", "x"}, false},
		{[]string{"revert", "x"}, false},
		{[]string{"bisect", "start"}, false},
		{[]string{"init"}, false},
		{[]string{"clone", "x"}, false},
		{[]string{"LOG"}, false},
		// output and environment escapes on otherwise allowed subcommands
		{[]string{"log", "--output=x"}, false},
		{[]string{"log", "--output", "x"}, false},
		{[]string{"diff", "--output-indicator-new=+"}, false},
		{[]string{"show", "-o", "x"}, false},
		{[]string{"log", "--exec-path=/tmp"}, false},
		{[]string{"log", "--git-dir=/tmp"}, false},
		{[]string{"log", "--work-tree=/tmp"}, false},
		{[]string{"log", "-C", "/tmp"}, false},
		{[]string{"log", "-C/tmp"}, false},
		{[]string{"log", "-c", "core.pager=x"}, false},
		{[]string{"log", "-c"}, false},
		{[]string{"grep", "-o", "x"}, false},
		{[]string{"status", "--", "-o"}, false},
	}
	for _, c := range cases {
		if got := Allowed(c.args); got != c.want {
			t.Errorf("Allowed(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}

func TestGitTruncatesToLimit(t *testing.T) {
	dir := newRepo(t)
	commit(t, dir, "second")
	out := Probe{Root: dir}.Git(context.Background(), []string{"log", "--oneline"}, 1)
	if strings.Count(out, "\n") != 0 || !strings.HasSuffix(out, " second") {
		t.Fatalf("Git log limited to 1 = %q", out)
	}
	full := Probe{Root: dir}.Git(context.Background(), []string{"log", "--oneline"}, 0)
	if strings.Count(full, "\n") != 1 {
		t.Fatalf("unlimited Git log = %q", full)
	}
}

func TestGitDisallowedReturnsFallbackWithoutRunning(t *testing.T) {
	cases := [][]string{
		{"push"},
		{"reset", "--hard"},
		{"log", "--output=x"},
		{},
	}
	for _, args := range cases {
		rec := &recordingRunner{out: "should not be seen"}
		got := Probe{Root: "/nowhere", Runner: rec}.Git(context.Background(), args, 0)
		if want := collect.Fallback("git", args); got != want {
			t.Errorf("Git(%q) = %q, want %q", args, got, want)
		}
		if len(rec.calls) != 0 {
			t.Errorf("Git(%q) ran %v, want no call", args, rec.calls)
		}
	}
}

// The Probe's own git calls and those gitinfo makes for it are about Root,
// whatever repository the environment names.
func TestProbeIgnoresTheRepositoryInTheEnvironment(t *testing.T) {
	ctx := context.Background()
	dir, other := newRepoOn(t, "mine"), newRepoOn(t, "other")
	runGit(t, dir, "remote", "add", "origin", "https://example.com/mine.git")
	runGit(t, other, "remote", "add", "origin", "https://example.com/other.git")
	writeFile(t, other, "new.txt", "new")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	p := Probe{Root: dir}
	if got, err := p.OriginURL(ctx); err != nil || got != "https://example.com/mine.git" || got != p.Origin(ctx) {
		t.Errorf("OriginURL = %q, %v; Origin = %q", got, err, p.Origin(ctx))
	}
	if got, err := p.CurrentBranch(ctx); err != nil || got != "mine" || got != p.Branch(ctx) {
		t.Errorf("CurrentBranch = %q, %v; Branch = %q", got, err, p.Branch(ctx))
	}
	if got := p.IsClean(ctx); got != collect.Yes {
		t.Errorf("IsClean = %q", got)
	}
}

func TestGitOutsideRepoReturnsSentinel(t *testing.T) {
	requireGit(t)
	got := Probe{Root: t.TempDir()}.Git(context.Background(), []string{"log", "--oneline"}, 0)
	if got != collect.NotGitRepo {
		t.Fatalf("Git outside a repo = %q, want %q", got, collect.NotGitRepo)
	}
}

func TestGitKeepsPartialStdoutOnError(t *testing.T) {
	rec := &recordingRunner{out: "a\nb\nc", err: errors.New("exit status 1")}
	got := Probe{Root: "/repo", Runner: rec}.Git(context.Background(), []string{"log"}, 2)
	if got != "a\nb" {
		t.Fatalf("Git with partial stdout = %q", got)
	}
	if len(rec.calls) != 1 {
		t.Fatalf("calls = %v", rec.calls)
	}
	if want := []string{"git", "-C", "/repo", "log"}; strings.Join(rec.calls[0], " ") != strings.Join(want, " ") {
		t.Fatalf("call = %v, want %v", rec.calls[0], want)
	}
}

func TestGitEmptyRootUsesDot(t *testing.T) {
	rec := &recordingRunner{out: "x"}
	Probe{Runner: rec}.Git(context.Background(), []string{"status"}, 0)
	if len(rec.calls) != 1 || rec.calls[0][2] != "." {
		t.Fatalf("calls = %v, want -C .", rec.calls)
	}
}

func TestIsClean(t *testing.T) {
	dir := newRepo(t)
	p := Probe{Root: dir}
	if got := p.IsClean(context.Background()); got != collect.Yes {
		t.Fatalf("IsClean of fresh repo = %q", got)
	}
	writeFile(t, dir, "new.txt", "x\n")
	if got := p.IsClean(context.Background()); got != collect.No {
		t.Fatalf("IsClean with untracked file = %q", got)
	}
	runGit(t, dir, "add", "new.txt")
	commit(t, dir, "add new")
	if got := p.IsClean(context.Background()); got != collect.Yes {
		t.Fatalf("IsClean after commit = %q", got)
	}
}

func TestIsCleanOutsideRepo(t *testing.T) {
	requireGit(t)
	if got := (Probe{Root: t.TempDir()}).IsClean(context.Background()); got != collect.No {
		t.Fatalf("IsClean outside a repo = %q", got)
	}
}

func TestCommitsSinceTag(t *testing.T) {
	dir := newRepo(t)
	p := Probe{Root: dir}
	if got := p.CommitsSinceTag(context.Background()); got != collect.Unknown {
		t.Fatalf("CommitsSinceTag without tags = %q", got)
	}
	runGit(t, dir, "tag", "v1.0.0")
	if got := p.CommitsSinceTag(context.Background()); got != "0" {
		t.Fatalf("CommitsSinceTag right after tagging = %q", got)
	}
	commit(t, dir, "after tag")
	if got := p.CommitsSinceTag(context.Background()); got != "1" {
		t.Fatalf("CommitsSinceTag after one commit = %q", got)
	}
}

func TestCommitsSinceTagOutsideRepo(t *testing.T) {
	requireGit(t)
	if got := (Probe{Root: t.TempDir()}).CommitsSinceTag(context.Background()); got != collect.Unknown {
		t.Fatalf("CommitsSinceTag outside a repo = %q", got)
	}
}

func TestOriginDelegates(t *testing.T) {
	dir := newRepo(t)
	runGit(t, dir, "remote", "add", "origin", "https://example.com/clued.git")
	if got := (Probe{Root: dir}).Origin(context.Background()); got != "https://example.com/clued.git" {
		t.Fatalf("Origin = %q", got)
	}
}

func TestBranchDelegates(t *testing.T) {
	dir := newRepo(t)
	if got := (Probe{Root: dir}).Branch(context.Background()); got != "main" {
		t.Fatalf("Branch = %q", got)
	}
}

func TestDefaultBranch(t *testing.T) {
	t.Run("main", func(t *testing.T) {
		dir := newRepo(t)
		if got := (Probe{Root: dir}).DefaultBranch(context.Background()); got != "main" {
			t.Fatalf("DefaultBranch = %q", got)
		}
	})
	t.Run("master", func(t *testing.T) {
		dir := newRepoOn(t, "master")
		if got := (Probe{Root: dir}).DefaultBranch(context.Background()); got != "master" {
			t.Fatalf("DefaultBranch = %q", got)
		}
	})
	t.Run("prefers origin HEAD", func(t *testing.T) {
		dir := newRepo(t)
		runGit(t, dir, "update-ref", "refs/remotes/origin/develop", "HEAD")
		runGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")
		if got := (Probe{Root: dir}).DefaultBranch(context.Background()); got != "develop" {
			t.Fatalf("DefaultBranch = %q", got)
		}
	})
	t.Run("none", func(t *testing.T) {
		dir := newRepoOn(t, "trunk")
		if got := (Probe{Root: dir}).DefaultBranch(context.Background()); got != "" {
			t.Fatalf("DefaultBranch = %q, want empty", got)
		}
	})
	t.Run("outside repo", func(t *testing.T) {
		requireGit(t)
		if got := (Probe{Root: t.TempDir()}).DefaultBranch(context.Background()); got != "" {
			t.Fatalf("DefaultBranch = %q, want empty", got)
		}
	})
}

func TestLog(t *testing.T) {
	dir := newRepo(t)
	commit(t, dir, "second")
	got := Probe{Root: dir}.Log(context.Background(), "main", 1)
	if strings.Count(got, "\n") != 0 || !strings.HasSuffix(got, " second") {
		t.Fatalf("Log(main, 1) = %q", got)
	}
	if got := (Probe{Root: dir}).Log(context.Background(), "no-such-ref", 1); got != "" {
		t.Fatalf("Log of a missing ref = %q, want empty", got)
	}
}

func TestDiffStat(t *testing.T) {
	dir := newRepo(t)
	p := Probe{Root: dir}
	if got := p.DiffStat(context.Background(), "main"); got != "" {
		t.Fatalf("DiffStat on main = %q, want empty", got)
	}
	runGit(t, dir, "checkout", "-q", "-b", "feature")
	writeFile(t, dir, "README.md", "hello\nworld\n")
	runGit(t, dir, "add", "README.md")
	commit(t, dir, "change readme")
	got := p.DiffStat(context.Background(), "main")
	if !strings.Contains(got, "README.md") || !strings.Contains(got, "1 file changed") {
		t.Fatalf("DiffStat on feature = %q", got)
	}
	if got := p.DiffStat(context.Background(), "no-such-base"); got != "" {
		t.Fatalf("DiffStat against a missing base = %q, want empty", got)
	}
}

func TestLogAndDiffStatRefsAreNotOptions(t *testing.T) {
	dir := newRepo(t)
	out := filepath.Join(t.TempDir(), "written")
	p := Probe{Root: dir}
	if got := p.Log(context.Background(), "--output="+out, 1); got != "" {
		t.Errorf("Log of an option = %q", got)
	}
	if got := p.DiffStat(context.Background(), "--output="+out); got != "" {
		t.Errorf("DiffStat of an option = %q", got)
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a ref read as an option wrote %s: %v", out, err)
	}
}

func TestCommitsSinceTagIsNotAnOption(t *testing.T) {
	dir := newRepo(t)
	out := t.TempDir()
	runGit(t, dir, "update-ref", "refs/tags/--output="+filepath.Join(out, "w"), "HEAD")
	commit(t, dir, "second")
	got := Probe{Root: dir}.CommitsSinceTag(context.Background())
	if ents, _ := os.ReadDir(out); len(ents) != 0 {
		t.Errorf("a tag read as an option wrote %s", ents[0].Name())
	}
	if got != "1" {
		t.Errorf("CommitsSinceTag = %q, want 1", got)
	}
}

func TestStatusSummary(t *testing.T) {
	dir := newRepo(t)
	p := Probe{Root: dir}
	if got := p.StatusSummary(context.Background()); got != collect.Clean {
		t.Fatalf("StatusSummary of fresh repo = %q", got)
	}
	writeFile(t, dir, "a.txt", "a\n")
	writeFile(t, dir, "b.txt", "b\n")
	if got := p.StatusSummary(context.Background()); got != "2 changed files" {
		t.Fatalf("StatusSummary with two files = %q", got)
	}
}

func TestStatusSummaryOutsideRepo(t *testing.T) {
	requireGit(t)
	if got := (Probe{Root: t.TempDir()}).StatusSummary(context.Background()); got != "" {
		t.Fatalf("StatusSummary outside a repo = %q, want empty", got)
	}
}

func TestCommits(t *testing.T) {
	dir := newRepo(t)
	commit(t, dir, "fix: a | b\tc")
	commit(t, dir, "third")
	p := Probe{Root: dir}
	got, err := p.Commits(context.Background(), "HEAD", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Subject != "third" || got[1].Subject != "fix: a | b\tc" {
		t.Fatalf("commits = %+v", got)
	}
	if got[0].Author != "t" || got[0].SHA == "" || got[0].Time.IsZero() {
		t.Fatalf("fields = %+v", got[0])
	}
}

func TestCommitsNoCommitsYet(t *testing.T) {
	requireGit(t)
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	got, err := Probe{Root: dir}.Commits(context.Background(), "HEAD", 5)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want none and no error", got, err)
	}
}

func TestCommitsUnknownRef(t *testing.T) {
	dir := newRepo(t)
	_, err := Probe{Root: dir}.Commits(context.Background(), "nosuchbranch", 5)
	if err == nil || errors.Is(err, ErrNotRepo) {
		t.Fatalf("err = %v, want a failure that is not ErrNotRepo", err)
	}
}

func TestChanged(t *testing.T) {
	dir := newRepo(t)
	writeFile(t, dir, "old name.txt", "x\n")
	runGit(t, dir, "add", ".")
	commit(t, dir, "add")
	runGit(t, dir, "mv", "old name.txt", "new name.txt")
	writeFile(t, dir, "README.md", "changed\n")
	writeFile(t, dir, "spaced file.txt", "u\n")
	got, err := Probe{Root: dir}.Changed(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"README.md": true, "new name.txt": true, "spaced file.txt": true}
	if len(got) != len(want) {
		t.Fatalf("changed = %q", got)
	}
	for _, g := range got {
		if !want[g] {
			t.Fatalf("changed = %q", got)
		}
	}
}

func TestChangedClean(t *testing.T) {
	got, err := Probe{Root: newRepo(t)}.Changed(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestDiffStatAgainst(t *testing.T) {
	dir := newRepo(t)
	runGit(t, dir, "checkout", "-q", "-b", "topic")
	writeFile(t, dir, "b.txt", "b\n")
	runGit(t, dir, "add", ".")
	commit(t, dir, "b")
	p := Probe{Root: dir}
	out, err := p.DiffStatAgainst(context.Background(), "main")
	if err != nil || !strings.Contains(out, "b.txt") {
		t.Fatalf("out = %q, err = %v", out, err)
	}
	if _, err := p.DiffStatAgainst(context.Background(), "nosuch"); err == nil {
		t.Fatal("unknown base must be an error")
	}
}

func TestErrorsAreReported(t *testing.T) {
	requireGit(t)
	dir := t.TempDir() // not in a repository
	p := Probe{Root: dir}
	ctx := context.Background()
	if _, err := p.Commits(ctx, "HEAD", 3); !errors.Is(err, ErrNotRepo) {
		t.Errorf("Commits: %v", err)
	}
	if _, err := p.Changed(ctx); !errors.Is(err, ErrNotRepo) {
		t.Errorf("Changed: %v", err)
	}
	if _, err := p.DiffStatAgainst(ctx, "main"); !errors.Is(err, ErrNotRepo) {
		t.Errorf("DiffStatAgainst: %v", err)
	}

	repo := Probe{Root: newRepo(t)}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := repo.Commits(cancelled, "HEAD", 3); err == nil || errors.Is(err, ErrNotRepo) {
		t.Errorf("Commits cancelled: %v", err)
	}
	if _, err := repo.Changed(cancelled); err == nil || errors.Is(err, ErrNotRepo) {
		t.Errorf("Changed cancelled: %v", err)
	}
	if _, err := repo.DiffStatAgainst(cancelled, "main"); err == nil || errors.Is(err, ErrNotRepo) {
		t.Errorf("DiffStatAgainst cancelled: %v", err)
	}
	// A cancelled context in a non-repository is still not "not a repository".
	if _, err := p.Changed(cancelled); err == nil || errors.Is(err, ErrNotRepo) {
		t.Errorf("Changed cancelled outside repo: %v", err)
	}
}

// funcRunner answers each call from a function of its git arguments.
type funcRunner func(args []string) (string, error)

func (f funcRunner) Run(_ context.Context, _, _ string, args ...string) (string, error) {
	return f(args)
}

func exitError(t *testing.T, code int) error {
	t.Helper()
	err := exec.Command("sh", "-c", "exit "+strconv.Itoa(code)).Run()
	if err == nil {
		t.Fatal("expected an exit error")
	}
	return fmt.Errorf("git: %w: fatal", err)
}

func TestCommitsDeadlineIsNotNoCommits(t *testing.T) {
	r := funcRunner(func(args []string) (string, error) {
		if len(args) > 2 && args[2] == "log" {
			return "", fmt.Errorf("git: %w", context.DeadlineExceeded)
		}
		return "", exitError(t, 1)
	})
	got, err := Probe{Runner: r}.Commits(context.Background(), "HEAD", 3)
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrNotRepo) || got != nil {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestNotRepoWithoutEnglishText(t *testing.T) {
	r := funcRunner(func(args []string) (string, error) {
		return "", exitError(t, 128) // "fatal: kein Git-Repository"
	})
	p := Probe{Runner: r}
	ctx := context.Background()
	if _, err := p.Commits(ctx, "HEAD", 3); !errors.Is(err, ErrNotRepo) {
		t.Errorf("Commits: %v", err)
	}
	if _, err := p.Changed(ctx); !errors.Is(err, ErrNotRepo) {
		t.Errorf("Changed: %v", err)
	}
	if _, err := p.DiffStatAgainst(ctx, "main"); !errors.Is(err, ErrNotRepo) {
		t.Errorf("DiffStatAgainst: %v", err)
	}
}

func TestCommitsUnbornHead(t *testing.T) {
	requireGit(t)
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	got, err := Probe{Root: dir}.Commits(context.Background(), "HEAD", 3)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("got %#v, %v", got, err)
	}
}

func TestRevisionsAreNotOptions(t *testing.T) {
	dir := newRepo(t)
	out := filepath.Join(t.TempDir(), "out.txt")
	p := Probe{Root: dir}
	if _, err := p.DiffStatAgainst(context.Background(), "--output="+out); err == nil {
		t.Error("DiffStatAgainst accepted an option as base")
	}
	if _, err := p.Commits(context.Background(), "--output="+out, 3); err == nil {
		t.Error("Commits accepted an option as ref")
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("an option written as a revision created a file")
	}
}

type errRunner struct{ err error }

func (r errRunner) Run(context.Context, string, string, ...string) (string, error) {
	return "", r.err
}

func TestHasBranch(t *testing.T) {
	dir := newRepo(t)
	p := Probe{Root: dir}
	if ok, err := p.HasBranch(context.Background(), "main"); err != nil || !ok {
		t.Fatalf("main: %v %v", ok, err)
	}
	if ok, err := p.HasBranch(context.Background(), "nope"); err != nil || ok {
		t.Fatalf("nope: %v %v", ok, err)
	}
	if _, err := (Probe{Root: t.TempDir()}).HasBranch(context.Background(), "main"); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("not a repo: %v", err)
	}
	timeout := Probe{Root: dir, Runner: errRunner{fmt.Errorf("git: %w", context.DeadlineExceeded)}}
	if _, err := timeout.HasBranch(context.Background(), "main"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline: %v", err)
	}
}

func TestHasRef(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	runGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	p := Probe{Root: dir}
	if ok, err := p.HasRef(ctx, "refs/remotes/origin/main"); err != nil || !ok {
		t.Fatalf("origin/main: %v %v", ok, err)
	}
	if ok, err := p.HasRef(ctx, "refs/remotes/origin/nope"); err != nil || ok {
		t.Fatalf("origin/nope: %v %v", ok, err)
	}
	if _, err := (Probe{Root: t.TempDir()}).HasRef(ctx, "refs/remotes/origin/main"); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("not a repo: %v", err)
	}
	timeout := Probe{Root: dir, Runner: errRunner{fmt.Errorf("git: %w", context.DeadlineExceeded)}}
	if _, err := timeout.HasRef(ctx, "refs/remotes/origin/main"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline: %v", err)
	}
}

func TestTypedOriginBranchAndDefaultBranch(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	p := Probe{Root: dir}
	if got, err := p.OriginURL(ctx); err != nil || got != "" {
		t.Fatalf("OriginURL without origin = %q, %v", got, err)
	}
	runGit(t, dir, "remote", "add", "origin", "https://example.com/x.git")
	if got, err := p.OriginURL(ctx); err != nil || got != "https://example.com/x.git" {
		t.Fatalf("OriginURL = %q, %v", got, err)
	}
	if got, err := p.CurrentBranch(ctx); err != nil || got != "main" {
		t.Fatalf("CurrentBranch = %q, %v", got, err)
	}
	if got, err := p.DefaultBranchName(ctx); err != nil || got != "main" {
		t.Fatalf("DefaultBranchName = %q, %v", got, err)
	}
	runGit(t, dir, "update-ref", "refs/remotes/origin/develop", "HEAD")
	runGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")
	if got, err := p.DefaultBranchName(ctx); err != nil || got != "develop" {
		t.Fatalf("DefaultBranchName with origin/HEAD = %q, %v", got, err)
	}
	runGit(t, dir, "checkout", "-q", "--detach")
	if got, err := p.CurrentBranch(ctx); err != nil || got != "" {
		t.Fatalf("CurrentBranch detached = %q, %v", got, err)
	}
	trunk := newRepoOn(t, "trunk")
	if got, err := (Probe{Root: trunk}).DefaultBranchName(ctx); err != nil || got != "" {
		t.Fatalf("DefaultBranchName with none = %q, %v", got, err)
	}
	outside := Probe{Root: t.TempDir()}
	if _, err := outside.OriginURL(ctx); !errors.Is(err, ErrNotRepo) {
		t.Errorf("OriginURL outside a repository: %v", err)
	}
	if _, err := outside.CurrentBranch(ctx); !errors.Is(err, ErrNotRepo) {
		t.Errorf("CurrentBranch outside a repository: %v", err)
	}
	if _, err := outside.DefaultBranchName(ctx); !errors.Is(err, ErrNotRepo) {
		t.Errorf("DefaultBranchName outside a repository: %v", err)
	}
}

// TestBranchNamesBesideSameNamedTags pins that a tag named like the current
// branch or like origin's default branch changes neither name: a short ref
// name would come back qualified ("heads/feat", "remotes/origin/main").
func TestBranchNamesBesideSameNamedTags(t *testing.T) {
	ctx := context.Background()
	dir := newRepoOn(t, "feat")
	runGit(t, dir, "tag", "feat")
	runGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	runGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	runGit(t, dir, "tag", "origin/main")
	p := Probe{Root: dir}
	if got, err := p.CurrentBranch(ctx); err != nil || got != "feat" {
		t.Errorf("CurrentBranch = %q, %v; want feat", got, err)
	}
	if got, err := p.DefaultBranchName(ctx); err != nil || got != "main" {
		t.Errorf("DefaultBranchName = %q, %v; want main", got, err)
	}
}

// oldGit runs real git in the test's repository except `remote get-url`,
// which answers as an older git does: getURL is its exit code.
func oldGit(t *testing.T, getURL int) funcRunner {
	return func(args []string) (string, error) {
		if hasAll(args, []string{"remote", "get-url"}) {
			return "", exitError(t, getURL)
		}
		return collect.ExecRunner{}.Run(context.Background(), "", "git", args...)
	}
}

// TestOriginURLOnOlderGit pins how a missing origin reads on git before
// 2.30, where `remote get-url` dies with 128 for a missing remote, and
// before 2.7, where get-url does not exist and git exits 129 with its
// usage: no origin is "" and no error, an origin that is there is read
// with its insteadOf rewriting, and a failure while origin exists stays an
// error.
func TestOriginURLOnOlderGit(t *testing.T) {
	ctx := context.Background()
	for _, code := range []int{128, 129} {
		dir := newRepo(t)
		p := Probe{Root: dir, Runner: oldGit(t, code)}
		if got, err := p.OriginURL(ctx); err != nil || got != "" {
			t.Fatalf("exit %d without origin = %q, %v", code, got, err)
		}
		runGit(t, dir, "config", "url.https://example.com/.insteadOf", "ex:")
		runGit(t, dir, "remote", "add", "origin", "ex:x.git")
		got, err := p.OriginURL(ctx)
		switch code {
		case 128: // get-url exists and failed though origin is there
			if err == nil {
				t.Errorf("exit 128 with origin = %q and no error", got)
			}
		case 129: // no get-url: read the URL another way
			if err != nil || got != "https://example.com/x.git" {
				t.Errorf("exit 129 with origin = %q, %v", got, err)
			}
		}
	}
}

func TestOriginURLIsWithoutALogin(t *testing.T) {
	dir := newRepo(t)
	runGit(t, dir, "remote", "add", "origin", "https://me:secret@example.com/x.git")
	if got, err := (Probe{Root: dir}).OriginURL(context.Background()); err != nil || got != "https://example.com/x.git" {
		t.Fatalf("OriginURL = %q, %v", got, err)
	}
}

func TestOriginURLRewritesInsteadOf(t *testing.T) {
	dir := newRepo(t)
	runGit(t, dir, "config", "url.https://example.com/.insteadOf", "ex:")
	runGit(t, dir, "remote", "add", "origin", "ex:x.git")
	if got, err := (Probe{Root: dir}).OriginURL(context.Background()); err != nil || got != "https://example.com/x.git" {
		t.Fatalf("OriginURL = %q, %v", got, err)
	}
}

// TestTypedProbesReportFailures pins that a timeout or an unexpected exit
// of each command the typed probes run is an error, never "no origin",
// "detached HEAD" or "no default branch".
func TestTypedProbesReportFailures(t *testing.T) {
	dir := newRepo(t)
	runGit(t, dir, "remote", "add", "origin", "https://example.com/x.git")
	ctx := context.Background()
	failures := map[string]func() error{
		"timeout":  func() error { return fmt.Errorf("git: %w", context.DeadlineExceeded) },
		"exit 129": func() error { return exitError(t, 129) },
		"exit 128": func() error { return exitError(t, 128) },
		"exit 2":   func() error { return exitError(t, 2) },
		"exit 1":   func() error { return exitError(t, 1) },
	}
	probes := []struct {
		name   string
		match  []string // the command that fails
		expect []string // the failures that must stay errors
		call   func(Probe, context.Context) (string, error)
	}{
		{"origin", []string{"remote", "get-url"}, []string{"timeout", "exit 128", "exit 1"}, Probe.OriginURL},
		{"origin list", []string{"remote"}, []string{"timeout", "exit 129", "exit 128", "exit 1"}, Probe.OriginURL},
		{"branch", []string{"symbolic-ref", "HEAD"}, []string{"timeout", "exit 129", "exit 2"}, Probe.CurrentBranch},
		{"origin HEAD", []string{"symbolic-ref", "refs/remotes/origin/HEAD"}, []string{"timeout", "exit 129", "exit 2"}, Probe.DefaultBranchName},
		{"local main", []string{"rev-parse", "refs/heads/main"}, []string{"timeout", "exit 129", "exit 2"}, Probe.DefaultBranchName},
	}
	for _, pr := range probes {
		for _, name := range pr.expect {
			t.Run(pr.name+" "+name, func(t *testing.T) {
				r := funcRunner(func(args []string) (string, error) {
					if hasAll(args, pr.match) {
						return "", failures[name]()
					}
					return collect.ExecRunner{}.Run(ctx, "", "git", args...)
				})
				got, err := pr.call(Probe{Root: dir, Runner: r}, ctx)
				if err == nil {
					t.Fatalf("got %q and no error", got)
				}
			})
		}
	}
}

func hasAll(args, words []string) bool {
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

// branchRepo builds main with one commit and a branch "feat" whose three
// commits edit a file, rename a.go to b.go with an edit, and add a binary
// file and a file whose name holds a space.
func branchRepo(t *testing.T) string {
	t.Helper()
	dir := newRepo(t)
	writeFile(t, dir, "a.go", "package a\n\nfunc A() {}\n\nfunc B() {}\n\nfunc C() {}\n")
	runGit(t, dir, "add", "a.go")
	commit(t, dir, "add a.go")
	runGit(t, dir, "checkout", "-q", "-b", "feat")
	writeFile(t, dir, "README.md", "hello\nworld\n")
	runGit(t, dir, "add", "README.md")
	commit(t, dir, "first")
	runGit(t, dir, "mv", "a.go", "b.go")
	writeFile(t, dir, "b.go", "package a\n\nfunc A() {}\n\nfunc B() {}\n\nfunc D() {}\n")
	runGit(t, dir, "add", "b.go")
	commit(t, dir, "second")
	if err := os.WriteFile(filepath.Join(dir, "blob.bin"), []byte{0, 1, 2, 0, 255, 0}, 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "has space.md", "one\ntwo\n")
	writeFile(t, dir, "naïve.md", "x\n")
	runGit(t, dir, "add", ".")
	commit(t, dir, "third")
	return dir
}

func TestMergeBase(t *testing.T) {
	dir := branchRepo(t)
	ctx := context.Background()
	p := Probe{Root: dir}
	want, err := p.Commits(ctx, "main", 1)
	if err != nil {
		t.Fatal(err)
	}
	sha, at, err := p.MergeBase(ctx, "refs/heads/main", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if sha != want[0].SHA || !at.Equal(want[0].Time) {
		t.Fatalf("merge base = %q at %v, want %q at %v", sha, at, want[0].SHA, want[0].Time)
	}

	// Unrelated histories have no merge base: an answer, not a failure.
	runGit(t, dir, "checkout", "-q", "--orphan", "lone")
	commit(t, dir, "lone")
	sha, at, err = p.MergeBase(ctx, "refs/heads/main", "HEAD")
	if err != nil || sha != "" || !at.IsZero() {
		t.Fatalf("unrelated = %q, %v, %v; want none and no error", sha, at, err)
	}

	if _, _, err := p.MergeBase(ctx, "nosuchref", "HEAD"); err == nil {
		t.Fatal("an unknown ref gave no error")
	}
	if _, _, err := (Probe{Root: t.TempDir()}).MergeBase(ctx, "main", "HEAD"); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("outside a repository err = %v, want ErrNotRepo", err)
	}
}

func TestCommitsBetween(t *testing.T) {
	dir := branchRepo(t)
	ctx := context.Background()
	p := Probe{Root: dir}
	got, more, err := p.CommitsBetween(ctx, "refs/heads/main", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !more || got[0].Subject != "third" || got[1].Subject != "second" {
		t.Fatalf("commits = %+v, more %v; want third, second and more", got, more)
	}
	got, more, err = p.CommitsBetween(ctx, "refs/heads/main", 3)
	if err != nil || len(got) != 3 || more {
		t.Fatalf("n=3: %+v, more %v, %v; want all three and no more", got, more, err)
	}
	got, more, err = p.CommitsBetween(ctx, "HEAD", 5)
	if err != nil || got == nil || len(got) != 0 || more {
		t.Fatalf("HEAD..HEAD = %#v, %v, %v; want an empty list", got, more, err)
	}
}

func TestNumStat(t *testing.T) {
	dir := branchRepo(t)
	got, err := Probe{Root: dir}.NumStat(context.Background(), "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]ctxdata.FileChange{}
	for _, f := range got {
		byPath[f.Path] = f
	}
	if len(got) != 5 {
		t.Fatalf("files = %+v, want 5", got)
	}
	if f := byPath["b.go"]; f.OldPath != "a.go" || f.Added != 1 || f.Removed != 1 || f.Binary {
		t.Errorf("rename = %+v, want a.go -> b.go +1 -1", f)
	}
	if f, ok := byPath["blob.bin"]; !ok || !f.Binary || f.Added != 0 || f.Removed != 0 {
		t.Errorf("binary = %+v (found %v), want Binary with zero counts", f, ok)
	}
	if f, ok := byPath["has space.md"]; !ok || f.Added != 2 || f.Removed != 0 || f.OldPath != "" {
		t.Errorf("spaced path = %+v (found %v)", f, ok)
	}
	if f, ok := byPath["naïve.md"]; !ok || f.Added != 1 {
		t.Errorf("non-ASCII path = %+v (found %v)", f, ok)
	}
	if f := byPath["README.md"]; f.Added != 1 || f.Removed != 0 {
		t.Errorf("README.md = %+v, want +1", f)
	}

	none, err := Probe{Root: dir}.NumStat(context.Background(), "HEAD")
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("against HEAD = %#v, %v; want an empty list", none, err)
	}
}

func TestNumStatParsesRecords(t *testing.T) {
	out := "3\t1\tplain.go\x00-\t-\tpic.png\x00" +
		"2\t0\t\x00old\tname.go\x00new\tname.go\x00" +
		"0\t4\ttail.go\x00"
	got, err := Probe{Runner: &recordingRunner{out: out}}.NumStat(context.Background(), "main")
	if err != nil {
		t.Fatal(err)
	}
	want := []ctxdata.FileChange{
		{Path: "plain.go", Added: 3, Removed: 1},
		{Path: "pic.png", Binary: true},
		{Path: "new\tname.go", OldPath: "old\tname.go", Added: 2},
		{Path: "tail.go", Removed: 4},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("record %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	for _, bad := range []string{"x\t1\ta\x00", "1\t1\x00", "1\t1\t\x00only-old\x00"} {
		if _, err := (Probe{Runner: &recordingRunner{out: bad}}).NumStat(context.Background(), "main"); err == nil {
			t.Errorf("NumStat accepted %q", bad)
		}
	}
}

func TestNewRevisionsAreNotOptions(t *testing.T) {
	dir := newRepo(t)
	out := filepath.Join(t.TempDir(), "out.txt")
	p := Probe{Root: dir}
	ctx := context.Background()
	if _, _, err := p.MergeBase(ctx, "--output="+out, "HEAD"); err == nil {
		t.Error("MergeBase accepted an option as a ref")
	}
	if _, _, err := p.CommitsBetween(ctx, "--output="+out, 3); err == nil {
		t.Error("CommitsBetween accepted an option as base")
	}
	if _, err := p.NumStat(ctx, "--output="+out); err == nil {
		t.Error("NumStat accepted an option as base")
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("an option written as a revision created a file")
	}
}

func TestAllowedMergeBase(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"merge-base", "main", "HEAD"}, true},
		{[]string{"merge-base", "--is-ancestor", "main", "HEAD"}, true},
		{[]string{"merge-base", "--all", "main", "HEAD"}, true},
		{[]string{"merge-base", "--fork-point", "main"}, false},
		{[]string{"merge-base", "main", "--fork-point"}, false},
	}
	for _, c := range cases {
		if got := Allowed(c.args); got != c.want {
			t.Errorf("Allowed(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}

func TestHeadMovesSince(t *testing.T) {
	dir := newRepo(t) // "init" on main
	ctx := context.Background()
	p := Probe{Root: dir}
	// Reflog times are whole seconds: the moves after t must be at least a
	// second later than the ones before it.
	commit(t, dir, "second")
	moves, err := p.HeadMovesSince(ctx, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(moves) != 2 || moves[0].Action != "commit" || moves[1].Action != "commit (initial)" {
		t.Fatalf("moves = %+v, want commit then commit (initial)", moves)
	}
	if moves[0].At.IsZero() || moves[0].At.Before(moves[1].At) {
		t.Fatalf("moves are not newest first with times: %+v", moves)
	}
	t0 := moves[0].At
	time.Sleep(1100 * time.Millisecond)
	runGit(t, dir, "checkout", "-q", "-b", "feat")
	commit(t, dir, "third")
	moves, err = p.HeadMovesSince(ctx, t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(moves) != 2 || moves[0].Action != "commit" || moves[1].Action != "checkout" {
		t.Fatalf("moves after %v = %+v, want commit then checkout", t0, moves)
	}
	for _, m := range moves {
		if !m.At.After(t0) {
			t.Errorf("move %+v is not after %v", m, t0)
		}
	}

	// A repository with no commit has no reflog yet: no moves, no error.
	requireGit(t)
	empty := t.TempDir()
	runGit(t, empty, "init", "-q", "-b", "main")
	if moves, err := (Probe{Root: empty}).HeadMovesSince(ctx, time.Time{}); err != nil || len(moves) != 0 {
		t.Fatalf("no commits = %+v, %v; want none and no error", moves, err)
	}
	if _, err := (Probe{Root: t.TempDir()}).HeadMovesSince(ctx, time.Time{}); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("outside a repository err = %v, want ErrNotRepo", err)
	}
}

func TestParseHeadMoves(t *testing.T) {
	out := "HEAD@{1766052000}\x1fpull: Fast-forward\n" +
		"HEAD@{1766051000}\x1frebase (finish): returning to refs/heads/feat\n" +
		"HEAD@{1766050000}\x1fmerge origin/main: Fast-forward\n" +
		"HEAD@{1766049000}\x1freset: moving to HEAD~1\n" +
		"HEAD@{1766048000}\x1fupdate by push\n"
	moves, err := parseHeadMoves(out, time.Unix(1766049000, 0))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range moves {
		got = append(got, m.Action)
	}
	if strings.Join(got, "|") != "pull|rebase (finish)|merge origin/main" {
		t.Fatalf("actions = %q", got)
	}
	if !moves[0].At.Equal(time.Unix(1766052000, 0)) {
		t.Fatalf("time = %v", moves[0].At)
	}
	if _, err := parseHeadMoves("HEAD@{x}\x1fcommit: y\n", time.Time{}); err == nil {
		t.Fatal("a malformed selector gave no error")
	}
}

func TestAllowedHeadMoves(t *testing.T) {
	if !Allowed(headMovesArgs) {
		t.Fatalf("Allowed(%q) = false", headMovesArgs)
	}
}

func TestTopLevel(t *testing.T) {
	dir := newRepo(t)
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Probe{Root: sub}.TopLevel(context.Background())
	if err != nil || got != want {
		t.Fatalf("top level = %q, %v; want %q", got, err, want)
	}
	if _, err := (Probe{Root: t.TempDir()}).TopLevel(context.Background()); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("outside a repository err = %v, want ErrNotRepo", err)
	}
}

// diffRepo is a repository whose main holds the files the DiffRanges tests
// change, and whose HEAD is checked out on a branch "feat" from it; it
// returns the directory and main's sha.
func diffRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := newRepo(t)
	writeFile(t, dir, "a.go", "package a\n\nfunc A() {\n\treturn\n}\n\nfunc B() {\n\treturn\n}\n")
	writeFile(t, dir, "old.go", "package a\n\nfunc Old() {}\n\nfunc Keep() {}\n")
	writeFile(t, dir, "gone.go", "package a\n\nfunc Gone() {}\n")
	writeFile(t, dir, "has space.go", "package a\n\nfunc S() {}\n")
	writeFile(t, dir, "dash.go", "package a\n\n-- a/evil\n+++ b/evil\n")
	writeFile(t, dir, "notes.txt", "one\n")
	runGit(t, dir, "add", ".")
	commit(t, dir, "base files")
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "checkout", "-q", "-b", "feat")
	return dir, strings.TrimSpace(string(out))
}

func rangesByPath(t *testing.T, files []ctxdata.FileRanges) map[string]ctxdata.FileRanges {
	t.Helper()
	m := map[string]ctxdata.FileRanges{}
	for _, f := range files {
		if _, dup := m[f.Path]; dup {
			t.Fatalf("path %q listed twice: %+v", f.Path, files)
		}
		m[f.Path] = f
	}
	return m
}

func TestDiffRanges(t *testing.T) {
	dir, base := diffRepo(t)
	ctx := context.Background()
	p := Probe{Root: dir}

	// Committed on the branch: an added line inside A, a pure deletion in
	// B, a rename with an edit, a deleted file, a path with a space, a
	// removed line that reads like a patch header, a binary file with a code
	// name, a new Markdown document and a text file.
	writeFile(t, dir, "a.go", "package a\n\nfunc A() {\n\tx := 1\n\treturn\n}\n\nfunc B() {\n}\n")
	runGit(t, dir, "mv", "old.go", "new.go")
	writeFile(t, dir, "new.go", "package a\n\nfunc Old() { _ = 1 }\n\nfunc Keep() {}\n")
	runGit(t, dir, "rm", "-q", "gone.go")
	writeFile(t, dir, "has space.go", "package a\n\nfunc S() { _ = 2 }\n")
	writeFile(t, dir, "dash.go", "package a\n\n+++ b/evil\n")
	if err := os.WriteFile(filepath.Join(dir, "blob.go"), []byte{0, 1, 2, 0, 255, 0}, 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "doc.md", "# Title\n\ntext\n")
	writeFile(t, dir, "notes.txt", "one\ntwo\n")
	runGit(t, dir, "add", "-A")
	commit(t, dir, "branch work")
	// Uncommitted, after the commit: another edit of a.go.
	writeFile(t, dir, "a.go", "package a\n\nfunc A() {\n\tx := 1\n\treturn\n}\n\nfunc B() {\n}\n\nfunc C() {}\n")

	files, more, err := p.DiffRanges(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if more {
		t.Error("more = true for a handful of files")
	}
	got := rangesByPath(t, files)
	want := map[string]ctxdata.FileRanges{
		// +1 line at 4 (committed), line 9 "\treturn" removed (at 8), lines
		// 10-11 added (uncommitted).
		"a.go": {Path: "a.go", Ranges: [][2]int{{4, 4}, {8, 8}, {10, 11}}, OldRanges: [][2]int{{8, 8}},
			RemovedLines: []string{"\treturn"}},
		// The rename's removed line is the old file's.
		"new.go": {Path: "new.go", OldPath: "old.go", Ranges: [][2]int{{3, 3}}, OldRanges: [][2]int{{3, 3}},
			RemovedLines: []string{"func Old() {}"}},
		// A deleted file's removed lines are all of it.
		"gone.go":      {Path: "gone.go", Deleted: true, OldRanges: [][2]int{{1, 3}}, RemovedLines: []string{"package a", "", "func Gone() {}"}},
		"has space.go": {Path: "has space.go", Ranges: [][2]int{{3, 3}}, OldRanges: [][2]int{{3, 3}}, RemovedLines: []string{"func S() {}"}},
		// The removed line that reads like a header is text.
		"dash.go": {Path: "dash.go", Ranges: [][2]int{{2, 2}}, OldRanges: [][2]int{{3, 3}}, RemovedLines: []string{"-- a/evil"}},
		"doc.md":  {Path: "doc.md", Ranges: [][2]int{{1, 3}}},
	}
	if len(got) != len(want) {
		t.Errorf("files = %+v, want %d of them (no blob.go, no notes.txt)", files, len(want))
	}
	for path, w := range want {
		g, ok := got[path]
		if !ok {
			t.Errorf("%s missing from %+v", path, files)
			continue
		}
		if fmt.Sprint(g) != fmt.Sprint(w) || fmt.Sprintf("%q", g.RemovedLines) != fmt.Sprintf("%q", w.RemovedLines) {
			t.Errorf("%s = %+v, want %+v", path, g, w)
		}
	}
	if _, ok := got["old.go"]; ok {
		t.Error("the rename's old path is listed")
	}

	// HEAD at the base with a clean tree: nothing.
	runGit(t, dir, "checkout", "-q", "--", "a.go")
	runGit(t, dir, "checkout", "-q", "main")
	files, more, err = p.DiffRanges(ctx, base)
	if err != nil || files == nil || len(files) != 0 || more {
		t.Fatalf("at the base = %#v, %v, %v; want an empty list", files, more, err)
	}

	if _, _, err := (Probe{Root: t.TempDir()}).DiffRanges(ctx, base); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("outside a repository err = %v, want ErrNotRepo", err)
	}
}

func TestDiffRangesCapsFiles(t *testing.T) {
	dir, base := diffRepo(t)
	for i := 0; i < MaxDiffFiles+5; i++ {
		writeFile(t, dir, fmt.Sprintf("f%03d.go", i), "package a\n")
	}
	runGit(t, dir, "add", "-A")
	commit(t, dir, "many")
	files, more, err := Probe{Root: dir}.DiffRanges(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != MaxDiffFiles || !more || files[0].Path != "f000.go" {
		t.Fatalf("%d files (first %q), more %v; want %d, the first in git's order, and more", len(files), files[0].Path, more, MaxDiffFiles)
	}
}

// paths limit the diff before the cap, by file or directory, literally.
func TestDiffRangesLimitedToPaths(t *testing.T) {
	dir, base := diffRepo(t)
	for i := 0; i < MaxDiffFiles+5; i++ {
		writeFile(t, dir, fmt.Sprintf("f%03d.go", i), "package a\n")
	}
	for _, d := range []string{"pkg/sub", "pkgx"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, dir, "pkg/x.go", "package pkg\n")
	writeFile(t, dir, "pkg/sub/y.go", "package sub\n")
	writeFile(t, dir, "pkgx/z.go", "package pkgx\n")
	writeFile(t, dir, "a.go", "package a\n\nfunc A() {\n\tx := 1\n\treturn\n}\n\nfunc B() {\n\treturn\n}\n")
	runGit(t, dir, "add", "-A")
	commit(t, dir, "many")
	files, more, err := Probe{Root: dir}.DiffRanges(context.Background(), base, "pkg", "a.go", "f*.go")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	if fmt.Sprint(paths) != "[a.go pkg/sub/y.go pkg/x.go]" || more {
		t.Fatalf("paths %v, more %v; want a.go and pkg's files only, no glob", paths, more)
	}
}

func TestDiffRangesMergesPastTheRangeCap(t *testing.T) {
	dir, _ := diffRepo(t)
	var before, after strings.Builder
	for i := 0; i < 2*MaxDiffRanges+10; i++ {
		fmt.Fprintf(&before, "// line %d\n", i)
		if i%2 == 0 {
			fmt.Fprintf(&after, "// changed %d\n", i)
		} else {
			fmt.Fprintf(&after, "// line %d\n", i)
		}
	}
	writeFile(t, dir, "many.go", before.String())
	runGit(t, dir, "add", "-A")
	commit(t, dir, "many")
	base2 := strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))
	writeFile(t, dir, "many.go", after.String())
	files, _, err := Probe{Root: dir}.DiffRanges(context.Background(), base2)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || len(files[0].Ranges) != MaxDiffRanges || len(files[0].OldRanges) != MaxDiffRanges {
		t.Fatalf("files = %+v; want one with %d ranges", files, MaxDiffRanges)
	}
	rs := files[0].Ranges
	if rs[0][0] != 1 || rs[len(rs)-1][1] != 2*MaxDiffRanges+9 {
		t.Errorf("merged ranges %v do not cover every change (1 to %d)", rs, 2*MaxDiffRanges+9)
	}
}

// The removed lines kept per file are bounded in number and length; past
// either, RemovedCut says a name may be on a line left out.
func TestDiffRangesBoundsTheRemovedLines(t *testing.T) {
	dir, _ := diffRepo(t)
	var before strings.Builder
	for i := range MaxRemovedLines + 20 {
		fmt.Fprintf(&before, "// line %d\n", i)
	}
	long := "// " + strings.Repeat("é", MaxRemovedLineBytes) + " Tail\n"
	writeFile(t, dir, "many.go", before.String())
	writeFile(t, dir, "long.go", "package a\n"+long)
	runGit(t, dir, "add", "-A")
	commit(t, dir, "many")
	base2 := strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))
	runGit(t, dir, "rm", "-q", "many.go")
	writeFile(t, dir, "long.go", "package a\n")
	files, _, err := Probe{Root: dir}.DiffRanges(context.Background(), base2)
	if err != nil {
		t.Fatal(err)
	}
	got := rangesByPath(t, files)
	many, lng := got["many.go"], got["long.go"]
	if len(many.RemovedLines) != MaxRemovedLines || !many.RemovedCut || many.RemovedLines[MaxRemovedLines-1] != fmt.Sprintf("// line %d", MaxRemovedLines-1) {
		t.Errorf("many.go: %d removed lines (cut %v), want the first %d and cut", len(many.RemovedLines), many.RemovedCut, MaxRemovedLines)
	}
	if len(lng.RemovedLines) != 1 || len(lng.RemovedLines[0]) > MaxRemovedLineBytes || !utf8.ValidString(lng.RemovedLines[0]) || !lng.RemovedCut {
		t.Errorf("long.go: %d bytes kept (cut %v), want at most %d of valid UTF-8, cut", len(lng.RemovedLines[0]), lng.RemovedCut, MaxRemovedLineBytes)
	}
	// Past the cut, an unknown name may have been removed.
	if !lng.Removed("Tail") || !many.Removed("Anything") {
		t.Error("a cut file reported a name not removed")
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}

func TestDiffRangesBaseIsNotAnOption(t *testing.T) {
	r := &recordingRunner{}
	if _, _, err := (Probe{Runner: r}).DiffRanges(context.Background(), "--output=/tmp/x"); err != nil {
		t.Fatal(err)
	}
	args := r.calls[0]
	end := slices.Index(args, "--end-of-options")
	if end < 0 || end+2 >= len(args) || args[end+1] != "--output=/tmp/x" || args[end+2] != "--" {
		t.Fatalf("args = %q: the base must follow --end-of-options", args)
	}
}

func TestParseDiffRangesQuotedAndHeaderOnlyPaths(t *testing.T) {
	out := "diff --git \"a/tab\\tq.go\" \"b/tab\\tq.go\"\nnew file mode 100644\nindex 0000000..8ba3a16\n--- /dev/null\n+++ \"b/tab\\tq.go\"\n@@ -0,0 +1 @@\n+n\n" +
		"diff --git a/caf\u00e9.go b/caf\u00e9.go\nold mode 100644\nnew mode 100755\n" +
		"diff --git a/empty.go b/empty.go\ndeleted file mode 100644\nindex e69de29..0000000\n" +
		"diff --git \"a/na\\303\\257ve.go\" \"b/na\\303\\257ve.go\"\nindex 1..2 100644\n--- \"a/na\\303\\257ve.go\"\n+++ \"b/na\\303\\257ve.go\"\n@@ -2 +2 @@\n-x\n+y\n"
	files, err := parseDiffRanges(out)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, fmt.Sprintf("%s:%v:%v", f.Path, f.Ranges, f.Deleted))
	}
	want := []string{"tab\tq.go:[[1 1]]:false", "café.go:[]:false", "empty.go:[]:true", "naïve.go:[[2 2]]:false"}
	if fmt.Sprint(paths) != fmt.Sprint(want) {
		t.Fatalf("paths = %q, want %q", paths, want)
	}
}

func TestCapRanges(t *testing.T) {
	for _, c := range []struct {
		in    [][2]int
		limit int
		want  string
	}{
		{nil, 3, "[]"},
		{[][2]int{{5, 6}, {1, 2}, {3, 3}, {10, 12}, {11, 13}}, 5, "[[1 3] [5 6] [10 13]]"},
		{[][2]int{{1, 1}, {4, 4}, {6, 6}, {20, 20}}, 2, "[[1 6] [20 20]]"},
		{[][2]int{{1, 1}, {3, 3}, {5, 5}}, 1, "[[1 5]]"},
	} {
		if got := fmt.Sprint(capRanges(c.in, c.limit)); got != c.want {
			t.Errorf("capRanges(%v, %d) = %s, want %s", c.in, c.limit, got, c.want)
		}
	}
}
