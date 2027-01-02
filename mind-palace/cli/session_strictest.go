package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// settleStrictest is settle for a command that makes something of sessions of more than one
// repository, or of one that nothing tells: it goes by the strictest settings of all copies
// on this machine (reposettings.Strictest), as such data does in a hook. It asks nothing.
func (a *App) settleStrictest() error {
	id, linked := reposettings.IdentityOf(a.ownSessionConfig())
	if !linked {
		return nil
	}
	if told, err := a.settleAsParent(); told {
		return err
	}
	state, err := a.strictest("", id)
	if err == nil && !state.isFor(id) {
		err = errLoginChanged
	}
	if err != nil {
		return a.refused(err)
	}
	a.sess.repo, a.sess.cfg = state, &state.applied.Config
	return nil
}

// settleSession is settle for the folder that the record of a session names, and
// settleStrictest when the record cannot be read, names none, or is from another machine.
func (a *App) settleSession(ctx context.Context, sessionID string) error {
	own := a.ownSessionConfig()
	if _, linked := reposettings.IdentityOf(own); !linked {
		return nil
	}
	folder := ""
	if store, err := openSessionStore(ctx, own); err == nil {
		record, err := store.GetSession(ctx, session.AccountIDFor(own), sessionID)
		if err == nil && export.OfThisMachine(record) {
			folder, _ = record.String("cwd")
		}
		_ = store.Close(ctx)
	}
	if !filepath.IsAbs(folder) || redact.OnlyByName(redact.NetworkByName(ctx), folder) {
		return a.settleStrictest()
	}
	return a.settle(ctx, folder)
}

// runSettings is what the run of an engine is told of the settings that its parent goes by
// (session.RunSettingsEnv): what says how a text is masked. All of it has to be there.
type runSettings struct {
	RedactAtCapture *bool     `json:"redactAtCapture"`
	CaptureContent  *bool     `json:"captureContent"`
	CaptureLinks    *bool     `json:"captureLinks"`
	RedactPatterns  *[]string `json:"redactPatterns"`
}

// engineEnv is the environment that an engine's own run gets beside that of this process:
// what its agent writes is masked as what this process writes is, wherever the agent runs
// and without a request. settle or one like it has to come first. It is nil where no
// repository has settings. It holds no credential.
func (a *App) engineEnv() []string {
	cfg := a.sessionConfig()
	if _, linked := reposettings.IdentityOf(cfg); !linked {
		return nil
	}
	links, patterns := cfg.CaptureLinks == nil || *cfg.CaptureLinks, append([]string{}, cfg.RedactPatterns...)
	raw, err := json.Marshal(runSettings{new(cfg.RedactsAtCapture()), new(cfg.CapturesContent()), &links, &patterns})
	if err != nil {
		raw = nil // the run then refuses to store
	}
	return []string{session.RunSettingsEnv + "=" + string(raw)}
}

// settleAsParent makes the configuration of a process in an engine's own run the machine's
// with the settings of engineEnv, and reports whether there are any. The error is that of
// settle: they cannot be read, so it cannot be told how the parent masks.
func (a *App) settleAsParent() (told bool, err error) {
	text, told := os.LookupEnv(session.RunSettingsEnv)
	if !told || !session.NoCapture() {
		return false, nil
	}
	cfg, err := a.machineConfig()
	if err != nil {
		return true, a.refused(err)
	}
	var s runSettings
	if err := json.Unmarshal([]byte(text), &s); err != nil || s.RedactAtCapture == nil || s.CaptureContent == nil || s.CaptureLinks == nil || s.RedactPatterns == nil {
		return true, a.refused(errors.New("the settings in " + session.RunSettingsEnv + ", of the run that started this one, cannot be read"))
	}
	cfg.RedactAtCapture, cfg.CaptureContent, cfg.CaptureLinks, cfg.RedactPatterns = s.RedactAtCapture, s.CaptureContent, s.CaptureLinks, *s.RedactPatterns
	a.sess.repo, a.sess.cfg = nil, &cfg
	return true, nil
}

// settingsUnknown is the reason in stopped for a rollout file of a folder whose settings
// cannot be told. The others are those of the packages codex and backfill.
const settingsUnknown = "settings-unknown"

// settingsUntold is why a load leaves out data of a folder. A backfill of Codex reports it
// for the file and goes on with the next one.
type settingsUntold struct{ error }

func (e settingsUntold) Unwrap() []error {
	return []error{e.error, &codex.Stopped{Reason: settingsUnknown}}
}

// strictestStore is the store of a load for data of which nothing tells the repository. A
// load learns of more repositories as it goes on, also in the sessions that it handles at
// the same time, so each write looks up the strictest settings of then: under the lock of
// repoStores, which a request for a copy holds until the copy is there. Reads go to the
// store that it was made with.
type strictestStore struct {
	session.Store
	now func(ctx context.Context) (session.Store, error)
}

// strictestNow is now of a strictestStore, for a command that settled for the login id. An
// error is the whole process's (repoStores.over), or that of reposettings.Strictest.
func (a *App) strictestNow(id reposettings.Identity) func(context.Context) (session.Store, error) {
	known := &a.sess.repos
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
		state, err := a.strictest("", id)
		switch {
		case err != nil:
			return nil, err
		case !state.isFor(id):
			known.over = errLoginOver
		case !containsAll(a.sessionConfig().ExcludePaths, state.applied.Config.ExcludePaths):
			known.over = errFoldersMoved
		}
		if known.over != nil {
			return nil, known.over
		}
		store, looks = a.capturing(a.sess.opened, state.applied.Config), len(known.folders)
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
