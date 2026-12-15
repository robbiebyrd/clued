package fingerprint

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// isolate makes git and the fingerprint independent of the machine's git
// configuration and of a surrounding git hook's environment.
func isolate(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "T")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "T")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
	for _, name := range gitEnvOverrides {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, file, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", file)
	git(t, dir, "commit", "-q", "-m", "c "+file+content)
}

// newRepo makes a repository with an origin (a bare clone) so that
// refs/remotes/origin/HEAD exists, and returns the working clone.
func newRepo(t *testing.T) string {
	t.Helper()
	isolate(t)
	base := t.TempDir()
	seed := filepath.Join(base, "seed")
	git(t, base, "init", "-q", "-b", "main", seed)
	commit(t, seed, "a.txt", "a")
	bare := filepath.Join(base, "origin.git")
	git(t, base, "clone", "-q", "--bare", seed, bare)
	work := filepath.Join(base, "work")
	git(t, base, "clone", "-q", bare, work)
	return work
}

func mustGit(t *testing.T, root string) string {
	t.Helper()
	sum, ok := Git(root)
	if !ok {
		t.Fatalf("Git(%s): ok == false", root)
	}
	return sum
}

func TestGitChanges(t *testing.T) {
	work := newRepo(t)
	steps := []struct {
		name string
		do   func()
	}{
		{"commit", func() { commit(t, work, "b.txt", "b") }},
		{"checkout", func() { git(t, work, "checkout", "-q", "-b", "feat") }},
		{"commit to the base from a second worktree", func() {
			wt := filepath.Join(t.TempDir(), "wt")
			git(t, work, "worktree", "add", "-q", wt, "main")
			commit(t, wt, "c.txt", "c")
			git(t, work, "worktree", "remove", "--force", wt)
		}},
		{"fetch into the base", func() {
			other := filepath.Join(t.TempDir(), "other")
			git(t, work, "clone", "-q", git(t, work, "remote", "get-url", "origin"), other)
			commit(t, other, "d.txt", "d")
			git(t, other, "push", "-q", "origin", "main")
			git(t, work, "fetch", "-q", "origin", "+main:main")
		}},
		{"pack-refs then commit", func() {
			git(t, work, "pack-refs", "--all")
			commit(t, work, "e.txt", "e")
		}},
		{"remote set-url", func() { git(t, work, "remote", "set-url", "origin", "https://example.com/x.git") }},
		{"origin/HEAD repointed", func() {
			git(t, work, "branch", "-q", "trunk", "main")
			git(t, work, "update-ref", "refs/remotes/origin/trunk", "main")
			git(t, work, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
		}},
		{"branch deleted", func() { git(t, work, "branch", "-q", "-D", "trunk") }},
	}
	prev := mustGit(t, work)
	for _, s := range steps {
		s.do()
		cur := mustGit(t, work)
		if cur == prev {
			t.Errorf("fingerprint did not change after %s", s.name)
		}
		prev = cur
	}
}

func TestGitStable(t *testing.T) {
	work := newRepo(t)
	before := mustGit(t, work)
	git(t, work, "status")
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, work, "status")
	if after := mustGit(t, work); after != before {
		t.Error("fingerprint changed without a commit")
	}
}

func TestGitFromSubdirectoryAndWorktree(t *testing.T) {
	work := newRepo(t)
	sub := filepath.Join(work, "x", "y")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if mustGit(t, sub) != mustGit(t, work) {
		t.Error("a subdirectory fingerprints differently from the root")
	}
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, work, "worktree", "add", "-q", "-b", "other", wt)
	wtSum := mustGit(t, wt)
	if wtSum == mustGit(t, work) {
		t.Error("a linked worktree on another branch matches the main one")
	}
	before := wtSum
	commit(t, wt, "w.txt", "w")
	if mustGit(t, wt) == before {
		t.Error("a commit in the linked worktree is not noticed")
	}
	// the main worktree's branch is unchanged by it, but the shared base
	// moving is seen from the linked worktree
	before = mustGit(t, wt)
	commit(t, work, "m.txt", "m")
	if mustGit(t, wt) == before {
		t.Error("the base moving is not seen from a linked worktree")
	}
}

func TestGitUnknownLayout(t *testing.T) {
	work := newRepo(t)
	git(t, work, "config", "extensions.refStorage", "reftable")
	if _, ok := Git(work); ok {
		t.Error("reftable layout gave ok == true")
	}
}

func TestGitNoRepositoryIsConstant(t *testing.T) {
	isolate(t)
	a, ok := Git(t.TempDir())
	b, ok2 := Git(t.TempDir())
	if !ok || !ok2 || a != b {
		t.Errorf("no repository: %q %v, %q %v", a, ok, b, ok2)
	}
}

func TestGitEnvironmentRedirect(t *testing.T) {
	work := newRepo(t)
	t.Setenv("GIT_DIR", filepath.Join(work, ".git"))
	if _, ok := Git(work); ok {
		t.Error("GIT_DIR set gave ok == true")
	}
}

func TestGitSymbolicRefLoopAndEscape(t *testing.T) {
	work := newRepo(t)
	gd := filepath.Join(work, ".git")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(gd, filepath.FromSlash(name)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("refs/heads/loopa", "ref: refs/heads/loopb\n")
	write("refs/heads/loopb", "ref: refs/heads/loopa\n")
	write("HEAD", "ref: refs/heads/loopa\n")
	if _, ok := Git(work); ok {
		t.Error("symbolic loop gave ok == true")
	}
	write("HEAD", "ref: refs/heads/../../../../etc/passwd\n")
	if _, ok := Git(work); ok {
		t.Error("escaping ref name gave ok == true")
	}
}

func TestGitIncludedConfig(t *testing.T) {
	work := newRepo(t)
	inc := filepath.Join(t.TempDir(), "inc")
	if err := os.WriteFile(inc, []byte("[url \"https://a/\"]\n\tinsteadOf = https://b/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, work, "config", "include.path", inc)
	before := mustGit(t, work)
	if err := os.WriteFile(inc, []byte("[url \"https://c/\"]\n\tinsteadOf = https://b/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if mustGit(t, work) == before {
		t.Error("a change in an included config file is not noticed")
	}
}

func TestJoinNoCollision(t *testing.T) {
	if Join("ab", "c") == Join("a", "bc") || Join("a", "") == Join("a") || Join("a\x00b") == Join("a", "b") {
		t.Error("Join collides")
	}
	if Join("a", "b") != Join("a", "b") {
		t.Error("Join is not deterministic")
	}
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "f")
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	missing, ok := Files(f, sub)
	if !ok {
		t.Fatal("ok == false")
	}
	if err := os.WriteFile(f, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	created, _ := Files(f, sub)
	if created == missing {
		t.Error("creating a file is not noticed")
	}
	if err := os.WriteFile(f, []byte("three"), 0o644); err != nil {
		t.Fatal(err)
	}
	edited, _ := Files(f, sub)
	if edited == created {
		t.Error("editing a file is not noticed")
	}
	// same size, later mtime
	if err := os.WriteFile(f, []byte("fives"), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(f, later, later); err != nil {
		t.Fatal(err)
	}
	if again, _ := Files(f, sub); again == edited {
		t.Error("a new mtime is not noticed")
	}
	withEntry, _ := Files(f, sub)
	if err := os.WriteFile(filepath.Join(sub, "x"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(sub, future, future); err != nil {
		t.Fatal(err)
	}
	if grown, _ := Files(f, sub); grown == withEntry {
		t.Error("a change in a directory is not noticed")
	}
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	if removed, _ := Files(f, sub); removed == edited {
		t.Error("removing a file is not noticed")
	}
}
