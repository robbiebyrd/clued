package eventstream

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

// Verdict is what one look at a request's token found (Follower.Check).
type Verdict int

const (
	// Live: the token is present and still opens the request's project,
	// under the namespace the Follower started with.
	Live Verdict = iota
	// Gone: the token was revoked, expired or deleted.
	Gone
	// Refused: the token no longer may open the request's project (its
	// viewer is refused with ErrForbidden), or the project's namespace is
	// no longer the one the Follower started with.
	Refused
	// Failed: the viewer could not be resolved for another reason (a
	// transient failure, such as a namespace lookup that erred).
	Failed
)

// Follower looks again at the token behind one request bound to one
// project: a legacy event stream (the WebSocket's legacy subscribe, the
// legacy SSE stream, GET /mcp, a legacy MCP watch call) or a WebSocket's
// service operations. It reuses the R40 refresh (Refresher: the clued
// server's resolver over auth.Checker) and asks the resolver for the
// request's viewer as the refreshed principal. It is safe for concurrent
// use.
type Follower struct {
	r  *http.Request
	rf Refresher
	vr Resolver

	mu    sync.Mutex
	ns    string // the namespace the Follower started with
	known bool   // ns is set
}

// NewFollower returns the Follower of r, or nil when res is not a
// Refresher (nil, Default, ViewerFunc: `mind-palace serve`, which has no
// tokens; nothing is rechecked there). It resolves r's viewer at once, so
// the starting namespace is the one of now, not of a later first round
// (when that fails, the first Check that resolves it sets it). Every
// lookup runs on r's context: give it the stream's.
func NewFollower(r *http.Request, res Resolver) *Follower {
	rf, ok := res.(Refresher)
	if !ok {
		return nil
	}
	f := &Follower{r: r, rf: rf, vr: res}
	if v, err := res.Viewer(r); err == nil {
		f.ns, f.known = v.Namespace, true
	}
	return f
}

// Check is one look at the token: its verdict and r's context carrying the
// principal as the token stands now (nil only when Gone), so a caller
// refused for r's project can still act as the refreshed principal on
// others (a topic subscription authorizes its projects itself).
func (f *Follower) Check() (context.Context, Verdict) {
	next, alive := f.rf.Refresh(f.r.Context())
	if !alive {
		return nil, Gone
	}
	v, err := f.vr.Viewer(f.r.WithContext(next))
	switch {
	case errors.Is(err, ErrForbidden):
		return next, Refused
	case err != nil:
		return next, Failed
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.known {
		f.ns, f.known = v.Namespace, true
	}
	if v.Namespace != f.ns {
		return next, Refused
	}
	return next, Live
}

// Run is the recheck of a legacy stream: every `every` (DefaultRecheck
// when <= 0) until ctx ends it runs Check, and calls end once and returns
// on Gone or Refused, or on Failed MaxFailedRounds rounds in a row (as
// CheckOnce tolerates a transient failure). It never calls end once ctx
// has ended. It blocks; a nil Follower returns at once.
func (f *Follower) Run(ctx context.Context, every time.Duration, end func()) {
	if f == nil {
		return
	}
	if every <= 0 {
		every = DefaultRecheck
	}
	t := time.NewTicker(every)
	defer t.Stop()
	fails := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		_, verdict := f.Check()
		if ctx.Err() != nil {
			return
		}
		switch verdict {
		case Live:
			fails = 0
			continue
		case Failed:
			if fails++; fails < MaxFailedRounds {
				continue
			}
		}
		end()
		return
	}
}

// Follow starts the recheck of a legacy stream bound to r's project: it
// makes the Follower of r on ctx (NewFollower(r.WithContext(ctx), res), so
// the starting namespace is resolved before Follow returns and every
// lookup ends with the stream) and runs it in its own goroutine until ctx
// ends: a token that is gone, no longer allowed r's project, or whose
// project moved to another namespace calls end. ctx must carry r's
// principal (derive it from r.Context()). Without a Refresher it does
// nothing.
func Follow(ctx context.Context, r *http.Request, res Resolver, every time.Duration, end func()) {
	f := NewFollower(r.WithContext(ctx), res)
	if f == nil {
		return
	}
	go f.Run(ctx, every, end)
}
