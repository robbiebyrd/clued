package backfill

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// errUntold is returned (wrapped) for a session of which it cannot be told whether
// it was in an excluded folder.
var errUntold = errors.New("it cannot be told whether the session was in an excluded folder")

// Known is what is known of a session beside its transcripts, asked before
// anything of it is stored: codex.ErrExcluded for one that was in an excluded
// folder, any other error when that cannot be told.
type Known func(sessionID string) error

// gate tells before anything of a session is stored whether it was in an excluded
// folder: the record comes first, and the store judges only what it is given.
type gate struct {
	rule        *redact.Store // the store's rule, nil without excluded folders
	known       []Known
	store       session.Store
	projectsDir string
	accountID   string
	copies      map[string][]transcript // by session: it can be in more than one folder
}

func newGate(store session.Store, projectsDir, accountID string, transcripts []transcript, known []Known) *gate {
	g := &gate{rule: redact.Excluding(store), known: known, store: store, projectsDir: projectsDir, accountID: accountID}
	if g.rule != nil {
		g.copies = map[string][]transcript{}
		for _, t := range transcripts {
			g.copies[t.sessionID] = append(g.copies[t.sessionID], t)
		}
	}
	return g
}

// judge is errNotTaken for an excluded session and errUntold for one that cannot
// be judged. lines is those of t, which are not decoded again.
func (g *gate) judge(ctx context.Context, t transcript, lines []session.TranscriptLine) error {
	for _, known := range g.known {
		if err := known(t.sessionID); errors.Is(err, codex.ErrExcluded) {
			return errNotTaken
		} else if err != nil {
			return fmt.Errorf("%w: %v", errUntold, err)
		}
	}
	if g.rule == nil {
		return nil
	}
	for _, c := range g.copies[t.sessionID] {
		if excluded, err := g.rule.JudgeFolder(ctx, c.projectPath); err != nil {
			return fmt.Errorf("%w: %v", errUntold, err)
		} else if excluded {
			return errNotTaken
		}
	}
	excluded, err := g.names(ctx, t, lines, "")
	if excluded && err == nil {
		// A line can name a folder below that of the session's record, which is
		// asked for only then.
		doc, gerr := g.store.GetSession(ctx, g.accountID, t.sessionID)
		if gerr != nil && !errors.Is(gerr, session.ErrNotFound) {
			err = gerr
		} else if cwd, _ := doc.String("cwd"); cwd != "" {
			excluded, err = g.names(ctx, t, lines, cwd)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%w: %v", errUntold, err)
	}
	if excluded {
		return errNotTaken
	}
	return nil
}

// names reports whether a line of the session excludes it: one of lines, or one of
// its other files.
func (g *gate) names(ctx context.Context, t transcript, lines []session.TranscriptLine, cwd string) (bool, error) {
	for _, l := range lines {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if excluded, err := g.rule.JudgeLine(ctx, l.Line, cwd); excluded || err != nil {
			return excluded, err
		}
	}
	for _, c := range g.copies[t.sessionID] {
		files, err := exclusion.Transcripts(g.projectsDir, c.sessionID, c.filePath)
		if err != nil {
			return false, err
		}
		for _, file := range files {
			if file == t.filePath {
				continue
			}
			if _, excluded, err := exclusion.File(ctx, g.rule, file, 0, cwd); excluded || err != nil {
				return excluded, err
			}
		}
	}
	return false, nil
}

// unread is the error of a transcript that cannot be read: with excluded folders
// nothing tells then where its session was.
func (g *gate) unread(err error) error {
	if g.rule == nil || errors.Is(err, os.ErrNotExist) {
		return err
	}
	return fmt.Errorf("%w: %v", errUntold, err)
}
