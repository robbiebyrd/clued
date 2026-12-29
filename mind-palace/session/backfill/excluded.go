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
var errUntold = exclusion.ErrUntold

// Known is what is known of a session beside its transcripts.
type Known = exclusion.Known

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
	whole := exclusion.Whole{ID: t.sessionID, Known: g.known,
		RecordCwd: func(ctx context.Context) (string, error) {
			doc, err := g.store.GetSession(ctx, g.accountID, t.sessionID)
			if err != nil && !errors.Is(err, session.ErrNotFound) {
				return "", err
			}
			cwd, _ := doc.String("cwd")
			return cwd, nil
		},
		Names: func(ctx context.Context, cwd string) (bool, error) { return g.names(ctx, t, lines, cwd) },
	}
	for _, c := range g.copies[t.sessionID] {
		whole.Folders = append(whole.Folders, c.projectPath)
	}
	err := exclusion.Judge(ctx, g.rule, whole)
	if errors.Is(err, codex.ErrExcluded) {
		return errNotTaken
	}
	return err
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
