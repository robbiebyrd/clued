package repovis

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/service"
)

const (
	local   = service.VisibilityLocal
	private = service.VisibilityPrivate
	public  = service.VisibilityPublic
	unknown = service.VisibilityUnknown
)

// fakeGH answers `gh repo view` from a map of "owner/name" to visibility; a
// repository it does not have fails, as a login without access does.
type fakeGH struct {
	mu      sync.Mutex
	answers map[string]string
	asked   []string
	block   bool // wait for the context instead of answering
}

func (f *fakeGH) Run(ctx context.Context, _, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if name != "gh" || len(args) != 5 || args[0] != "repo" || args[1] != "view" || args[3] != "--json" || args[4] != "visibility" {
		return "", errors.New("unexpected command")
	}
	repo := strings.TrimPrefix(args[2], "github.com/")
	f.asked = append(f.asked, repo)
	if f.block {
		<-ctx.Done()
		return "", ctx.Err()
	}
	v, ok := f.answers[repo]
	if !ok {
		return "", errors.New("could not resolve to a Repository")
	}
	return `{"visibility":"` + v + `"}`, nil
}

func (f *fakeGH) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.asked)
}

// repoWith is a repository with the remotes r0, r1, ….
func repoWith(t *testing.T, remotes ...string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	for i, u := range remotes {
		git(t, dir, "remote", "add", "r"+string(rune('0'+i)), u)
	}
	return dir
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestOf(t *testing.T) {
	const (
		mine     = "https://github.com/me/mine.git"
		open     = "https://github.com/acme/open.git"
		internal = "https://github.com/acme/internal"
		gone     = "https://github.com/acme/gone"
	)
	for _, tc := range []struct {
		name    string
		remotes []string
		want    service.Visibility
		asked   int
	}{
		{"no remote", nil, local, 0},
		{"private", []string{mine}, private, 1},
		{"public", []string{open}, public, 1},
		{"internal is not private", []string{internal}, public, 1},
		{"no access", []string{gone}, unknown, 1},
		{"one repository, two URLs", []string{mine, "git@github.com:Me/Mine.git"}, private, 1},
		{"private fork of a public repository", []string{mine, open}, public, 2},
		{"public first", []string{open, mine}, public, 2},
		{"private and unknown", []string{mine, gone}, unknown, 2},
		{"private and elsewhere", []string{mine, "https://gitlab.com/me/mine.git"}, unknown, 0},
		{"a folder", []string{"/srv/git/mine.git"}, unknown, 0},
		{"an ssh alias", []string{"git@github-work:me/mine.git"}, unknown, 0},
		{"a look-alike host", []string{"https://github.com.example.org/me/mine"}, unknown, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gh := &fakeGH{answers: map[string]string{"me/mine": "PRIVATE", "acme/open": "PUBLIC", "acme/internal": "INTERNAL"}}
			c := Checker{CacheDir: filepath.Join(t.TempDir(), "cache"), Runner: gh}
			dir := repoWith(t, tc.remotes...)
			for range 2 { // the second is answered from the cache
				if got := c.Of(context.Background(), filepath.Join(dir, "docs", "missing")); got != tc.want {
					t.Errorf("Of = %s, want %s", got, tc.want)
				}
			}
			if gh.count() != tc.asked {
				t.Errorf("asked %v, want %d questions", gh.asked, tc.asked)
			}
		})
	}
}

func TestOfSeveralFolders(t *testing.T) {
	gh := &fakeGH{answers: map[string]string{"me/mine": "PRIVATE", "acme/open": "PUBLIC"}}
	c := Checker{CacheDir: t.TempDir(), Runner: gh}
	mine, open := repoWith(t, "https://github.com/me/mine"), repoWith(t, "https://github.com/acme/open")
	if got := c.Of(context.Background(), mine, open); got != public {
		t.Errorf("Of = %s", got)
	}
	if got := c.Of(context.Background(), t.TempDir(), mine); got != private {
		t.Errorf("Of = %s", got)
	}
}

func TestOfABrokenRepositoryIsUnknown(t *testing.T) {
	dir := repoWith(t)
	if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := (Checker{CacheDir: t.TempDir(), Runner: &fakeGH{}}).Of(context.Background(), dir); got != unknown {
		t.Errorf("Of = %s", got)
	}
}

func TestAnAnswerIsKeptForItsAge(t *testing.T) {
	for v, age := range map[string]time.Duration{"PRIVATE": privateAge, "PUBLIC": publicAge, "": unknownAge} {
		gh := &fakeGH{answers: map[string]string{}}
		if v != "" {
			gh.answers["me/mine"] = v
		}
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		c := Checker{CacheDir: t.TempDir(), Runner: gh, Now: func() time.Time { return now }}
		dir := repoWith(t, "https://github.com/me/mine")
		start := now
		for _, step := range []struct {
			at    time.Duration
			asked int
		}{{0, 1}, {age - time.Second, 1}, {age, 2}, {-time.Hour, 3}} { // the last: the clock went back
			now = start.Add(step.at)
			c.Of(context.Background(), dir)
			if gh.count() != step.asked {
				t.Errorf("%q after %v: asked %d times, want %d", v, step.at, gh.count(), step.asked)
			}
		}
	}
}

// A kept answer that decides spares asking about the other remotes.
func TestAKeptPublicRemoteDecides(t *testing.T) {
	gh := &fakeGH{answers: map[string]string{"me/mine": "PRIVATE", "acme/open": "PUBLIC"}}
	c := Checker{CacheDir: t.TempDir(), Runner: gh}
	c.Of(context.Background(), repoWith(t, "https://github.com/acme/open"))
	if got := c.Of(context.Background(), repoWith(t, "https://github.com/me/mine", "https://github.com/acme/open")); got != public {
		t.Errorf("Of = %s", got)
	}
	if !slices.Equal(gh.asked, []string{"acme/open"}) {
		t.Errorf("asked %v", gh.asked)
	}
}

func TestOfStopsAtItsTimeout(t *testing.T) {
	gh := &fakeGH{block: true}
	c := Checker{CacheDir: t.TempDir(), Runner: gh, Timeout: 100 * time.Millisecond}
	dir := repoWith(t, "https://github.com/me/mine")
	start := time.Now()
	for range 3 {
		if got := c.Of(context.Background(), dir); got != unknown {
			t.Errorf("Of = %s", got)
		}
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %v", took)
	}
	if gh.count() != 1 {
		t.Errorf("asked %d times", gh.count())
	}
}

// A write that was given up says nothing about the remote.
func TestACancelledQuestionIsNotKept(t *testing.T) {
	gh := &fakeGH{answers: map[string]string{"me/mine": "PRIVATE"}}
	c := Checker{CacheDir: t.TempDir(), Runner: gh}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.ask(ctx, "me/mine")
	if _, ok := c.load("me/mine"); ok {
		t.Error("kept")
	}
}

func TestTheCacheHoldsNoNameAndNoCredential(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	c := Checker{CacheDir: dir, Runner: &fakeGH{answers: map[string]string{"me/mine": "PRIVATE"}}}
	c.Of(context.Background(), repoWith(t, "https://user:s3cret@github.com/me/mine.git"))
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("cache: %v, %v", entries, err)
	}
	path := filepath.Join(dir, entries[0].Name())
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"s3cret", "user", "mine"} {
		if strings.Contains(entries[0].Name()+string(b), s) {
			t.Errorf("%s: %s has %q", entries[0].Name(), b, s)
		}
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("mode %v", fi.Mode())
	}
}

// An unusable cache folder costs a question each time, never the answer.
func TestOfWithoutACache(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	c := Checker{CacheDir: file, Runner: &fakeGH{answers: map[string]string{"me/mine": "PRIVATE"}}}
	if got := c.Of(context.Background(), repoWith(t, "https://github.com/me/mine")); got != private {
		t.Errorf("Of = %s", got)
	}
}

func TestGithubRepo(t *testing.T) {
	for _, u := range []string{
		"https://github.com/Me/Mine.git", "https://github.com/me/mine/", "https://token@github.com/me/mine",
		"http://user:pw@github.com:443/me/mine.git", "git@github.com:me/mine.git", "github.com:me/mine",
		"ssh://git@github.com/me/mine.git", "ssh://git@github.com:22/me/mine", "ssh://git@ssh.github.com:443/me/mine.git",
		"git://github.com/me/mine.git", "https://www.github.com/me/mine",
	} {
		if got, ok := githubRepo(u); !ok || got != "me/mine" {
			t.Errorf("githubRepo(%q) = %q, %v", u, got, ok)
		}
	}
	for _, u := range []string{
		"", "origin", "https://github.com/me", "https://github.com/me/mine/tree", "https://gist.github.com/me/abc",
		"https://ghe.example.com/me/mine", "file:///srv/github.com/me/mine", "../mine", "https://github.com/me/mi ne",
		"https://github.com/me/%zz",
	} {
		if got, ok := githubRepo(u); ok {
			t.Errorf("githubRepo(%q) = %q", u, got)
		}
	}
}

// A git hook has GIT_DIR in its environment. The folder decides, not the
// repository that names.
func TestOfIgnoresTheRepositoryInTheEnvironment(t *testing.T) {
	gh := &fakeGH{answers: map[string]string{"me/mine": "PRIVATE", "acme/open": "PUBLIC"}}
	c := Checker{CacheDir: t.TempDir(), Runner: gh}
	mine, open, alone := repoWith(t, "https://github.com/me/mine"), repoWith(t, "https://github.com/acme/open"), repoWith(t)
	for _, other := range []string{mine, alone} {
		t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
		t.Setenv("GIT_WORK_TREE", other)
		if got := c.Of(context.Background(), open); got != public {
			t.Errorf("Of = %s, want public", got)
		}
	}
	t.Setenv("GIT_DIR", filepath.Join(open, ".git"))
	if got := c.Of(context.Background(), mine); got != private {
		t.Errorf("Of = %s, want private", got)
	}
}
