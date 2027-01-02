package repocall

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// RenewFor asks the server for the settings of the repository that dir is in, within
// wait, and reports whether the outcome is in the copy. A problem is in hook.log.
func (p *Process) RenewFor(ctx context.Context, dir string, wait time.Duration) bool {
	id, linked := reposettings.IdentityOf(p.host.Own())
	if !linked {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	place, err := p.Place(ctx, dir)
	written := false
	if err == nil {
		_, written, err = p.Renew(ctx, place, id)
	}
	if err != nil {
		p.Problem(err)
	}
	return written
}

// Renewal is how a request for the settings of a repository ended. Two values are for one
// that was not sent, since only what is not to be asked at all leaves the machine's own
// configuration in force (waitsFor).
type Renewal int

const (
	AskNothing   Renewal = iota // nothing is asked about this folder, now or later
	AskLater                    // the request could not be sent now, and a later call can send it
	AskedNotKept                // the server answered, and that could not or may not be written (reposettings.Unkept), or can still answer
	Asked                       // what the server said is in the copy, or it gave no answer
	FailedLately                // it gave no answer a moment ago (reposettings.RetryAfter), which counts as now
)

// sent reports whether there was a request, now or a moment ago.
func (r Renewal) sent() bool { return r == AskedNotKept || r == Asked || r == FailedLately }

// waitsFor reports whether the data of the repository at place waits after such a renewal:
// there are settings for it that this machine does not have, or can be, and a later call
// will know. A login that changed is not for this to judge: nothing of such a call goes
// out (ErrLoginChanged). An answer that could not be written is known to this call, which goes
// on with it. So it is without an answer for the login id in the copy, and where one would
// apply: in a checkout that needs a yes and has none nothing of it does.
func (p *Process) waitsFor(place Place, id reposettings.Identity, how Renewal) bool {
	if how != AskLater && how != AskedNotKept {
		return false
	}
	store, slug := p.Copies(), place.Project.Slug
	if c, has := store.Read(slug); !c.Unanswered(has, p.host.Now(), id) {
		return false
	}
	return place.Project.Source == clientcfg.ProjectFromOrigin || store.MayBeAllowed(id, place.Root, slug)
}

// Renew asks the server for the settings of the repository at place, for a call of a
// machine linked as id, and reports whether the outcome is in the copy. It asks nothing
// for a folder that the machine's own excludePaths cover, and not now when that cannot be
// told: not even the name of such a repository leaves the machine. Nor does it in an
// engine's own run, which cannot ask now. A server that gave no answer is no error; the copy has
// the time, and no call asks it again for reposettings.RetryAfter.
func (p *Process) Renew(ctx context.Context, place Place, id reposettings.Identity) (how Renewal, written bool, err error) {
	own := p.host.Own()
	current := func() (reposettings.Identity, bool) { return reposettings.IdentityOf(p.host.Own()) }
	if now, _ := reposettings.IdentityOf(own); now != id {
		return AskLater, false, ErrLoginChanged
	}
	if excluded, err := ownExcludes(ctx, own, place.Dir, place.Root); excluded {
		return AskNothing, false, nil
	} else if err != nil {
		return AskLater, false, err
	}
	if !session.SafeID(place.Project.Slug) { // no copy can have this name
		return AskNothing, false, fmt.Errorf("the project slug %q is no safe file name", place.Project.Slug)
	}
	if p.host.NoCapture() {
		return AskLater, false, errors.New("nothing is asked with " + session.NoCaptureEnv + "=1")
	}
	client, ok := p.host.Sender(own)
	if !ok {
		// The client's error can hold the address, and a login in it.
		return AskLater, false, errors.New("no requests can be sent with the configured server")
	}
	if ctx.Err() != nil {
		return AskLater, false, fmt.Errorf("%w: the time was used up", reposettings.ErrAskLater)
	}
	if p.Copies().FailedLately(place.Project.Slug, id) {
		return FailedLately, false, nil
	}
	// The listeners' requests have shorter deadlines than an exchange may take, and
	// share its token. When it fails, Renew finds out why and keeps or clears the copy.
	_ = client.Authenticate(ctx)
	_, written, err = p.Copies().Renew(ctx, client, place.Project.Slug, id, current)
	switch now, _ := current(); {
	case now != id:
		return AskLater, written, ErrLoginChanged
	case errors.Is(err, reposettings.ErrAskLater):
		return AskLater, written, err
	case errors.Is(err, reposettings.ErrNotKept):
		return AskedNotKept, written, err
	}
	return Asked, written, err
}

// ErrLoginChanged is for a call that began with another login than the machine has now.
var ErrLoginChanged = errors.New("the login changed during the call")

// whyNotAsked is why the server is not asked for the settings of the repository at place,
// "" when it is. A checkout that needs a yes and has none is asked about, since the yes is
// for what the answer names. A folder without a .git from it up is not, unless git names an
// origin or there is a yes: it is in no repository. This says nothing of whose settings
// apply. The error means that it cannot be told now.
func (p *Process) whyNotAsked(ctx context.Context, place Place, id reposettings.Identity) (string, error) {
	excluded, err := ownExcludes(ctx, p.host.Own(), place.Dir, place.Root)
	switch {
	case excluded:
		return "the machine's own excludePaths cover this folder, so the server is not asked about it", nil
	case err != nil:
		return "", err
	case !session.SafeID(place.Project.Slug):
		return "the name of the project cannot be the name of a file, so nothing can be kept for it", nil
	case !p.needsYes(place, id):
		return "", nil
	}
	f, err := p.lookAtFolder(ctx, place.Dir)
	if err != nil && !errors.Is(err, ErrConfig) {
		return "", err
	}
	if in, err := exists(filepath.Join(f.top, ".git")); err != nil || in {
		return "", err
	}
	return whyNoRepository, nil
}

// whyNoRepository is the whyNotAsked that does not hold for a person who decides there (Report).
const whyNoRepository = "the folder is in no git repository, and nobody has allowed the settings of a project there"

// needsYes reports whether nothing of an answer could apply at place: the project is not
// from an origin, and there is no yes for it, as far as the decisions can be read.
func (p *Process) needsYes(place Place, id reposettings.Identity) bool {
	return place.Project.Source != clientcfg.ProjectFromOrigin && !p.Copies().MayBeAllowed(id, place.Root, place.Project.Slug)
}
