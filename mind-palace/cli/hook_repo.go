package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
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
}

// repoPlace is the repository that the folder dir is in.
type repoPlace struct {
	dir, root string
	project   clientcfg.Project
}

// repoOutcome is what the step before the listeners found: no state when the machine's
// configuration stays, and the problems for hook.log.
type repoOutcome struct {
	state    *repoState
	problems []error
}

// lookUpRepo is the work of beforeListeners; a test makes it hang.
var lookUpRepo = (*App).lookUpRepo

// beforeListeners builds the configuration for the repository of the event, in place
// of the machine's that hookRunCmd has loaded (loadMachineConfig), so that no listener reads
// another one. A problem is a line in hook.log and leaves the machine's configuration, or
// the one that the copy on disk gives when only the renewal failed.
//
// The work can hang where no context reaches, in a file system that is away or a child
// of git. It is then abandoned after repoRenewTimeout, as the dispatcher does with a
// listener, and what it finds later goes nowhere: only this function changes a.
func (a *App) beforeListeners(ctx context.Context, ev *agenthook.Event, background bool) {
	id, linked := reposettings.IdentityOf(a.sessionConfig())
	if !linked {
		return
	}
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
	for _, problem := range o.problems {
		a.repoProblem(problem)
	}
	if o.state != nil {
		a.sess.repo, a.sess.cfg, a.sess.foldersErr = o.state, &o.state.applied.Config, o.state.foldersErr
	}
	if a.sess.foldersErr != nil {
		a.repoProblem(a.sess.foldersErr)
	}
}

// lookUpRepo finds the repository of the event and what applies there, for the machine
// linked as id. It renews the copy of what Clued Cloud sets first: at a session start
// that the agent waits for, and in the background run when the copy is missing or
// stale. It may go on after beforeListeners has left, beside the listeners, so it must
// change nothing of a, and read only what is set before the hook run.
func (a *App) lookUpRepo(ctx context.Context, id reposettings.Identity, ev *agenthook.Event, background bool) (o repoOutcome) {
	dir := ev.Session.CWD
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if dir == "" {
		o.problems = append(o.problems, errors.New("the event names no folder, and there is no working directory"))
		return o
	}
	place, err := a.repoPlace(ctx, dir)
	if err != nil {
		o.problems = append(o.problems, err)
		return o
	}
	starts := !background && ev.Kind == agenthook.KindSessionStart
	renew := starts
	if background {
		c, has := a.repoStore().Read(place.project.Slug)
		renew = !has || c.Stale(time.Now(), id)
	}
	if renew && !session.NoCapture() {
		if _, err := a.renewPlace(ctx, place); err != nil {
			o.problems = append(o.problems, err)
		}
	}
	// After the renewal: a copy that was answered later than Now counts as expired.
	o.state, err = a.repoAt(ctx, place, id, reposettings.Use{Session: ev.Session.ID, SessionStart: starts, Now: time.Now()})
	if err != nil {
		o.problems = append(o.problems, err)
	}
	return o
}

// repoStore keeps the copies beside the config file. It gets the folder as it is: a
// relative one, which a hook would look for in the repository, is refused there.
func (a *App) repoStore() reposettings.Store {
	return reposettings.Store{Dir: filepath.Dir(a.sess.configPath)}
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
	if !a.ownSessionConfig().Remote() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	place, err := a.repoPlace(ctx, dir)
	written := false
	if err == nil {
		written, err = a.renewPlace(ctx, place)
	}
	if err != nil {
		a.repoProblem(err)
	}
	return written
}

// renewPlace asks the server for the settings of the repository at place, and reports
// whether the outcome is in the copy. It asks nothing when the machine is not linked to
// a server, and nothing for a folder that the machine's own excludePaths cover: not
// even the name of such a repository leaves the machine. A server that gave no answer
// is no error; the copy has the time.
func (a *App) renewPlace(ctx context.Context, place repoPlace) (written bool, err error) {
	own := a.ownSessionConfig()
	id, linked := reposettings.IdentityOf(own)
	if !linked || ownExcludes(ctx, own, place.dir, place.root) {
		return false, nil
	}
	client, ok := remote.FromConfig(own)
	if !ok {
		// The client's error can hold the address, and a login in it.
		return false, errors.New("no requests can be sent with the configured server")
	}
	// The listeners' requests have shorter deadlines than an exchange may take, and
	// share its token. When it fails, Renew finds out why and keeps or clears the copy.
	_ = client.Authenticate(ctx)
	_, written, err = a.repoStore().Renew(ctx, client, place.project.Slug, id, func() (reposettings.Identity, bool) {
		return reposettings.IdentityOf(a.ownSessionConfig())
	})
	return written, err
}

// repoPlace finds the repository that dir is in and the slug of its project. It is an
// error when git did not answer in time, since the slug would be a guess.
func (a *App) repoPlace(ctx context.Context, dir string) (repoPlace, error) {
	repo, err := a.loadConfigIn(dir)
	if err != nil {
		// Its error can quote the file, which can hold the login of a store.
		return repoPlace{}, errors.New("the repository's mind-palace configuration does not load")
	}
	p := repoPlace{dir: dir, root: reposettings.Root(ctx, dir), project: clientcfg.ResolveProject(ctx, dir, repo.Remote.Project)}
	if p.project.OriginErr != nil || ctx.Err() != nil {
		return repoPlace{}, errors.New("git did not answer in time")
	}
	return p, nil
}

// ownExcludes reports whether the excludePaths of own, the machine's configuration
// without a repository's settings, cover one of the folders. It is the rule by which
// the sessions there are not stored; a folder of which that cannot be told counts.
func ownExcludes(ctx context.Context, own session.Config, dirs ...string) bool {
	rule := redact.FolderRule(own.ExcludePaths)
	if rule == nil {
		return false
	}
	for _, dir := range dirs {
		if excluded, err := rule.Judge(ctx, dir); excluded || err != nil {
			return true
		}
	}
	return false
}

// repoProblem writes a problem with the settings of a repository to hook.log. err
// must hold no credential and nothing of an answer.
func (a *App) repoProblem(err error) { a.hookLogf("repository settings: %v", err) }
