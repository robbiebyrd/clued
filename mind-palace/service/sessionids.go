package service

import (
	"context"
	"regexp"
	"slices"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/model"
	"github.com/robbiebyrd/clued/mind-palace/store"
)

// Visibility is who can read the repository a kind's documents are in, as
// far as its remotes tell.
type Visibility string

const (
	// VisibilityLocal: no repository, or one without a remote.
	VisibilityLocal Visibility = "local"
	// VisibilityPrivate: every remote is known to be private.
	VisibilityPrivate Visibility = "private"
	// VisibilityPublic: a remote is known not to be private.
	VisibilityPublic Visibility = "public"
	// VisibilityUnknown: a remote's visibility could not be learned.
	VisibilityUnknown Visibility = "unknown"
)

// sessionIDRe is the shape of a session id the schemas accept.
var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// WithSession credits the writes of the palace to the Claude Code session
// id: a write appends it to the document's `sessions` once, as the
// configuration's sessionIds says. An id that does not look like one (empty,
// spaces, too short) is ignored, so writes go on uncredited rather than
// failing.
//
// visibility answers for a kind's documents under sessionIds auto. It is
// called when a write starts, before the document is read (startWrite), and
// answers VisibilityUnknown rather than fail. nil means VisibilityUnknown.
func WithSession(id string, visibility func(ctx context.Context, kind string) Visibility) PalaceOption {
	return func(p *Palace) {
		if sessionIDRe.MatchString(id) {
			p.session, p.visibility = id, visibility
		}
	}
}

// Session returns the session id writes are credited to ("" for none).
func (p *Palace) Session() string { return p.session }

// creditKey is the context key of what startWrite decided: a map of kind
// name to whether the write adds the session's id to a document of it.
type creditKey struct{}

// startWrite decides whether the write that begins adds the palace's session
// to the document, and returns the context that tells creditSession. Learning
// the visibility may take seconds, so an operation calls it before it reads
// anything it writes back or takes a lock: what others write meanwhile would
// be overwritten otherwise. Within a write that has begun it decides nothing.
//
// Before the wait it looks for a hand edit of the document id ("" for none)
// and of the plans the operation links, which pushLocalEdit sends after it:
// the store then knows the version each was made on, so another member's write
// meanwhile makes it a conflict and not an old copy to replace.
//
// The error is the store's, or that of a cancelled ctx: the visibility is then
// unknown only because the operation was given up, so it ends here.
func (s *Service) startWrite(ctx context.Context, id string, plans ...model.Link) (context.Context, error) {
	if s.palace.session == "" {
		return ctx, nil
	}
	credit, _ := ctx.Value(creditKey{}).(map[string]bool)
	if _, ok := credit[s.kind.Name]; ok {
		return ctx, nil
	}
	if err := ctx.Err(); err != nil {
		return ctx, storageErr(err)
	}
	if id != "" {
		if _, err := s.localEdit(ctx, id); err != nil {
			return ctx, err
		}
	}
	for _, l := range plans {
		if !model.PlanIDRe.MatchString(l.ID) {
			continue // checkPlanLink refuses it
		}
		if _, err := s.other(kind.Plan).localEdit(ctx, l.ID); err != nil {
			return ctx, err
		}
	}
	kinds := []string{s.kind.Name}
	// Where hand edits are tracked, a write also sends those of the documents
	// it only reads (pushLocalEdit), such as a story's linked plan.
	if t, ok := s.palace.store.(interface{ Tracked() store.Store }); ok && t.Tracked() != nil {
		kinds = kind.Names()
	}
	credit = map[string]bool{}
	for _, k := range kinds {
		credit[k] = s.other(k).writesSessionIDs(ctx)
	}
	if err := ctx.Err(); err != nil {
		return ctx, storageErr(err)
	}
	return context.WithValue(ctx, creditKey{}, credit), nil
}

// creditSession adds the palace's session to the document about to be
// written, as startWrite decided, unless it is there already. Ids the
// document has stay whatever the setting is.
func (s *Service) creditSession(ctx context.Context, d *model.Document) {
	id := s.palace.session
	credit, _ := ctx.Value(creditKey{}).(map[string]bool)
	if credit[s.kind.Name] && !slices.Contains(d.FrontMatter.Sessions, id) {
		d.FrontMatter.Sessions = append(d.FrontMatter.Sessions, id)
	}
}

// writesSessionIDs is the sessionIds rule. Under auto a missing id only
// costs the panel's session filter a row, so everything but a repository
// known to be the author's or the team's own leaves it out.
func (s *Service) writesSessionIDs(ctx context.Context) bool {
	switch s.palace.cfg.SessionIDsMode() {
	case config.SessionIDsAlways:
		return true
	case config.SessionIDsAuto:
		if s.palace.visibility == nil {
			return false
		}
		v := s.palace.visibility(ctx, s.kind.Name)
		return v == VisibilityLocal || v == VisibilityPrivate
	}
	return false
}
