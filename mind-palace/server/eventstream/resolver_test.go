package eventstream

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
)

type fakeRes struct {
	mu  sync.Mutex
	ns  map[string]string // project -> namespace; absent: forbidden
	err error
}

func (f *fakeRes) set(p, ns string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ns == "" {
		delete(f.ns, p)
		return
	}
	f.ns[p] = ns
}

func (f *fakeRes) Shared(_ context.Context, ps []string) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	out := map[string]string{}
	for _, p := range ps {
		ns, ok := f.ns[p]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrForbidden, p)
		}
		out[p] = ns
	}
	return out, nil
}

func TestDefaultViewerAndShared(t *testing.T) {
	r := httptest.NewRequest("GET", "/ws?project=q", nil)
	if v, _ := (Default{}).Viewer(r); v.Project != "q" {
		t.Errorf("query project: %+v", v)
	}
	r.Header.Set("X-Clued-Project", " h ")
	if v, _ := (Default{}).Viewer(r); v.Project != "h" {
		t.Errorf("header project: %+v", v)
	}
	if _, err := (Default{}).Shared(context.Background(), []string{"x"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("Shared: %v", err)
	}
	if m, err := (Default{}).Shared(context.Background(), nil); err != nil || m != nil {
		t.Errorf("Shared(nil): %v %v", m, err)
	}
}

func nextRevoked(t *testing.T, s *events.Stream, want string) {
	t.Helper()
	select {
	case e := <-s.C:
		if e.Type != events.TypeStreamRevoked || e.Subject != want {
			t.Errorf("event %s %s, want revoked %s", e.Type, e.Subject, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("no stream.revoked for %s", want)
	}
}

func sharedSel(ns map[string]string) events.Selector {
	var ps []string
	for p := range ns {
		ps = append(ps, p)
	}
	return events.Selector{Topics: []string{"story"}, Scope: events.ScopeAccount, Projects: ps, Shared: ns}
}

func TestCheckOnceRevokesAndRevokesAgain(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "e"})
	s := hub.Subscribe(events.Viewer{Account: "a", Project: "p"})
	defer s.Close()
	sel := sharedSel(map[string]string{"x": "nx", "y": "ny"})
	if _, err := s.Add(sel, nil); err != nil {
		t.Fatal(err)
	}
	res := &fakeRes{ns: map[string]string{"x": "nx", "y": "ny"}}
	fails := map[string]int{}
	CheckOnce(context.Background(), s, res, fails)
	res.set("x", "")
	res.set("y", "other") // namespace changed
	CheckOnce(context.Background(), s, res, fails)
	nextRevoked(t, s, "x")
	nextRevoked(t, s, "y")

	// Re-granted and subscribed again on the same stream, then denied again:
	// revoked a second time.
	res.set("x", "nx")
	sel2 := sharedSel(map[string]string{"x": "nx"})
	if _, err := s.Add(sel2, nil); err != nil {
		t.Fatal(err)
	}
	CheckOnce(context.Background(), s, res, fails)
	res.set("x", "")
	CheckOnce(context.Background(), s, res, fails)
	nextRevoked(t, s, "x")
	// Nothing is left to revoke: a further round sends nothing.
	CheckOnce(context.Background(), s, res, fails)
	select {
	case e := <-s.C:
		t.Errorf("unexpected %s %s", e.Type, e.Subject)
	default:
	}
}

func TestCheckOnceTransientErrorsRevokeAfterBound(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "e"})
	s := hub.Subscribe(events.Viewer{Account: "a", Project: "p"})
	defer s.Close()
	sel := sharedSel(map[string]string{"x": "nx"})
	if _, err := s.Add(sel, nil); err != nil {
		t.Fatal(err)
	}
	res := &fakeRes{ns: map[string]string{"x": "nx"}}
	fails := map[string]int{}
	run := func() { CheckOnce(context.Background(), s, res, fails) }
	res.err = errors.New("down")
	for range MaxFailedRounds - 1 {
		run()
	}
	res.err = nil
	run() // a success resets the count
	res.err = errors.New("down")
	for range MaxFailedRounds - 1 {
		run()
	}
	select {
	case e := <-s.C:
		t.Fatalf("revoked too early: %s", e.Type)
	default:
	}
	run()
	nextRevoked(t, s, "x")
}

func TestRecheckStopsWithContext(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "e"})
	s := hub.Subscribe(events.Viewer{})
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		Recheck(ctx, s, Default{}, time.Hour)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Recheck did not stop")
	}
}

func (f *fakeRes) Viewer(*http.Request) (events.Viewer, error) { return events.Viewer{}, nil }

func TestCheckOnceTwoSelectorsDisagreeingNamespaces(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "e"})
	s := hub.Subscribe(events.Viewer{Account: "a", Project: "p"})
	defer s.Close()
	for _, ns := range []string{"n1", "n2"} {
		if _, err := s.Add(sharedSel(map[string]string{"p": ns}), nil); err != nil {
			t.Fatal(err)
		}
	}
	res := &fakeRes{ns: map[string]string{"p": "n2"}}
	fails := map[string]int{}
	CheckOnce(context.Background(), s, res, fails)
	nextRevoked(t, s, "p")
	if len(s.Shared()) != 0 {
		t.Errorf("Shared after revoke: %v", s.Shared())
	}
	// Subscribed again with the namespace the resolver now answers: kept.
	if _, err := s.Add(sharedSel(map[string]string{"p": "n2"}), nil); err != nil {
		t.Fatal(err)
	}
	CheckOnce(context.Background(), s, res, fails)
	select {
	case e := <-s.C:
		t.Errorf("unexpected %s %s", e.Type, e.Subject)
	default:
	}
}

func TestConfineTicketed(t *testing.T) {
	v := events.Viewer{Account: "a", Project: "p1", Namespace: "ns1"}
	ticketed := auth.WithTicket(context.Background())

	// Bearer requests and project scope are untouched.
	sel := events.Selector{Topics: []string{"story"}, Scope: events.ScopeAccount}
	if err := ConfineTicketed(context.Background(), v, &sel); err != nil || sel.Projects != nil {
		t.Fatalf("bearer: %v %v", sel.Projects, err)
	}
	sel = events.Selector{Topics: []string{"story"}, Scope: events.ScopeProject}
	if err := ConfineTicketed(ticketed, v, &sel); err != nil || sel.Projects != nil {
		t.Fatalf("project scope: %v %v", sel.Projects, err)
	}
	// Account scope on a ticket: the ticket's project, exactly.
	sel = events.Selector{Topics: []string{"story"}, Scope: events.ScopeAccount}
	if err := ConfineTicketed(ticketed, v, &sel); err != nil || len(sel.Projects) != 1 || sel.Projects[0] != "p1" {
		t.Fatalf("ticketed account scope: %v %v", sel.Projects, err)
	}
	sel = events.Selector{Topics: []string{"story"}, Scope: events.ScopeAccount, Projects: []string{"p1", "p2"}}
	if err := ConfineTicketed(ticketed, v, &sel); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ticketed account scope naming p2: %v", err)
	}
	sel = events.Selector{Topics: []string{"story"}, Scope: events.ScopeAccount}
	if err := ConfineTicketed(ticketed, events.Viewer{Account: "a"}, &sel); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ticketed without a project: %v", err)
	}
}
