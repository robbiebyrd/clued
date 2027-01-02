package memory

import (
	"context"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/summary"
)

// keptError says that the record id stays as it is. It counts as summary.ErrSkipped.
type keptError struct{ id string }

func (e keptError) Error() string {
	return e.id + " has text and stays, since content is left out here (captureContent is false)"
}
func (keptError) Is(target error) bool { return target == summary.ErrSkipped }

// keepsText is a keptError when one of the records ids has text and the store takes no
// content: a record that has text is never replaced by one without. A new one is stored
// without text.
func (s *Service) keepsText(ctx context.Context, ids ...string) error {
	if !redact.LeavesContentOut(s.Store) {
		return nil
	}
	events, err := s.Store.MemoryEvents(ctx, session.MemoryQuery{AccountID: s.AccountID, IDs: ids, IncludePrivate: true})
	for _, n := range notesOf(events) {
		if n.Text != "" {
			return keptError{n.ID}
		}
	}
	return err
}
