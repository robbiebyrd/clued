package cli

import (
	"context"
	"errors"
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

// repoRenewTimeout is the time the step before the listeners may take, in which the
// server is asked for the settings of the event's repository. At a session start it
// counts against the time that Codex gives a hook.
const repoRenewTimeout = 2 * time.Second * timescale.Factor

// repoState is what Clued Cloud sets for the repository of a folder, and what of it
// applies there.
type repoState struct {
	dir, root string // the folder, and its repository's top folder (reposettings.Root)
	project   clientcfg.Project
	id        reposettings.Identity
	copy      reposettings.Copy
	has       bool // there is a copy
	applied   reposettings.Applied
}

// repoPlace is the repository that the folder dir is in.
type repoPlace struct {
	dir, root string
	project   clientcfg.Project
}

// beforeListeners builds the configuration for the repository of the event, in place
// of the machine's own that hookRunCmd has loaded, so that no listener reads another
// one. It renews the copy of what Clued Cloud sets there first: at a session start
// that the agent waits for, and in the background run when the copy is missing or
// stale. The whole step has repoRenewTimeout. A problem is a line in hook.log and
// leaves the machine's own configuration, or the one that the copy on disk gives when
// only the renewal failed.
func (a *App) beforeListeners(ctx context.Context, ev *agenthook.Event, background bool) {
	id, linked := reposettings.IdentityOf(a.sessionConfig())
	if !linked {
		return
	}
	dir := ev.Session.CWD
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if dir == "" {
		a.repoProblem(errors.New("the event names no folder, and there is no working directory"))
		return
	}
	ctx, cancel := context.WithTimeout(ctx, repoRenewTimeout)
	defer cancel()
	place, err := a.repoPlace(ctx, dir)
	if err != nil {
		a.repoProblem(err)
		return
	}
	// git is asked once, and not again when the renewal has used up the time.
	a.sess.place = &place
	defer func() { a.sess.place = nil }()

	starts := !background && ev.Kind == agenthook.KindSessionStart
	renew := starts
	if background {
		c, has := a.repoStore().Read(place.project.Slug)
		renew = !has || c.Stale(time.Now(), id)
	}
	if renew && !session.NoCapture() {
		a.renewRepo(ctx, dir, repoRenewTimeout)
	}
	// After the renewal: a copy that was answered later than Now counts as expired.
	r := a.repoFor(ctx, dir, reposettings.Use{Session: ev.Session.ID, SessionStart: starts, Now: time.Now()})
	if r == nil {
		return
	}
	a.sess.repo, a.sess.cfg = r, &r.applied.Config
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
	// No repository's settings change the server or the account.
	id, linked := reposettings.IdentityOf(a.sessionConfig())
	if !linked {
		return nil
	}
	place, err := a.repoPlace(ctx, dir)
	if err != nil {
		a.repoProblem(err)
		return nil
	}
	r := &repoState{dir: dir, root: place.root, project: place.project, id: id}
	store := a.repoStore()
	r.copy, r.has = store.Read(r.project.Slug)
	use.Root = r.root
	use.Allowed = r.project.Source == clientcfg.ProjectFromOrigin
	if !use.Allowed && r.has {
		use.Allowed, _ = store.Decided(id, r.root, r.project.Slug, r.copy.Answer.Authority())
	}
	r.applied = reposettings.Effective(a.sess.configPath, r.copy, r.has, id, use)
	return r
}

// renewRepo asks the server for the settings of the repository that dir is in, within
// wait, and reports whether the outcome is in the copy. It asks nothing when the
// machine is not linked to a server, and nothing for a folder that the machine's own
// excludePaths cover: not even the name of such a repository leaves the machine. A
// server that gave no answer is no problem for hook.log; the copy has the time.
func (a *App) renewRepo(ctx context.Context, dir string, wait time.Duration) bool {
	own := a.ownSessionConfig()
	id, linked := reposettings.IdentityOf(own)
	if !linked {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	place, err := a.repoPlace(ctx, dir)
	if err != nil {
		a.repoProblem(err)
		return false
	}
	if ownExcludes(ctx, own, dir, place.root) {
		return false
	}
	client, ok := remote.FromConfig(own)
	if !ok {
		// The client's error can hold the address, and a login in it.
		a.repoProblem(errors.New("no requests can be sent with the configured server"))
		return false
	}
	// The listeners' requests have shorter deadlines than an exchange may take, and
	// share its token. When it fails, Renew finds out why and keeps or clears the copy.
	_ = client.Authenticate(ctx)
	_, written, err := a.repoStore().Renew(ctx, client, place.project.Slug, id, func() (reposettings.Identity, bool) {
		return reposettings.IdentityOf(a.ownSessionConfig())
	})
	if err != nil {
		a.repoProblem(err)
	}
	return written
}

// repoPlace finds the repository that dir is in and the slug of its project. It is an
// error when git did not answer in time, since the slug would be a guess.
func (a *App) repoPlace(ctx context.Context, dir string) (repoPlace, error) {
	if p := a.sess.place; p != nil && p.dir == dir {
		return *p, nil
	}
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
