package repocall

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// StoresByFolder gives a command that loads the sessions of many folders the store for each
// of them (StoreFor), nil when Settle found no repository: in local mode, and on a machine
// that is not linked. Then all go to the command's own. Data of which
// nothing tells the repository goes to a strictestStore, the same one for all. refused is
// why data was left out, the first reason, or nil.
func (p *Process) StoresByFolder() (stores tail.StoreFor, refused func() error) {
	if p.Repo == nil {
		return nil, func() error { return nil }
	}
	var mu sync.Mutex
	var first error
	leftOut := func(ctx context.Context, err error) error {
		err = errors.New(p.Plainly(err))
		mu.Lock()
		defer mu.Unlock()
		if first == nil && ctx.Err() == nil {
			first = err
		}
		return settingsUntold{err}
	}
	known, now := &p.repos, p.strictestNow(p.Repo.ID)
	var strictest *strictestStore
	stores = func(ctx context.Context, cwd string) (session.Store, error) {
		known.mu.Lock()
		known.took = 0 // the time for all folders together is for a hook, which an agent waits for
		known.mu.Unlock()
		to, err := p.StoreFor(ctx, cwd)
		if err != nil {
			return nil, leftOut(ctx, err)
		}
		known.mu.Lock()
		defer known.mu.Unlock()
		if !known.folders[cwd].repo.state.strictest {
			return to, nil
		}
		if strictest == nil {
			strictest = &strictestStore{to, func(ctx context.Context) (session.Store, error) {
				to, err := now(ctx)
				if err != nil {
					return nil, leftOut(ctx, err)
				}
				return to, nil
			}}
		}
		return strictest, nil
	}
	return stores, func() error {
		mu.Lock()
		defer mu.Unlock()
		if first == nil {
			return nil
		}
		return fmt.Errorf("sessions were left out, run the command again: %w", first)
	}
}

// SettingsUnknown is the reason in stopped for a rollout file of a folder whose settings
// cannot be told. The others are those of the packages codex and backfill.
const SettingsUnknown = "settings-unknown"

// settingsUntold is why a load leaves out data of a folder. A backfill of Codex reports it
// for the file and goes on with the next one, and one of Claude Code's counts the session as
// untold, also when its record was stored before.
type settingsUntold struct{ error }

func (e settingsUntold) Unwrap() []error {
	return []error{e.error, &codex.Stopped{Reason: SettingsUnknown}, exclusion.ErrUntold}
}

// strictestStore is the store of a load for data of which nothing tells the repository. A
// load learns of more repositories as it goes on, also in the sessions that it handles at
// the same time, so each write looks up the strictest settings of then: under the lock of
// folderStores, which a request for a copy holds until the copy is there. Reads go to the
// store that it was made with.
type strictestStore struct {
	session.Store
	now func(ctx context.Context) (session.Store, error)
}

// strictestNow is now of a strictestStore, for a command that settled for the login id. An
// error is the whole process's (folderStores.over), or that of reposettings.Strictest.
func (p *Process) strictestNow(id reposettings.Identity) func(context.Context) (session.Store, error) {
	known := &p.repos
	var store session.Store
	looks := 0 // the folders that were looked at when store was made
	return func(context.Context) (session.Store, error) {
		known.mu.Lock()
		defer known.mu.Unlock()
		if known.over != nil {
			return nil, known.over
		}
		// No copy is learned but in the look at a folder, and each look leaves an entry.
		if store != nil && looks == len(known.folders) {
			return store, nil
		}
		state, err := p.strictest("", id)
		switch {
		case err != nil:
			return nil, err
		case !state.isFor(id):
			known.over = errLoginOver
		case !containsAll(p.Config().ExcludePaths, state.Applied.Config.ExcludePaths):
			known.over = errFoldersMoved
		}
		if known.over != nil {
			return nil, known.over
		}
		store, looks = p.host.Capturing(p.host.Opened(), state.Applied.Config), len(known.folders)
		return store, nil
	}
}

// Unwrap is for session.ExcluderOf and redact.For.
func (s *strictestStore) Unwrap() session.Store {
	if to, err := s.now(context.Background()); err == nil {
		return to
	}
	return s.Store
}

// write is one write to the store of now.
func (s *strictestStore) write(ctx context.Context, do func(to session.Store) error) error {
	to, err := s.now(ctx)
	if err != nil {
		return err
	}
	return do(to)
}

func (s *strictestStore) UpsertSession(ctx context.Context, v session.Session) error {
	return s.write(ctx, func(to session.Store) error { return to.UpsertSession(ctx, v) })
}

func (s *strictestStore) TouchSession(ctx context.Context, accountID, sessionID string, at time.Time) error {
	return s.write(ctx, func(to session.Store) error { return to.TouchSession(ctx, accountID, sessionID, at) })
}

func (s *strictestStore) SetGitInfoIfMissing(ctx context.Context, accountID, sessionID, origin, branch string) error {
	return s.write(ctx, func(to session.Store) error {
		return to.SetGitInfoIfMissing(ctx, accountID, sessionID, origin, branch)
	})
}

func (s *strictestStore) SetModel(ctx context.Context, accountID, sessionID, model string, at time.Time) (previous string, changed bool, err error) {
	err = s.write(ctx, func(to session.Store) (err error) {
		previous, changed, err = to.SetModel(ctx, accountID, sessionID, model, at)
		return err
	})
	return previous, changed, err
}

func (s *strictestStore) SetModelIfNewest(ctx context.Context, accountID, sessionID, model string, at time.Time) (previous string, changed bool, err error) {
	err = s.write(ctx, func(to session.Store) (err error) {
		previous, changed, err = to.SetModelIfNewest(ctx, accountID, sessionID, model, at)
		return err
	})
	return previous, changed, err
}

func (s *strictestStore) SetLiveState(ctx context.Context, accountID, sessionID, state, reason string, at time.Time) (previous string, changed bool, err error) {
	err = s.write(ctx, func(to session.Store) (err error) {
		previous, changed, err = to.SetLiveState(ctx, accountID, sessionID, state, reason, at)
		return err
	})
	return previous, changed, err
}

func (s *strictestStore) SetSessionMeta(ctx context.Context, accountID, sessionID string, fields session.Doc) error {
	return s.write(ctx, func(to session.Store) error { return to.SetSessionMeta(ctx, accountID, sessionID, fields) })
}

func (s *strictestStore) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	return s.write(ctx, func(to session.Store) error { return to.InsertHookEvent(ctx, ev) })
}

func (s *strictestStore) SetHookEventFieldIfAbsent(ctx context.Context, id any, field string, value any) (set bool, err error) {
	err = s.write(ctx, func(to session.Store) (err error) {
		set, err = to.SetHookEventFieldIfAbsent(ctx, id, field, value)
		return err
	})
	return set, err
}

func (s *strictestStore) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	return s.write(ctx, func(to session.Store) error { return to.UpsertTranscriptLines(ctx, lines) })
}

func (s *strictestStore) UpsertSubagentLine(ctx context.Context, l session.SubagentLine) error {
	return s.write(ctx, func(to session.Store) error { return to.UpsertSubagentLine(ctx, l) })
}

func (s *strictestStore) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	return s.write(ctx, func(to session.Store) error { return to.UpsertSubagentLines(ctx, lines) })
}

func (s *strictestStore) UpsertBlob(ctx context.Context, b session.Blob) error {
	return s.write(ctx, func(to session.Store) error { return to.UpsertBlob(ctx, b) })
}

func (s *strictestStore) InsertOtelEvents(ctx context.Context, events []session.OtelEvent) (n int, err error) {
	err = s.write(ctx, func(to session.Store) (err error) {
		n, err = to.InsertOtelEvents(ctx, events)
		return err
	})
	return n, err
}

func (s *strictestStore) SetEnrichment(ctx context.Context, collection string, id any, enricher string, result any) error {
	return s.write(ctx, func(to session.Store) error { return to.SetEnrichment(ctx, collection, id, enricher, result) })
}

func (s *strictestStore) SetEnrichmentFailure(ctx context.Context, collection string, id any, enricher, message string, at time.Time) error {
	return s.write(ctx, func(to session.Store) error {
		return to.SetEnrichmentFailure(ctx, collection, id, enricher, message, at)
	})
}

func (s *strictestStore) SetEnrichmentSkipped(ctx context.Context, collection string, id any, enricher string) error {
	return s.write(ctx, func(to session.Store) error { return to.SetEnrichmentSkipped(ctx, collection, id, enricher) })
}
