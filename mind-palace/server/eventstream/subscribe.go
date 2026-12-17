package eventstream

import (
	"context"
	"fmt"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
)

// AllowedOf is the Selector.Allowed of a principal: nil when its token may
// see every project ("*"), else the set of its projects (empty, not nil,
// when it has none).
func AllowedOf(p auth.Principal) map[string]bool {
	out := map[string]bool{}
	for _, s := range p.Projects {
		if s == "*" {
			return nil
		}
		out[s] = true
	}
	return out
}

// MaxProjects caps the projects one topic subscription may name.
const MaxProjects = 32

// Check is what every transport checks of a topic subscription a client
// sent, before it asks the resolver anything: at most MaxProjects projects,
// the selector's syntax (Selector.Validate), and projects only in account
// scope (a project-scope subscription is its connection's project). An
// empty scope becomes events.ScopeProject. Its errors wrap
// events.ErrInvalidSelector.
func Check(sel *events.Selector) error {
	if len(sel.Projects) > MaxProjects {
		return fmt.Errorf("%w: at most %d projects per subscription", events.ErrInvalidSelector, MaxProjects)
	}
	if err := sel.Validate(); err != nil {
		return err
	}
	if sel.Scope == "" {
		sel.Scope = events.ScopeProject
	}
	if sel.Scope != events.ScopeAccount && len(sel.Projects) > 0 {
		return fmt.Errorf("%w: projects needs scope account", events.ErrInvalidSelector)
	}
	return nil
}

// Authorize readies a checked selector for the viewer v of the request
// whose context is ctx: a ticketed request's account scope is confined to
// the ticket's project (ConfineTicketed), the selector's Allowed is set to
// the projects of the request's principal (AllowedOf; nil without one or
// for a "*" token), then the projects an account-scope selector names are
// resolved into sel.Shared (Resolver.Shared). A refusal wraps
// ErrForbidden; any other error is the resolver's own and transient.
func Authorize(ctx context.Context, res Resolver, v events.Viewer, sel *events.Selector) error {
	if err := ConfineTicketed(ctx, v, sel); err != nil {
		return err
	}
	sel.Allowed = nil
	if p, ok := auth.FromContext(ctx); ok {
		sel.Allowed = AllowedOf(p)
	}
	if sel.Scope != events.ScopeAccount || len(sel.Projects) == 0 {
		return nil
	}
	shared, err := res.Shared(ctx, sel.Projects)
	if err != nil {
		return err
	}
	sel.Shared = shared
	return nil
}
