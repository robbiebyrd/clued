package reposettings_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

// A share that is away must not hold up a hook.
func TestRootDoesNotWaitForAFileSystemThatIsAway(t *testing.T) {
	dir, release := t.TempDir(), make(chan struct{})
	var asked atomic.Bool
	restore := realpath.Replace(func(string) (string, error) {
		asked.Store(true)
		<-release
		return "", os.ErrNotExist
	})
	t.Cleanup(restore)
	t.Cleanup(func() { close(release) })
	began := time.Now()
	if got := reposettings.Root(t.Context(), dir); got != dir {
		t.Errorf("Root = %q, want the folder as it is named, %q", got, dir)
	}
	if took := time.Since(began); !asked.Load() || took > realpath.Limit+time.Second {
		t.Errorf("took %v, the file system was asked %v", took, asked.Load())
	}
}

// yes is dana's yes for one checkout.
func yes() reposettings.Decision {
	return reposettings.Decision{
		Identity: dana, Root: "/src/shop", Slug: slug, Authority: "workspace:w1a2b3", Allowed: true, At: start,
	}
}

func decide(t *testing.T, s reposettings.Store, d reposettings.Decision) {
	t.Helper()
	if err := s.Decide(t.Context(), d, linkedTo(&d.Identity)); err != nil {
		t.Fatal(err)
	}
}

// wantDecided checks what s says about the five parts of d.
func wantDecided(t *testing.T, s reposettings.Store, d reposettings.Decision, allowed, decided bool) {
	t.Helper()
	gotAllowed, gotDecided := s.Decided(d.Identity, d.Root, d.Slug, d.Authority)
	if gotAllowed != allowed || gotDecided != decided {
		t.Errorf("Decided(%+v) = %v, %v; want %v, %v", d, gotAllowed, gotDecided, allowed, decided)
	}
}

func decisionsFile(s reposettings.Store) string {
	return filepath.Join(s.Dir, "repositories-allowed.json")
}

func TestADecisionHoldsForItsFiveParts(t *testing.T) {
	s, _ := clock(t)
	wantDecided(t, s, yes(), false, false)
	decide(t, s, yes())
	wantDecided(t, s, yes(), true, true)
	for name, change := range map[string]func(*reposettings.Decision){
		"another server":     func(d *reposettings.Decision) { d.Identity.Server = "https://other.example" },
		"another credential": func(d *reposettings.Decision) { d.Identity = erin },
		"another root":       func(d *reposettings.Decision) { d.Root = "/src/shop-2" },
		"another slug":       func(d *reposettings.Decision) { d.Slug = "github.com__acme__other" },
		"another authority":  func(d *reposettings.Decision) { d.Authority = "personal" },
	} {
		t.Run(name, func(t *testing.T) {
			other := yes()
			change(&other)
			wantDecided(t, s, other, false, false)
		})
	}
}

func TestDenyIsRemembered(t *testing.T) {
	s, _ := clock(t)
	no := yes()
	no.Allowed = false
	decide(t, s, no)
	// A later process reads it from the file.
	wantDecided(t, reposettings.Store{Dir: s.Dir}, no, false, true)
}

func TestDecideReplacesTheEarlierAnswer(t *testing.T) {
	s, _ := clock(t)
	other := yes()
	other.Root = "/src/shop-2"
	decide(t, s, yes())
	decide(t, s, other)
	for _, allowed := range []bool{false, true} {
		d := yes()
		d.Allowed, d.At = allowed, d.At.Add(time.Minute)
		decide(t, s, d)
		wantDecided(t, s, d, allowed, true)
		wantDecided(t, s, other, true, true)

		data, err := os.ReadFile(decisionsFile(s))
		if err != nil {
			t.Fatal(err)
		}
		var list []reposettings.Decision
		if err := json.Unmarshal(data, &list); err != nil {
			t.Fatal(err)
		}
		if want := []reposettings.Decision{other, d}; !reflect.DeepEqual(list, want) {
			t.Errorf("the file holds %+v, want %+v", list, want)
		}
	}
}

// What cannot be read as a whole is no yes, and does not keep a new answer out.
func TestAnUnreadableDecisionFileCountsAsEmpty(t *testing.T) {
	s, _ := clock(t)
	decide(t, s, yes())
	whole, err := os.ReadFile(decisionsFile(s))
	if err != nil {
		t.Fatal(err)
	}
	var list []map[string]any
	if err := json.Unmarshal(whole, &list); err != nil {
		t.Fatal(err)
	}
	list[0]["at"] = "not a time" // the five parts and the yes before it still decode
	partly, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{"", "{", "{}", string(partly)} {
		if err := os.WriteFile(decisionsFile(s), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		wantDecided(t, s, yes(), false, false)
		decide(t, s, yes())
		wantDecided(t, s, yes(), true, true)
	}
}

// writeDecisions makes content the file of the decisions.
func writeDecisions(t *testing.T, s reposettings.Store, content string) {
	t.Helper()
	if err := os.WriteFile(decisionsFile(s), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestADecisionNeedsAllItsParts(t *testing.T) {
	s, _ := clock(t)
	writeDecisions(t, s, `[{"allowed":true}]`)
	wantDecided(t, s, reposettings.Decision{}, false, false)
	for name, empty := range map[string]func(*reposettings.Decision){
		"server":     func(d *reposettings.Decision) { d.Identity.Server = "" },
		"credential": func(d *reposettings.Decision) { d.Identity.Credential = "" },
		"root":       func(d *reposettings.Decision) { d.Root = "" },
		"slug":       func(d *reposettings.Decision) { d.Slug = "" },
		"authority":  func(d *reposettings.Decision) { d.Authority = "" },
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := clock(t)
			d := yes()
			empty(&d)
			if err := s.Decide(t.Context(), d, linkedTo(&d.Identity)); err == nil {
				t.Error("Decide took it")
			}
			if got := files(t, s.Dir); len(got) != 0 {
				t.Errorf("Decide wrote %q", got)
			}
			writeDecisions(t, s, quoted(t, []reposettings.Decision{d}))
			wantDecided(t, s, d, false, false)
		})
	}
}

func TestADamagedDecisionCostsNoOther(t *testing.T) {
	s, _ := clock(t)
	good, later := yes(), yes()
	good.Allowed = false
	later.Root = "/src/shop-2"
	writeDecisions(t, s, `[null,7,{"allowed":"yes"},`+quoted(t, good)+`]`)
	wantDecided(t, s, good, false, true)
	decide(t, s, later)
	wantDecided(t, s, good, false, true)
	wantDecided(t, s, later, true, true)
}

func TestANoWinsOverAYesToTheSameQuestion(t *testing.T) {
	no := yes()
	no.Allowed = false
	for _, list := range [][]reposettings.Decision{{yes(), no}, {no, yes()}} {
		s, _ := clock(t)
		writeDecisions(t, s, quoted(t, list))
		wantDecided(t, s, yes(), false, true)
		// A new answer replaces both.
		decide(t, s, yes())
		wantDecided(t, s, yes(), true, true)
	}
}

// A yes that is written while a logout runs would hold after it.
func TestDecideAfterALogoutOrAnotherLoginWritesNothing(t *testing.T) {
	for name, current := range map[string]*reposettings.Identity{"a logout": nil, "another login": &erin} {
		t.Run(name, func(t *testing.T) {
			s, _ := clock(t)
			if err := s.Decide(t.Context(), yes(), linkedTo(current)); !errors.Is(err, reposettings.ErrNotLinked) {
				t.Errorf("Decide = %v, want ErrNotLinked", err)
			}
			if _, err := os.Stat(decisionsFile(s)); !os.IsNotExist(err) {
				t.Errorf("the decisions are there (%v)", err)
			}
		})
	}
}

func TestDecisionsThatCannotBeReadAreNotReplaced(t *testing.T) {
	s, _ := clock(t)
	if err := os.Mkdir(decisionsFile(s), 0o700); err != nil {
		t.Fatal(err)
	}
	wantDecided(t, s, yes(), false, false)
	if err := s.Decide(t.Context(), yes(), linkedTo(&dana)); err == nil {
		t.Error("Decide is no error")
	}
}

func TestTwoWritersKeepEachOthersDecisions(t *testing.T) {
	s, _ := clock(t)
	s.LockWait = time.Minute
	const each = 20
	question := func(writer, i int) reposettings.Decision {
		d := yes()
		d.Root = fmt.Sprintf("/src/%d/%d", writer, i)
		return d
	}
	var wg sync.WaitGroup
	for writer := range 2 {
		wg.Go(func() {
			for i := range each {
				if err := s.Decide(t.Context(), question(writer, i), linkedTo(&dana)); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	for writer := range 2 {
		for i := range each {
			wantDecided(t, s, question(writer, i), true, true)
		}
	}
}

func TestTheDecisionsAre0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such modes")
	}
	s, _ := clock(t)
	decide(t, s, yes())
	info, err := os.Stat(decisionsFile(s))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("the file has mode %o, want 600", got)
	}
}

func TestDecideWithoutTheLockWritesNothing(t *testing.T) {
	s, _ := clock(t)
	s.LockWait = 50 * time.Millisecond
	decide(t, s, yes())
	release, held, err := statefile.TryLock(filepath.Join(s.Dir, "repositories.lock"))
	if err != nil || held {
		t.Fatal(held, err)
	}
	defer release()
	no := yes()
	no.Allowed = false
	if err := s.Decide(t.Context(), no, linkedTo(&dana)); err == nil {
		t.Error("Decide without the lock is no error")
	}
	wantDecided(t, s, yes(), true, true)
}

func TestRootIsTheSameFromASubfolderAndThroughASymlink(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	// A temporary folder can itself be behind a symlink, as on macOS.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	sub := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	git := exec.Command("git", "init", "-q", repo)
	git.Env = gitinfo.FolderEnv()
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	for _, dir := range []string{repo, sub} {
		if got := reposettings.Root(t.Context(), dir); got != repo {
			t.Errorf("Root(%q) = %q, want %q", dir, got, repo)
		}
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Skip("symlinks cannot be made:", err)
	}
	for _, dir := range []string{link, filepath.Join(link, "a", "b")} {
		if got := reposettings.Root(t.Context(), dir); got != repo {
			t.Errorf("Root(%q) = %q, want %q", dir, got, repo)
		}
	}
}

// git gives its top folder resolved; a folder in no repository is resolved here.
func TestRootOutsideARepositoryIsTheFolderItself(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", base)
	plain := filepath.Join(base, "plain")
	if err := os.Mkdir(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(base)
	if got := reposettings.Root(t.Context(), "plain"); got != plain {
		t.Errorf("Root of a relative folder = %q, want %q", got, plain)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(plain, link); err != nil {
		t.Skip("symlinks cannot be made:", err)
	}
	if got := reposettings.Root(t.Context(), link); got != plain {
		t.Errorf("Root(%q) = %q, want %q", link, got, plain)
	}
}

func TestHasDecision(t *testing.T) {
	s, _ := clock(t)
	d := yes()
	no := d
	no.Slug, no.Allowed = "refused", false
	writeDecisions(t, s, quoted(t, []reposettings.Decision{d, no}))
	for name, tc := range map[string]struct {
		id         reposettings.Identity
		root, slug string
		want       bool
	}{
		"a yes":            {d.Identity, d.Root, d.Slug, true},
		"a no":             {d.Identity, d.Root, no.Slug, true},
		"another login":    {reposettings.Identity{Server: d.Identity.Server, Credential: "another"}, d.Root, d.Slug, false},
		"another checkout": {d.Identity, d.Root + "/in", d.Slug, false},
		"another project":  {d.Identity, d.Root, "another", false},
	} {
		if got := s.HasDecision(tc.id, tc.root, tc.slug); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
	writeDecisions(t, s, strings.TrimSuffix(quoted(t, []reposettings.Decision{d}), "]")+`, {"root": 3}]`)
	if s.HasDecision(d.Identity, d.Root, d.Slug) {
		t.Error("a file of which not all can be read decides")
	}
}
