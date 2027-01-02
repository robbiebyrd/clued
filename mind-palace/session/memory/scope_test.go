package memory

import (
	"reflect"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

func sessionIDs(docs []session.Doc) []string {
	out := []string{}
	for _, d := range docs {
		id, _ := d.String("session_id")
		out = append(out, id)
	}
	return out
}

// A run keeps to what its caller has looked at.
func TestARunKeepsToItsScope(t *testing.T) {
	st := memsession.New()
	c := &clock{t: day1.Add(3 * time.Hour)}
	svc := newService(st, c)
	addSession(t, st, account, "old", "/w/beta", "git@github.com:acme/beta.git", day1)
	_, err := svc.Run(ctx, "", &fakeEngine{}, "")
	must(t, err)
	addSession(t, st, account, "s1", project, "", day1.Add(time.Hour))
	c.set(day1.AddDate(0, 0, 1))

	scope, err := svc.Scope(ctx, "")
	must(t, err)
	if got := sessionIDs(scope.Sessions); !reflect.DeepEqual(got, []string{"s1"}) || !reflect.DeepEqual(scope.Projects, []string{"github.com/acme/beta"}) {
		t.Fatalf("scope = %q and %q", got, scope.Projects)
	}
	one, err := svc.Scope(ctx, project)
	must(t, err)
	if got := sessionIDs(one.Sessions); !reflect.DeepEqual(got, []string{"s1"}) || len(one.Projects) != 0 {
		t.Errorf("scope of the project = %q and %q", got, one.Projects)
	}

	addSession(t, st, account, "late", "/w/gamma", "", day1.Add(2*time.Hour)) // since the scope was made
	rep, err := svc.RunScope(ctx, scope, &fakeEngine{}, "")
	must(t, err)
	if got := ids(t, st, KindSession); !reflect.DeepEqual(got, []string{"session-summary/old", "session-summary/s1"}) || rep.Days != 2 {
		t.Errorf("notes = %q, report = %+v", got, rep)
	}
	scope.Projects = nil
	c.set(day1.AddDate(0, 0, 9)) // an archive is due for each project
	rep, err = svc.RunScope(ctx, scope, &fakeEngine{}, "")
	must(t, err)
	if got := ids(t, st, KindArchive); !reflect.DeepEqual(got, []string{"memory-archive//w/alpha/2026-10"}) {
		t.Errorf("archives = %q, report = %+v, want that of the scope alone", got, rep)
	}
}

func TestSessionsOfAProject(t *testing.T) {
	st := memsession.New()
	svc := newService(st, &clock{t: day1})
	addSession(t, st, account, "a", "/w/shop", "git@github.com:acme/shop.git", day1)
	addSession(t, st, account, "b", "/elsewhere", "https://github.com/Acme/Shop", day1.Add(time.Hour))
	addSession(t, st, account, "c", "/w/shop", "git@github.com:acme/shop-two.git", day1)
	addSession(t, st, account, "d", "/w/shop", "", day1)
	for key, want := range map[string][]string{"github.com/acme/shop": {"b", "a"}, "/w/shop": {"d"}, "github.com/acme/none": {}} {
		docs, err := svc.SessionsOf(ctx, key)
		must(t, err)
		if got := sessionIDs(docs); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}
