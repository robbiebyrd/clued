package reposettings_test

import (
	"encoding/json"
	"errors"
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

func begin(t *testing.T, s reposettings.Store) uint64 {
	t.Helper()
	n, err := s.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return n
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

func TestTheIdentityIsTheAddressWithoutALogin(t *testing.T) {
	of := func(address string) reposettings.Identity {
		t.Helper()
		id, ok := reposettings.IdentityOf(session.Config{ServerURL: address, ServerToken: "token"})
		if !ok {
			t.Fatalf("%q is not linked", address)
		}
		return id
	}
	plain := of("https://cloud.example")
	for address, server := range map[string]string{
		"https://cloud.example":           "https://cloud.example",
		"https://cloud.example/":          "https://cloud.example",
		"https://cloud.example//":         "https://cloud.example",
		"HTTPS://Cloud.Example/":          "https://cloud.example",
		"https://cloud.example/?a=b#c":    "https://cloud.example",
		"https://cloud.example/clued/":    "https://cloud.example/clued",
		"https://cloud.example/Clued%2Fa": "https://cloud.example/Clued%2Fa",
		"https://cloud.example:8443/":     "https://cloud.example:8443",
		"http://[::1]:8443":               "http://[::1]:8443",
	} {
		if got, want := of(address), (reposettings.Identity{Server: server, Credential: plain.Credential}); got != want {
			t.Errorf("%q: %+v, want %+v", address, got, want)
		}
	}
	login, other := of("https://robot:s3cret@cloud.example/"), of("https://robot:changed@cloud.example/")
	if login.Server != plain.Server || other.Server != plain.Server {
		t.Errorf("with a login the servers are %q and %q", login.Server, other.Server)
	}
	if login.Credential == plain.Credential || login.Credential == other.Credential {
		t.Error("another login in the address has the same fingerprint")
	}
	for _, address := range []string{"cloud.example", "cloud.example:8443", "//cloud.example", "://x", "https://", "https://:8443"} {
		if id, ok := reposettings.IdentityOf(session.Config{ServerURL: address, ServerToken: "token"}); ok || id != (reposettings.Identity{}) {
			t.Errorf("%q: %+v, %v; want not linked", address, id, ok)
		}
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

func TestAFailedLaterFetchDoesNotShutOutAnEarlierAnswer(t *testing.T) {
	old, a := answer("false", "project"), answer("true", "project")
	for name, tc := range map[string]struct {
		over  bool // over a copy that holds an answer
		quick reposettings.Outcome
	}{
		"Failed":                          {true, reposettings.Outcome{Kind: reposettings.Failed}},
		"Failed, no copy":                 {false, reposettings.Outcome{Kind: reposettings.Failed}},
		"NoRoute":                         {true, reposettings.Outcome{Kind: reposettings.NoRoute}},
		"NoRoute, no copy":                {false, reposettings.Outcome{Kind: reposettings.NoRoute}},
		"a 304 that confirmed nothing":    {true, reposettings.Outcome{Kind: reposettings.Same, Revision: "another"}},
		"a 304 without a copy to confirm": {false, reposettings.Outcome{Kind: reposettings.Same}},
	} {
		t.Run(name, func(t *testing.T) {
			s, now := clock(t)
			if tc.over {
				commit(t, s, begin(t, s), dana, fresh(old))
			}
			slow, quick := begin(t, s), begin(t, s)
			*now = now.Add(time.Minute)
			if got := commit(t, s, quick, dana, tc.quick); !got.Checked.Equal(*now) {
				t.Errorf("Checked is %v, want %v", got.Checked, *now)
			}
			want := reposettings.Copy{Answer: a, Client: remote.Version, Identity: dana, Fetch: slow, LastAnswered: *now, Checked: *now}
			if got := commit(t, s, slow, dana, fresh(a)); !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestAnEarlierFetchStillLosesToALaterAnswer(t *testing.T) {
	a := answer("true", "project")
	for name, answered := range map[string]reposettings.Outcome{
		"Fresh":    fresh(a),
		"Same":     {Kind: reposettings.Same, Revision: a.Revision},
		"Gone":     {Kind: reposettings.Gone},
		"NotFound": {Kind: reposettings.NotFound},
	} {
		t.Run(name, func(t *testing.T) {
			s, now := clock(t)
			commit(t, s, begin(t, s), dana, fresh(a))
			slow, quick := begin(t, s), begin(t, s)
			want := commit(t, s, quick, dana, answered)
			if want.Fetch != quick {
				t.Errorf("Fetch is %d, want %d", want.Fetch, quick)
			}
			*now = now.Add(time.Minute)
			for _, late := range []reposettings.Outcome{fresh(answer("false", "project")), {Kind: reposettings.Failed}} {
				if _, written, err := s.Commit(t.Context(), slug, slow, dana, linkedTo(&dana), late); written || err != nil {
					t.Errorf("Commit of kind %d = %v, %v; want false", late.Kind, written, err)
				}
				if got := read(t, s); !reflect.DeepEqual(got, want) {
					t.Errorf("kind %d changed the copy to %+v", late.Kind, got)
				}
			}
		})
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
		keeps  bool
	}{
		"another revision": {fresh(a), dana, same("another"), true},
		"another identity": {fresh(a), erin, same(a.Revision), false},
		"a cleared copy":   {reposettings.Outcome{Kind: reposettings.Gone}, dana, same(""), true},
	} {
		t.Run(name, func(t *testing.T) {
			s, now := clock(t)
			want := commit(t, s, 1, dana, tc.before)
			*now = now.Add(time.Minute)
			if !tc.keeps {
				want = reposettings.Copy{Answer: nothing, Identity: tc.id, Fetch: 1, OthersFetch: true}
			}
			want.Checked = *now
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

func TestAnotherIdentitysCopyIsDroppedByAnyOutcome(t *testing.T) {
	a := answer("true", "project")
	other := answer("false", "project")
	for name, tc := range map[string]struct {
		o    reposettings.Outcome
		want reposettings.Copy // without Identity and Checked
	}{
		"Failed":   {reposettings.Outcome{Kind: reposettings.Failed}, reposettings.Copy{Answer: nothing, Fetch: 1, OthersFetch: true, Failed: true}},
		"NoRoute":  {reposettings.Outcome{Kind: reposettings.NoRoute}, reposettings.Copy{Answer: nothing, Fetch: 1, OthersFetch: true, NotFoundUntil: start.Add(time.Hour)}},
		"Same":     {reposettings.Outcome{Kind: reposettings.Same, Revision: a.Revision}, reposettings.Copy{Answer: nothing, Fetch: 1, OthersFetch: true}},
		"Gone":     {reposettings.Outcome{Kind: reposettings.Gone}, reposettings.Copy{Answer: nothing, Fetch: 2}},
		"NotFound": {reposettings.Outcome{Kind: reposettings.NotFound}, reposettings.Copy{Answer: nothing, Fetch: 2, NotFoundUntil: start.Add(time.Hour)}},
		"Fresh":    {fresh(other), reposettings.Copy{Answer: other, Client: remote.Version, Fetch: 2, LastAnswered: start}},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := clock(t)
			commit(t, s, 1, dana, fresh(a))
			announce(t, s, dana, []reposettings.Mark{mark("true", "project")}, a.GuidanceRevision(), "s1")
			tc.want.Identity, tc.want.Checked = erin, start
			got := commit(t, s, 2, erin, tc.o)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v\nwant %+v", got, tc.want)
			}
			if got.Stale(start, erin) {
				t.Error("the copy is stale at once")
			}
		})
	}
}

// A yes to the user's own value is none to the same value from a workspace.
func TestMarksHoldForOneAuthority(t *testing.T) {
	s, _ := clock(t)
	a := answer("true", "project")
	commit(t, s, 1, dana, fresh(a))
	announce(t, s, dana, []reposettings.Mark{mark("true", "project")}, a.GuidanceRevision(), "s1")
	a.Workspace, a.WorkspaceID = "Acme", "w1a2b3"
	a = a.WithRevision()
	c := commit(t, s, 2, dana, fresh(a))
	if c.Announced != nil || c.GuidanceShown != "" || c.AskedSession != "s1" {
		t.Errorf("the marks are %+v, GuidanceShown %q, AskedSession %q; want only s1", c.Announced, c.GuidanceShown, c.AskedSession)
	}
	// Under the workspace they are made again, and stay.
	announce(t, s, dana, []reposettings.Mark{mark("true", "project")}, a.GuidanceRevision(), "")
	if c := commit(t, s, 3, dana, fresh(a)); len(c.Announced) != 1 || c.GuidanceShown != a.GuidanceRevision() {
		t.Errorf("the marks are %+v, GuidanceShown %q; want both kept", c.Announced, c.GuidanceShown)
	}
}

// In a hook the working directory is the repository, which could hold such files.
func TestAStoreWithoutAnAbsoluteFolderReadsAndWritesNothing(t *testing.T) {
	planted, _ := clock(t)
	commit(t, planted, 1, dana, fresh(answer("true", "project")))
	decide(t, planted, yes())
	t.Chdir(planted.Dir)
	before := files(t, planted.Dir)
	want := read(t, planted)
	for _, dir := range []string{"", ".", filepath.Join("..", filepath.Base(planted.Dir))} {
		s := reposettings.Store{Dir: dir}
		if c, ok := s.Read(slug); ok || !reflect.DeepEqual(c, reposettings.Copy{}) {
			t.Errorf("%q: Read = %+v, %v", dir, c, ok)
		}
		wantDecided(t, s, yes(), false, false)
		if n, err := s.Begin(t.Context()); err == nil {
			t.Errorf("%q: Begin = %d", dir, n)
		}
		if _, written, err := s.Commit(t.Context(), slug, 2, dana, linkedTo(&dana), reposettings.Outcome{Kind: reposettings.Gone}); written || err == nil {
			t.Errorf("%q: Commit = %v, %v; want an error", dir, written, err)
		}
		if err := s.Announce(t.Context(), slug, dana, nil, "", "s1"); err == nil {
			t.Errorf("%q: Announce is no error", dir)
		}
		if err := s.Decide(t.Context(), yes(), linkedTo(&dana)); err == nil {
			t.Errorf("%q: Decide is no error", dir)
		}
		if err := s.Logout(t.Context()); err == nil {
			t.Errorf("%q: Logout is no error", dir)
		}
		if got := files(t, planted.Dir); !reflect.DeepEqual(got, before) {
			t.Fatalf("%q: the files were %q and are %q", dir, before, got)
		}
		if got := read(t, planted); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: the copy became %+v", dir, got)
		}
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

// Clued Cloud changes an author's label with that person's rights, which changes no guidance.
func TestTheGuidanceRevisionIsOfItsScopeAndItsText(t *testing.T) {
	two := func(change func(texts []reposettings.Text)) string {
		texts := []reposettings.Text{
			{From: "workspace", Name: "Acme", Text: "One.", UpdatedAt: start, UpdatedBy: "Dana"},
			{From: "project", Name: "github.com/acme/shop", Text: "Two.", UpdatedAt: start, UpdatedBy: "Dana"},
		}
		change(texts)
		return reposettings.Answer{Guidance: texts}.GuidanceRevision()
	}
	first := two(func([]reposettings.Text) {})
	for name, tc := range map[string]struct {
		change func(texts []reposettings.Text)
		same   bool
	}{
		"another author": {func(texts []reposettings.Text) { texts[0].UpdatedBy = "a former member" }, true},
		"another time":   {func(texts []reposettings.Text) { texts[0].UpdatedAt = start.Add(time.Hour) }, true},
		"another text":   {func(texts []reposettings.Text) { texts[1].Text = "Three." }, false},
		"another name":   {func(texts []reposettings.Text) { texts[0].Name = "Apex" }, false},
		"another source": {func(texts []reposettings.Text) { texts[1].From = "workspace" }, false},
	} {
		if got := two(tc.change); (got == first) != tc.same {
			t.Errorf("%s: the revision is %q, and was %q; want the same: %v", name, got, first, tc.same)
		}
	}
	one := reposettings.Answer{Guidance: []reposettings.Text{{From: "workspace", Name: "Acme", Text: "One.", UpdatedAt: start, UpdatedBy: "Dana"}}}
	if one.GuidanceRevision() == first {
		t.Error("a guidance that went away did not change it")
	}
	if one.Guidance[0].UpdatedBy != "Dana" {
		t.Error("the answer itself was changed")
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
	want := reposettings.Copy{Answer: nothing, Identity: dana, Checked: *now, Failed: true}
	if got := commit(t, s, 1, dana, failed); !reflect.DeepEqual(got, want) {
		t.Errorf("without a copy: got %+v\nwant %+v", got, want)
	}

	a := answer("true", "project")
	commit(t, s, 2, dana, fresh(a))
	announce(t, s, dana, []reposettings.Mark{mark("true", "project")}, a.GuidanceRevision(), "s1")
	want = read(t, s)
	*now = now.Add(time.Minute)
	want.Checked, want.Failed = *now, true // and Fetch stays 2
	if got := commit(t, s, 3, dana, failed); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

// A server that is away is asked once a minute for a repository, whatever its copy is like.
func TestAFailedFetchHoldsTheNextOneBackForAMinute(t *testing.T) {
	failed := reposettings.Outcome{Kind: reposettings.Failed}
	damage := func(t *testing.T, s reposettings.Store) {
		if err := os.WriteFile(s.Path(slug), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, before := range map[string]func(*testing.T, reposettings.Store){
		"without a copy":    func(*testing.T, reposettings.Store) {},
		"with an answer":    func(t *testing.T, s reposettings.Store) { commit(t, s, 1, dana, fresh(answer("true", "project"))) },
		"of another login":  func(t *testing.T, s reposettings.Store) { commit(t, s, 1, erin, fresh(answer("true", "project"))) },
		"that is not sound": func(t *testing.T, s reposettings.Store) { commit(t, s, 1, dana, failed); damage(t, s) },
	} {
		t.Run(name, func(t *testing.T) {
			s, now := clock(t)
			before(t, s)
			*now = now.Add(time.Hour)
			if s.FailedLately(slug, dana) {
				t.Error("held back before the request")
			}
			if _, _, err := s.Commit(t.Context(), slug, 2, dana, linkedTo(&dana), failed); err != nil {
				t.Fatal(err)
			}
			ended := *now
			for after, want := range map[time.Duration]bool{0: true, reposettings.RetryAfter - time.Nanosecond: true, reposettings.RetryAfter: false, -time.Second: false} {
				if *now = ended.Add(after); s.FailedLately(slug, dana) != want {
					t.Errorf("after %v: held back is %v, want %v", after, !want, want)
				}
			}
			*now = ended
			if s.FailedLately(slug, erin) || s.FailedLately("other", dana) || s.FailedLately("..", dana) {
				t.Error("it holds back another login, or another project")
			}
			commit(t, s, 3, dana, fresh(answer("true", "project")))
			if s.FailedLately(slug, dana) {
				t.Error("held back after an answer")
			}
			damage(t, s)
			if s.FailedLately(slug, dana) {
				t.Error("held back for a copy that was damaged after its answer")
			}
		})
	}
	t.Run("a damaged copy that was removed", func(t *testing.T) {
		s, _ := clock(t)
		commit(t, s, 1, dana, failed)
		damage(t, s)
		_, _, _ = s.Commit(t.Context(), slug, 2, dana, linkedTo(&dana), failed)
		if err := os.Remove(s.Path(slug)); err != nil || s.FailedLately(slug, dana) {
			t.Errorf("held back (%v), want it asked for at once", err)
		}
	})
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

func TestLogoutRemovesAllButTheLock(t *testing.T) {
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
		want := []string{"config.json", "repositories.lock"}
		if runtime.GOOS == "windows" { // a release removes the lock file there
			want = []string{"config.json"}
		}
		if got := files(t, s.Dir); !reflect.DeepEqual(got, want) {
			t.Errorf("the files are %q, want %q", got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "repositories")); !os.IsNotExist(err) {
		t.Errorf("the folder of the copies is still there (%v)", err)
	}
	if next, err := s.Begin(t.Context()); err != nil || next != 1 {
		t.Errorf("Begin after the logout = %d, %v; want 1", next, err)
	}
}

// The config file can be in a folder that has a folder of this name for another reason.
func TestLogoutLeavesWhatIsNotOfThisPackage(t *testing.T) {
	s, _ := clock(t)
	commit(t, s, 1, dana, fresh(answer("true", "project")))
	other := filepath.Join(s.Dir, "repositories", "shop", "main.go")
	if err := errors.Join(os.MkdirAll(filepath.Dir(other), 0o700), os.WriteFile(other, []byte("package main"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := s.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(s.Path(slug)); !os.IsNotExist(err) {
		t.Errorf("the copy is still there (%v)", err)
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
		want := reposettings.Copy{Answer: nothing, Identity: dana, Checked: *now, Fetch: 1}
		if got := commit(t, s, 1, dana, reposettings.Outcome{Kind: reposettings.Gone}); !reflect.DeepEqual(got, want) {
			t.Errorf("over %q Commit wrote %+v", content, got)
		}
	}
}

// What such a file held may have been settings that protect, and a copy without any in its
// place would say that there are none.
func TestOnlyTheServersWordReplacesAnUnreadableCopy(t *testing.T) {
	for kind, replaces := range map[reposettings.OutcomeKind]bool{
		reposettings.Failed: false, reposettings.NoRoute: false, reposettings.Same: false,
		reposettings.Fresh: true, reposettings.Gone: true, reposettings.NotFound: true,
	} {
		s, _ := clock(t)
		commit(t, s, 1, dana, fresh(answer("true", "project")))
		if err := os.WriteFile(s.Path(slug), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		o := reposettings.Outcome{Kind: kind}
		if kind == reposettings.Fresh {
			o = fresh(answer("true", "project"))
		}
		_, written, err := s.Commit(t.Context(), slug, 2, dana, linkedTo(&dana), o)
		raw, _ := os.ReadFile(s.Path(slug))
		if err != nil || written != replaces || (string(raw) != "{") != replaces {
			t.Errorf("outcome %d: written %v, %v; the file is %q, want it replaced: %v", kind, written, err, raw, replaces)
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
