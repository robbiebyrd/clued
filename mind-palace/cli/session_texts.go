package cli

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/digest"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/memory"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// textsOf says what a command makes its texts from, or whose texts it replaces.
type textsOf struct {
	// here is the folder that the command itself is for, "" for none.
	here string
	// read finds the folders of this machine that the data names, in the store as the
	// machine's own configuration opens it. all is false when a part of the data names
	// none. nil is for a command that is for here alone.
	read func(ctx context.Context, store session.Store) (folders []string, all bool, err error)
	// wayOut is what the refusal of settleTexts ends with.
	wayOut string
}

// settleTexts is settle for a command that makes a text from sessions, or stores one again.
// Each folder that the data names is looked at as a hook does it (repoStored), which asks
// for a repository without an answer, and where the hook's data would wait the command gets
// an error. When all folders have the same settings for a text, these apply. Else, and when
// a part of the data names no folder, the masking of the strictest settings does, of the
// copies that are there then. These never empty a text: when they leave content out the
// command gets an error too.
func (a *App) settleTexts(ctx context.Context, d textsOf) error {
	id, linked := reposettings.IdentityOf(a.ownSessionConfig())
	if !linked {
		return nil
	}
	var states []*repoState
	if d.here != "" {
		if err := a.settle(ctx, d.here); err != nil {
			return err
		}
		states = append(states, a.sess.repo)
	} else {
		cfg, err := a.machineConfig()
		if err != nil {
			return a.refused(err)
		}
		a.sess.cfg = &cfg
	}
	all := true
	if d.read != nil {
		store, err := openSessionStore(ctx, a.ownSessionConfig())
		if err != nil {
			return err
		}
		var folders []string
		folders, all, err = d.read(ctx, store)
		_ = store.Close(ctx)
		if err != nil {
			return err
		}
		slices.Sort(folders)
		for _, folder := range slices.Compact(folders) {
			r, err := a.lookedAt(ctx, folder)
			if err != nil {
				return a.refused(err)
			}
			states = append(states, r.state)
		}
	}
	another := func(r *repoState) bool {
		return r.strictest || !reflect.DeepEqual(textSettings(r.applied.Config), textSettings(states[0].applied.Config))
	}
	if all && !slices.ContainsFunc(states, another) {
		if d.here == "" && len(states) > 0 {
			return a.settle(ctx, states[0].dir) // it is known by now; this renews a stale copy
		}
		return nil
	}
	if err := a.settleStrictest(id); err != nil {
		return err
	}
	if !a.sessionConfig().CapturesContent() {
		return a.refused(errors.New("captureContent is false on this machine or for one of its repositories, which would empty the text, " +
			"and this is about more than one repository or one that cannot be told; " + d.wayOut))
	}
	return nil
}

// lookedAt is repoStored for a command, which can take its time for each folder.
func (a *App) lookedAt(ctx context.Context, folder string) (*repoStored, error) {
	known := &a.sess.repos
	known.mu.Lock()
	defer known.mu.Unlock()
	known.took = 0
	return a.repoStored(ctx, folder)
}

// recordFolder is the folder of this machine that the record of a session names, "" for
// none: of a session of another machine, and of one on the network, nothing is asked.
func recordFolder(ctx context.Context, record session.Doc) string {
	folder, _ := record.String("cwd")
	if !export.OfThisMachine(record) || redact.OnlyByName(redact.NetworkByName(ctx), folder) {
		return ""
	}
	return folder
}

// recordFolders are those of the records. all is false when one names none.
func recordFolders(ctx context.Context, records []session.Doc) (folders []string, all bool) {
	all = true
	for _, record := range records {
		if folder := recordFolder(ctx, record); folder != "" {
			folders = append(folders, folder)
		} else {
			all = false
		}
	}
	return folders, all
}

// projectFolder is a folder of this machine for the project key: that of its latest
// session here, or the key itself when it is a path. "" is for none.
func projectFolder(ctx context.Context, svc *memory.Service, key string) (string, error) {
	records, err := svc.SessionsOf(ctx, key)
	if err != nil {
		return "", err
	}
	for _, record := range records {
		if folder := recordFolder(ctx, record); folder != "" {
			return folder, nil
		}
	}
	if filepath.IsAbs(key) && !redact.OnlyByName(redact.NetworkByName(ctx), key) {
		return key, nil
	}
	return "", nil
}

const oneRepository = "run it for one repository, with --cwd"

// settleRun is settleTexts for `session memory run`. The scope is what the run has to keep
// to, since only that was looked at; nil is for a run of one session, and for a machine that
// is not linked.
func (a *App) settleRun(ctx context.Context, pf *projectFlags, sessionID string) (*memory.Scope, error) {
	if _, linked := reposettings.IdentityOf(a.ownSessionConfig()); !linked {
		return nil, nil
	}
	d := textsOf{wayOut: oneRepository}
	if sessionID != "" {
		if pf.cwd != "" { // a hook names the folder of its event
			d.here = pf.folder()
		}
		d.read = func(ctx context.Context, store session.Store) ([]string, bool, error) {
			record, err := store.GetSession(ctx, session.AccountIDFor(a.ownSessionConfig()), sessionID)
			if errors.Is(err, session.ErrNotFound) {
				return nil, false, nil
			}
			if err != nil {
				return nil, false, err
			}
			folders, all := recordFolders(ctx, []session.Doc{record})
			return folders, all, nil
		}
		return nil, a.settleTexts(ctx, d)
	}
	project, err := pf.resolve(ctx)
	if err != nil {
		return nil, err
	}
	if !pf.all && pf.project == "" {
		d.here = pf.folder()
	}
	var scope memory.Scope
	d.read = func(ctx context.Context, store session.Store) (folders []string, all bool, err error) {
		svc := a.memoryService(store, "")
		if scope, err = svc.Scope(ctx, project); err != nil {
			return nil, false, err
		}
		folders, all = recordFolders(ctx, scope.Sessions)
		if d.here != "" {
			return folders, all, nil // the notes that are rolled up are of the project of here
		}
		for _, p := range scope.Projects {
			folder, err := projectFolder(ctx, svc, p)
			if err != nil {
				return nil, false, err
			}
			if folder == "" {
				all = false
				continue
			}
			folders = append(folders, folder)
		}
		return folders, all, nil
	}
	err = a.settleTexts(ctx, d)
	return &scope, err
}

// settleEdit is settleTexts for `session memory edit`.
func (a *App) settleEdit(ctx context.Context, pf *projectFlags) error {
	d := textsOf{wayOut: oneRepository}
	if pf.project == "" {
		d.here = pf.folder()
		return a.settleTexts(ctx, d)
	}
	d.read = func(ctx context.Context, store session.Store) ([]string, bool, error) {
		folder, err := projectFolder(ctx, a.memoryService(store, ""), pf.project)
		if err != nil || folder == "" {
			return nil, false, err
		}
		return []string{folder}, true, nil
	}
	return a.settleTexts(ctx, d)
}

// settleMemoryImport is settleTexts for `session memory import`, whose records name no
// folder of this machine.
func (a *App) settleMemoryImport(ctx context.Context) error {
	return a.settleTexts(ctx, textsOf{
		read:   func(context.Context, session.Store) ([]string, bool, error) { return nil, false, nil },
		wayOut: "an import cannot tell the repository of a record",
	})
}

// settleDigest is settleTexts for `session digest`. stored is the digest that answers
// already, for which nothing is settled. Else opts has the digest keep to the sessions that
// were looked at.
func (a *App) settleDigest(ctx context.Context, p digest.Period, opts *digest.Options, force bool) (stored *digest.Digest, err error) {
	err = a.settleTexts(ctx, textsOf{
		wayOut: "name the sessions of one repository, with --project-path or --git-origin",
		read: func(ctx context.Context, store session.Store) ([]string, bool, error) {
			src, err := a.digestService(store).Sources(ctx, p, *opts, force)
			if err != nil || src.Stored != nil {
				stored = src.Stored
				return nil, true, err
			}
			opts.Only = map[string]bool{}
			for _, record := range src.Sessions {
				id, _ := record.String("session_id")
				opts.Only[id] = true
			}
			folders, all := recordFolders(ctx, src.Sessions)
			return folders, all && !src.Digests, nil // a digest names no folder
		},
	})
	return stored, err
}
