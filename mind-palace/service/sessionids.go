package service

import (
	"context"
	"regexp"
	"slices"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/model"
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
// called on a write only, and only when the document does not list the id
// yet; it must be quick and answer VisibilityUnknown rather than fail. nil
// means VisibilityUnknown.
func WithSession(id string, visibility func(ctx context.Context, kind string) Visibility) PalaceOption {
	return func(p *Palace) {
		if sessionIDRe.MatchString(id) {
			p.session, p.visibility = id, visibility
		}
	}
}

// Session returns the session id writes are credited to ("" for none).
func (p *Palace) Session() string { return p.session }

// creditSession adds the palace's session to the document about to be
// written, unless it is there already or sessionIds leaves it out. Ids the
// document has stay whatever the setting is.
func (s *Service) creditSession(ctx context.Context, d *model.Document) {
	id := s.palace.session
	if id == "" || slices.Contains(d.FrontMatter.Sessions, id) || !s.writesSessionIDs(ctx) {
		return
	}
	d.FrontMatter.Sessions = append(d.FrontMatter.Sessions, id)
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
