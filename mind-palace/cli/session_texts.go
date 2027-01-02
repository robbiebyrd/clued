package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
	"github.com/robbiebyrd/clued/mind-palace/session/digest"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/memory"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// textData is what the data of a command says of where it comes from.
type textData struct {
	// folders are those of this machine that the sessions name.
	folders []string
	// projects are the memory keys of the projects that the texts are of.
	projects []string
	// unnamed is the part of the data that names no project, "" for none.
	unnamed string
}

// textsOf says what a command makes its texts from, or whose texts it replaces.
type textsOf struct {
	// here is the folder that the command itself is for, "" for none.
	here string
	// read finds the data in the store as the machine's own configuration opens it.
	read func(ctx context.Context, store session.Store) (textData, error)
	// The ways out that a refusal names, "" for none: for a project that no folder is of,
	// for one whose folders differ, and for two projects that differ.
	untold, folders, projects string
}

// settleTexts is settle for a command that makes a text from sessions, or stores one again.
// Each folder that the data names, and each of the text's projects, is looked at as a hook
// does it (repoStored), which asks for a repository without an answer, and where the hook's data
// would wait the command gets an error. The text is masked by the strictest settings of all
// copies that are there then.
// Where these leave content out, whether it is stored is for the project that the text is of
// (contentOf), and the command gets an error when that cannot be told.
func (a *App) settleTexts(ctx context.Context, d textsOf) error {
	id, linked := reposettings.IdentityOf(a.ownSessionConfig())
	if !linked {
		return nil
	}
	looked := map[string]*repoState{}
	if d.here != "" {
		if err := a.settle(ctx, d.here); err != nil {
			return err
		}
		looked[d.here] = a.sess.repo
	} else {
		cfg, err := a.machineConfig()
		if err != nil {
			return a.refused(err)
		}
		a.sess.cfg = &cfg
	}
	store, err := openSessionStore(ctx, a.ownSessionConfig())
	if err != nil {
		return err
	}
	defer func() { _ = store.Close(ctx) }()
	data, err := d.read(ctx, store)
	if err != nil {
		return err
	}
	look := func(folders []string) error {
		for _, folder := range folders {
			if looked[folder] != nil {
				continue
			}
			r, err := a.lookedAt(ctx, folder)
			if err != nil {
				return a.refused(err)
			}
			looked[folder] = r.state
		}
		return nil
	}
	if err := look(data.folders); err != nil {
		return err
	}
	if d.here == "" {
		for _, folder := range data.folders {
			if r := looked[folder]; !r.strictest {
				if err := a.settle(ctx, r.dir); err != nil { // it is known by now; this renews a stale copy
					return err
				}
				break
			}
		}
	}
	more, err := a.foldersOf(ctx, store, d.here, data.projects, looked)
	if err != nil {
		return err
	}
	if err := look(more); err != nil {
		return err
	}
	if err := a.settleStrictest(id); err != nil || a.sessionConfig().CapturesContent() {
		return err
	}
	keeps, err := contentOf(ctx, d, data, looked)
	if err != nil {
		return a.refused(err)
	}
	if keeps {
		a.sess.repo.applied.Config.CaptureContent = new(true) // the state is this command's own
	}
	return nil
}

// foldersOf are the folders of the projects that sessions of this machine name, but for those
// that were looked at. A folder of another project says nothing about one, whichever session
// ended there; one of which that cannot be told is among them. A project that here is of goes
// by here.
func (a *App) foldersOf(ctx context.Context, store session.Store, here string, projects []string, looked map[string]*repoState) ([]string, error) {
	hereKey := ""
	if here != "" {
		hereKey, _ = folderKey(ctx, here, looked[here])
	}
	var out []string
	seen := map[string]bool{}
	for _, project := range projects {
		if project == hereKey {
			continue
		}
		records, err := a.memoryService(store, "").SessionsOf(ctx, project)
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			folder := recordFolder(ctx, record)
			if folder == "" || seen[folder] || looked[folder] != nil {
				continue
			}
			seen[folder] = true
			if key, err := folderKey(ctx, folder, nil); err != nil || slices.Contains(projects, key) {
				out = append(out, folder)
			}
		}
	}
	return out, nil
}

// folderKey is the key of the project that a folder is of, made as that of --cwd. looked is
// what a look at it found, nil before one: the key is of the same moment as the settings. It is
// "" for what is no folder of this machine, and for one that nothing tells the repository of.
// The error means that git does not tell it.
func folderKey(ctx context.Context, folder string, looked *repoState) (string, error) {
	dir, readable := value.Folder(folder)
	if !readable || !filepath.IsAbs(dir) || looked != nil && looked.strictest {
		return "", nil
	}
	if looked != nil && looked.project.Source != clientcfg.ProjectFromConfig { // else git was not asked
		return memory.ProjectKey(looked.project.Origin, dir), nil
	}
	origin, err := within(ctx, repoFolderTimeout, func(ctx context.Context) (string, error) { return gitinfo.LookupOrigin(ctx, dir) })
	if err != nil { // without its text, which can have the folder
		return "", fmt.Errorf("%w: git does not tell the project of a folder", errRepoUntold)
	}
	return memory.ProjectKey(origin, dir), nil
}

// contentOf reports whether the texts are stored with their text, where the strictest
// settings say no: each goes by captureContent in the folders of its project. The error says
// for which project or folder that cannot be told, or that not all come out the same, since a process
// stores by one value.
func contentOf(ctx context.Context, d textsOf, data textData, looked map[string]*repoState) (keeps bool, err error) {
	refuse := func(why, wayOut string) error {
		if wayOut != "" {
			wayOut = "; " + wayOut
		}
		return errors.New("captureContent is false on this machine or for one of its repositories, which would empty the text, and " + why + wayOut)
	}
	if data.unnamed != "" {
		return false, refuse(data.unnamed+" does not tell which folder of this machine it goes by", "")
	}
	told := map[string]bool{} // by project
	for folder, r := range looked {
		if r.strictest {
			continue
		}
		project, err := folderKey(ctx, folder, r)
		if err != nil {
			return false, err
		}
		content := r.applied.Config.CapturesContent()
		if before, there := told[project]; there && before != content && slices.Contains(data.projects, project) {
			return false, refuse("two folders of the project "+project+" on this machine differ in it", d.folders)
		}
		told[project] = content
	}
	for i, project := range data.projects {
		content, there := told[project]
		switch first := data.projects[0]; {
		case project == "":
			return false, refuse("a session names no project", "")
		case !there:
			return false, refuse("no session of this machine names a folder of the project "+project, d.untold)
		case i > 0 && content != keeps:
			return false, refuse("the projects "+first+" and "+project+" differ in it", d.projects)
		}
		keeps = content
	}
	return keeps, nil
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

// of adds the sessions of the records: their projects, and the folders that they name.
func (t *textData) of(ctx context.Context, records []session.Doc) {
	for _, record := range records {
		t.project(memory.ProjectOf(record))
		if folder := recordFolder(ctx, record); folder != "" {
			t.folders = append(t.folders, folder)
		}
	}
}

func (t *textData) project(key string) {
	if !slices.Contains(t.projects, key) {
		t.projects = append(t.projects, key)
	}
}

// latest adds the folder of this machine that the latest session of the project here names.
func (t *textData) latest(ctx context.Context, svc *memory.Service, project string) error {
	records, err := svc.SessionsOf(ctx, project)
	if err != nil {
		return err
	}
	for _, record := range records {
		if folder := recordFolder(ctx, record); folder != "" {
			t.folders = append(t.folders, folder)
			return nil
		}
	}
	return nil
}

const aCheckout = "if this machine has a checkout of it, name that with --cwd"

// settleRun is settleTexts for `session memory run`. The scope is what the run has to keep
// to, since only that was looked at; nil is for a run of one session, and for a machine that
// is not linked.
func (a *App) settleRun(ctx context.Context, pf *projectFlags, sessionID string) (*memory.Scope, error) {
	if _, linked := reposettings.IdentityOf(a.ownSessionConfig()); !linked {
		return nil, nil
	}
	d := textsOf{
		untold:   aCheckout,
		folders:  "run it for one session, with --session and --cwd",
		projects: "run it for one project at a time, with --cwd",
	}
	if pf.cwd != "" { // a hook names the folder of its event
		d.here = pf.folder()
	}
	if sessionID != "" {
		d.read = func(ctx context.Context, store session.Store) (data textData, err error) {
			record, err := store.GetSession(ctx, session.AccountIDFor(a.ownSessionConfig()), sessionID)
			if errors.Is(err, session.ErrNotFound) {
				return textData{unnamed: "a session that is not stored"}, nil
			}
			if err == nil {
				data.of(ctx, []session.Doc{record}) // the roll-ups after its note are of its project
			}
			return data, err
		}
		return nil, a.settleTexts(ctx, d)
	}
	project, err := pf.resolve(ctx)
	if err != nil {
		return nil, err
	}
	byFolder := !pf.all && pf.project == ""
	if byFolder {
		d.here = pf.folder()
	}
	var scope memory.Scope
	d.read = func(ctx context.Context, store session.Store) (data textData, err error) {
		svc := a.memoryService(store, "")
		if scope, err = svc.Scope(ctx, project); err != nil {
			return data, err
		}
		data.of(ctx, scope.Sessions)
		for _, p := range scope.Projects {
			data.project(p)
			if byFolder { // p is the project of here
				continue
			}
			if err := data.latest(ctx, svc, p); err != nil {
				return data, err
			}
		}
		return data, nil
	}
	err = a.settleTexts(ctx, d)
	return &scope, err
}

// settleEdit is settleTexts for `session memory edit`.
func (a *App) settleEdit(ctx context.Context, pf *projectFlags) error {
	if _, linked := reposettings.IdentityOf(a.ownSessionConfig()); !linked {
		return nil
	}
	project, err := pf.resolve(ctx)
	if err != nil {
		return err
	}
	d := textsOf{untold: aCheckout, folders: "name one of them with --cwd"}
	if pf.cwd != "" || pf.project == "" {
		d.here = pf.folder()
	}
	d.read = func(ctx context.Context, store session.Store) (textData, error) {
		data := textData{projects: []string{project}}
		if pf.project == "" {
			return data, nil
		}
		return data, data.latest(ctx, a.memoryService(store, ""), project)
	}
	return a.settleTexts(ctx, d)
}

// settleMemoryImport is settleTexts for `session memory import`, which looks at no folder.
func (a *App) settleMemoryImport(ctx context.Context) error {
	return a.settleTexts(ctx, textsOf{read: func(context.Context, session.Store) (textData, error) {
		return textData{unnamed: "an import"}, nil
	}})
}

// errAnswered ends settleTexts for a command that has its answer.
var errAnswered = errors.New("the digest is stored already")

// settleDigest is settleTexts for `session digest`. stored is the digest that answers
// already, for which nothing is settled. Else opts has the digest keep to the sessions that
// were looked at.
func (a *App) settleDigest(ctx context.Context, p digest.Period, opts *digest.Options, force bool) (stored *digest.Digest, err error) {
	err = a.settleTexts(ctx, textsOf{
		projects: "name the sessions of one project, with --project-path or --git-origin",
		read: func(ctx context.Context, store session.Store) (data textData, err error) {
			src, err := a.digestService(store).Sources(ctx, p, *opts, force)
			if err != nil {
				return data, err
			}
			if stored = src.Stored; stored != nil {
				return data, errAnswered
			}
			opts.Only = map[string]bool{}
			for _, record := range src.Sessions {
				id, _ := record.String("session_id")
				opts.Only[id] = true
			}
			data.of(ctx, src.Sessions)
			if src.Digests {
				data.unnamed = "a stored digest of a day, which goes into this one,"
			}
			return data, nil
		},
	})
	if errors.Is(err, errAnswered) {
		err = nil
	}
	return stored, err
}
