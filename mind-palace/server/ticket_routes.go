package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream"
	"github.com/robbiebyrd/clued/mind-palace/server/httpapi"
	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/server/tickets"
)

// TicketQuery is the query parameter that carries an event ticket on GET
// PathWS and GET pathEvents.
const TicketQuery = "ticket"

// pathEvents is the service API's SSE stream.
const pathEvents = httpapi.Prefix + "/events"

// ticketCORSHeaders are the request headers a page may send to the ticket route.
const ticketCORSHeaders = "Authorization, X-Clued-Project, Content-Type"

// ticketPreflight answers the CORS preflight of tickets.Path: any origin,
// POST, the bearer and project headers; never credentials.
func ticketPreflight(w http.ResponseWriter, _ *http.Request) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	h.Set("Access-Control-Allow-Headers", ticketCORSHeaders)
	h.Set("Access-Control-Max-Age", "600")
	w.WriteHeader(http.StatusNoContent)
}

// anyOrigin lets any origin read next's answer (its failures included, so
// a page sees a 401 or 403 rather than a CORS error). It never allows
// credentials: the bearer header is not an ambient credential.
func anyOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		next.ServeHTTP(w, r)
	})
}

// mintTicket answers POST tickets.Path behind auth.Middleware: a ticket
// for the principal and the project the request names (RequestProject),
// checked as a palace would be (slug, token projects, NamespaceCtx) without
// opening its store. The result is {ticket, expires_at, project}; 429
// rate_limited past the store's caps. The ticket is never logged.
func (c *Clued) mintTicket() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := auth.FromContext(r.Context())
		if !ok {
			auth.Unauthorized(w, "missing Authorization header")
			return
		}
		project := RequestProject(r)
		t, expires, err := c.MintTicket(r.Context(), p, project)
		var se *httpapi.StatusError
		switch {
		case errors.As(err, &se):
			httpapi.WriteError(w, se.Status, se.Kind, se.Message)
			return
		case errors.Is(err, tickets.ErrFull):
			httpapi.WriteError(w, http.StatusTooManyRequests, "rate_limited", err.Error())
			return
		case err != nil:
			httpapi.WriteError(w, http.StatusInternalServerError, "internal", "could not mint a ticket")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		httpapi.WriteResult(w, http.StatusOK, map[string]any{
			"ticket": t, "expires_at": expires.UTC(), "project": project,
		})
	})
}

// MintTicket mints an event ticket for p and project, checked as a palace
// would be (slug, token projects, NamespaceCtx) without opening its store:
// what POST tickets.Path does for a bearer request, for a host that
// authenticates its own users otherwise (Clued Cloud's web app mints for
// its signed-in user and hands the ticket to its page). A refusal is a
// *httpapi.StatusError; tickets.ErrFull past the store's caps. The ticket
// is never logged.
func (c *Clued) MintTicket(ctx context.Context, p auth.Principal, project string) (string, time.Time, error) {
	var err error
	if project == "" {
		err = ErrMissingProject
	} else {
		_, err = c.projectKey(ctx, p, project)
	}
	if err != nil {
		return "", time.Time{}, mapResolveError(err)
	}
	return c.tickets.Mint(p, project)
}

// ticketGate routes GET PathWS and GET pathEvents that carry a ticket
// query parameter: a live ticket serves the request through ticketed with
// the ticket's principal, the auth.WithTicket mark and the ticket's project
// as the ProjectHeader (whatever header or ?project= the request sent);
// any other ticket is 401. The ticket and project parameters are removed
// before ticketed sees the request. Every other request goes to authed
// (auth.Middleware), so a ticket on any other route is no credential.
func (c *Clued) ticketGate(ticketed, authed http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != http.MethodGet || !q.Has(TicketQuery) || (r.URL.Path != PathWS && r.URL.Path != pathEvents) {
			authed.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == pathEvents {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		p, project, ok := c.tickets.Redeem(q.Get(TicketQuery))
		if !ok {
			auth.Unauthorized(w, "unknown or expired ticket")
			return
		}
		q.Del(TicketQuery)
		q.Del(ProjectQuery)
		ctx := context.WithValue(auth.WithTicket(auth.WithPrincipal(r.Context(), p)), ticketProjectKey{}, project)
		r2 := r.Clone(ctx)
		r2.URL.RawQuery = q.Encode()
		r2.URL.RawPath = "" // route on the path this gate checked
		r2.Header.Del("Authorization")
		r2.Header.Set(ProjectHeader, project)
		ticketed.ServeHTTP(w, r2)
	})
}

// ticketProjectKey carries the project of the ticket a request was
// authenticated by (set by ticketGate only).
type ticketProjectKey struct{}

// ticketProject returns the project of the request's ticket; false for a
// request authenticated by a bearer header.
func ticketProject(ctx context.Context) (string, bool) {
	if !auth.Ticketed(ctx) {
		return "", false
	}
	p, ok := ctx.Value(ticketProjectKey{}).(string)
	return p, ok && p != ""
}

// eventResolver is the clued server's eventstream.Resolver for the
// WebSocket's topic mode.
type eventResolver struct{ c *Clued }

// Viewer is the principal's account, the request's project
// (RequestProject; a ticket's own) and the key that project maps to.
func (er eventResolver) Viewer(r *http.Request) (events.Viewer, error) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		return events.Viewer{}, eventstream.ErrForbidden
	}
	project := RequestProject(r)
	if tp, ok := ticketProject(r.Context()); ok {
		project = tp
	}
	ns, err := er.c.projectKey(r.Context(), p, project)
	if err != nil {
		return events.Viewer{}, accessErr(project, err)
	}
	return events.Viewer{Account: p.AccountID, Project: project, Namespace: ns}, nil
}

// Shared checks each project of an account-scope subscription the way a
// request to it is checked (slug, token projects, NamespaceCtx) and maps
// it to its key; one that fails refuses them all. A project the principal
// may not open is an error wrapping eventstream.ErrForbidden (revoked at
// once by the recheck); any other failure is transient. A request
// authenticated by a ticket may name the ticket's project only.
func (er eventResolver) Shared(ctx context.Context, projects []string) (map[string]string, error) {
	p, ok := auth.FromContext(ctx)
	if !ok || (auth.Ticketed(ctx) && !hasTicketProject(ctx)) {
		return nil, eventstream.ErrForbidden
	}
	tp, ticketed := ticketProject(ctx)
	out := make(map[string]string, len(projects))
	for _, slug := range projects {
		if ticketed && slug != tp {
			return nil, fmt.Errorf("%w: %q: the ticket is for project %q only", eventstream.ErrForbidden, slug, tp)
		}
		ns, err := er.c.projectKey(ctx, p, slug)
		if err != nil {
			return nil, accessErr(slug, err)
		}
		out[slug] = ns
	}
	return out, nil
}

// Refresh implements eventstream.Refresher: the principal on ctx as its
// token stands now (auth.Checker.Current, when the token source is one), or
// false when the token is gone. Without a Checker the principal is kept.
func (er eventResolver) Refresh(ctx context.Context) (context.Context, bool) {
	p, ok := auth.FromContext(ctx)
	if !ok {
		return ctx, false
	}
	checker, ok := er.c.opts.Tokens.(auth.Checker)
	if !ok {
		return ctx, true
	}
	cur, ok := checker.Current(p)
	if !ok {
		return ctx, false
	}
	return auth.WithPrincipal(ctx, cur), true
}

func hasTicketProject(ctx context.Context) bool {
	_, ok := ticketProject(ctx)
	return ok
}

// accessErr wraps eventstream.ErrForbidden for a refusal (a slug that is
// invalid or outside the token, NamespaceCtx's ErrProjectForbidden or a
// 4xx StatusError other than 408 and 429) and keeps any other error as a
// transient one.
func accessErr(project string, err error) error {
	if refused(err) {
		return fmt.Errorf("%w: %q", eventstream.ErrForbidden, project)
	}
	return fmt.Errorf("project %q: %w", project, err)
}

func refused(err error) bool {
	if errors.Is(err, ErrProjectForbidden) || errors.Is(err, projects.ErrInvalidProject) || errors.Is(err, ErrMissingProject) {
		return true
	}
	var se *httpapi.StatusError
	return errors.As(err, &se) && se.Status >= 400 && se.Status < 500 &&
		se.Status != http.StatusRequestTimeout && se.Status != http.StatusTooManyRequests
}
