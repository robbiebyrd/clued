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

func TestCheckOnceRevokesForbiddenOnce(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "e"})
	s := hub.Subscribe(events.Viewer{Account: "a", Project: "p"})
	defer s.Close()
	sel := events.Selector{Topics: []string{"story"}, Scope: events.ScopeAccount, Projects: []string{"x", "y"}, Shared: map[string]string{"x": "nx", "y": "ny"}}
	if _, err := s.Add(sel, nil); err != nil {
		t.Fatal(err)
	}
	res := &fakeRes{ns: map[string]string{"x": "nx", "y": "ny"}}
	revoked := map[string]bool{}
	CheckOnce(context.Background(), s, []events.Selector{sel}, res, revoked)
	if len(revoked) != 0 {
		t.Fatalf("revoked with access intact: %v", revoked)
	}
	// A transient error revokes nothing.
	res.err = errors.New("down")
	CheckOnce(context.Background(), s, []events.Selector{sel}, res, revoked)
	if len(revoked) != 0 {
		t.Fatalf("revoked on a transient error: %v", revoked)
	}
	res.err = nil
	res.set("x", "")
	res.set("y", "other") // namespace changed
	CheckOnce(context.Background(), s, []events.Selector{sel}, res, revoked)
	if !revoked["x"] || !revoked["y"] {
		t.Fatalf("revoked = %v", revoked)
	}
	for _, want := range []string{"x", "y"} {
		select {
		case e := <-s.C:
			if e.Type != events.TypeStreamRevoked || e.Subject != want {
				t.Errorf("event %s %s, want revoked %s", e.Type, e.Subject, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no stream.revoked for %s", want)
		}
	}
}

func TestRecheckStopsWithContext(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "e"})
	s := hub.Subscribe(events.Viewer{})
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		Recheck(ctx, s, func() []events.Selector { return nil }, Default{}, time.Hour)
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
