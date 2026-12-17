package eventstream

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
)

// followRes is a Refresher whose token and viewer the test changes while
// Follow runs.
type followRes struct {
	mu      sync.Mutex
	gone    bool   // Refresh: the token is gone
	ns      string // Viewer's namespace
	err     error  // Viewer's error
	viewers int    // Viewer calls
}

func (f *followRes) Refresh(ctx context.Context) (context.Context, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return ctx, !f.gone
}

func (f *followRes) Viewer(*http.Request) (events.Viewer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.viewers++
	if f.err != nil {
		return events.Viewer{}, f.err
	}
	return events.Viewer{Account: "a", Project: "p1", Namespace: f.ns}, nil
}

func (f *followRes) Shared(context.Context, []string) (map[string]string, error) { return nil, nil }

func (f *followRes) set(fn func(*followRes)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *followRes) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.viewers
}

// follow runs Follow every 5ms and returns a channel closed when it called
// end, plus one closed when Follow returned.
func follow(t *testing.T, ctx context.Context, res Resolver) (ended, returned chan struct{}) {
	t.Helper()
	ended, returned = make(chan struct{}), make(chan struct{})
	var once sync.Once
	r := httptest.NewRequest(http.MethodGet, "/ws", nil)
	r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Name: "n", AccountID: "a", Projects: []string{"p1"}}))
	go func() {
		defer close(returned)
		Follow(ctx, r, res, 5*time.Millisecond, func() { once.Do(func() { close(ended) }) })
	}()
	return ended, returned
}

func waitClosed(t *testing.T, c chan struct{}, what string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not happen", what)
	}
}

func TestFollowEndsWhenTheTokenIsGone(t *testing.T) {
	res := &followRes{ns: "k1"}
	ended, returned := follow(t, t.Context(), res)
	time.Sleep(30 * time.Millisecond) // a few rounds with a live token
	select {
	case <-ended:
		t.Fatal("ended with a live token")
	default:
	}
	res.set(func(f *followRes) { f.gone = true })
	waitClosed(t, ended, "end")
	waitClosed(t, returned, "Follow's return")
}

func TestFollowEndsWhenTheProjectIsRefused(t *testing.T) {
	res := &followRes{ns: "k1"}
	ended, returned := follow(t, t.Context(), res)
	time.Sleep(20 * time.Millisecond)
	res.set(func(f *followRes) { f.err = ErrForbidden })
	waitClosed(t, ended, "end")
	waitClosed(t, returned, "Follow's return")
}

func TestFollowEndsWhenTheNamespaceMoves(t *testing.T) {
	res := &followRes{ns: "k1"}
	ended, _ := follow(t, t.Context(), res)
	time.Sleep(20 * time.Millisecond)
	res.set(func(f *followRes) { f.ns = "k2" })
	waitClosed(t, ended, "end")
}

func TestFollowToleratesTransientErrors(t *testing.T) {
	res := &followRes{ns: "k1"}
	ended, _ := follow(t, t.Context(), res)
	time.Sleep(20 * time.Millisecond)
	// Fewer failed rounds than the bound, then a good one: the stream stays.
	res.set(func(f *followRes) { f.err = errors.New("store down"); f.viewers = 0 })
	for res.calls() < MaxFailedRounds-1 {
		time.Sleep(time.Millisecond)
	}
	res.set(func(f *followRes) { f.err = nil })
	time.Sleep(30 * time.Millisecond)
	select {
	case <-ended:
		t.Fatal("ended within the bound of transient failures")
	default:
	}
	// MaxFailedRounds failed rounds in a row end it.
	res.set(func(f *followRes) { f.err = errors.New("store down") })
	waitClosed(t, ended, "end")
}

func TestFollowStopsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	res := &followRes{ns: "k1"}
	ended, returned := follow(t, ctx, res)
	cancel()
	waitClosed(t, returned, "Follow's return")
	select {
	case <-ended:
		t.Fatal("end called for a context that ended")
	default:
	}
}

// Without a Refresher (mind-palace serve: no tokens) Follow returns at once
// and never ends the stream.
func TestFollowWithoutRefresherDoesNothing(t *testing.T) {
	for _, res := range []Resolver{nil, Default{}, ViewerFunc(func(*http.Request) (events.Viewer, error) { return events.Viewer{}, nil })} {
		ended, returned := follow(t, t.Context(), res)
		waitClosed(t, returned, "Follow's return")
		select {
		case <-ended:
			t.Fatalf("%T ended the stream", res)
		default:
		}
	}
}
