package query

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// masks is what masks the account's sessions in the store, nil for none. The
// links of a session go by it. A call asks for it once, however many sessions
// it reads.
func (s *Service) masks(ctx context.Context) *redact.Redactor {
	return redact.For(ctx, s.Store, s.AccountID)
}

// withLinks puts the session's links (links.Of) in the place of the fields
// they are stored in; a session without any has no "links".
func withLinks(masks *redact.Redactor, d session.Doc) {
	found := links.Of(masks, d)
	delete(d, session.LinksField)
	delete(d, session.UserLinksField)
	if len(found) > 0 {
		d["links"] = found
	}
}

// LinkRef names a link to add: a web address, a ticket key or owner/repo#7.
type LinkRef struct {
	Ref   string `json:"ref"`
	Kind  string `json:"kind,omitempty"`
	Title string `json:"title,omitempty"`
}

// SessionLinksArgs reads a session's links and changes them first. Remove
// holds refs as LinkRef.Ref, or the ID or URL of a link the session has.
type SessionLinksArgs struct {
	SessionID string    `json:"session_id,omitempty"`
	Add       []LinkRef `json:"add,omitempty"`
	Remove    []string  `json:"remove,omitempty"`
}

// SessionLinks is the answer of Links.
type SessionLinks struct {
	SessionID string       `json:"session_id"`
	Links     []links.Link `json:"links"`
}

// maxLinkChanges is the most links one call may add and remove together.
const maxLinkChanges = 50

// Links adds and removes links of a session and returns those it then has.
// One bad ref changes nothing.
func (s *Service) Links(ctx context.Context, args SessionLinksArgs) (SessionLinks, error) {
	var none SessionLinks
	if args.SessionID == "" {
		return none, errors.New("session_id is required")
	}
	stored, err := s.Store.GetSession(ctx, s.AccountID, args.SessionID)
	if err != nil {
		return none, fmt.Errorf("session %s: %w", args.SessionID, err)
	}
	if len(args.Add)+len(args.Remove) > maxLinkChanges {
		return none, fmt.Errorf("at most %d links at once", maxLinkChanges)
	}
	now, masks := s.now(), s.masks(ctx)
	changes, added := session.Doc{}, []links.Link{}
	change := func(fields session.Doc) {
		users, _ := fields[session.UserLinksField].(session.Doc)
		for key, v := range users {
			changes[key] = v
		}
	}
	have := links.Of(masks, stored)
	for _, ref := range args.Remove {
		l, err := linkNamed(masks, have, ref)
		if err != nil {
			return none, err
		}
		change(links.Removal(l, now))
	}
	for _, a := range args.Add {
		l, err := links.ParseMasked(masks, a.Ref, a.Kind, a.Title)
		if err != nil {
			return none, err
		}
		added = append(added, l)
	}
	change(links.Fields(added, now))
	if len(changes) == 0 {
		return SessionLinks{SessionID: args.SessionID, Links: have}, nil
	}
	if err := s.Store.SetSessionMeta(ctx, s.AccountID, args.SessionID, session.Doc{session.UserLinksField: changes}); err != nil {
		return none, err
	}
	if stored, err = s.Store.GetSession(ctx, s.AccountID, args.SessionID); err != nil {
		return none, fmt.Errorf("session %s: %w", args.SessionID, err)
	}
	// A store that keeps metadata only drops the links without an error. One
	// whose masking is not known here can store them under other keys.
	if len(added) > 0 && !links.AddedAt(stored, now) {
		return none, errors.New("the links were not stored: this session's capture keeps metadata only, excludes its folder or masks what names them")
	}
	return SessionLinks{SessionID: args.SessionID, Links: links.Of(masks, stored)}, nil
}

// linkNamed is the link of have that ref names, by its ID or URL or as
// links.ParseMasked reads it.
func linkNamed(r *redact.Redactor, have []links.Link, ref string) (links.Link, error) {
	ref = strings.TrimSpace(ref)
	parsed, err := links.ParseMasked(r, ref, "", "")
	for _, l := range have {
		if ref != "" && (strings.EqualFold(l.ID, ref) || l.URL == ref) || err == nil && (l.Key() == parsed.Key() || l.URL != "" && l.URL == parsed.URL) {
			return l, nil
		}
	}
	return links.Link{}, fmt.Errorf("the session has no link %q", ref)
}

// WorkLinksArgs selects the sessions of a piece of work: those of Branch in
// the repository GitOrigin, in any worktree, and Self. Without a branch of its
// own (Branch empty) it is Self and the newest other session of Dir.
type WorkLinksArgs struct {
	GitOrigin, Branch, Dir, Self string
}

// WorkLink is a link and the newest session that has it.
type WorkLink struct {
	links.Link
	SessionID string
}

const (
	// workWithin is how far back WorkLinks looks for other sessions.
	workWithin = 30 * 24 * time.Hour
	// workScan is the most sessions of the repository it reads.
	workScan = 200
	// maxWorkLinks is the most links it returns, and the most stories and
	// plans beside them.
	maxWorkLinks = 20
)

// WorkLinks returns the links of a piece of work's sessions, each once, the
// user's first and then the ones named last. A link the user removed from one
// session is left out, unless the user added it to another.
func (s *Service) WorkLinks(ctx context.Context, args WorkLinksArgs) ([]WorkLink, error) {
	q := session.SessionQuery{AccountID: s.AccountID, LastSeenFrom: s.now().Add(-workWithin), Limit: workScan}
	byBranch := args.Branch != "" && args.GitOrigin != ""
	if byBranch {
		q.GitOriginRe = "^" + regexp.QuoteMeta(args.GitOrigin) + "$"
	} else {
		q.QueryRe, q.Limit = "^"+regexp.QuoteMeta(args.Dir)+"$", 2
	}
	docs, err := s.Store.FindSessions(ctx, q)
	if err != nil {
		return nil, err
	}
	selfRead, others := false, 0
	var work []session.Doc
	for _, d := range docs {
		id, _ := d.String("session_id")
		branch, _ := d.String("git_branch")
		switch {
		case args.Self != "" && id == args.Self:
			selfRead = true
		case byBranch && branch != args.Branch:
			continue
		case !byBranch && args.Self != "" && others == 1:
			continue
		default:
			others++
		}
		work = append(work, d)
	}
	if args.Self != "" && !selfRead {
		if d, err := s.Store.GetSession(ctx, s.AccountID, args.Self); err == nil {
			work = append(work, d)
		} else if !errors.Is(err, session.ErrNotFound) {
			return nil, err
		}
	}
	// What the user took off one of the sessions is off the work, however
	// often another one detected it.
	removed := map[string]bool{}
	for _, d := range work {
		for _, key := range links.Removed(d) {
			removed[key] = true
		}
	}
	masks, byKey := s.masks(ctx), map[string]WorkLink{}
	for _, d := range work {
		id, _ := d.String("session_id")
		for _, l := range links.Of(masks, d) {
			key := l.Key()
			if removed[key] && l.Source != links.SourceUser {
				continue
			}
			next := WorkLink{Link: l, SessionID: id}
			if known, ok := byKey[key]; ok {
				if !saysMore(l, known.Link) {
					next, known = known, next
				}
				next.Link = links.Over(known.Link, next.Link)
			}
			byKey[key] = next
		}
	}
	out := make([]WorkLink, 0, len(byKey))
	for _, l := range byKey {
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b WorkLink) int { return links.Compare(a.Link, b.Link) })
	return links.Capped(out, maxWorkLinks, func(l WorkLink) links.Link { return l.Link }), nil
}

// saysMore reports whether a says more of a link than b: the user's word
// before a detected one, then the newer.
func saysMore(a, b links.Link) bool {
	if mine := a.Source == links.SourceUser; mine != (b.Source == links.SourceUser) {
		return mine
	}
	return a.SeenAt.After(b.SeenAt)
}
