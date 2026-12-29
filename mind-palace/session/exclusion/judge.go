package exclusion

import (
	"context"
	"errors"
	"fmt"

	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// Known is what is known of a session beside its lines, asked before anything of it
// is stored: codex.ErrExcluded for one that was in an excluded folder, any other
// error when that cannot be told.
type Known func(sessionID string) error

// Whole is a session that is there as a whole before any of it is stored, as
// session backfill and session import read one.
type Whole struct {
	ID    string
	Known []Known
	// Folders are those of its record.
	Folders []string
	// Cwd is the folder that its lines are in when they do not say it, "" when that
	// is not known. RecordCwd is then asked for that of the stored record, and only
	// when a line excludes the session without it; "" is for a session without one.
	Cwd       string
	RecordCwd func(ctx context.Context) (string, error)
	// Names reports whether one of its lines or events excludes it.
	Names func(ctx context.Context, cwd string) (bool, error)
}

// Judge tells whether the session was in an excluded folder, before anything of it is
// stored: its record comes first, and a store judges only what it is given. It is
// codex.ErrExcluded for one that was, ErrUntold (wrapped) for one of which that cannot be
// told, and the error of ctx when that ended. rule is the store's (redact.Excluding);
// without one only Known is asked.
func Judge(ctx context.Context, rule *redact.Store, s Whole) error {
	untold := func(err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrUntold) {
			return err
		}
		return fmt.Errorf("%w: %v", ErrUntold, err)
	}
	for _, known := range s.Known {
		if err := known(s.ID); errors.Is(err, codex.ErrExcluded) {
			return codex.ErrExcluded
		} else if err != nil {
			return untold(err)
		}
	}
	if rule == nil {
		return nil
	}
	for _, folder := range s.Folders {
		if excluded, err := rule.JudgeFolder(ctx, folder); err != nil {
			return untold(err)
		} else if excluded {
			return codex.ErrExcluded
		}
	}
	excluded, err := s.Names(ctx, s.Cwd)
	if excluded && err == nil && s.Cwd == "" {
		// A line can name a folder below that of the session's record.
		var cwd string
		if cwd, err = s.RecordCwd(ctx); err == nil && cwd != "" {
			excluded, err = s.Names(ctx, cwd)
		}
	}
	if err != nil || ctx.Err() != nil {
		return untold(err)
	}
	if excluded {
		return codex.ErrExcluded
	}
	return nil
}
