package eventstream

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Follow is the token recheck of a legacy stream: the WebSocket's legacy
// subscribe, the legacy SSE stream (GET /api/v1/events without topic
// parameters) and a legacy MCP watch call. Those read one project's palace
// bus, so there is no events.Stream for Recheck to narrow: the stream
// either stays or ends.
//
// When res is a Refresher (the clued server's resolver, over auth.Checker)
// Follow, every `every` (DefaultRecheck when <= 0) until ctx ends,
// refreshes the principal on r's context as Recheck does and asks res for
// r's viewer as that principal. It calls end once and returns when the
// token is gone, when the viewer is refused (an error wrapping
// ErrForbidden: the token no longer may see r's project), when the
// viewer's namespace is no longer the one the stream started with, or
// when the viewer failed with any other error MaxFailedRounds rounds in a
// row (as CheckOnce tolerates a transient failure). Without a Refresher
// (res nil, Default, ViewerFunc: `mind-palace serve`, which has no tokens)
// it returns at once and never calls end. The caller runs it in its own
// goroutine for the life of the stream.
func Follow(ctx context.Context, r *http.Request, res Resolver, every time.Duration, end func()) {
	rf, ok := res.(Refresher)
	if !ok {
		return
	}
	if every <= 0 {
		every = DefaultRecheck
	}
	// The namespace the stream was opened on (the palace's key): the
	// viewer now, before the first round.
	var ns string
	known := false
	if v, err := res.Viewer(r); err == nil {
		ns, known = v.Namespace, true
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
		next, alive := rf.Refresh(r.Context())
		if ctx.Err() != nil {
			return
		}
		if !alive {
			end()
			return
		}
		v, err := res.Viewer(r.WithContext(next))
		if ctx.Err() != nil {
			return
		}
		switch {
		case err == nil && (!known || v.Namespace == ns):
			ns, known, fails = v.Namespace, true, 0
			continue
		case err != nil && !errors.Is(err, ErrForbidden):
			if fails++; fails < MaxFailedRounds {
				continue
			}
		}
		end()
		return
	}
}
