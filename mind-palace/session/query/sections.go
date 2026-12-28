package query

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// sectionBatch is how many lines or hook events a section is read by.
const sectionBatch = 50

// FullPage reads a page of the lists of a full session, no more of them than
// the page needs.
type FullPage struct {
	// Session is the session without the lists.
	Session session.Doc

	svc *Service
	id  string
	// whole holds the lists that have to be read whole.
	whole     session.Doc
	subagents []string
}

// FullPage starts a page of the lists of the session. The lists wanted are
// session.FullLists or some of them.
func (s *Service) FullPage(ctx context.Context, sessionID string, wanted []string) (*FullPage, error) {
	doc, err := s.Store.GetSession(ctx, s.AccountID, sessionID)
	if err != nil {
		return nil, fmt.Errorf("session %s: %w", sessionID, err)
	}
	withLinks(s.masks(ctx), doc)
	p := &FullPage{Session: doc, svc: s, id: sessionID}
	var whole []string
	for _, list := range wanted {
		switch list {
		case session.ListBlobs: // only their names and types, so never much
			whole = append(whole, list)
		case session.ListSubagents:
			if p.subagents, err = s.Store.SubagentIDs(ctx, s.AccountID, sessionID); err != nil {
				return nil, err
			}
			// A server answers no request that names an id it takes from no
			// client, one that another program stored.
			if slices.ContainsFunc(p.subagents, func(id string) bool { return !session.SafeID(id) }) {
				whole = append(whole, list)
			}
		case session.ListHookEvents:
			_, err := s.Store.HookEvents(ctx, session.HookEventQuery{AccountID: s.AccountID, SessionID: sessionID, Limit: 1})
			if errors.Is(err, session.ErrUnsupported) {
				whole = append(whole, list)
			} else if err != nil {
				return nil, err
			}
		}
	}
	if len(whole) > 0 {
		if p.whole, err = s.Store.FullSession(ctx, s.AccountID, sessionID, whole...); err != nil {
			return nil, fmt.Errorf("session %s: %w", sessionID, err)
		}
	}
	return p, nil
}

// Section is the items of a list from offset on that fit maxTokens, as Fit
// keeps them, whether that left something out or clipped it, and whether there
// are more items after them.
func (p *FullPage) Section(ctx context.Context, list string, offset, maxTokens int) (kept []any, truncated, more bool, err error) {
	items, size := []any{}, 0
	// Fit needs the first item that is too much, and more the one after a
	// first item that is clipped.
	err = p.read(ctx, list, offset, func(d session.Doc) bool {
		item := Generic(d)
		items = append(items, item)
		size += Tokens(item)
		return size <= maxTokens || len(items) < 2
	})
	if err != nil {
		return nil, false, false, err
	}
	kept, truncated = Fit(items, maxTokens)
	return kept, truncated, len(kept) < len(items), nil
}

// read gives yield the items of the list from offset on until it returns false.
func (p *FullPage) read(ctx context.Context, list string, offset int, yield func(session.Doc) bool) error {
	st, account := p.svc.Store, p.svc.AccountID
	if _, ok := p.whole[list]; ok {
		items := p.whole.Docs(list)
		for _, d := range items[min(offset, len(items)):] {
			if !yield(d) {
				return nil
			}
		}
		return nil
	}
	switch list {
	case session.ListTranscript:
		for {
			lines, err := st.TranscriptLines(ctx, session.LineQuery{AccountID: account, SessionID: p.id, Offset: offset, Limit: sectionBatch})
			if err != nil {
				return err
			}
			for _, l := range lines {
				if !yield(session.JoinedLine(l)) {
					return nil
				}
			}
			if len(lines) < sectionBatch {
				return nil
			}
			offset += len(lines)
		}
	case session.ListSubagents:
		for _, id := range p.subagents {
			lines, err := st.SubagentLines(ctx, account, p.id, id)
			if err != nil {
				return err
			}
			skipped := min(offset, len(lines))
			offset -= skipped
			for _, l := range lines[skipped:] {
				if !yield(session.JoinedLine(l)) {
					return nil
				}
			}
		}
	case session.ListHookEvents:
		q := session.HookEventQuery{AccountID: account, SessionID: p.id, Offset: offset, Limit: sectionBatch}
		for {
			page, err := st.HookEvents(ctx, q)
			if err != nil {
				return err
			}
			for _, d := range page.Events {
				if !yield(d) {
					return nil
				}
			}
			if page.Next == "" {
				return nil
			}
			q.After, q.Offset = page.Next, 0
		}
	}
	return nil
}
