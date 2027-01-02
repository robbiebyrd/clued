package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// repoRenewTimeout is the time of the step before the listeners, in which the server
// can be asked for the settings of the event's repository. It counts against the time
// that Codex gives a hook, so nobody waits longer, whatever the step is doing.
const repoRenewTimeout = 2 * time.Second * timescale.Factor

// repoApplyReserve is the end of repoRenewTimeout that no request and no git command
// gets, so that the copy on disk still applies after a server that did not answer.
const repoApplyReserve = 200 * time.Millisecond * timescale.Factor

// repoState is what Clued Cloud sets for the repository of a folder, and what of it
// applies there.
type repoState struct {
	dir, root string // the folder, and its repository's top folder (reposettings.Root)
	project   clientcfg.Project
	id        reposettings.Identity
	copy      reposettings.Copy
	has       bool // there is a copy
	applied   reposettings.Applied
	// foldersErr is that of sessionState, for the configuration of applied.
	foldersErr error
	// strictest is set when nothing tells the repository: applied has only the
	// configuration of reposettings.Strictest then, and the rest is empty.
	strictest bool
}

// repoPlace is the repository that the folder dir is in.
type repoPlace struct {
	dir, root string
	project   clientcfg.Project
}

// repoOutcome is what the step before the listeners found: no state when the machine's
// configuration stays, and the problems for hook.log.
type repoOutcome struct {
	state *repoState
	// asked is the slug for which the server was asked, "" for none, and askedErr what is
	// remembered of it (repoStores.asked).
	asked    string
	askedErr error
	problems []error
}

// lookUpRepo is the work of beforeListeners; a test makes it hang.
var lookUpRepo = (*App).lookUpRepo

// beforeListeners builds the configuration for the repository of the event, in place
// of the machine's that hookRunCmd has loaded (loadMachineConfig), so that no listener reads
// another one. A problem is a line in hook.log and leaves the machine's configuration, or
// the one that the copy on disk gives when only the renewal failed. Without the
// repository, and without the excluded folders of the others, the line of the background
// run says that the capture waits (holdsBack).
//
// The work can hang where no context reaches, in a file system that is away or a child
// of git. It is then abandoned after repoRenewTimeout, as the dispatcher does with a
// listener, and what it finds later goes nowhere: only this function changes a.
func (a *App) beforeListeners(ctx context.Context, ev *agenthook.Event, background bool) {
	id, linked := reposettings.IdentityOf(a.sessionConfig())
	if !linked {
		return
	}
	a.sess.hookSession = ev.Session.ID
	limit := time.NewTimer(repoRenewTimeout)
	defer limit.Stop()
	ctx, cancel := context.WithTimeout(ctx, repoRenewTimeout-repoApplyReserve)
	defer cancel()
	look, done := lookUpRepo, make(chan repoOutcome, 1)
	go func() {
		defer func() {
			// The panic value is left out: it may hold hook content.
			if recover() != nil {
				done <- repoOutcome{problems: []error{errors.New("panic")}}
			}
		}()
		done <- look(a, ctx, id, ev, background)
	}()
	var o repoOutcome
	select {
	case o = <-done:
	case <-limit.C:
		o.problems = []error{fmt.Errorf("no answer within %v", repoRenewTimeout)}
	}
	a.sess.untold = o.state == nil
	captures := background && !session.NoCapture()
	for _, problem := range o.problems {
		if a.sess.untold && captures {
			problem = waiting(problem)
		}
		a.repoProblem(problem)
	}
	if o.asked != "" {
		a.sess.repos.asked = map[string]error{o.asked: o.askedErr}
	}
	if o.state != nil {
		a.sess.repo, a.sess.cfg, a.sess.foldersErr = o.state, &o.state.applied.Config, o.state.foldersErr
	}
	if problem := a.sess.foldersErr; problem != nil {
		if captures {
			problem = waiting(problem)
		}
		a.repoProblem(problem)
	}
}

// waiting is the problem that makes the capture wait, and until when it does.
func waiting(problem error) error {
	if _, ok := errors.AsType[*reposettings.Unreadable](problem); ok {
		return fmt.Errorf("%w; the capture waits until then", problem)
	}
	return fmt.Errorf("%w; the capture waits until a hook can tell the repository", problem)
}

// lookUpRepo finds the repository of the event and what applies there, for the machine
// linked as id. It renews the copy of what Clued Cloud sets first: at a session start
// that the agent waits for, and in the background run when the copy is missing, has no
// answer or is stale. It may go on after beforeListeners has left, beside the listeners, so it must
// change nothing of a, and read only what is set before the hook run.
//
// The folder can be gone, as a worktree that was removed. In a checkout it has the
// settings of that one, and else the strictest ones, since git would take it for a
// project that only has its name.
//
// The state is one for the login that the call began with, or there is none: with another
// one nothing of the call may be stored or sent.
func (a *App) lookUpRepo(ctx context.Context, id reposettings.Identity, ev *agenthook.Event, background bool) (o repoOutcome) {
	defer func() {
		if o.state != nil && !o.state.isFor(id) {
			o.state = nil
			o.problems = append(o.problems, errLoginChanged)
		}
	}()
	dir := callFolder(ev)
	if dir == "" {
		o.problems = append(o.problems, errors.New("the event names no folder, and there is no working directory"))
		return o
	}
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		f, err := a.lookAtFolder(ctx, dir)
		if err == nil && f.gone {
			o.state, err = a.strictest(dir, id)
		}
		if err != nil {
			o.problems = append(o.problems, err)
		}
		if err != nil || f.gone {
			return o
		}
		dir = f.dir
	}
	place, err := a.repoPlace(ctx, dir)
	if err != nil {
		return a.untoldFor(o, err, dir, id)
	}
	starts := !background && ev.Kind == agenthook.KindSessionStart
	renew := starts
	if background {
		// Without an answer each call asks again, a minute after the last request: until there
		// is one the data goes out by the machine's own configuration.
		c, has := a.repoStore().Read(place.project.Slug)
		now := time.Now()
		renew = c.Unanswered(has, now, id) || c.Stale(now, id)
	}
	if renew && !session.NoCapture() {
		how, _, err := a.renewPlace(ctx, place, id)
		if background && !errors.Is(err, errLoginChanged) && a.waitsFor(place, id, how) {
			return a.untoldFor(o, err, dir, id)
		}
		if err != nil {
			o.problems = append(o.problems, err)
		}
		if errors.Is(err, errLoginChanged) {
			return o
		}
		if how.sent() {
			o.asked = place.project.Slug
		}
		if how == askedNotKept {
			o.askedErr = err
		}
	}
	// After the renewal: a copy that was answered later than Now counts as expired.
	state, err := a.repoAt(ctx, place, id, reposettings.Use{Session: ev.Session.ID, SessionStart: starts, Now: time.Now()})
	// The folders that cannot be read have a word of their own (beforeListeners).
	if untold := a.unread(state, err); background && untold != nil && state.foldersErr == nil {
		o.problems = append(o.problems, untold)
		return o
	}
	if err != nil {
		o.problems = append(o.problems, err)
	}
	o.state = state
	return o
}

// untoldFor is o for data whose settings cannot be told because of err. When that lasts it has
// the strictest settings (reposettings.Lasting), and without them the reason is why these
// cannot be told, which has to end first. Else it has no state, and the data waits.
func (a *App) untoldFor(o repoOutcome, err error, dir string, id reposettings.Identity) repoOutcome {
	if reposettings.Lasts(err) != nil {
		state, untold := a.strictest(dir, id)
		if untold != nil {
			err = untold
		} else {
			o.state = state
		}
	}
	o.problems = append(o.problems, err)
	return o
}

// isFor reports whether r was built for a machine linked as id. Its configuration was read
// after the call began.
func (r *repoState) isFor(id reposettings.Identity) bool {
	built, linked := reposettings.IdentityOf(r.applied.Config)
	return linked && built == id
}

// strictest is the state for a folder of which nothing tells the repository.
func (a *App) strictest(dir string, id reposettings.Identity) (*repoState, error) {
	cfg, err := a.repoStore().Strictest(a.sess.configPath, id)
	if err != nil {
		return nil, err
	}
	return &repoState{dir: dir, id: id, strictest: true, applied: reposettings.Applied{Config: cfg, Own: a.ownSessionConfig()}}, nil
}

// repoStore keeps the copies beside the config file. It gets the folder as it is: a
// relative one, which a hook would look for in the repository, is refused there.
func (a *App) repoStore() reposettings.Store {
	return reposettings.Store{Dir: filepath.Dir(a.sess.configPath), Unkept: &a.sess.unkept}
}

// repoFor is the settings of the repository that dir is in, from the copy on disk,
// over the machine's own configuration. use says when they are used; Root and Allowed
// are filled in here. It is nil when the machine is not linked to a server, and after
// a problem, which is in hook.log.
func (a *App) repoFor(ctx context.Context, dir string, use reposettings.Use) *repoState {
	id, linked := reposettings.IdentityOf(a.ownSessionConfig())
	if !linked {
		return nil
	}
	place, err := a.repoPlace(ctx, dir)
	if err != nil {
		a.repoProblem(err)
		return nil
	}
	r, err := a.repoAt(ctx, place, id, use)
	for _, problem := range []error{err, r.foldersErr} {
		if problem != nil {
			a.repoProblem(problem)
		}
	}
	return r
}

// repoAt is repoFor for the repository at place, on a machine linked as id. The folders
// that the copy excludes are kept for every other process, and theirs are in this
// configuration. The error is of the keeping alone: there is a state all the same, with
// the folders of this checkout and those that were kept before, or with foldersErr when
// these cannot be read.
func (a *App) repoAt(ctx context.Context, place repoPlace, id reposettings.Identity, use reposettings.Use) (*repoState, error) {
	r := &repoState{dir: place.dir, root: place.root, project: place.project, id: id}
	store := a.repoStore()
	r.copy, r.has = store.Read(r.project.Slug)
	use.Root = r.root
	use.Allowed = r.project.Source == clientcfg.ProjectFromOrigin
	var err error
	if !use.Allowed && r.has {
		use.Allowed, err = store.Allowed(id, r.root, r.project.Slug, r.copy.Answer.Authority())
	}
	r.applied = reposettings.Effective(a.sess.configPath, r.copy, r.has, id, use)
	folders := r.applied.Excluded()
	// What could not be read, a copy or a yes, retires no folder.
	if err == nil && r.has && r.copy.Told(id) {
		err = store.KeepFolders(ctx, id, r.root, r.project.Slug, folders, func() (reposettings.Identity, bool) {
			// Asked under the lock of the copies. When another process has renewed this
			// one since, its folders are the present ones, and that process keeps them.
			if now, _ := store.Read(r.project.Slug); now.Fetch != r.copy.Fetch {
				return reposettings.Identity{}, false
			}
			return reposettings.IdentityOf(a.ownSessionConfig())
		})
		if errors.Is(err, reposettings.ErrNotLinked) {
			err = nil
		}
	}
	kept, foldersErr := store.Folders(id)
	if r.foldersErr = foldersErr; foldersErr != nil && errors.Is(err, reposettings.ErrFoldersUnknown) {
		err = nil // the same problem
	}
	r.applied.Config.ExcludePaths = reposettings.JoinFolders(r.applied.Own.ExcludePaths, append(kept, folders...))
	return r, err
}

// renewRepo asks the server for the settings of the repository that dir is in, within
// wait, and reports whether the outcome is in the copy. A problem is in hook.log.
func (a *App) renewRepo(ctx context.Context, dir string, wait time.Duration) bool {
	id, linked := reposettings.IdentityOf(a.ownSessionConfig())
	if !linked {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	place, err := a.repoPlace(ctx, dir)
	written := false
	if err == nil {
		_, written, err = a.renewPlace(ctx, place, id)
	}
	if err != nil {
		a.repoProblem(err)
	}
	return written
}

// renewal is how a request for the settings of a repository ended. Two values are for one
// that was not sent, since only what is not to be asked at all leaves the machine's own
// configuration in force (waitsFor).
type renewal int

const (
	askNothing   renewal = iota // nothing is asked about this folder, now or later
	askLater                    // the request could not be sent now, and a later call can send it
	askedNotKept                // the server answered, and that could not be written (reposettings.Unkept), or can still answer
	asked                       // what the server said is in the copy, or it gave no answer
	failedLately                // it gave no answer a moment ago (reposettings.RetryAfter), which counts as now
)

// sent reports whether there was a request, now or a moment ago.
func (r renewal) sent() bool { return r == askedNotKept || r == asked || r == failedLately }

// waitsFor reports whether the data of the repository at place waits after such a renewal:
// there are settings for it that this machine does not have, or can be, and a later call
// will know. A login that changed is not for this to judge: nothing of such a call goes
// out (errLoginChanged). An answer that could not be written is known to this call, which goes
// on with it. So it is without an answer for the login id in the copy, and where one would
// apply: in a checkout that needs a yes and has none nothing of it does.
func (a *App) waitsFor(place repoPlace, id reposettings.Identity, how renewal) bool {
	if how != askLater && how != askedNotKept {
		return false
	}
	store, slug := a.repoStore(), place.project.Slug
	if c, has := store.Read(slug); !c.Unanswered(has, time.Now(), id) {
		return false
	}
	return place.project.Source == clientcfg.ProjectFromOrigin || store.MayBeAllowed(id, place.root, slug)
}

// renewPlace asks the server for the settings of the repository at place, for a call of a
// machine linked as id, and reports whether the outcome is in the copy. It asks nothing
// for a folder that the machine's own excludePaths cover, and not now when that cannot be
// told: not even the name of such a repository leaves the machine. Nor does it in an
// engine's own run, which cannot ask now. A server that gave no answer is no error; the copy has
// the time, and no call asks it again for reposettings.RetryAfter.
func (a *App) renewPlace(ctx context.Context, place repoPlace, id reposettings.Identity) (how renewal, written bool, err error) {
	own := a.ownSessionConfig()
	current := func() (reposettings.Identity, bool) { return reposettings.IdentityOf(a.ownSessionConfig()) }
	if now, _ := reposettings.IdentityOf(own); now != id {
		return askLater, false, errLoginChanged
	}
	if excluded, err := ownExcludes(ctx, own, place.dir, place.root); excluded {
		return askNothing, false, nil
	} else if err != nil {
		return askLater, false, err
	}
	if !session.SafeID(place.project.Slug) { // no copy can have this name
		return askNothing, false, fmt.Errorf("the project slug %q is no safe file name", place.project.Slug)
	}
	if session.NoCapture() {
		return askLater, false, errors.New("nothing is asked with " + session.NoCaptureEnv + "=1")
	}
	client, ok := remote.FromConfig(own)
	if !ok {
		// The client's error can hold the address, and a login in it.
		return askLater, false, errors.New("no requests can be sent with the configured server")
	}
	if ctx.Err() != nil {
		return askLater, false, fmt.Errorf("%w: the time was used up", reposettings.ErrAskLater)
	}
	if a.repoStore().FailedLately(place.project.Slug, id) {
		return failedLately, false, nil
	}
	// The listeners' requests have shorter deadlines than an exchange may take, and
	// share its token. When it fails, Renew finds out why and keeps or clears the copy.
	_ = client.Authenticate(ctx)
	_, written, err = a.repoStore().Renew(ctx, client, place.project.Slug, id, current)
	switch now, _ := current(); {
	case now != id:
		return askLater, written, errLoginChanged
	case errors.Is(err, reposettings.ErrAskLater):
		return askLater, written, err
	case errors.Is(err, reposettings.ErrNotKept):
		return askedNotKept, written, err
	}
	return asked, written, err
}

// errLoginChanged is for a call that began with another login than the machine has now.
var errLoginChanged = errors.New("the login changed during the call")

var errGitLate = errors.New("git did not answer in time")

var errRepoConfig = errors.New("the repository's mind-palace configuration does not load")

// repoPlace finds the repository that dir is in and the slug of its project. It is an
// error when git did not say whether there is an origin (gitinfo.LookupOrigin), since the
// slug would be a guess. So is one where git names no top folder beside a .git, but for a
// project that needs no git (knownPlace).
func (a *App) repoPlace(ctx context.Context, dir string) (repoPlace, error) {
	repo, err := a.loadConfigIn(dir)
	if err != nil {
		// Its error can quote the file, which can hold the login of a store.
		return repoPlace{}, errRepoConfig
	}
	root, named := reposettings.Top(ctx, dir)
	p := repoPlace{dir: dir, root: root, project: clientcfg.ResolveProject(ctx, dir, repo.Remote.Project)}
	switch err := p.project.OriginErr; {
	case ctx.Err() != nil, errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return repoPlace{}, errGitLate
	case err != nil:
		return repoPlace{}, a.gitFailed(ctx, err, dir, named)
	}
	if !named && p.project.Source != clientcfg.ProjectFromOrigin {
		return a.knownPlace(ctx, p)
	}
	return p, nil
}

// knownPlace is p, the place for a folder that git names no top folder of, when there is
// no .git from it up: then it is in no repository. Else git is not there, or refuses the
// folder, and the project is known only when the repository's own configuration names it,
// which needs no git, and a decision for it confirms the top folder. The name of the
// directory does not count, whatever was decided for it, nor do the folders that were
// excluded there: an origin can have been added or changed since.
func (a *App) knownPlace(ctx context.Context, p repoPlace) (repoPlace, error) {
	f, err := a.lookAtFolder(ctx, p.dir)
	if err != nil {
		return repoPlace{}, err
	}
	if there, err := exists(filepath.Join(f.top, ".git")); err != nil {
		return repoPlace{}, err
	} else if !there {
		return p, nil
	}
	id, _ := reposettings.IdentityOf(a.ownSessionConfig())
	if p.project.Source != clientcfg.ProjectFromConfig || !a.repoStore().HasDecision(id, f.top, p.project.Slug) {
		_, err := gitinfo.LookupOrigin(ctx, p.dir) // of a project from the configuration git was not asked
		if err == nil {
			var root string
			if root, err = gitinfo.LookupRoot(ctx, p.dir); root != "" { // it named none a moment ago
				return repoPlace{}, errors.New("git named the repository of the folder at the second try only")
			}
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return repoPlace{}, errGitLate
		}
		return repoPlace{}, a.gitFailed(ctx, err, p.dir, false)
	}
	p.root = f.top
	return p, nil
}

// gitFailed is why the repository of dir cannot be told, for a git that did not run out of time.
func (a *App) gitFailed(ctx context.Context, err error, dir string, named bool) error {
	top := dir
	if f, err := a.lookAtFolder(ctx, dir); err == nil {
		top = f.top
	}
	return reposettings.GitFailed(err, top, named)
}

// ownExcludes reports whether the excludePaths of own, the machine's configuration
// without a repository's settings, cover one of the folders. It is the rule by which
// the sessions there are not stored. The error says that none is known to be covered, and
// that it cannot be told of each.
func ownExcludes(ctx context.Context, own session.Config, dirs ...string) (bool, error) {
	rule := redact.FolderRule(own.ExcludePaths)
	if rule == nil {
		return false, nil
	}
	var untold error
	for _, dir := range dirs {
		excluded, err := rule.Judge(ctx, dir)
		if excluded {
			return true, nil
		}
		if err != nil {
			untold = errors.New("whether the machine excludes the folder cannot be told")
		}
	}
	return false, untold
}

// repoProblem writes a problem with the settings of a repository to hook.log, once as long as
// it stays the same, in a hook once for a session. err must hold no credential and nothing
// of an answer.
func (a *App) repoProblem(err error) {
	where := "repository settings"
	if a.sess.hookSession != "" {
		where += " session=" + a.sess.hookSession
	}
	hookLog{path: a.hookLogPath()}.writeOnce(where + ": " + a.plainly(err))
}

// errRepoUntold means that it cannot be told now under whose settings some data goes
// out, so that it has to wait.
var errRepoUntold = errors.New("the settings of its repository cannot be told now")

// What the looks at the folders of other data than the hook's own event may take: that
// at one folder, and all of them in a process. It is the time for git, which the file
// system gets a part of.
const (
	repoFolderTimeout  = 500 * time.Millisecond * timescale.Factor
	repoFoldersTimeout = time.Second * timescale.Factor
	// repoFileTimeout is what the file system gets for a folder once that is used up, so
	// that the data of the hook's own repository still goes out.
	repoFileTimeout = 100 * time.Millisecond * timescale.Factor
)

// repoStores is what storeFor knows, for the life of the process.
type repoStores struct {
	mu      sync.Mutex
	folders map[string]repoAnswered
	repos   []*repoStored    // those that were found, the event's own first
	took    time.Duration    // for the looks, of repoFoldersTimeout
	asked   map[string]error // why data waits, or nil, by the slugs that a request was sent for (askForRepo)
	over    error            // why nothing more goes out in this process (nothingMore): errFoldersMoved or errLoginOver
}

// repoAnswered is what was found for a folder.
type repoAnswered struct {
	repo *repoStored
	err  error
}

// repoStored is the store for the data of a repository.
type repoStored struct {
	state *repoState
	cfg   session.Config
	store session.Store // over the open one, nil until it is asked for
	links *links.Scanner
}

// storeFor is the store for data that came from the folder cwd: that of the hook's own
// event inside the top folder of its repository, and else the open one with what the
// settings of the folder's repository say of redaction, content and excluded folders. A
// repository without an answer of the server is asked for first. For a folder in no
// repository those are the machine's own configuration with the folders that Clued Cloud
// excludes. Where nothing will ever tell the repository, without a folder or of one that is
// gone, masked or of another system, they are the strictest of all (reposettings.Strictest).
// The error is errRepoUntold, and never one of a context.
func (a *App) storeFor(ctx context.Context, cwd string) (session.Store, error) {
	a.sess.repos.mu.Lock()
	defer a.sess.repos.mu.Unlock()
	r, err := a.repoStored(ctx, cwd)
	if err != nil {
		return nil, err
	}
	own, err := a.sessionStore(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: the store is not open", errRepoUntold)
	}
	if r.state == a.sess.repo {
		return own, nil
	}
	if r.store == nil {
		r.store = a.capturing(a.sess.opened, r.cfg)
	}
	return r.store, nil
}

// nothingMore is why nothing more goes out in this process, also of what storeFor is not
// asked for, or nil: storeFor found that the login or the excluded folders changed since
// the call began. What was sent until then stays sent.
func (a *App) nothingMore() error {
	a.sess.repos.mu.Lock()
	defer a.sess.repos.mu.Unlock()
	return a.sess.repos.over
}

// linksFor is the scanner for the links of an event that storeFor has a store for.
func (a *App) linksFor(ctx context.Context, cwd string) *links.Scanner {
	a.sess.repos.mu.Lock()
	defer a.sess.repos.mu.Unlock()
	r, err := a.repoStored(ctx, cwd)
	if err != nil {
		return nil
	}
	return r.links
}

// repoStored finds the repository of the folder cwd, once in a process also when it
// cannot be told. The caller holds the lock.
func (a *App) repoStored(ctx context.Context, cwd string) (*repoStored, error) {
	known := &a.sess.repos
	if known.over != nil {
		return nil, known.over
	}
	if a.sess.repo != nil && len(known.repos) == 0 {
		known.repos = append(known.repos, &repoStored{state: a.sess.repo, cfg: a.sessionConfig(), links: links.ScannerFor(a.sessionConfig())})
	}
	if found, ok := known.folders[cwd]; ok {
		return found.repo, found.err
	}
	began := time.Now()
	r, err := a.findRepoStored(ctx, cwd)
	known.took += time.Since(began)
	if err == nil && r.links == nil {
		r.links = links.ScannerFor(r.cfg)
	}
	if err == nil && !containsAll(a.sessionConfig().ExcludePaths, r.cfg.ExcludePaths) {
		// A session can have been in a folder that nothing in this call knows of. The
		// next call has the whole list.
		r, err, known.over = nil, errFoldersMoved, errFoldersMoved
	}
	if errors.Is(err, errLoginChanged) {
		err, known.over = errLoginOver, errLoginOver
	}
	if err != nil && !errors.Is(err, errRepoUntold) {
		err = fmt.Errorf("%w: %v", errRepoUntold, err)
	}
	if known.folders == nil {
		known.folders = map[string]repoAnswered{}
	}
	known.folders[cwd] = repoAnswered{r, err}
	return r, err
}

// errLoginOver is errRepoUntold for the whole call.
var errLoginOver = fmt.Errorf("%w: %w", errRepoUntold, errLoginChanged)

// errFoldersMoved is errRepoUntold for the whole call.
var errFoldersMoved = fmt.Errorf("%w: the excluded folders changed during the call", errRepoUntold)

func containsAll(list, of []string) bool {
	return !slices.ContainsFunc(of, func(s string) bool { return !slices.Contains(list, s) })
}

// findRepoStored is repoStored for a folder that was not asked for yet.
func (a *App) findRepoStored(ctx context.Context, cwd string) (*repoStored, error) {
	known := &a.sess.repos
	id, _ := reposettings.IdentityOf(a.sessionConfig())
	if now, linked := reposettings.IdentityOf(a.ownSessionConfig()); !linked || now != id {
		return nil, errLoginChanged
	}
	// The one for all that no repository can be told for.
	strictest := func() (*repoStored, error) {
		for _, r := range known.repos {
			if r.state.strictest {
				return r, nil
			}
		}
		state, err := a.strictest("", id)
		if err == nil && !state.isFor(id) {
			err = errLoginChanged
		}
		if err != nil {
			return nil, err
		}
		r := &repoStored{state: state, cfg: state.applied.Config}
		known.repos = append(known.repos, r)
		return r, nil
	}
	// For a reason that no later call ends the data does not wait either.
	lasting := func(why error) (*repoStored, error) {
		if reposettings.Lasts(why) == nil {
			return nil, why
		}
		r, err := strictest()
		if err == nil {
			a.repoProblem(why)
		}
		return r, err
	}
	dir, readable := value.Folder(cwd)
	if !readable || !filepath.IsAbs(dir) || redact.Marked(dir) {
		return strictest()
	}
	left := func() time.Duration { return min(repoFolderTimeout, repoFoldersTimeout-known.took) }
	began := time.Now()
	f, err := within(ctx, max(left(), repoFileTimeout), func(ctx context.Context) (repoFolder, error) { return a.lookAtFolder(ctx, dir) })
	if err != nil {
		return nil, err
	}
	if f.gone {
		return strictest()
	}
	for _, r := range known.repos {
		if r.state.holds(f) {
			return r, nil
		}
	}
	errUsedUp := errors.New("the time for other repositories is used up")
	limit := left() - time.Since(began)
	if limit <= 0 {
		return nil, errUsedUp
	}
	place, err := within(ctx, limit, func(ctx context.Context) (repoPlace, error) { return a.repoPlace(ctx, f.dir) })
	if err != nil {
		return lasting(err)
	}
	// The request has a limit of its own, and takes nothing from the time of the looks.
	asking := time.Now()
	err = a.askForRepo(ctx, place, id)
	took := time.Since(asking)
	known.took -= took
	if err != nil {
		return lasting(err)
	}
	if limit = left() - (time.Since(began) - took); limit <= 0 {
		return nil, errUsedUp
	}
	type outcome struct {
		state   *repoState
		problem error
	}
	o, err := within(ctx, limit, func(ctx context.Context) (outcome, error) {
		state, problem := a.repoAt(ctx, place, id, reposettings.Use{Now: time.Now()})
		if !state.isFor(id) {
			return outcome{}, errLoginChanged
		}
		if err := a.unread(state, problem); err != nil {
			return outcome{}, err
		}
		return outcome{state, problem}, nil
	})
	if err != nil {
		return nil, err
	}
	if o.problem != nil {
		a.repoProblem(o.problem)
	}
	for _, r := range known.repos {
		if r.state.root == o.state.root && r.state.project.Slug == o.state.project.Slug {
			return r, nil
		}
	}
	r := &repoStored{state: o.state, cfg: o.state.applied.Config}
	known.repos = append(known.repos, r)
	return r, nil
}

// askForRepo asks the server for the settings of another repository than the event's,
// once in a process, when no answer for the login id is there (Copy.Unanswered): a
// session can have begun there while the server was away. It is the request, with the
// limit, by which lookUpRepo asks for the event's own, and the same outcomes make the data
// wait (waitsFor): the error says so. A copy that cannot be read is left to unread, and to
// a hook in that repository.
//
// Only what came of a request that was sent, or may have been, is remembered. A checkout
// about which nothing is asked sends none, and another one of the project still does.
func (a *App) askForRepo(ctx context.Context, place repoPlace, id reposettings.Identity) error {
	known, slug := &a.sess.repos, place.project.Slug
	c, has := a.repoStore().Read(slug)
	if !c.Unanswered(has, time.Now(), id) || !has && a.copyThere(slug) {
		return nil
	}
	if err, done := known.asked[slug]; done {
		if err != nil && !a.waitsFor(place, id, askedNotKept) {
			err = nil
		}
		return err
	}
	type outcome struct {
		how     renewal
		problem error
	}
	o, err := within(ctx, repoRenewTimeout, func(ctx context.Context) (outcome, error) {
		ctx, cancel := context.WithTimeout(ctx, repoRenewTimeout-repoApplyReserve)
		defer cancel()
		how, _, err := a.renewPlace(ctx, place, id)
		return outcome{how, err}, nil
	})
	if err == nil && ctx.Err() != nil {
		err = errors.New("the time of the capture is over")
	}
	if err != nil { // the request can be on its way all the same
		o = outcome{askedNotKept, err}
	}
	if o.how.sent() {
		if known.asked == nil {
			known.asked = map[string]error{}
		}
		known.asked[slug] = nil
		if o.how == askedNotKept {
			known.asked[slug] = o.problem
		}
	}
	if errors.Is(o.problem, errLoginChanged) || a.waitsFor(place, id, o.how) {
		return o.problem
	}
	if o.problem != nil {
		a.repoProblem(o.problem)
	}
	return nil
}

// copyThere reports whether there is a file of a copy for slug, or that cannot be told.
func (a *App) copyThere(slug string) bool {
	_, err := os.Lstat(a.repoStore().Path(slug))
	return !errors.Is(err, fs.ErrNotExist)
}

// unread is why the state of a repository cannot be taken for what is set there:
// something that is there could not be read. problem is the error of repoAt.
func (a *App) unread(r *repoState, problem error) error {
	switch {
	case r.foldersErr != nil:
		return r.foldersErr
	case problem != nil && r.applied.State == reposettings.StateUndecided:
		return problem
	case !r.has && a.copyThere(r.project.Slug):
		if err := a.repoStore().Unreadable(r.project.Slug); err != nil {
			return err
		}
		return errors.New("the copy of its settings came during the call")
	}
	return nil
}

// repoFolder is what the file system says of a folder.
type repoFolder struct {
	dir string // the folder; of one that is gone from a repository, the one above it that is there
	top string // the nearest one from it up that has a .git, without symlinks; itself when none has
	// slug is that of remote.project in the configuration for dir, "" without one.
	slug string
	gone bool // it is not there, and no folder above it has a .git
}

// lookAtFolder tells the repository of dir without git.
func (a *App) lookAtFolder(ctx context.Context, dir string) (repoFolder, error) {
	real, told := realpath.Of(ctx, dir, false)
	if !told {
		return repoFolder{}, errors.New("its file system does not answer")
	}
	f := repoFolder{dir: dir, top: real}
	there := ""
	for at := real; ; at = filepath.Dir(at) {
		if there == "" {
			if is, err := exists(at); err != nil {
				return f, err
			} else if is {
				there = at
			}
		}
		if is, err := exists(filepath.Join(at, ".git")); err != nil {
			return f, err
		} else if is {
			f.top = at
			if there != real {
				f.dir = there
			}
			break
		}
		if filepath.Dir(at) == at {
			f.gone = there != real
			break
		}
	}
	cfg, err := a.loadConfigIn(f.dir)
	if err != nil {
		return f, errRepoConfig
	}
	f.slug = projects.Slug(cfg.Remote.Project)
	return f, nil
}

// exists reports whether there is something at path. The error is for a folder that may
// not be looked into, without its name.
func exists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return err == nil, nil
	}
	return false, errors.New("its folder cannot be looked at")
}

// holds reports whether f is in the repository of r and has its project.
func (r *repoState) holds(f repoFolder) bool {
	if r.root != f.top {
		return false
	}
	switch r.project.Source {
	case clientcfg.ProjectFromConfig:
		return f.slug == r.project.Slug
	case clientcfg.ProjectFromDirectory:
		// The slug is after the folder itself, so one below it can have another.
		return f.slug == "" && (r.has || projects.Slug(filepath.Base(f.dir)) == r.project.Slug)
	}
	return f.slug == ""
}

// within is look, left alone after limit: it can hang where no context reaches, and
// what it finds then goes nowhere, so it must change nothing of the App. The error
// wraps none of a context.
func within[T any](ctx context.Context, limit time.Duration, look func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	type answer struct {
		found T
		err   error
	}
	done := make(chan answer, 1)
	go func() {
		var an answer
		defer func() {
			if recover() != nil { // its value can hold what was captured
				an.err = errors.New("panic")
			}
			done <- an
		}()
		an.found, an.err = look(ctx)
	}()
	select {
	case an := <-done:
		return an.found, an.err
	case <-ctx.Done():
		var none T
		return none, errors.New("no answer within the time for it") // without the limit, which is what was left: hook.log has the line once
	}
}

// holdsBack reports whether this call may send nothing of what the sessions hold: it
// cannot tell the repository of its event, or not in which folders a session must not
// have been. Nothing that it knows of the excluded sessions may be written down then
// either, since it goes by a list that can be too short.
func (a *App) holdsBack() bool { return a.sess.untold || a.sess.foldersErr != nil }

// nowhereToWait has the data of a call that holds back go out under the strictest settings,
// when the write-ahead log cannot be written, for whatever reason of the file system: there is no
// place to wait, and the event would be lost. That is no lasting reason (reposettings.Lasting),
// and says nothing of the next call. The error says that the event is lost all the same: for
// another reason, or since these settings cannot be told, or the login changed since the call began.
func (a *App) nowhereToWait(ev *agenthook.Event, lost error) error {
	why := reposettings.FileError(lost)
	if why == nil {
		return lost
	}
	id, _ := reposettings.IdentityOf(a.sessionConfig())
	state, err := a.strictest(callFolder(ev), id)
	if err == nil && !state.isFor(id) {
		err = errLoginChanged
	}
	if err != nil {
		return fmt.Errorf("%s; it cannot go out under the strictest settings either: %s", a.plainly(lost), a.plainly(err))
	}
	a.sess.repo, a.sess.cfg, a.sess.untold, a.sess.foldersErr = state, &state.applied.Config, false, nil
	a.repoProblem(fmt.Errorf("the write-ahead log cannot be written (%v), and data that has to wait goes out under the strictest settings on this machine instead", why))
	return nil
}
