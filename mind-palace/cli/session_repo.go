package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

const (
	// commandLookTimeout is what git and the file system get to tell the repository of a
	// command that reads, which goes on without it then.
	commandLookTimeout = time.Second * timescale.Factor
	// commandLookAgain is after how long a process that runs on looks again at a folder of
	// which no repository could be told.
	commandLookAgain = time.Minute
	// repoRefreshTimeout is for `session repo-settings --refresh`, which nobody waits for.
	repoRefreshTimeout = 10 * time.Second
)

// startRepoRefresh starts `session repo-settings --refresh` detached; tests replace it.
var startRepoRefresh = func(args []string) error { return detachSelf(args, nil) }

// commandRepo is the configuration of a process that is no hook: that of the repository
// of its working directory. The tool calls of an MCP server ask for it at the same time.
type commandRepo struct {
	mu     sync.Mutex
	cfg    *session.Config
	linked bool
	// marks is what the files that cfg came from were like, by their paths.
	marks map[string]fileMark
	until time.Time // cfg is built again then, also when they are as they were
	// repo is the repository whose copy can be asked for, nil when none can.
	repo *repoState
}

// repoRefresh is when this process last started a refresh.
type repoRefresh struct {
	mu sync.Mutex
	at time.Time
}

// fileMark tells whether a file was written since.
type fileMark struct {
	size int64
	at   time.Time
}

func markOf(path string) fileMark {
	info, err := os.Stat(path)
	if err != nil {
		return fileMark{size: -1}
	}
	return fileMark{info.Size(), info.ModTime()}
}

// commandConfig is sessionConfig outside a hook. In local mode it is the machine's own
// configuration, loaded once. On a linked machine it is built again when a file that it
// came from has changed, and by itself at least every RenewEvery; else a call costs the
// look at these files. No call waits for the server.
func (a *App) commandConfig() session.Config {
	c := &a.sess.command
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if c.cfg == nil || c.linked && (!now.Before(c.until) || c.changed()) {
		a.buildCommandConfig(now)
	}
	if c.repo != nil {
		a.refreshCopy(c.repo, now)
	}
	return *c.cfg
}

func (c *commandRepo) changed() bool {
	for path, mark := range c.marks {
		if markOf(path) != mark {
			return true
		}
	}
	return false
}

// buildCommandConfig makes the configuration of commandConfig, whose lock the caller holds.
// Whose settings apply in the working directory is told as for a hook's event from there,
// one that the agent waits for and that asks the server nothing (lookUpRepo).
func (a *App) buildCommandConfig(now time.Time) {
	c := &a.sess.command
	own := a.ownSessionConfig()
	var id reposettings.Identity
	if id, c.linked = reposettings.IdentityOf(own); !c.linked {
		c.cfg, c.repo = &own, nil
		return
	}
	store, dir := a.repoStore(), workingDir()
	marks := map[string]fileMark{}
	for _, path := range []string{a.repoFile(foldersFileName), a.repoFile(decisionsFileName)} {
		marks[path] = markOf(path)
	}
	type found struct {
		state    *repoState
		asks     bool
		problems []error // told here, since a look that is left behind must change nothing
	}
	f, err := within(context.Background(), commandLookTimeout, func(ctx context.Context) (found, error) {
		if !filepath.IsAbs(dir) {
			return found{}, errNoWorkingDir
		}
		o := a.lookUpRepo(ctx, id, &agenthook.Event{Session: agenthook.Session{CWD: dir}}, false)
		if o.state == nil || o.state.strictest {
			return found{state: o.state, problems: o.problems}, nil
		}
		why, err := a.whyNotAsked(ctx, o.state.place(), id)
		return found{o.state, err == nil && why == "", o.problems}, nil
	})
	if err != nil {
		f.problems = []error{err}
	}
	for _, problem := range f.problems {
		a.repoProblem(problem)
	}
	c.marks, c.until, c.repo = marks, now.Add(commandLookAgain), nil
	if f.state == nil {
		cfg, foldersErr := a.machineConfig()
		if foldersErr != nil {
			a.repoProblem(foldersErr)
		}
		c.cfg, a.sess.foldersErr = &cfg, foldersErr
		return
	}
	if a.sess.foldersErr = f.state.foldersErr; a.sess.foldersErr != nil {
		a.repoProblem(a.sess.foldersErr)
	}
	c.cfg, c.until = &f.state.applied.Config, now.Add(reposettings.RenewEvery)
	if f.asks {
		c.repo = f.state
	}
	if end := f.state.copy.LastAnswered.Add(reposettings.Lifetime); end.After(now) && end.Before(c.until) {
		c.until = end.Add(time.Millisecond)
	}
	path := store.Path(f.state.project.Slug)
	marks[path] = markOf(path)
	if latest, _ := store.Read(f.state.project.Slug); latest.Fetch != f.state.copy.Fetch || !latest.Checked.Equal(f.state.copy.Checked) {
		c.until = now // it was written between the two looks
	}
}

// The files beside the copies, whose names the package reposettings keeps to itself.
const (
	foldersFileName   = "repositories-folders.json"
	decisionsFileName = "repositories-allowed.json"
)

func (a *App) repoFile(name string) string {
	return filepath.Join(filepath.Dir(a.sess.configPath), name)
}

func (r *repoState) place() repoPlace {
	return repoPlace{dir: r.dir, root: r.root, project: r.project}
}

var errNoWorkingDir = errors.New("the working directory cannot be told")

// whyNotAsked is why the server is not asked for the settings of the repository at place,
// "" when it is. A checkout that needs a yes and has none is asked about, since the yes is
// for what the answer names. A folder without a .git from it up is not, unless git names an
// origin or there is a yes: it is in no repository. This says nothing of whose settings
// apply. The error means that it cannot be told now.
func (a *App) whyNotAsked(ctx context.Context, place repoPlace, id reposettings.Identity) (string, error) {
	excluded, err := ownExcludes(ctx, a.ownSessionConfig(), place.dir, place.root)
	switch {
	case excluded:
		return "the machine's own excludePaths cover this folder, so the server is not asked about it", nil
	case err != nil:
		return "", err
	case !session.SafeID(place.project.Slug):
		return "the name of the project cannot be the name of a file, so nothing can be kept for it", nil
	case !a.needsYes(place, id):
		return "", nil
	}
	f, err := a.lookAtFolder(ctx, place.dir)
	if err != nil && !errors.Is(err, errRepoConfig) {
		return "", err
	}
	if in, err := exists(filepath.Join(f.top, ".git")); err != nil || in {
		return "", err
	}
	return "the folder is in no git repository, and nobody has allowed the settings of a project there", nil
}

// needsYes reports whether nothing of an answer could apply at place: the project is not
// from an origin, and there is no yes for it, as far as the decisions can be read.
func (a *App) needsYes(place repoPlace, id reposettings.Identity) bool {
	return place.project.Source != clientcfg.ProjectFromOrigin && !a.repoStore().MayBeAllowed(id, place.root, place.project.Slug)
}

// refreshCopy starts the refresh of r's copy when that is missing or stale, at most once in
// RenewEvery for a process. The process does not wait for it.
func (a *App) refreshCopy(r *repoState, now time.Time) {
	// Without the folder of a config file no copy can be kept.
	if a.sess.noRefresh || a.sess.configPath == "" || session.NoCapture() || r.has && !r.copy.Stale(now, r.id) {
		return
	}
	started := a.sess.refresh
	started.mu.Lock()
	defer started.mu.Unlock()
	if !started.at.IsZero() && now.Sub(started.at) < reposettings.RenewEvery {
		return
	}
	started.at = now
	if err := startRepoRefresh([]string{"session", "repo-settings", "--refresh", "--cwd", r.dir, "--config", a.sess.configPath}); err != nil {
		a.repoProblem(errors.New("the refresh could not be started"))
	}
}

// settle makes the configuration of this process that of the repository of dir, for a
// command that stores or sends what sessions hold. It is the rule by which a hook sends the
// data of another folder (findRepoStored): a repository without an answer of the server is
// asked for first, and where the hook's data would wait the command gets an error, before
// it has opened a store. Where nothing of an answer could apply it does not wait for one. In
// local mode, and on a machine that is not linked, it changes nothing.
func (a *App) settle(ctx context.Context, dir string) error {
	id, linked := reposettings.IdentityOf(a.ownSessionConfig())
	if !linked {
		return nil
	}
	refused := func(err error) error {
		a.sess.cfg = nil
		return fmt.Errorf("nothing was stored or sent: %s", a.plainly(err))
	}
	cfg, err := a.machineConfig()
	if err != nil {
		return refused(err)
	}
	if !filepath.IsAbs(dir) {
		return refused(errNoWorkingDir)
	}
	a.sess.cfg = &cfg
	known, began := &a.sess.repos, time.Now()
	place, err := within(ctx, repoFolderTimeout, func(ctx context.Context) (repoPlace, error) { return a.repoPlace(ctx, dir) })
	if err != nil && time.Since(began) >= repoFolderTimeout {
		return refused(fmt.Errorf("%w: %w", errRepoUntold, err))
	}
	known.mu.Lock()
	skips := err == nil && a.needsYes(place, id)
	if skips { // as if it had been asked for (askForRepo); the refresh asks
		known.asked = map[string]error{place.project.Slug: nil}
	}
	r, err := a.findRepoStored(ctx, dir)
	if skips { // another checkout of the project can have an origin
		known.asked = nil
	}
	known.mu.Unlock()
	asks := false
	if err == nil && !r.state.strictest {
		// What is stored of an excluded folder is for the store to leave out.
		asks, err = within(ctx, commandLookTimeout, func(ctx context.Context) (bool, error) {
			why, err := a.whyNotAsked(ctx, r.state.place(), r.state.id)
			return why == "", err
		})
	}
	if err != nil {
		if !errors.Is(err, errRepoUntold) && !errors.Is(err, reposettings.ErrFoldersUnknown) {
			err = fmt.Errorf("%w: %w", errRepoUntold, err)
		}
		err = refused(err)
		if time.Since(began) < repoFolderTimeout { // else git does not answer there either
			a.commandConfig() // a copy that cannot be read is fetched again for the next try
		}
		return err
	}
	a.sess.repo, a.sess.cfg = r.state, &r.state.applied.Config
	if asks {
		a.refreshCopy(r.state, time.Now())
	}
	return nil
}

// plainly is err in one sentence for the user or an agent: without a path of the config
// folder, and for what is damaged with how to repair it.
func (a *App) plainly(err error) string {
	text := err.Error()
	var file *fs.PathError
	if errors.As(err, &file) {
		text = strings.ReplaceAll(text, file.Path, filepath.Base(file.Path))
	}
	var link *os.LinkError
	if errors.As(err, &link) {
		text = strings.NewReplacer(link.Old, filepath.Base(link.Old), link.New, filepath.Base(link.New)).Replace(text)
	}
	text = strings.ReplaceAll(text, filepath.Dir(a.sess.configPath)+string(filepath.Separator), "")
	if errors.Is(err, reposettings.ErrFoldersUnknown) {
		text += "; remove " + foldersFileName + " beside the clued config file to go on without them"
	}
	return text
}

// storingAction is sessionAction for a command that stores or sends what sessions hold.
func (a *App) storingAction(fn func(ctx context.Context, store session.Store, svc *query.Service) (any, error)) func(*cobra.Command, []string) error {
	run := a.sessionAction(fn)
	return func(cmd *cobra.Command, args []string) error {
		if err := a.settle(cmd.Context(), workingDir()); err != nil {
			return a.sessionFail(err)
		}
		return run(cmd, args)
	}
}

// storesByFolder gives a command that loads the sessions of many folders the store for each
// of them (storeFor), nil when the machine is not linked: then all go to the command's own.
// settle has to come first. refused is why the data of a folder was left out, the first
// one's reason, or nil.
func (a *App) storesByFolder() (stores tail.StoreFor, refused func() error) {
	if _, linked := reposettings.IdentityOf(a.sessionConfig()); !linked {
		return nil, func() error { return nil }
	}
	var mu sync.Mutex
	var first error
	known := &a.sess.repos
	// The strictest settings are those of all copies that are known now, and a load learns
	// of more as it goes on: with each request they are worked out again.
	learned := 0
	forget := func() {
		maps.DeleteFunc(known.folders, func(_ string, f repoAnswered) bool {
			return f.repo != nil && f.repo.state.strictest && f.repo.state != a.sess.repo
		})
		known.repos = slices.DeleteFunc(known.repos, func(r *repoStored) bool { return r.state.strictest && r.state != a.sess.repo })
	}
	stores = func(ctx context.Context, cwd string) (session.Store, error) {
		known.mu.Lock()
		known.took = 0 // the time for all folders together is for a hook, which an agent waits for
		if n := len(known.asked); n != learned {
			forget()
			learned = n
		}
		known.mu.Unlock()
		to, err := a.storeFor(ctx, cwd)
		if err == nil {
			return to, nil
		}
		err = errors.New(a.plainly(err))
		mu.Lock()
		defer mu.Unlock()
		if first == nil && ctx.Err() == nil {
			first = err
		}
		return nil, err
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

// watchedStores is stores with watch around each store, one for each.
func watchedStores(stores tail.StoreFor, watch func(session.Store) session.Store) tail.StoreFor {
	if stores == nil {
		return nil
	}
	known := map[session.Store]session.Store{}
	return func(ctx context.Context, cwd string) (session.Store, error) {
		store, err := stores(ctx, cwd)
		if err != nil {
			return nil, err
		}
		if known[store] == nil {
			known[store] = watch(store)
		}
		return known[store], nil
	}
}

// settingsUnknown is the reason in stopped for a rollout file of a folder whose settings
// cannot be told. The others are those of the packages codex and backfill.
const settingsUnknown = "settings-unknown"

// stoppedStores is stores for a backfill of Codex, which goes on with the next file.
func stoppedStores(stores tail.StoreFor) tail.StoreFor {
	if stores == nil {
		return nil
	}
	return func(ctx context.Context, cwd string) (session.Store, error) {
		store, err := stores(ctx, cwd)
		if err != nil {
			return nil, &codex.Stopped{Reason: settingsUnknown}
		}
		return store, nil
	}
}

// loaded is the outcome of a command that used storesByFolder: with a session left out its counts are printed
// with "ok": false, and the reason is the error.
func (a *App) loaded(result any, err error, refused func() error) (any, error) {
	if why := refused(); err == nil && why != nil {
		a.print(a.Stdout, map[string]any{"ok": false, "result": session.JSONTimes(result)})
		return result, why
	}
	return result, err
}

// storingCalls is the sessionmcp.Tools.Storing of a server that started with the login
// began: each call settles the repository of its own folder. opened is the server's store
// without what capturing wraps around it.
func (a *App) storingCalls(began reposettings.Identity, opened func() session.Store) func(ctx context.Context, dir string) (session.Store, session.Config, error) {
	return func(ctx context.Context, dir string) (session.Store, session.Config, error) {
		call := New()
		call.Stdout, call.Stderr = a.Stdout, a.Stderr
		call.sess.configPath, call.sess.refresh = a.sess.configPath, a.sess.refresh
		if err := call.settle(ctx, dir); err != nil {
			return nil, session.Config{}, err
		}
		cfg := call.sessionConfig()
		if now, _ := reposettings.IdentityOf(cfg); now != began {
			return nil, session.Config{}, errors.New("nothing was stored or sent: the login changed since this MCP server started; start the server again")
		}
		store := opened()
		if store == nil {
			return nil, session.Config{}, errors.New("nothing was stored or sent: the store is not open")
		}
		return call.capturing(store, cfg), cfg, nil
	}
}

// repoSettingsResult is what `session repo-settings` prints.
type repoSettingsResult struct {
	Project      string     `json:"project,omitempty"`
	State        string     `json:"state"`
	LastAnswered *time.Time `json:"last_answered"`
	Refresh      string     `json:"refresh,omitempty"`
	Problem      string     `json:"problem,omitempty"`
}

// sessionRepoSettingsCmd is `session repo-settings`: what this machine has of the settings
// that Clued Cloud gives a repository, and the request for them.
func (a *App) sessionRepoSettingsCmd() *cobra.Command {
	var cwd string
	var refresh bool
	c := &cobra.Command{
		Use:   "repo-settings [--cwd dir] [--refresh]",
		Short: "Show whether this machine has settings of Clued Cloud for a repository, and ask for them with --refresh",
		Long: `Prints the project of the repository of --cwd (the working directory by
default), the state of the copy that this machine keeps of its settings, and
when the server last gave or confirmed them (null for never). The state is none
(no answer), other (the answer is for another server or login), undecided (a
checkout without an origin, whose settings nobody has allowed here), fresh, or
expired (older than 24 hours: only what protects still applies).

With --refresh it asks the server first, for at most 10 seconds, and refresh
says what came of it, or why nothing was asked: in local mode, on a machine that
is not linked, for a folder that the machine's own excludePaths cover, and for one
in no git repository where nobody has allowed a project. In a checkout without an origin that nobody has allowed it
asks, and says that nothing of the answer applies there. Commands and MCP servers start it in the background when the copy is
missing or older than 10 minutes. problem is there when something could not be
read. The exit code is 0 in all these cases.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a.sess.noRefresh = true
			dir := workingDir()
			if cwd != "" {
				var err error
				if dir, err = filepath.Abs(cwd); err != nil {
					return a.sessionBadRequest(err.Error())
				}
			}
			a.ok(a.repoSettings(cmd.Context(), dir, refresh))
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&cwd, "cwd", "", "a directory of the repository (default: the working directory)")
	f.BoolVar(&refresh, "refresh", false, "ask the server for the settings first")
	return c
}

func (a *App) repoSettings(ctx context.Context, dir string, refresh bool) repoSettingsResult {
	res := repoSettingsResult{State: reposettings.StateNone}
	not := func(why string) repoSettingsResult {
		if refresh {
			res.Refresh = why
		}
		return res
	}
	problem := func(err error) {
		if res.Problem == "" {
			res.Problem = a.plainly(err)
		}
		if refresh {
			a.repoProblem(err) // the detached one has no other place for it
		}
	}
	own := a.ownSessionConfig()
	id, linked := reposettings.IdentityOf(own)
	switch {
	case !own.Remote():
		return not("this machine is in local mode, so there is no server to ask")
	case !linked:
		return not("this machine is not linked to a server: its address has no scheme or no host")
	}
	if _, err := a.machineConfig(); err != nil {
		problem(err)
	}
	ctx, cancel := context.WithTimeout(ctx, repoRefreshTimeout)
	defer cancel()
	type found struct {
		place repoPlace
		why   string
	}
	f, err := within(ctx, repoRefreshTimeout, func(ctx context.Context) (f found, err error) {
		if f.place, err = a.repoPlace(ctx, dir); err != nil {
			return f, err
		}
		f.why, err = a.whyNotAsked(ctx, f.place, id)
		return f, err
	})
	if f.place.project.Slug != "" {
		res.Project = f.place.project.Slug
	}
	switch {
	case err != nil && res.Project == "":
		problem(err)
		return not("nothing was asked, because the repository cannot be told")
	case err != nil:
		problem(err)
		not("nothing was asked, because it cannot be told whether it may be")
	case f.why != "":
		not(f.why)
	case refresh:
		began := time.Now()
		how, _, err := a.renewPlace(ctx, f.place, id)
		if err != nil {
			problem(err)
		}
		c, _ := a.repoStore().Read(res.Project)
		if res.Refresh = refreshed(how, c, id, began); errors.Is(err, errLoginChanged) {
			res.Refresh = "the login changed meanwhile, so nothing was kept"
		}
	}
	state, err := a.repoAt(ctx, f.place, id, reposettings.Use{Now: time.Now()})
	if err != nil {
		problem(err)
	}
	if err := a.unread(state, err); err != nil {
		problem(err)
	}
	if res.State = state.applied.State; refresh && err == nil && f.why == "" && res.State == reposettings.StateUndecided {
		res.Refresh += "; nothing of it applies in this checkout, because no yes is recorded for it"
	}
	if at := state.copy.LastAnswered; !at.IsZero() {
		res.LastAnswered = &at
	}
	return res
}

// refreshed says how a request ended that began at the time began and left the copy c.
func refreshed(how renewal, c reposettings.Copy, id reposettings.Identity, began time.Time) string {
	now := time.Now()
	switch {
	case how == askLater || how == askNothing:
		return "nothing was asked"
	case how == askedNotKept:
		return "the server answered, and its answer could not be kept"
	case !c.LastAnswered.Before(began):
		return "the server answered, and the copy is renewed"
	case !c.LastAnswered.IsZero():
		return "the server gave no answer, and the copy is as it was"
	case c.Checked.Before(began):
		return "the server gave no answer"
	case c.Told(id) && now.Before(c.NotFoundUntil):
		return "the server knows no such project, and is asked again in an hour"
	case c.Told(id):
		return "the server refused the request"
	case now.Before(c.NotFoundUntil):
		return "the server has no settings for repositories, and is asked again in an hour"
	}
	return "the server gave no answer"
}
