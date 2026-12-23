package eventstream

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
)

// round is what one Viewer call of gatedRes answers.
type round struct {
	ns  string
	err error
}

// gatedRes is a Refresher whose every Viewer call waits for the test to
// hand it a round, so the test steps Follower.Run round by round.
type gatedRes struct {
	gone   atomic.Bool
	rounds chan round
}

func newGatedRes() *gatedRes { return &gatedRes{rounds: make(chan round)} }

func (g *gatedRes) Refresh(ctx context.Context) (context.Context, bool) {
	return ctx, !g.gone.Load()
}

func (g *gatedRes) Viewer(r *http.Request) (events.Viewer, error) {
	select {
	case rd := <-g.rounds:
		if rd.err != nil {
			return events.Viewer{}, rd.err
		}
		return events.Viewer{Account: "a", Project: "p1", Namespace: rd.ns}, nil
	case <-r.Context().Done():
		return events.Viewer{}, r.Context().Err()
	}
}

func (g *gatedRes) Shared(context.Context, []string) (map[string]string, error) { return nil, nil }

// step hands Viewer its next round; it fails when Run no longer asks.
func (g *gatedRes) step(t *testing.T, rd round) {
	t.Helper()
	select {
	case g.rounds <- rd:
	case <-time.After(5 * time.Second):
		t.Fatal("Run asked for no further round")
	}
}

func principalRequest(ctx context.Context) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/ws", nil)
	return r.WithContext(auth.WithPrincipal(ctx, auth.Principal{Name: "n", AccountID: "a", Projects: []string{"p1"}}))
}

// follow starts Follow on res every millisecond (its baseline viewer is
// answered first with namespace k1) and returns a channel closed when end
// is called.
func follow(ctx context.Context, t *testing.T, res *gatedRes) chan struct{} {
	t.Helper()
	ended := make(chan struct{})
	started := make(chan struct{})
	go func() {
		defer close(started)
		r := principalRequest(ctx)
		Follow(r.Context(), r, res, time.Millisecond, func() { close(ended) })
	}()
	res.step(t, round{ns: "k1"}) // the baseline, taken synchronously
	<-started
	return ended
}

func wantEnded(t *testing.T, ended chan struct{}) {
	t.Helper()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("end was not called")
	}
}

func wantOpen(t *testing.T, ended chan struct{}) {
	t.Helper()
	select {
	case <-ended:
		t.Fatal("end was called")
	default:
	}
}

func TestFollowEndsWhenTheTokenIsGone(t *testing.T) {
	res := newGatedRes()
	ended := follow(t.Context(), t, res)
	res.step(t, round{ns: "k1"})
	res.step(t, round{ns: "k1"})
	wantOpen(t, ended)
	res.gone.Store(true)
	select {
	case res.rounds <- round{ns: "k1"}: // a round that began before the token went
	case <-ended:
	}
	wantEnded(t, ended)
}

func TestFollowEndsWhenTheProjectIsRefused(t *testing.T) {
	res := newGatedRes()
	ended := follow(t.Context(), t, res)
	res.step(t, round{ns: "k1"})
	res.step(t, round{err: ErrForbidden})
	wantEnded(t, ended)
}

func TestFollowEndsWhenTheNamespaceMoves(t *testing.T) {
	res := newGatedRes()
	ended := follow(t.Context(), t, res)
	res.step(t, round{ns: "k1"})
	res.step(t, round{ns: "k2"})
	wantEnded(t, ended)
}

// The baseline is the namespace when Follow is called, not of its first
// round: a project that moved before the first round ends the stream.
func TestFollowBaselineIsTakenAtStart(t *testing.T) {
	res := newGatedRes()
	ended := follow(t.Context(), t, res) // baseline k1
	res.step(t, round{ns: "k2"})
	wantEnded(t, ended)
}

func TestFollowToleratesTransientErrors(t *testing.T) {
	res := newGatedRes()
	ended := follow(t.Context(), t, res)
	down := errors.New("store down")
	// MaxFailedRounds-1 failed rounds, then a good one: the stream stays
	// (the next round being asked for shows Run went on).
	for range MaxFailedRounds - 1 {
		res.step(t, round{err: down})
	}
	res.step(t, round{ns: "k1"})
	res.step(t, round{ns: "k1"})
	wantOpen(t, ended)
	// MaxFailedRounds failed rounds in a row end it.
	for range MaxFailedRounds {
		res.step(t, round{err: down})
	}
	wantEnded(t, ended)
}

func TestFollowStopsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	res := newGatedRes()
	ended := follow(ctx, t, res)
	res.step(t, round{ns: "k1"})
	cancel()
	// Run's next Viewer call (if any) ends with the context; end is never
	// called for a stream whose context ended.
	time.Sleep(20 * time.Millisecond)
	wantOpen(t, ended)
}

// Without a Refresher (mind-palace serve: no tokens) there is no Follower,
// and Follow returns at once and never ends the stream.
func TestFollowWithoutRefresherDoesNothing(t *testing.T) {
	for _, res := range []Resolver{nil, Default{}, ViewerFunc(func(*http.Request) (events.Viewer, error) { return events.Viewer{}, nil })} {
		r := principalRequest(t.Context())
		if f := NewFollower(r, res); f != nil {
			t.Errorf("%T has a Follower", res)
		}
		called := make(chan struct{})
		Follow(r.Context(), r, res, time.Millisecond, func() { close(called) })
		time.Sleep(10 * time.Millisecond)
		wantOpen(t, called)
	}
}

// Check is one look: Live with the refreshed principal, Gone, Refused or
// Failed.
func TestFollowerCheck(t *testing.T) {
	res := newGatedRes()
	r := principalRequest(t.Context())
	made := make(chan *Follower)
	go func() { made <- NewFollower(r, res) }()
	res.step(t, round{ns: "k1"})
	f := <-made
	type got struct {
		ctx context.Context
		v   Verdict
	}
	check := func(rd round) got {
		out := make(chan got)
		go func() {
			ctx, v := f.Check()
			out <- got{ctx, v}
		}()
		res.step(t, rd)
		return <-out
	}
	if g := check(round{ns: "k1"}); g.v != Live {
		t.Errorf("live: %v", g.v)
	} else if p, ok := auth.FromContext(g.ctx); !ok || p.Name != "n" {
		t.Errorf("live principal %+v %v", p, ok)
	}
	// Refused and Failed still carry the refreshed principal (a caller may
	// act as it on other projects); Gone carries none.
	for _, c := range []struct {
		name string
		rd   round
		want Verdict
	}{
		{"forbidden", round{err: ErrForbidden}, Refused},
		{"moved", round{ns: "k2"}, Refused},
		{"transient", round{err: errors.New("x")}, Failed},
	} {
		g := check(c.rd)
		if g.v != c.want {
			t.Errorf("%s: %v, want %v", c.name, g.v, c.want)
		}
		if g.ctx == nil {
			t.Errorf("%s: no refreshed context", c.name)
		} else if p, ok := auth.FromContext(g.ctx); !ok || p.Name != "n" {
			t.Errorf("%s principal %+v %v", c.name, p, ok)
		}
	}
	res.gone.Store(true)
	if ctx, v := f.Check(); v != Gone || ctx != nil {
		t.Errorf("gone: %v %v", v, ctx)
	}
}
