package events

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Scopes of a selector.
const (
	// ScopeProject (the default) sees the viewer's own project.
	ScopeProject = "project"
	// ScopeAccount sees every project of the viewer's account, narrowed by
	// Selector.Projects, plus the shared projects in Selector.Shared.
	ScopeAccount = "account"
)

// ErrInvalidSelector wraps every error Selector.Validate returns.
var ErrInvalidSelector = errors.New("events: invalid selector")

// Viewer is who a stream delivers to: the account of its token, the project
// and the namespace of the request that opened it.
type Viewer struct {
	Account   string
	Project   string
	Namespace string
}

// Selector is one topic subscription on a stream.
type Selector struct {
	// Topics lists topics by name; "*" means every topic except the
	// high-volume ones, which are delivered only when named.
	Topics []string `json:"topics"`
	// Types narrows by type: exact, or a prefix ending in one trailing "*".
	Types []string `json:"types,omitempty"`
	// Subjects narrows by subject.
	Subjects []string `json:"subjects,omitempty"`
	// Projects narrows account scope to these project slugs.
	Projects []string `json:"projects,omitempty"`
	// Scope is ScopeProject ("" too) or ScopeAccount.
	Scope string `json:"scope,omitempty"`
	// Shared maps a project slug to its namespace: the shared projects this
	// selector may see in account scope. The transport fills it from
	// Projects after its access checks; it never comes from a client.
	Shared map[string]string `json:"-"`
	// Allowed, when not nil, is the projects the viewer's token may see:
	// an event of a project store (routed with a namespace), the account's
	// own or shared, is delivered only for a project in it. Nil means every
	// project (a "*" token, or a transport with no tokens). The transport
	// fills it from the principal (eventstream.Authorize) and narrows it
	// with Stream.Restrict; it never comes from a client. Session-derived
	// events carry no namespace and are not affected.
	Allowed map[string]bool `json:"-"`
}

// Validate checks the selector's syntax and names.
func (s Selector) Validate() error {
	if len(s.Topics) == 0 {
		return fmt.Errorf("%w: no topics", ErrInvalidSelector)
	}
	known := Topics()
	for _, t := range s.Topics {
		if t != "*" && !slices.Contains(known, t) {
			return fmt.Errorf("%w: unknown topic %q", ErrInvalidSelector, t)
		}
	}
	switch s.Scope {
	case "", ScopeProject, ScopeAccount:
	default:
		return fmt.Errorf("%w: unknown scope %q", ErrInvalidSelector, s.Scope)
	}
	for _, typ := range s.Types {
		if typ == "" {
			return fmt.Errorf("%w: empty type", ErrInvalidSelector)
		}
		if i := strings.IndexByte(typ, '*'); i >= 0 && i != len(typ)-1 {
			return fmt.Errorf("%w: type %q: \"*\" is allowed only at the end", ErrInvalidSelector, typ)
		}
	}
	if slices.Contains(s.Subjects, "") {
		return fmt.Errorf("%w: empty subject", ErrInvalidSelector)
	}
	if slices.Contains(s.Projects, "") {
		return fmt.Errorf("%w: empty project", ErrInvalidSelector)
	}
	return nil
}

// clone copies the selector's slices and map, so a caller that changes its
// own after Stream.Add cannot race with the hub.
func (s Selector) clone() Selector {
	s.Topics = slices.Clone(s.Topics)
	s.Types = slices.Clone(s.Types)
	s.Subjects = slices.Clone(s.Subjects)
	s.Projects = slices.Clone(s.Projects)
	s.Shared = maps.Clone(s.Shared)
	s.Allowed = maps.Clone(s.Allowed)
	return s
}

// matches reports whether the selector's topics, types and subjects take e;
// highVolume is the catalogue's flag for e's type.
func (s Selector) matches(e *CloudEvent, highVolume bool) bool {
	topic := false
	for _, t := range s.Topics {
		if t == e.Topic || (t == "*" && !highVolume) {
			topic = true
			break
		}
	}
	if !topic {
		return false
	}
	if len(s.Types) > 0 && !slices.ContainsFunc(s.Types, func(t string) bool {
		if p, ok := strings.CutSuffix(t, "*"); ok {
			return strings.HasPrefix(e.Type, p)
		}
		return t == e.Type
	}) {
		return false
	}
	return len(s.Subjects) == 0 || slices.Contains(s.Subjects, e.Subject)
}

// visible decides whether a viewer may receive an event routed by r through
// the selector sel. Account-routed events go only to their account; in
// project scope a namespaced event must be in the viewer's namespace and
// any other in the viewer's project; in account scope an account's own
// events come from every project (narrowed by Projects) and shared events
// only from the projects the transport resolved into Shared: any slug
// Shared maps to the event's namespace takes it, since one namespace may
// serve several slugs and the event names only one of them. In both
// scopes an event of a project store (a namespace) is visible only for a
// project in Allowed, when the selector has one (allowedIn).
func visible(r Route, sel Selector, v Viewer, singleTenant bool) bool {
	if r.Namespace != "" && sel.Allowed != nil && !allowedIn(r, sel, v) {
		return false
	}
	if r.Account != "" {
		if r.Account != v.Account {
			return false
		}
		if sel.Scope == ScopeAccount {
			return len(sel.Projects) == 0 || slices.Contains(sel.Projects, r.Project)
		}
		if r.Namespace != "" {
			return r.Namespace == v.Namespace
		}
		return r.Project == v.Project
	}
	if r.Namespace == "" {
		return singleTenant // only `serve`; refused at Publish otherwise
	}
	if sel.Scope == ScopeAccount {
		for _, ns := range sel.Shared {
			if ns == r.Namespace {
				return true
			}
		}
		return false
	}
	return r.Namespace == v.Namespace
}

// allowedIn reports whether the namespace of r is reached through a
// project in sel.Allowed: the event's own slug, the viewer's project when
// r is in the viewer's namespace, or a slug Shared maps to it (one
// namespace may serve several slugs, and the event names only one).
func allowedIn(r Route, sel Selector, v Viewer) bool {
	if sel.Allowed[r.Project] {
		return true
	}
	if r.Namespace == v.Namespace && sel.Allowed[v.Project] {
		return true
	}
	for slug, ns := range sel.Shared {
		if ns == r.Namespace && sel.Allowed[slug] {
			return true
		}
	}
	return false
}
