package reposettings_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

const slug = "github.com__acme__shop"

var (
	dana  = reposettings.Identity{Server: "https://cloud.example", Credential: "dana"}
	erin  = reposettings.Identity{Server: "https://cloud.example", Credential: "erin"}
	start = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
)

// linkedTo is a machine that is linked to id; nil is one without a server.
func linkedTo(id *reposettings.Identity) func() (reposettings.Identity, bool) {
	return func() (reposettings.Identity, bool) {
		if id == nil {
			return reposettings.Identity{}, false
		}
		return *id, true
	}
}

// clock is a Store in a new folder and the time it goes by.
func clock(t *testing.T) (reposettings.Store, *time.Time) {
	t.Helper()
	now := start
	return reposettings.Store{Dir: t.TempDir(), Now: func() time.Time { return now }}, &now
}

// commit writes the outcome of fetch n for id, which the machine is linked to, and is
// the copy as it reads back.
func commit(t *testing.T, s reposettings.Store, n uint64, id reposettings.Identity, o reposettings.Outcome) reposettings.Copy {
	t.Helper()
	c, written, err := s.Commit(t.Context(), slug, n, id, linkedTo(&id), o)
	if err != nil || !written {
		t.Fatalf("Commit of fetch %d = %v, %v; want it written", n, written, err)
	}
	if reflect.DeepEqual(c.Answer, reposettings.Answer{}) {
		c.Answer = nothing
	}
	stored := read(t, s)
	if !reflect.DeepEqual(stored, c) {
		t.Fatalf("Commit returned %+v\nand stored %+v", c, stored)
	}
	return stored
}

func read(t *testing.T, s reposettings.Store) reposettings.Copy {
	t.Helper()
	c, ok := s.Read(slug)
	if !ok {
		t.Fatal("no copy")
	}
	return c
}

// answer is one that sets codeSync, with a guidance text.
func answer(codeSync, from string) reposettings.Answer {
	return reposettings.Answer{
		Project: slug,
		Settings: map[string]reposettings.Setting{
			"codeSync":  {Value: json.RawMessage(codeSync), From: from},
			"peerGuard": value("false"),
		},
		Guidance: []reposettings.Text{{From: from, Name: "Acme", Text: "Run the tests.", UpdatedAt: start}},
	}.WithRevision()
}

func fresh(a reposettings.Answer) reposettings.Outcome {
	return reposettings.Outcome{Kind: reposettings.Fresh, Answer: a}
}

func mark(codeSync, from string) reposettings.Mark {
	return reposettings.Mark{Key: "codeSync", Value: json.RawMessage(codeSync), From: from, Session: "s1"}
}

func announce(t *testing.T, s reposettings.Store, id reposettings.Identity, shown []reposettings.Mark, guidance, asked string) {
	t.Helper()
	if err := s.Announce(t.Context(), slug, id, shown, guidance, asked); err != nil {
		t.Fatal(err)
	}
}

// files is the names of the files below dir, with slashes.
func files(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			name, _ := filepath.Rel(dir, path)
			names = append(names, filepath.ToSlash(name))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func TestIdentityOfIsTheServerAndTheCredentialInUse(t *testing.T) {
	if id, ok := reposettings.IdentityOf(session.Config{ServerToken: "token"}); ok {
		t.Errorf("without a server: %+v; want none", id)
	}
	of := func(token, key string) reposettings.Identity {
		t.Helper()
		id, ok := reposettings.IdentityOf(session.Config{ServerURL: dana.Server, ServerToken: token, ServerKey: key})
		if !ok || id.Server != dana.Server {
			t.Fatalf("IdentityOf = %+v, %v", id, ok)
		}
		return id
	}
	// The first 32 characters of: printf 'clued-repo-settings\ntoken' | sha256sum
	if got, want := of("token", "").Credential, "d2183752fe82818016f03e272b4ab7d0"; got != want {
		t.Errorf("the fingerprint of the token is %q, want %q", got, want)
	}
	if of("", "key") == of("", "other") || of("", "key") == of("token", "") {
		t.Error("two credentials have one fingerprint")
	}
	// As remote.New, which uses the key only when there is no token.
	if of("token", "key") != of("token", "") || of("token", "key") == of("other", "key") {
		t.Error("beside a token the key must not count: another login would go unseen")
	}
}

func TestBeginGivesEachFetchItsOwnNumber(t *testing.T) {
	s, _ := clock(t)
	s.LockWait = time.Minute
	const fetches = 20
	numbers := make([]uint64, fetches)
	var wg sync.WaitGroup
	for i := range numbers {
		wg.Go(func() {
			n, err := s.Begin(t.Context())
			if err != nil {
				t.Error(err)
			}
			numbers[i] = n
		})
	}
	wg.Wait()
	seen := map[uint64]bool{}
	for _, n := range numbers {
		if n < 1 || n > fetches || seen[n] {
			t.Errorf("the numbers are %v; want each from 1 to %d once", numbers, fetches)
			break
		}
		seen[n] = true
	}
}

// A number that started again at 1 would be refused by every copy for as long as
// it took to pass the copy's own.
func TestBeginGoesOnAfterTheCopiesWhenTheNumberIsLost(t *testing.T) {
	s, _ := clock(t)
	commit(t, s, 41, dana, fresh(answer("true", "project")))
	for name, lose := range map[string]func(path string) error{
		"removed":    os.Remove,
		"unreadable": func(path string) error { return os.WriteFile(path, []byte("x"), 0o600) },
	} {
		path := filepath.Join(s.Dir, "repositories.seq")
		if err := os.WriteFile(path, []byte("41"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := lose(path); err != nil {
			t.Fatal(err)
		}
		if n, err := s.Begin(t.Context()); err != nil || n != 42 {
			t.Errorf("%s: Begin = %d, %v; want 42", name, n, err)
		}
	}
}

func TestCommitRefusesAnEarlierFetch(t *testing.T) {
	s, now := clock(t)
	a := answer("true", "project")
	want := commit(t, s, 5, dana, fresh(a))
	*now = now.Add(time.Minute)
	for name, o := range map[string]reposettings.Outcome{
		"Fresh": fresh(answer("false", "workspace")),
		"Same":  {Kind: reposettings.Same, Revision: a.Revision},
		"Gone":  {Kind: reposettings.Gone},
	} {
		for _, n := range []uint64{4, 5} {
			c, written, err := s.Commit(t.Context(), slug, n, dana, linkedTo(&dana), o)
			if written || err != nil {
				t.Errorf("%s of fetch %d after fetch 5 = %v, %v; want false", name, n, written, err)
			}
			if !reflect.DeepEqual(c, want) || !reflect.DeepEqual(read(t, s), want) {
				t.Errorf("%s of fetch %d changed the copy of fetch 5", name, n)
			}
		}
	}
}

func TestA304RenewsTheAnswer(t *testing.T) {
	s, now := clock(t)
	a := answer("true", "project")
	want := commit(t, s, 1, dana, fresh(a))
	*now = now.Add(time.Minute)
	want.Fetch, want.LastAnswered, want.Checked = 2, *now, *now
	if got := commit(t, s, 2, dana, reposettings.Outcome{Kind: reposettings.Same, Revision: a.Revision}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestA304ForAnotherRevisionRenewsNothing(t *testing.T) {
	same := func(revision string) reposettings.Outcome {
		return reposettings.Outcome{Kind: reposettings.Same, Revision: revision}
	}
	a := answer("true", "project")
	for name, tc := range map[string]struct {
		before reposettings.Outcome
		id     reposettings.Identity
		then   reposettings.Outcome
	}{
		"another revision": {fresh(a), dana, same("another")},
		"another identity": {fresh(a), erin, same(a.Revision)},
		"a cleared copy":   {reposettings.Outcome{Kind: reposettings.Gone}, dana, same("")},
	} {
		t.Run(name, func(t *testing.T) {
			s, now := clock(t)
			want := commit(t, s, 1, dana, tc.before)
			*now = now.Add(time.Minute)
			want.Fetch, want.Checked = 2, *now
			if got := commit(t, s, 2, tc.id, tc.then); !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v\nwant %+v", got, want)
			}
		})
	}
}

func refusedFor(t *testing.T, current func() (reposettings.Identity, bool)) {
	t.Helper()
	for _, kind := range []reposettings.OutcomeKind{
		reposettings.Fresh, reposettings.Same, reposettings.Gone, reposettings.NotFound, reposettings.NoRoute, reposettings.Failed,
	} {
		s, _ := clock(t)
		o := reposettings.Outcome{Kind: kind, Answer: answer("true", "project")}
		if _, written, err := s.Commit(t.Context(), slug, 1, dana, current, o); written || err != nil {
			t.Errorf("Commit of kind %d = %v, %v; want false", kind, written, err)
		}
		if _, err := os.Stat(s.Path(slug)); !os.IsNotExist(err) {
			t.Errorf("kind %d: a copy is there (%v)", kind, err)
		}
	}
}

func TestCommitAfterLogoutWritesNothing(t *testing.T) { refusedFor(t, linkedTo(nil)) }

func TestCommitAfterAnotherLoginWritesNothing(t *testing.T) {
	refusedFor(t, linkedTo(&erin))
	refusedFor(t, linkedTo(&reposettings.Identity{Server: "https://other.example", Credential: dana.Credential}))
}

func TestMarksFollowTheAnswer(t *testing.T) {
	first := answer("true", "project")
	marks := []reposettings.Mark{mark("true", "project")}
	later := answer("true", "project")
	later.Settings["peerGuard"] = value("true")
	later.Guidance = nil
	later = later.WithRevision()
	without := answer("true", "project")
	delete(without.Settings, "codeSync")

	for name, tc := range map[string]struct {
		id           reposettings.Identity
		o            reposettings.Outcome
		marks        []reposettings.Mark
		keepsTheRest bool // GuidanceShown and AskedSession
	}{
		"the answer still holds it": {dana, fresh(later), marks, true},
		"another value":             {dana, fresh(answer("false", "project")), nil, true},
		"another source":            {dana, fresh(answer("true", "workspace")), nil, true},
		"the key is gone":           {dana, fresh(without), nil, true},
		"another identity":          {erin, fresh(first), nil, false},
		"a 304":                     {dana, reposettings.Outcome{Kind: reposettings.Same, Revision: first.Revision}, marks, true},
		"a failed fetch":            {dana, reposettings.Outcome{Kind: reposettings.Failed}, marks, true},
		"Gone":                      {dana, reposettings.Outcome{Kind: reposettings.Gone}, nil, false},
		"NotFound":                  {dana, reposettings.Outcome{Kind: reposettings.NotFound}, nil, false},
		"NoRoute":                   {dana, reposettings.Outcome{Kind: reposettings.NoRoute}, marks, true},
		"NoRoute for another login": {erin, reposettings.Outcome{Kind: reposettings.NoRoute}, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := clock(t)
			commit(t, s, 1, dana, fresh(first))
			announce(t, s, dana, marks, first.GuidanceRevision(), "s1")
			c := commit(t, s, 2, tc.id, tc.o)
			if !reflect.DeepEqual(c.Announced, tc.marks) {
				t.Errorf("the marks are %+v, want %+v", c.Announced, tc.marks)
			}
			guidance, asked := "", ""
			if tc.keepsTheRest {
				guidance, asked = first.GuidanceRevision(), "s1"
			}
			if c.GuidanceShown != guidance || c.AskedSession != asked {
				t.Errorf("GuidanceShown %q, AskedSession %q; want %q, %q", c.GuidanceShown, c.AskedSession, guidance, asked)
			}
		})
	}
}

func TestAnnounceRecordsOnlyWhatTheCopyStillHolds(t *testing.T) {
	s, _ := clock(t)
	announce(t, s, dana, []reposettings.Mark{mark("true", "project")}, "g", "s1")
	if c, ok := s.Read(slug); ok {
		t.Fatalf("without a copy Announce wrote %+v", c)
	}

	a := answer("true", "project")
	before := commit(t, s, 1, dana, fresh(a))
	announce(t, s, erin, []reposettings.Mark{mark("true", "project")}, a.GuidanceRevision(), "s1")
	if got := read(t, s); !reflect.DeepEqual(got, before) {
		t.Errorf("for another identity Announce wrote %+v", got)
	}

	unknown := mark("true", "project")
	unknown.Key = "captureContent"
	gone := []reposettings.Mark{mark("false", "project"), mark("true", "workspace"), unknown, {Key: "codeSync", From: "project"}}
	announce(t, s, dana, gone, "of an earlier text", "")
	if got := read(t, s); !reflect.DeepEqual(got, before) {
		t.Errorf("Announce recorded what the answer does not hold: %+v", got)
	}

	want := before
	want.Announced = []reposettings.Mark{mark("true", "project")}
	want.GuidanceShown, want.AskedSession = a.GuidanceRevision(), "s1"
	announce(t, s, dana, append(gone, mark("true", "project")), a.GuidanceRevision(), "s1")
	if got := read(t, s); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	// What is not given stays, and a value is announced once.
	again := mark("true", "project")
	again.Session = "s2"
	announce(t, s, dana, []reposettings.Mark{again}, "", "")
	if got := read(t, s); !reflect.DeepEqual(got, want) {
		t.Errorf("after the second Announce: %+v\nwant %+v", got, want)
	}
}

// The file holds a value in another spelling than the server sent it in.
func TestAMarkHoldsInAnySpellingOfItsValue(t *testing.T) {
	s, _ := clock(t)
	a := answer(`[ "a<b", "c" ]`, "project")
	commit := func(n uint64) {
		t.Helper()
		if _, written, err := s.Commit(t.Context(), slug, n, dana, linkedTo(&dana), fresh(a)); err != nil || !written {
			t.Fatal(written, err)
		}
	}
	commit(1)
	announce(t, s, dana, []reposettings.Mark{mark(`["a<b","c"]`, "project")}, "", "")
	commit(2)
	if c := read(t, s); len(c.Announced) != 1 {
		t.Errorf("the marks are %+v; want the one", c.Announced)
	}
}

func TestTheGuidanceRevisionIsOfTheGuidanceAlone(t *testing.T) {
	a := answer("true", "project")
	first := a.GuidanceRevision()
	if first == "" {
		t.Fatal("guidance without a revision")
	}
	if got := answer("false", "project").GuidanceRevision(); got != first {
		t.Error("another setting changed it")
	}
	a.Guidance[0].Text = "Run all the tests."
	if a.GuidanceRevision() == first {
		t.Error("another text did not change it")
	}
	a.Guidance = nil
	if got := a.GuidanceRevision(); got != "" {
		t.Errorf("without guidance it is %q", got)
	}
}

func TestNotFoundWaitsAnHour(t *testing.T) {
	s, now := clock(t)
	commit(t, s, 1, dana, fresh(answer("true", "project")))
	announce(t, s, dana, []reposettings.Mark{mark("true", "project")}, "", "s1")
	*now = now.Add(time.Minute)
	want := reposettings.Copy{Answer: nothing, Identity: dana, Fetch: 2, Checked: *now, NotFoundUntil: now.Add(time.Hour)}
	if got := commit(t, s, 2, dana, reposettings.Outcome{Kind: reposettings.NotFound}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if got := commit(t, s, 3, dana, fresh(answer("true", "project"))); !got.NotFoundUntil.IsZero() {
		t.Errorf("after an answer NotFoundUntil is %v", got.NotFoundUntil)
	}
}

func TestGoneClearsTheCopy(t *testing.T) {
	s, now := clock(t)
	commit(t, s, 1, dana, fresh(answer("true", "project")))
	*now = now.Add(time.Minute)
	want := reposettings.Copy{Answer: nothing, Identity: dana, Fetch: 2, Checked: *now}
	if got := commit(t, s, 2, dana, reposettings.Outcome{Kind: reposettings.Gone}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestAFailedFetchKeepsTheCopy(t *testing.T) {
	failed := reposettings.Outcome{Kind: reposettings.Failed}
	s, now := clock(t)
	want := reposettings.Copy{Answer: nothing, Identity: dana, Fetch: 1, Checked: *now}
	if got := commit(t, s, 1, dana, failed); !reflect.DeepEqual(got, want) {
		t.Errorf("without a copy: got %+v\nwant %+v", got, want)
	}

	a := answer("true", "project")
	commit(t, s, 2, dana, fresh(a))
	announce(t, s, dana, []reposettings.Mark{mark("true", "project")}, a.GuidanceRevision(), "s1")
	want = read(t, s)
	*now = now.Add(time.Minute)
	want.Fetch, want.Checked = 3, *now
	if got := commit(t, s, 3, dana, failed); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestACopyNamesTheClientThatWroteItsAnswer(t *testing.T) {
	a := answer("true", "project")
	for name, tc := range map[string]struct {
		then reposettings.Outcome
		want string
	}{
		"fresh":     {fresh(a), "1.0.1"},
		"same":      {reposettings.Outcome{Kind: reposettings.Same, Revision: a.Revision}, "1.0.0"},
		"failed":    {reposettings.Outcome{Kind: reposettings.Failed}, "1.0.0"},
		"gone":      {reposettings.Outcome{Kind: reposettings.Gone}, ""},
		"not found": {reposettings.Outcome{Kind: reposettings.NotFound}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := clock(t)
			s.Client = "1.0.0"
			if got := commit(t, s, 1, dana, fresh(a)).Client; got != "1.0.0" {
				t.Fatalf("the first answer is of client %q, want 1.0.0", got)
			}
			s.Client = "1.0.1"
			if got := commit(t, s, 2, dana, tc.then).Client; got != tc.want {
				t.Errorf("the copy is of client %q, want %q", got, tc.want)
			}
		})
	}

	s, _ := clock(t)
	if got := commit(t, s, 1, dana, fresh(a)).Client; got != remote.Version {
		t.Errorf("a Store without a Client wrote %q, want %q", got, remote.Version)
	}
}

func TestLogoutRemovesCopiesAndDecisionsAndKeepsTheLock(t *testing.T) {
	s, _ := clock(t)
	n, err := s.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	commit(t, s, n, dana, fresh(answer("true", "project")))
	for _, name := range []string{"repositories-allowed.json", "config.json"} {
		if err := os.WriteFile(filepath.Join(s.Dir, name), []byte("[]"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // the second finds nothing to remove
		if err := s.Logout(t.Context()); err != nil {
			t.Fatal(err)
		}
		want := []string{"config.json", "repositories.lock", "repositories.seq"}
		if runtime.GOOS == "windows" { // a release removes the lock file there
			want = []string{"config.json", "repositories.seq"}
		}
		if got := files(t, s.Dir); !reflect.DeepEqual(got, want) {
			t.Errorf("the files are %q, want %q", got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "repositories")); !os.IsNotExist(err) {
		t.Errorf("the folder of the copies is still there (%v)", err)
	}
	if next, err := s.Begin(t.Context()); err != nil || next != n+1 {
		t.Errorf("Begin after the logout = %d, %v; want %d", next, err, n+1)
	}
}

func TestAnUnsafeSlugWritesNoFile(t *testing.T) {
	for _, unsafe := range []string{"..", "a/b", strings.Repeat("a", 300)} {
		s, _ := clock(t)
		n, err := s.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		before := files(t, s.Dir)
		// The long one is a safe name that no file system takes: that is an error.
		if _, written, _ := s.Commit(t.Context(), unsafe, n, dana, linkedTo(&dana), fresh(answer("true", "project"))); written {
			t.Errorf("Commit of %.10q reports a write", unsafe)
		}
		_ = s.Announce(t.Context(), unsafe, dana, nil, "", "s1")
		if c, ok := s.Read(unsafe); ok {
			t.Errorf("Read of %.10q = %+v", unsafe, c)
		}
		if got := files(t, s.Dir); !reflect.DeepEqual(got, before) {
			t.Errorf("%.10q: the files were %q and are %q", unsafe, before, got)
		}
	}
	// Not even a file that is there is read through such a slug.
	s, _ := clock(t)
	commit(t, s, 1, dana, fresh(answer("true", "project")))
	if _, ok := s.Read("../repositories/" + slug); ok {
		t.Error("Read followed a path")
	}
}

func TestAnUnreadableCopyCountsAsMissing(t *testing.T) {
	for _, content := range []string{"", "{", "null", "{}", "[]", `{"identity":{"server":"x"},"fetch":"9"}`} {
		s, now := clock(t)
		commit(t, s, 9, dana, fresh(answer("true", "project")))
		if err := os.WriteFile(s.Path(slug), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if c, ok := s.Read(slug); ok {
			t.Errorf("Read of %q = %+v; want none", content, c)
		}
		want := reposettings.Copy{Answer: nothing, Identity: dana, Fetch: 1, Checked: *now}
		if got := commit(t, s, 1, dana, reposettings.Outcome{Kind: reposettings.Failed}); !reflect.DeepEqual(got, want) {
			t.Errorf("over %q Commit wrote %+v", content, got)
		}
	}
}

func TestTheCopyIs0600InA0700Folder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such modes")
	}
	s, _ := clock(t)
	s.Dir = filepath.Join(s.Dir, "clued") // not there yet
	if _, err := s.Begin(t.Context()); err != nil {
		t.Fatal(err)
	}
	commit(t, s, 1, dana, fresh(answer("true", "project")))
	for path, want := range map[string]os.FileMode{
		s.Path(slug):                             0o600,
		filepath.Join(s.Dir, "repositories.seq"): 0o600,
		filepath.Dir(s.Path(slug)):               0o700,
		s.Dir:                                    0o700,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s has mode %o, want %o", filepath.Base(path), got, want)
		}
	}
}

func TestALockThatIsHeldWritesNothing(t *testing.T) {
	s, now := clock(t)
	s.LockWait = 50 * time.Millisecond
	n, err := s.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := commit(t, s, n, dana, fresh(answer("true", "project")))
	before := files(t, s.Dir)
	release, held, err := statefile.TryLock(filepath.Join(s.Dir, "repositories.lock"))
	if err != nil || held {
		t.Fatal(held, err)
	}
	*now = now.Add(time.Minute)

	began := time.Now()
	c, written, err := s.Commit(t.Context(), slug, n+1, dana, linkedTo(&dana), reposettings.Outcome{Kind: reposettings.Gone})
	if written || err == nil {
		t.Errorf("Commit = %v, %v; want false and why", written, err)
	}
	if waited := time.Since(began); waited < s.LockWait {
		t.Errorf("Commit waited %v, less than LockWait", waited)
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("Commit gave %+v; want the copy as it is", c)
	}
	if _, err := s.Begin(t.Context()); err == nil {
		t.Error("Begin gave a number without the lock")
	}
	if err := s.Announce(t.Context(), slug, dana, nil, "", "s1"); err == nil {
		t.Error("Announce without the lock is no error")
	}
	if err := s.Logout(t.Context()); err == nil {
		t.Error("Logout without the lock is no error")
	}
	release()
	if got := read(t, s); !reflect.DeepEqual(got, want) {
		t.Errorf("the copy became %+v", got)
	}
	if got := files(t, s.Dir); runtime.GOOS != "windows" && !reflect.DeepEqual(got, before) {
		t.Errorf("the files were %q and are %q", before, got)
	}
	if next, err := s.Begin(t.Context()); err != nil || next != n+1 {
		t.Errorf("Begin = %d, %v; want %d", next, err, n+1)
	}
}
