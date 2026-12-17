// Package eventstream holds what the event transports (WebSocket, SSE, MCP)
// share when they open an events.Stream: who the viewer is, how the shared
// projects of an account-scope selector are resolved, and the periodic
// recheck that revokes a project the viewer no longer may see.
package eventstream

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
)

// DefaultRecheck is how often Recheck asks the resolver again.
const DefaultRecheck = 60 * time.Second

// ErrForbidden is what Resolver.Shared returns (possibly wrapped) for a
// project the viewer may not see. Any other error is transient: the
// recheck keeps the project and asks again next time.
var ErrForbidden = errors.New("eventstream: project not accessible")

// Resolver decides who a request is and which projects it may see.
type Resolver interface {
	// Viewer is the account, project and namespace a request's events are
	// delivered to.
	Viewer(r *http.Request) (events.Viewer, error)
	// Shared checks the projects an account-scope selector names and
	// returns, for those that are shared with the viewer's account rather
	// than its own, the slug -> namespace map for Selector.Shared. A
	// project the viewer may not see yields an error wrapping ErrForbidden.
	Shared(ctx context.Context, projects []string) (map[string]string, error)
}

// Default is the resolver used when a transport is given none (and the one
// `mind-palace serve` runs with): the viewer is the project the request
// names in the X-Clued-Project header or the project query parameter (empty
// when it names none) with no account, and no project is ever shared, so an
// account-scope selector naming projects is refused as forbidden.
type Default struct{}

// Viewer implements Resolver.
func (Default) Viewer(r *http.Request) (events.Viewer, error) {
	p := strings.TrimSpace(r.Header.Get("X-Clued-Project"))
	if p == "" {
		p = strings.TrimSpace(r.URL.Query().Get("project"))
	}
	return events.Viewer{Project: p}, nil
}

// Shared implements Resolver; it refuses every project.
func (Default) Shared(_ context.Context, projects []string) (map[string]string, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	return nil, ErrForbidden
}

// ViewerFunc is a Resolver that takes its viewer from a function and shares
// no project (as Default).
type ViewerFunc func(r *http.Request) (events.Viewer, error)

// Viewer implements Resolver.
func (f ViewerFunc) Viewer(r *http.Request) (events.Viewer, error) { return f(r) }

// Shared implements Resolver.
func (ViewerFunc) Shared(ctx context.Context, projects []string) (map[string]string, error) {
	return Default{}.Shared(ctx, projects)
}

// Recheck, every d (DefaultRecheck when d <= 0) until ctx ends, asks res
// about each shared project of the selectors sels returns and calls
// s.Revoke for one the viewer no longer may see or whose namespace changed.
// A project is revoked once; a transient resolver error leaves it for the
// next round. sels is called from this goroutine only and must be safe to
// call concurrently with the caller's own use.
func Recheck(ctx context.Context, s *events.Stream, sels func() []events.Selector, res Resolver, every time.Duration) {
	if every <= 0 {
		every = DefaultRecheck
	}
	t := time.NewTicker(every)
	defer t.Stop()
	revoked := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			CheckOnce(ctx, s, sels(), res, revoked)
		}
	}
}

// CheckOnce is one round of Recheck; revoked remembers what an earlier
// round already revoked.
func CheckOnce(ctx context.Context, s *events.Stream, sels []events.Selector, res Resolver, revoked map[string]bool) {
	held := map[string]string{}
	for _, sel := range sels {
		for p, ns := range sel.Shared {
			if !revoked[p] {
				held[p] = ns
			}
		}
	}
	for _, p := range slices.Sorted(maps.Keys(held)) {
		if ctx.Err() != nil {
			return
		}
		got, err := res.Shared(ctx, []string{p})
		switch {
		case err == nil && got[p] == held[p]:
		case err == nil || errors.Is(err, ErrForbidden):
			revoked[p] = true
			s.Revoke(p)
		}
	}
}
