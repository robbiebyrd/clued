// Package eventstream holds what the event transports (WebSocket, SSE, MCP)
// share when they open an events.Stream: who the viewer is, how the shared
// projects of an account-scope selector are resolved, and the periodic
// recheck that revokes a project the viewer no longer may see.
package eventstream

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
)

// DefaultRecheck is how often Recheck asks the resolver again.
const DefaultRecheck = 60 * time.Second

// ErrForbidden is what Resolver.Shared returns (possibly wrapped) for a
// project the viewer may not see. Any other error is transient: the
// recheck keeps the project for up to MaxFailedRounds consecutive
// failed rounds, then revokes it.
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
	// Any other error is transient: Recheck tolerates MaxFailedRounds
	// consecutive failed rounds for a project and then revokes it.
	Shared(ctx context.Context, projects []string) (map[string]string, error)
}

// Refresher is a Resolver that can look again at the principal behind a
// stream (the clued server's, through auth.Checker). Refresh returns ctx
// with the principal as its token stands now, or false when the token is
// gone (revoked, expired or deleted); Recheck then ends the stream.
type Refresher interface {
	Refresh(ctx context.Context) (context.Context, bool)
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

// ConfineTicketed confines an account-scope selector of a request
// authenticated by an event ticket (auth.Ticketed(ctx)) to the viewer's
// project, the ticket's own: Projects naming any other project is an error
// wrapping ErrForbidden, and no Projects becomes exactly that project, so
// the selector sees the account's own and the shared events of it alone.
// Other requests and project scope are left as they are. A transport calls
// it before Resolver.Shared.
func ConfineTicketed(ctx context.Context, v events.Viewer, sel *events.Selector) error {
	if !auth.Ticketed(ctx) || sel.Scope != events.ScopeAccount {
		return nil
	}
	if v.Project == "" {
		return fmt.Errorf("%w: a ticketed connection has no project", ErrForbidden)
	}
	for _, p := range sel.Projects {
		if p != v.Project {
			return fmt.Errorf("%w: %q: the ticket is for project %q only", ErrForbidden, p, v.Project)
		}
	}
	sel.Projects = []string{v.Project}
	return nil
}

// MaxFailedRounds is how many consecutive rounds in which the resolver
// fails (with an error other than ErrForbidden) for a project Recheck
// tolerates; the next failure revokes it. A successful round resets the count.
const MaxFailedRounds = 3

// Recheck, every d (DefaultRecheck when d <= 0) until ctx ends, first
// refreshes the stream's principal when res is a Refresher: a token that is
// gone ends the stream (s.Close: the transport ends as when the hub closes
// it), and the projects of a token that lost some are taken from the
// stream (Stream.Restrict, with stream.revoked for each). It then asks res,
// as the refreshed principal, about each shared project the stream's
// selectors still hold (read from the hub with Stream.Shared) and calls
// s.Revoke for one the viewer no longer may see, whose namespace differs
// from what any selector holds, or for which the resolver failed
// MaxFailedRounds rounds in a row. Revoke is per project. Stream.Revoke
// does nothing when no selector holds the project any more, so a project
// already revoked costs nothing, and one granted and subscribed again is
// checked afresh. Transports run it for every topic stream.
func Recheck(ctx context.Context, s *events.Stream, res Resolver, every time.Duration) {
	if every <= 0 {
		every = DefaultRecheck
	}
	t := time.NewTicker(every)
	defer t.Stop()
	fails := map[string]int{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			rctx := ctx
			if rf, ok := res.(Refresher); ok {
				next, alive := rf.Refresh(ctx)
				if ctx.Err() != nil {
					return
				}
				if !alive {
					s.Close()
					return
				}
				rctx = next
				if p, ok := auth.FromContext(next); ok {
					s.Restrict(AllowedOf(p))
				}
			}
			CheckOnce(rctx, s, res, fails)
		}
	}
}

// CheckOnce is one round of Recheck; fails counts the consecutive failed
// rounds per project across rounds.
func CheckOnce(ctx context.Context, s *events.Stream, res Resolver, fails map[string]int) {
	held := map[string]map[string]bool{} // project -> namespaces held by some selector
	for _, shared := range s.Shared() {
		for p, ns := range shared {
			if held[p] == nil {
				held[p] = map[string]bool{}
			}
			held[p][ns] = true
		}
	}
	for p := range fails {
		if _, ok := held[p]; !ok {
			delete(fails, p)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(held)) {
		if ctx.Err() != nil {
			return
		}
		got, err := res.Shared(ctx, []string{p})
		switch {
		case err == nil && len(held[p]) == 1 && held[p][got[p]]:
			delete(fails, p)
		case err == nil || errors.Is(err, ErrForbidden):
			delete(fails, p)
			s.Revoke(p)
		default:
			fails[p]++
			if fails[p] >= MaxFailedRounds {
				delete(fails, p)
				s.Revoke(p)
			}
		}
	}
}
