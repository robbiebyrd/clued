package reposettings_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

func foldersFile(s reposettings.Store) string {
	return filepath.Join(s.Dir, "repositories-folders.json")
}

// keepFolders keeps folders for the project slug in the checkout root.
func keepFolders(t *testing.T, s reposettings.Store, id reposettings.Identity, root string, folders ...string) {
	t.Helper()
	keepFoldersOf(t, s, id, root, slug, folders...)
}

func keepFoldersOf(t *testing.T, s reposettings.Store, id reposettings.Identity, root, project string, folders ...string) {
	t.Helper()
	if err := s.KeepFolders(t.Context(), id, root, project, folders, linkedTo(&id)); err != nil {
		t.Fatal(err)
	}
}

func wantFolders(t *testing.T, s reposettings.Store, id reposettings.Identity, want ...string) {
	t.Helper()
	if got, err := s.Folders(id); !slices.Equal(got, want) || err != nil {
		t.Errorf("Folders = %q, %v; want %q", got, err, want)
	}
}

func wantRetired(t *testing.T, s reposettings.Store, id reposettings.Identity, want ...reposettings.RetiredFolder) {
	t.Helper()
	if got, err := s.Retired(id); !slices.Equal(got, want) || err != nil {
		t.Errorf("Retired = %+v, %v; want %+v", got, err, want)
	}
}

func freeFolders(t *testing.T, s reposettings.Store, id reposettings.Identity, shown ...reposettings.RetiredFolder) {
	t.Helper()
	told := reposettings.Told{Event: "e1", At: start}
	if s.Now != nil {
		told.At = s.Now()
	}
	if err := s.FreeFolders(t.Context(), id, shown, told, linkedTo(&id)); err != nil {
		t.Fatal(err)
	}
}

func TestFoldersOfEveryCheckout(t *testing.T) {
	s, _ := clock(t)
	wantFolders(t, s, dana)
	keepFolders(t, s, dana, "/src/shop", "/src/shop/secrets", "/srv/policy", "/src/shop/secrets")
	keepFolders(t, s, dana, "/src/blog", "/srv/policy", "/src/blog/drafts")
	// A later process reads them from the file.
	wantFolders(t, reposettings.Store{Dir: s.Dir}, dana, "/src/blog/drafts", "/src/shop/secrets", "/srv/policy")
	wantRetired(t, s, dana)
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(foldersFile(s)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("the file: %v, %v; want mode 600", info, err)
		}
	}
}

// A checkout can answer for more than one project, and none speaks for another.
func TestEachProjectOfACheckoutHasItsOwnFolders(t *testing.T) {
	s, _ := clock(t)
	const root = "/src/shop"
	keepFoldersOf(t, s, dana, root, "shop", root+"/secrets")
	keepFoldersOf(t, s, dana, root, "inner", root+"/drafts")
	wantFolders(t, s, dana, root+"/drafts", root+"/secrets")
	wantRetired(t, s, dana)
	keepFoldersOf(t, s, dana, root, "inner")
	wantFolders(t, s, dana, root+"/drafts", root+"/secrets")
	wantRetired(t, s, dana, reposettings.RetiredFolder{Root: root, Slug: "inner", Folder: root + "/drafts", Since: start})
}

func TestKeepFoldersWritesOnlyAChange(t *testing.T) {
	s, now := clock(t)
	const root = "/src/shop"
	keepFolders(t, s, dana, root)
	if names := files(t, s.Dir); len(names) != 0 {
		t.Errorf("no folders wrote %q", names)
	}
	keepFolders(t, s, dana, root, "/a", "/b", "/old")
	keepFolders(t, s, dana, root, "/a", "/b")
	*now = now.Add(time.Hour)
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
	if err := s.KeepFolders(t.Context(), dana, root, slug, []string{"/c"}, linkedTo(&dana)); !errors.Is(err, reposettings.ErrLocked) {
		t.Errorf("a change without the lock = %v, want ErrLocked", err)
	}
	release()
	if written() {
		t.Error("the same folders, or a change without the lock, were written")
	}
	wantFolders(t, s, dana, "/a", "/b", "/old")
	keepFolders(t, s, dana, root, "/c")
	if !written() {
		t.Error("a change was not written")
	}
}

func TestFoldersOfAnotherLoginCountForNothing(t *testing.T) {
	s, _ := clock(t)
	keepFolders(t, s, dana, "/src/shop", "/src/shop/secrets")
	wantFolders(t, s, erin)
	wantFolders(t, s, reposettings.Identity{Server: "https://other.example", Credential: dana.Credential})
	// The next change drops them.
	keepFolders(t, s, erin, "/src/blog", "/src/blog/drafts")
	wantFolders(t, s, erin, "/src/blog/drafts")
	wantFolders(t, s, dana)
}

func TestACheckoutThatIsGoneKeepsItsFolders(t *testing.T) {
	s, _ := clock(t)
	gone := t.TempDir()
	keepFolders(t, s, dana, gone, "/gone")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	keepFolders(t, s, dana, t.TempDir(), "/changed")
	wantFolders(t, s, dana, "/changed", "/gone")
	wantRetired(t, s, dana)
}

func TestAFolderThatLeavesTheAnswerIsRetiredUntilItIsFreed(t *testing.T) {
	s, now := clock(t)
	retired := func(root, folder string, since time.Time) reposettings.RetiredFolder {
		return reposettings.RetiredFolder{Root: root, Slug: slug, Folder: folder, Since: since}
	}
	keepFolders(t, s, dana, "/src/shop", "/b", "/a", "/stays")
	keepFolders(t, s, dana, "/src/blog", "/c")
	*now = start.Add(time.Hour)
	keepFolders(t, s, dana, "/src/shop", "/stays")
	*now = start.Add(2 * time.Hour)
	keepFolders(t, s, dana, "/src/blog")
	// A later answer does not change since when.
	keepFolders(t, s, dana, "/src/shop", "/stays", "/new")
	all := []string{"/a", "/b", "/c", "/new", "/stays"}
	wantFolders(t, s, dana, all...)
	c := retired("/src/blog", "/c", start.Add(2*time.Hour))
	a, b := retired("/src/shop", "/a", start.Add(time.Hour)), retired("/src/shop", "/b", start.Add(time.Hour))
	wantRetired(t, s, dana, c, a, b)
	wantRetired(t, s, erin)

	// One that is excluded again is active, and is not freed by what was shown before.
	keepFolders(t, s, dana, "/src/shop", "/stays", "/new", "/a")
	wantFolders(t, s, dana, all...)
	wantRetired(t, s, dana, c, b)
	freeFolders(t, s, dana, a, b)
	wantFolders(t, s, dana, "/a", "/c", "/new", "/stays")
	wantRetired(t, s, dana, c)

	// Nor is one that was retired once more since.
	*now = start.Add(3 * time.Hour)
	keepFolders(t, s, dana, "/src/shop", "/stays", "/new")
	freeFolders(t, s, dana, a)
	again := retired("/src/shop", "/a", start.Add(3*time.Hour))
	wantRetired(t, s, dana, c, again)
	freeFolders(t, s, dana, again, c)
	wantFolders(t, s, dana, "/new", "/stays")
	wantRetired(t, s, dana)

	// Nothing is left of a checkout that has none, once no call goes without that any more.
	keepFolders(t, s, dana, "/src/shop")
	last, err := s.Retired(dana)
	if err != nil {
		t.Fatal(err)
	}
	freeFolders(t, s, dana, last...)
	wantFolders(t, s, dana)
	for _, step := range []struct {
		after time.Duration
		left  bool
	}{{reposettings.HoldFor - time.Second, true}, {reposettings.HoldFor, false}} {
		*now = start.Add(3*time.Hour + step.after)
		keepFolders(t, s, dana, "/src/blog", step.after.String()) // a write
		if data, err := os.ReadFile(foldersFile(s)); strings.Contains(string(data), "/src/shop") != step.left || err != nil {
			t.Errorf("%v after it the file holds %q, %v", step.after, data, err)
		}
	}
}

func TestAnotherLoginKeepsAndFreesNothing(t *testing.T) {
	for name, current := range map[string]*reposettings.Identity{"a logout": nil, "another login": &erin} {
		t.Run(name, func(t *testing.T) {
			s, _ := clock(t)
			keepFolders(t, s, dana, "/src/shop", "/a")
			keepFolders(t, s, dana, "/src/shop")
			shown, err := s.Retired(dana)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.KeepFolders(t.Context(), dana, "/src/shop", slug, []string{"/b"}, linkedTo(current)); !errors.Is(err, reposettings.ErrNotLinked) {
				t.Errorf("KeepFolders = %v, want ErrNotLinked", err)
			}
			if err := s.FreeFolders(t.Context(), dana, shown, reposettings.Told{At: start}, linkedTo(current)); !errors.Is(err, reposettings.ErrNotLinked) {
				t.Errorf("FreeFolders = %v, want ErrNotLinked", err)
			}
			wantFolders(t, s, dana, "/a")
		})
	}
}

func TestLogoutRemovesTheFolders(t *testing.T) {
	s, _ := clock(t)
	keepFolders(t, s, dana, "/src/shop", "/a")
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

// wantUnknown checks that nobody takes the file for an empty one, nor writes over it.
func wantUnknown(t *testing.T, s reposettings.Store) {
	t.Helper()
	got, err := s.Folders(dana)
	errs := map[string]error{"Folders": err}
	_, errs["Retired"] = s.Retired(dana)
	errs["KeepFolders"] = s.KeepFolders(t.Context(), dana, "/src/shop", slug, []string{"/a"}, linkedTo(&dana))
	errs["KeepFolders of none"] = s.KeepFolders(t.Context(), dana, "/src/shop", slug, nil, linkedTo(&dana))
	errs["FreeFolders"] = s.FreeFolders(t.Context(), dana, []reposettings.RetiredFolder{{Root: "/src/shop", Slug: slug, Folder: "/a"}}, reposettings.Told{At: start}, linkedTo(&dana))
	for name, err := range errs {
		if !errors.Is(err, reposettings.ErrFoldersUnknown) {
			t.Errorf("%s = %v, want ErrFoldersUnknown", name, err)
		} else if text := err.Error(); !strings.Contains(text, "repositories-folders.json") || strings.Contains(text, s.Dir) {
			t.Errorf("%s = %q, want the base name of the file alone", name, text)
		}
	}
	if got != nil {
		t.Errorf("Folders = %q beside the error", got)
	}
}

func TestAFileOfFoldersThatCannotBeReadIsAnError(t *testing.T) {
	s, _ := clock(t)
	if err := os.Mkdir(foldersFile(s), 0o700); err != nil {
		t.Fatal(err)
	}
	wantUnknown(t, s)
}

func TestADamagedFileOfFoldersIsAnError(t *testing.T) {
	s, _ := clock(t)
	keepFolders(t, s, dana, "/src/blog", "/good")
	entry, err := os.ReadFile(foldersFile(s))
	if err != nil {
		t.Fatal(err)
	}
	list := strings.TrimSuffix(string(entry), "]")
	for name, content := range map[string]string{
		"nothing":               "",
		"no JSON":               list,
		"no list":               `{"folders": []}`,
		"null":                  "null",
		"an entry of no kind":   list + `, 7]`,
		"an entry without root": list + `, {"identity": {"server": "s", "credential": "c"}, "slug": "x", "folders": ["/x"]}]`,
		"one without folders":   list + `, {"identity": {"server": "s", "credential": "c"}, "slug": "x", "root": "/x"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(foldersFile(s), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			wantUnknown(t, s)
			if data, err := os.ReadFile(foldersFile(s)); string(data) != content || err != nil {
				t.Errorf("the file holds %q, %v; want it as it was", data, err)
			}
		})
	}
}

// In a hook a relative folder would be one of the repository.
func TestARelativeStoreHasNoFolders(t *testing.T) {
	t.Chdir(t.TempDir())
	s := reposettings.Store{Dir: "."}
	if err := os.WriteFile("repositories-folders.json", []byte("["), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.KeepFolders(t.Context(), dana, "/src/shop", slug, []string{"/a"}, linkedTo(&dana)); err == nil || errors.Is(err, reposettings.ErrFoldersUnknown) {
		t.Errorf("KeepFolders = %v, want the error of a relative folder", err)
	}
	wantFolders(t, s, dana)
	wantRetired(t, s, dana)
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

func TestExcludedIsWhatTheCopyExcludes(t *testing.T) {
	use := inSession()
	use.Root = t.TempDir()
	secrets, docs := filepath.Join(use.Root, "secrets"), filepath.Join(use.Root, "docs")
	// The machine's own list holds one of them.
	path := machine(t, `"excludePaths": ["/home/u/own", `+quoted(t, docs)+`]`)
	c := holding(map[string]reposettings.Setting{"excludePaths": entries("secrets", "docs"), "peerGuard": value("false")})
	a := reposettings.Effective(path, c, true, dana, use)
	if got := a.Excluded(); !slices.Equal(got, []string{secrets, docs}) {
		t.Errorf("Excluded = %q, want %q", got, []string{secrets, docs})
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
	// The first request, and the server did not answer.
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

// The number of a copy can be of another login.
func TestACopyTellsNothingToALoginThatHadNoAnswer(t *testing.T) {
	s, _ := clock(t)
	commit(t, s, 1, dana, fresh(answer("true", "project")))
	commit(t, s, 2, erin, fresh(answer("true", "project")))
	c := commit(t, s, 3, dana, reposettings.Outcome{Kind: reposettings.Failed})
	if c.Told(dana) || c.Told(erin) || c.Fetch != 2 {
		t.Errorf("the copy %+v tells folders, and nobody has had an answer", c)
	}
	// A later failure takes nothing away.
	commit(t, s, 4, dana, reposettings.Outcome{Kind: reposettings.Gone})
	if c := commit(t, s, 5, dana, reposettings.Outcome{Kind: reposettings.Failed}); !c.Told(dana) {
		t.Errorf("the copy %+v does not tell what the server said", c)
	}
}

// A name of a file system can be any bytes, and JSON takes only text.
func TestAFolderThatIsNoTextComesBackAsItIs(t *testing.T) {
	s, _ := clock(t)
	root, folder, old := "/src/caf\xe9", "/src/caf\xe9/\xff<geheim>", "/src/caf\xe9/old\xfe"
	keepFolders(t, s, dana, root, folder, old)
	for range 3 {
		keepFolders(t, s, dana, root, folder)
	}
	later := reposettings.Store{Dir: s.Dir}
	wantFolders(t, later, dana, old, folder)
	wantRetired(t, later, dana, reposettings.RetiredFolder{Root: root, Slug: slug, Folder: old, Since: start})
	raw, err := os.ReadFile(foldersFile(s))
	if err != nil {
		t.Fatal(err)
	}
	var list []any
	if err := json.Unmarshal(raw, &list); err != nil || len(list) != 1 {
		t.Errorf("the file = %s, %v; want one entry", raw, err)
	}
	freeFolders(t, later, dana, reposettings.RetiredFolder{Root: root, Slug: slug, Folder: old, Since: start})
	wantFolders(t, later, dana, folder)
}

// A folder that another entry excludes is not free once this one has let it go.
func TestARetiredFolderSaysWhetherItIsStillExcluded(t *testing.T) {
	s, _ := clock(t)
	keepFolders(t, s, dana, "/src/shop", "/srv/policy", "/src/shop/old")
	keepFolders(t, s, dana, "/src/blog", "/srv/policy")
	keepFolders(t, s, dana, "/src/shop")
	wantRetired(t, s, dana,
		reposettings.RetiredFolder{Root: "/src/shop", Slug: slug, Folder: "/src/shop/old", Since: start},
		reposettings.RetiredFolder{Root: "/src/shop", Slug: slug, Folder: "/srv/policy", Since: start, StillExcluded: true})
	keepFolders(t, s, dana, "/src/blog") // retired in both
	got, err := s.Retired(dana)
	for _, f := range got {
		if f.StillExcluded {
			t.Errorf("%+v, and no entry excludes it", f)
		}
	}
	if len(got) != 3 || err != nil {
		t.Errorf("Retired = %+v, %v", got, err)
	}
}

// A folder is named as captured again only when neither the machine nor another copy
// excludes it, by whatever entry; else it is freed without a word.
func TestWhatStillExcludesAFolder(t *testing.T) {
	const notice = `clued cloud no longer excludes "%s" on this machine; ` +
		"sessions there are captured from now on, also those that were in it before."
	link := filepath.Join(t.TempDir(), "link")
	real := t.TempDir()
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	for name, tc := range map[string]struct {
		folder string
		own    []string // the machine's
		others []string // another copy's
		still  bool
	}{
		"nothing":                        {folder: "/src/shop/fixtures"},
		"other folders":                  {folder: "/src/shop/fixtures", own: []string{"/src/shop/fix", "/srv"}, others: []string{"/src/blog"}},
		"an entry below it":              {folder: "/src/shop/fixtures", own: []string{"/src/shop/fixtures/a"}},
		"the same entry":                 {folder: "/src/shop/fixtures", own: []string{"/src/shop/fixtures"}, still: true},
		"the same entry, written anew":   {folder: "/src/shop/fixtures", own: []string{" /src/shop//fixtures/ "}, still: true},
		"an entry above it":              {folder: "/src/shop/fixtures", own: []string{"/src/*"}, still: true},
		"an entry of the home folder":    {folder: filepath.Join(home(t), "x", "y"), own: []string{"~/x"}, still: true},
		"a symlink to it":                {folder: filepath.Join(real, "x"), own: []string{link}, still: true},
		"the same entry of another copy": {folder: "/src/shop/fixtures", others: []string{"/src/shop/fixtures"}, still: true},
		"an entry of another copy above": {folder: "/src/shop/fixtures", others: []string{"/src/shop"}, still: true},
		"the same glob":                  {folder: "/src/shop/fix[ab]*", own: []string{"/src/shop/fix[ab]*"}, still: true},
		"an entry above a glob":          {folder: "/src/shop/fix*/a", own: []string{"/src/shop"}, still: true},
		"a narrower glob":                {folder: "/src/shop/*", own: []string{"/src/shop/?"}},
		"a sign of a glob in a name":     {folder: "/src/[[]a]/[*]x/fixtures", own: []string{"/src/[[]a]/?x"}, still: true},
		"a name that the glob is not of": {folder: "/src/[[]a]/fixtures", own: []string{"/src/a"}},
		"an entry that cannot be read":   {folder: "/src/shop/fixtures", own: []string{"/src/shop/fixtures["}},
		"a folder that is not readable":  {folder: "/src/shop/[", own: []string{"/src"}},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := clock(t)
			keepFolders(t, s, dana, "/src/shop", tc.folder)
			keepFolders(t, s, dana, "/src/other", tc.others...)
			keepFolders(t, s, dana, "/src/shop") // retired
			retired, err := s.Retired(dana)
			if err != nil || len(retired) != 1 {
				t.Fatalf("Retired = %+v, %v", retired, err)
			}
			excludes, err := s.StillExcludes(t.Context(), dana, tc.own)
			if err != nil {
				t.Fatal(err)
			}
			if got := excludes(tc.folder); got != tc.still {
				t.Errorf("still excluded: %v, want %v", got, tc.still)
			}
			want := ""
			if !tc.still {
				want = strings.Replace(notice, "%s", tc.folder, 1)
			}
			text, free := reposettings.FreedNotice(retired, excludes)
			if text != want || !slices.Equal(free, retired) {
				t.Errorf("FreedNotice = %q, %+v\nwant %q, %+v", text, free, want, retired)
			}
		})
	}
}

func home(t *testing.T) string {
	t.Helper()
	dir, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	return dir
}

// An entry for a link keeps out also what the link leads to, and one above the link does
// not. So such a folder is freed without a word only when both stay excluded.
func TestALinkIsNamedUnlessWhatItLeadsToStaysExcluded(t *testing.T) {
	type entries = []string
	for name, tc := range map[string]struct {
		folder  string  // the retired one; each path is below a new folder
		own     entries // the machine's
		others  entries // another copy's
		session string
		away    bool // the file system does not say where a link leads
		named   bool
	}{
		"an entry above the link":                 {folder: "shop/fixtures", own: entries{"shop"}, session: "data", named: true},
		"a glob below the link":                   {folder: "shop/fixtures/*", own: entries{"shop"}, session: "data/x", named: true},
		"an entry of another copy above the link": {folder: "shop/fixtures", others: entries{"shop"}, session: "data", named: true},
		"what it leads to is excluded too":        {folder: "shop/fixtures", own: entries{"shop", "data"}, session: "data"},
		"an entry above what it leads to":         {folder: "shop/fixtures/*", own: entries{"shop"}, others: entries{"dat?"}, session: "data/x"},
		"only what it leads to is excluded":       {folder: "shop/fixtures", own: entries{"data"}, session: "shop/fixtures"},
		"a link to a folder that is not there":    {folder: "shop/gone", own: entries{"shop"}, session: "nowhere", named: true},
		"a link that cannot be resolved":          {folder: "shop/fixtures", own: entries{"shop"}, session: "shop/fixtures", away: true, named: true},
	} {
		t.Run(name, func(t *testing.T) {
			top, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			at := func(paths ...string) entries {
				var all entries
				for _, path := range paths {
					all = append(all, filepath.Join(top, filepath.FromSlash(path)))
				}
				return all
			}
			for _, dir := range at("shop", "data/x") {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for link, target := range map[string]string{"shop/fixtures": "data", "shop/gone": "nowhere"} {
				if err := os.Symlink(at(target)[0], at(link)[0]); err != nil {
					t.Skip(err)
				}
			}
			if tc.away {
				t.Cleanup(realpath.Replace(func(string) (string, error) { return "", syscall.EIO }))
			}

			s, _ := clock(t)
			own, folder := at(tc.own...), at(tc.folder)[0]
			keepFolders(t, s, dana, "/src/shop", folder)
			keepFolders(t, s, dana, "/src/other", at(tc.others...)...)
			keepFolders(t, s, dana, "/src/shop") // retired
			captured := func() bool {
				t.Helper()
				kept, err := s.Folders(dana)
				if err != nil {
					t.Fatal(err)
				}
				excluded, _ := redact.FolderRule(slices.Concat(own, kept)).Judge(t.Context(), at(tc.session)[0])
				return !excluded
			}
			if captured() {
				t.Fatal("the session is captured before the folder is freed")
			}

			retired, err := s.Retired(dana)
			if err != nil {
				t.Fatal(err)
			}
			excludes, err := s.StillExcludes(t.Context(), dana, own)
			if err != nil {
				t.Fatal(err)
			}
			text, free := reposettings.FreedNotice(retired, excludes)
			if named := strings.Contains(text, strconv.Quote(folder)); named != tc.named || !slices.Equal(free, retired) {
				t.Errorf("FreedNotice = %q, %+v; want the folder named: %v, and freed", text, free, tc.named)
			}
			if captured() {
				t.Error("the session is captured before FreeFolders")
			}
			freeFolders(t, s, dana, free...)
			if captured() && text == "" {
				t.Error("the session is captured again, and the folder was not named")
			}
		})
	}
}

// Another login's folders and the retired ones exclude nothing, and the machine's own
// entries count also when the file cannot be read.
func TestStillExcludesGoesByTheFoldersOfTheLogin(t *testing.T) {
	s, _ := clock(t)
	keepFolders(t, s, dana, "/src/shop", "/src/shop/old")
	keepFolders(t, s, dana, "/src/shop", "/src/shop/new")
	for id, want := range map[reposettings.Identity]bool{dana: true, erin: false} {
		excludes, err := s.StillExcludes(t.Context(), id, nil)
		if err != nil || excludes("/src/shop/old") || excludes("/src/shop/new") != want {
			t.Errorf("for %s: %v; want /src/shop/new excluded: %v, and /src/shop/old not", id.Credential, err, want)
		}
	}
	if err := os.WriteFile(foldersFile(s), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	excludes, err := s.StillExcludes(t.Context(), dana, []string{"/own"})
	if !errors.Is(err, reposettings.ErrFoldersUnknown) || !excludes("/own/x") || excludes("/src") {
		t.Errorf("with a damaged file: %v; want ErrFoldersUnknown and the machine's own entries", err)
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

// A folder that was freed stays excluded in the calls that go without that.
func TestAFreedFolderIsFreeFromTheNextCallOn(t *testing.T) {
	s, _ := clock(t)
	keepFolders(t, s, dana, "/src/shop", "/a")
	keepFolders(t, s, dana, "/src/shop")
	shown, err := s.Retired(dana)
	if err != nil {
		t.Fatal(err)
	}
	for event, turn := range map[string]string{"e1": "t1", "e9": ""} { // two at the same time
		if err := s.FreeFolders(t.Context(), dana, shown, reposettings.Told{Event: event, Turn: turn, At: start}, linkedTo(&dana)); err != nil {
			t.Fatal(err)
		}
	}
	wantRetired(t, s, dana)
	for _, step := range append(toldSteps, toldSteps[1]) {
		s.Call = step.call
		got, err := s.Folders(dana)
		if err != nil || slices.Contains(got, "/a") != step.held {
			t.Errorf("%s: %q, %v; want it excluded %v", step.name, got, err, step.held)
		}
		cfg, err := s.Strictest(filepath.Join(s.Dir, "config.json"), dana)
		if err != nil || slices.Contains(cfg.ExcludePaths, "/a") != step.held {
			t.Errorf("%s: the strictest settings exclude %q, %v; want it excluded %v", step.name, cfg.ExcludePaths, err, step.held)
		}
	}
	s.Call = reposettings.Call{Began: start.Add(time.Minute), Event: "e9"}
	wantFolders(t, s, dana, "/a")
	// Once it is excluded again the telling is over.
	s.Call = reposettings.Call{}
	keepFolders(t, s, dana, "/src/shop", "/a")
	keepFolders(t, s, dana, "/src/shop")
	wantFolders(t, s, dana, "/a")
}
