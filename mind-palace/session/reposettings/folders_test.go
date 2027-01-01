package reposettings_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

func foldersFile(s reposettings.Store) string {
	return filepath.Join(s.Dir, "repositories-folders.json")
}

func keepFolders(t *testing.T, s reposettings.Store, id reposettings.Identity, root string, folders ...string) {
	t.Helper()
	if err := s.KeepFolders(t.Context(), id, root, folders, linkedTo(&id)); err != nil {
		t.Fatal(err)
	}
}

func wantFolders(t *testing.T, s reposettings.Store, id reposettings.Identity, want ...string) {
	t.Helper()
	if got := s.Folders(id); !slices.Equal(got, want) {
		t.Errorf("Folders = %q, want %q", got, want)
	}
}

func TestFoldersOfEveryCheckout(t *testing.T) {
	s, _ := clock(t)
	wantFolders(t, s, dana)
	shop, blog := t.TempDir(), t.TempDir()
	keepFolders(t, s, dana, shop, "/src/shop/secrets", "/srv/policy", "/src/shop/secrets")
	keepFolders(t, s, dana, blog, "/srv/policy", "/src/blog/drafts")
	// A later process reads them from the file.
	wantFolders(t, reposettings.Store{Dir: s.Dir}, dana, "/src/blog/drafts", "/src/shop/secrets", "/srv/policy")

	// Those of one checkout are replaced, and none removes it.
	keepFolders(t, s, dana, shop, "/src/shop/keys")
	wantFolders(t, s, dana, "/src/blog/drafts", "/src/shop/keys", "/srv/policy")
	keepFolders(t, s, dana, shop)
	wantFolders(t, s, dana, "/src/blog/drafts", "/srv/policy")
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(foldersFile(s)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("the file: %v, %v; want mode 600", info, err)
		}
	}
}

func TestKeepFoldersWritesOnlyAChange(t *testing.T) {
	s, _ := clock(t)
	root := t.TempDir()
	keepFolders(t, s, dana, root)
	if names := files(t, s.Dir); len(names) != 0 {
		t.Errorf("no folders wrote %q", names)
	}
	keepFolders(t, s, dana, root, "/a", "/b")
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(foldersFile(s), old, old); err != nil {
		t.Fatal(err)
	}
	written := func() bool {
		t.Helper()
		info, err := os.Stat(foldersFile(s))
		if err != nil {
			t.Fatal(err)
		}
		return !info.ModTime().Equal(old)
	}
	// Nor does it wait for the lock then.
	release, held, err := statefile.TryLock(filepath.Join(s.Dir, "repositories.lock"))
	if err != nil || held {
		t.Fatal(held, err)
	}
	keepFolders(t, s, dana, root, "/b", "/a", "/b")
	s.LockWait = 50 * time.Millisecond
	if err := s.KeepFolders(t.Context(), dana, root, []string{"/c"}, linkedTo(&dana)); !errors.Is(err, reposettings.ErrLocked) {
		t.Errorf("a change without the lock = %v, want ErrLocked", err)
	}
	release()
	if written() {
		t.Error("the same folders, or a change without the lock, were written")
	}
	wantFolders(t, s, dana, "/a", "/b")
	keepFolders(t, s, dana, root, "/c")
	if !written() {
		t.Error("a change was not written")
	}
}

func TestFoldersOfAnotherLoginCountForNothing(t *testing.T) {
	s, _ := clock(t)
	shop, blog := t.TempDir(), t.TempDir()
	keepFolders(t, s, dana, shop, "/src/shop/secrets")
	wantFolders(t, s, erin)
	wantFolders(t, s, reposettings.Identity{Server: "https://other.example", Credential: dana.Credential})
	// The next change drops them.
	keepFolders(t, s, erin, blog, "/src/blog/drafts")
	wantFolders(t, s, erin, "/src/blog/drafts")
	wantFolders(t, s, dana)
}

func TestACheckoutThatIsGoneIsDropped(t *testing.T) {
	s, _ := clock(t)
	gone, there, changed := t.TempDir(), t.TempDir(), t.TempDir()
	keepFolders(t, s, dana, gone, "/gone")
	keepFolders(t, s, dana, there, "/there")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	keepFolders(t, s, dana, changed, "/changed")
	wantFolders(t, s, dana, "/changed", "/there")
}

// A checkout of which the file system does not say that it is gone stays.
func TestACheckoutThatCannotBeLookedAtStays(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("the mode of a folder does not stop a look")
	}
	s, _ := clock(t)
	parent := t.TempDir()
	root := filepath.Join(parent, "shop")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	keepFolders(t, s, dana, root, "/hidden")
	if err := os.Chmod(parent, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
	keepFolders(t, s, dana, t.TempDir(), "/other")
	wantFolders(t, s, dana, "/hidden", "/other")
}

func TestKeepFoldersRefusesAnotherLogin(t *testing.T) {
	for name, current := range map[string]*reposettings.Identity{"a logout": nil, "another login": &erin} {
		t.Run(name, func(t *testing.T) {
			s, _ := clock(t)
			err := s.KeepFolders(t.Context(), dana, t.TempDir(), []string{"/a"}, linkedTo(current))
			if !errors.Is(err, reposettings.ErrNotLinked) {
				t.Errorf("KeepFolders = %v, want ErrNotLinked", err)
			}
			if _, err := os.Stat(foldersFile(s)); !os.IsNotExist(err) {
				t.Errorf("the folders are there (%v)", err)
			}
		})
	}
}

func TestLogoutRemovesTheFolders(t *testing.T) {
	s, _ := clock(t)
	keepFolders(t, s, dana, t.TempDir(), "/a")
	for range 2 { // the second finds nothing to remove
		if err := s.Logout(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(foldersFile(s)); !os.IsNotExist(err) {
			t.Errorf("the folders are still there (%v)", err)
		}
	}
	wantFolders(t, s, dana)
}

// What the file still says of other checkouts must not be lost to a write.
func TestFoldersThatCannotBeReadAreNotReplaced(t *testing.T) {
	s, _ := clock(t)
	if err := os.Mkdir(foldersFile(s), 0o700); err != nil {
		t.Fatal(err)
	}
	wantFolders(t, s, dana)
	for _, folders := range [][]string{nil, {"/a"}} {
		if err := s.KeepFolders(t.Context(), dana, t.TempDir(), folders, linkedTo(&dana)); err == nil {
			t.Errorf("KeepFolders(%q) is no error", folders)
		}
	}
}

// A damaged file is told once, and what can be read of it stays.
func TestADamagedFileOfFoldersIsWrittenAnew(t *testing.T) {
	good, root := t.TempDir(), t.TempDir()
	s, _ := clock(t)
	keepFolders(t, s, dana, good, "/good")
	entry, err := os.ReadFile(foldersFile(s))
	if err != nil {
		t.Fatal(err)
	}
	list := strings.TrimSuffix(string(entry), "]")
	for name, tc := range map[string]struct {
		content string
		want    []string
	}{
		"no JSON":          {list, nil},
		"no list":          {`{"folders": []}`, nil},
		"a damaged entry":  {list + `, {"root": 3}]`, []string{"/good"}},
		"one without root": {list + `, {"folders": ["/x"]}]`, []string{"/good"}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(foldersFile(s), []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			wantFolders(t, s, dana, tc.want...)
			if err := s.KeepFolders(t.Context(), dana, root, nil, linkedTo(&dana)); err == nil {
				t.Error("the damage is not told")
			}
			wantFolders(t, s, dana, tc.want...)
			keepFolders(t, s, dana, root)
		})
	}
}

// In a hook a relative folder would be one of the repository.
func TestARelativeStoreHasNoFolders(t *testing.T) {
	t.Chdir(t.TempDir())
	s := reposettings.Store{Dir: "."}
	if err := s.KeepFolders(t.Context(), dana, t.TempDir(), []string{"/a"}, linkedTo(&dana)); err == nil {
		t.Error("KeepFolders is no error")
	}
	wantFolders(t, s, dana)
}

func TestJoinFoldersIsOneListForEveryProcess(t *testing.T) {
	own := []string{"/z", "/b", "/z"}
	for name, tc := range map[string]struct{ own, folders, want []string }{
		"the machine's first, the folders sorted and once": {own, []string{"/y", "/a", "/y", "/b"}, []string{"/z", "/b", "/z", "/a", "/y"}},
		"no folders":       {own, nil, own},
		"none of its own":  {nil, []string{"/b", "/a"}, []string{"/a", "/b"}},
		"nothing at all":   {nil, nil, nil},
		"all are its own":  {own, []string{"/z"}, own},
		"another spelling": {[]string{"/a/"}, []string{"/a"}, []string{"/a/", "/a"}},
	} {
		given := slices.Clone(tc.folders)
		if got := reposettings.JoinFolders(tc.own, tc.folders); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
		if !slices.Equal(tc.folders, given) {
			t.Errorf("%s: the folders given were changed", name)
		}
	}
}

func TestExcludedIsWhatTheCopyAdds(t *testing.T) {
	use := inSession()
	use.Root = t.TempDir()
	secrets, docs := filepath.Join(use.Root, "secrets"), filepath.Join(use.Root, "docs")
	path := machine(t, `"excludePaths": ["/home/u/own", "`+filepath.ToSlash(docs)+`"]`)
	if runtime.GOOS == "windows" {
		docs = filepath.ToSlash(docs)
	}
	c := holding(map[string]reposettings.Setting{"excludePaths": entries("secrets", "docs"), "peerGuard": value("false")})
	a := reposettings.Effective(path, c, true, dana, use)
	if got := a.Excluded(); runtime.GOOS != "windows" && !slices.Equal(got, []string{secrets}) {
		t.Errorf("Excluded = %q, want %q without the machine's own %q", got, secrets, docs)
	}
	expired := use
	expired.Now = start.Add(reposettings.Lifetime + time.Hour)
	if got := reposettings.Effective(path, c, true, dana, expired).Excluded(); !slices.Contains(got, secrets) {
		t.Errorf("of an expired copy: %q, want %q", got, secrets)
	}

	undecided := use
	undecided.Allowed = false
	noRoot := use
	noRoot.Root = ""
	for name, a := range map[string]reposettings.Applied{
		"a checkout that is not allowed": reposettings.Effective(path, c, true, dana, undecided),
		"another login":                  reposettings.Effective(path, c, true, erin, use),
		"no copy":                        reposettings.Effective(path, c, false, dana, use),
		"a copy without the key":         reposettings.Effective(path, holding(nil), true, dana, use),
		"entries that are all skipped":   reposettings.Effective(path, c, true, dana, noRoot),
	} {
		if got := a.Excluded(); got != nil {
			t.Errorf("%s: Excluded = %q, want none", name, got)
		}
	}
}

func TestOnlyTheServersWordTellsTheFoldersOfACopy(t *testing.T) {
	s, _ := clock(t)
	// The copy was damaged, and then the server did not answer.
	if commit(t, s, 1, dana, reposettings.Outcome{Kind: reposettings.Failed}).Told(dana) {
		t.Error("a copy that the server said nothing about tells its folders")
	}
	c := commit(t, s, 2, dana, fresh(answer("true", "project")))
	if !c.Told(dana) || c.Told(erin) {
		t.Errorf("an answer: told %v, to another login %v", c.Told(dana), c.Told(erin))
	}
	for n, kind := range map[uint64]reposettings.OutcomeKind{3: reposettings.Gone, 4: reposettings.NotFound} {
		if s, _ := clock(t); !commit(t, s, n, dana, reposettings.Outcome{Kind: kind}).Told(dana) {
			t.Errorf("outcome %d: a cleared copy does not tell that it has none", kind)
		}
	}
}

// A yes that could not be read is not a no.
func TestAllowedTellsDecisionsThatCannotBeRead(t *testing.T) {
	s, _ := clock(t)
	ask := func() (bool, error) {
		d := yes()
		return s.Allowed(d.Identity, d.Root, d.Slug, d.Authority)
	}
	if allowed, err := ask(); allowed || err != nil {
		t.Errorf("without a decision: %v, %v", allowed, err)
	}
	other := yes()
	other.Root = "/src/other"
	good := quoted(t, []reposettings.Decision{other})
	for _, content := range []string{"[", `{}`, strings.TrimSuffix(good, "]") + `, {"root": 3}]`} {
		writeDecisions(t, s, content)
		if allowed, err := ask(); allowed || err == nil {
			t.Errorf("%s: %v, %v; want an error", content, allowed, err)
		}
	}
	writeDecisions(t, s, good)
	if allowed, err := ask(); allowed || err != nil {
		t.Errorf("only about another checkout: %v, %v", allowed, err)
	}
	writeDecisions(t, s, strings.TrimSuffix(quoted(t, []reposettings.Decision{yes()}), "]")+`, {"root": 3}]`)
	if allowed, err := ask(); !allowed || err != nil {
		t.Errorf("a yes beside a damaged one: %v, %v", allowed, err)
	}
	if err := os.Remove(decisionsFile(s)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(decisionsFile(s), 0o700); err != nil {
		t.Fatal(err)
	}
	if allowed, err := ask(); allowed || err == nil {
		t.Errorf("a file that cannot be read: %v, %v; want an error", allowed, err)
	}
}
