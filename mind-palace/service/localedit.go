package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/markdown"
	"github.com/robbiebyrd/clued/mind-palace/model"
	"github.com/robbiebyrd/clued/mind-palace/store"
)

// localEditor is implemented by a store that tracks hand edits to a local
// copy whose primary is elsewhere (store.MultiStore with TrackLocal: a
// shared project, whose primary is the clued server).
type localEditor interface {
	LocalEdit(ctx context.Context, kind, id string) (*store.LocalEdit, error)
}

// localEdit is the hand edit of the document's local copy that the primary
// store does not have; nil for none and on a store that tracks nothing.
func (s *Service) localEdit(ctx context.Context, id string) (*store.LocalEdit, error) {
	le, ok := s.palace.store.(localEditor)
	if !ok {
		return nil, nil
	}
	e, err := le.LocalEdit(ctx, s.kind.Name, id)
	if err != nil {
		return nil, storageErr(err)
	}
	return e, nil
}

// pushLocalEdit sends a hand edit of the document's local copy (its file)
// to the primary store before an operation reads it, as Update would: the
// copy's body on the primary's front matter, with a new updated, written only while
// the primary still has the version the edit was made on (PutIf). Every
// operation that resolves a document runs it first, so reads see the edit
// and the write that follows fans it back out instead of overwriting it.
// When the primary's copy changed since (another workspace member wrote
// it) nothing is written and the error is a Conflict naming the document
// and how to resolve it. A store that tracks nothing makes it a no-op.
func (s *Service) pushLocalEdit(ctx context.Context, id string) error {
	e, err := s.localEdit(ctx, id)
	if err != nil || e == nil {
		return err
	}
	// This is a write, also inside a read. startWrite may wait, so the edit
	// is read again after it.
	if ctx, err = s.startWrite(ctx, ""); err != nil {
		return err
	}
	if e, err = s.localEdit(ctx, id); err != nil || e == nil {
		return err
	}
	// Only the body travels, as with Update: the front matter is the
	// primary's, so a status, criterion state or any other field changed
	// in the file by hand (outside the write-guard) never reaches the
	// primary without its setter. The fan-out then rewrites the file's
	// front matter from the primary's.
	cur, err := s.palace.store.Get(ctx, s.kind.Name, id)
	if err != nil {
		return storageErr(err)
	}
	d := cur.Clone()
	d.Kind = s.kind.Name
	d.Content = e.Doc.Content
	d.FrontMatter.NormalizeDates()
	s.creditSession(ctx, d)
	d.FrontMatter.Updated = s.timestamp()
	d.Content = markdown.SetH1(d.Content, d.FrontMatter.Title)
	where := e.Store
	if e.File != "" {
		where = e.File
	}
	problems, err := s.check(d)
	if err != nil {
		return err
	}
	if s.kind.StrictProgressOnUpdate { // as Update checks a new content
		for _, k := range d.FrontMatter.Progress.SortedKeys() {
			if !markdown.HasSection(d.Content, k) {
				problems = append(problems, fmt.Sprintf("/progress/%s: no numbered heading %q in the content", k, k))
			}
		}
	}
	if len(problems) > 0 {
		return &Error{Kind: KindValidation, Message: fmt.Sprintf("%s %s: the edit in %s is not on %s yet and does not validate; fix the file, or replace the content with %s",
			s.kind.Name, id, where, e.Primary, s.updateCommand(id)), Problems: problems}
	}
	const op = "update"
	err = store.PutIf(store.WithLocalOverwrite(store.WithOperation(ctx, op)), s.palace.store, d, e.Base)
	var fe *store.FanoutError
	switch {
	case errors.As(err, &fe):
		s.publish(events.ActionUpdated, d, op)
		return &Error{Kind: KindStorage, Message: fe.Error(), Partial: true, Cause: err}
	case errors.Is(err, store.ErrPrecondition) && s.alreadyPushed(ctx, d):
		return nil
	case errors.Is(err, store.ErrPrecondition):
		return &Error{Kind: KindConflict, Cause: err, Message: fmt.Sprintf(
			"%s %s: %s has edits that are not on %s, and the copy on %s changed since they were made (another workspace member wrote it); nothing was written. "+
				"To keep the edit over the other change, send the file with %s, which replaces the content with the body of the file and ignores its front matter; "+
				"to keep the other change instead, restore the file (for example `git restore %s`) and run the command again",
			s.kind.Name, id, where, e.Primary, e.Primary, s.updateCommand(id), shellQuote(where))}
	case err != nil:
		return storageErr(err)
	}
	s.publish(events.ActionUpdated, d, op)
	return nil
}

// alreadyPushed reports whether the primary's copy already has the
// content of the edit d carries: another command in the same checkout (a
// second agent) pushed the same edit first, which is no conflict.
func (s *Service) alreadyPushed(ctx context.Context, d *model.Document) bool {
	cur, err := s.palace.store.Get(ctx, s.kind.Name, d.ID())
	return err == nil && cur.Content == d.Content
}

// updateCommand is the command that replaces a document's content with
// its file's body.
func (s *Service) updateCommand(id string) string {
	return fmt.Sprintf("`mind-palace %s update %s --content <file>` (or %s_update over MCP)", s.kind.Name, shellQuote(id), s.kind.Name)
}

// shellQuote quotes s for a POSIX shell when it holds anything but the
// characters of ids and ordinary paths, so a command the messages suggest
// can be pasted as it is.
func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
