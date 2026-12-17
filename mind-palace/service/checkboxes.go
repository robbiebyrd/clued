package service

import (
	"context"
	"errors"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/markdown"
	"github.com/robbiebyrd/clued/mind-palace/model"
)

// SetCheckbox sets the state of any checkbox of a document's content, by
// its 1-based index in document order (markdown.Checkboxes). A non-empty
// expect must equal the checkbox's text, so a caller acting on a stale copy
// gets a Conflict rather than ticking a different item. Every kind has
// checkboxes: a plan's steps as much as a story's criteria.
func (s *Service) SetCheckbox(ctx context.Context, identifier string, index int, state, expect string) (*model.Document, error) {
	first, err := s.Resolve(ctx, identifier)
	if err != nil {
		return nil, err
	}
	// Two clicks on different boxes each read, change one marker and write
	// the whole document: under the document's lock (the file store's, across
	// processes) the second reads what the first wrote.
	lockCtx, cancel := context.WithTimeout(ctx, claimLockTimeout)
	defer cancel()
	unlock, err := s.lock(lockCtx, first.ID())
	if err != nil {
		return nil, newErr(KindConflict, "%s %s is being written elsewhere: %v", s.kind.Name, first.ID(), err)
	}
	defer unlock()
	d, err := s.Resolve(ctx, first.ID()) // read again under the lock
	if err != nil {
		return nil, err
	}
	st, ok := normalizeCriterionState(state)
	if !ok {
		return nil, newErr(KindBadRequest, "unknown checkbox state %q (open, done, not_applicable)", state)
	}
	content, err := markdown.SetCheckbox(d.Content, index, st, expect)
	switch {
	case errors.Is(err, markdown.ErrUnknownCheckbox):
		return nil, newErr(KindUnknownCheckbox, "%s %s has no checkbox %d (%d in all)", s.kind.Name, d.ID(), index, len(markdown.Checkboxes(d.Content)))
	case errors.Is(err, markdown.ErrCheckboxChanged):
		return nil, newErr(KindConflict, "%s %s: checkbox %d now reads %q", s.kind.Name, d.ID(), index, markdown.Checkboxes(d.Content)[index-1].Text)
	case err != nil:
		return nil, storageErr(err)
	}
	d.Content = content
	return s.save(ctx, d, "setCheckbox", events.ActionUpdated)
}
