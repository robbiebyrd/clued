package repocall

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
	"github.com/robbiebyrd/clued/mind-palace/session/ingest"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// ErrUntold means that it cannot be told now under whose settings some data goes
// out, so that it has to wait.
var ErrUntold = errors.New("the settings of its repository cannot be told now")

// What the looks at the folders of other data than the hook's own event may take: that
// at one folder, and all of them in a process. It is the time for git, which the file
// system gets a part of.
const (
	folderTimeout = 500 * time.Millisecond * timescale.Factor
	// FoldersTimeout is for all folders together.
	FoldersTimeout = time.Second * timescale.Factor
	// fileTimeout is what the file system gets for a folder once that is used up, so
	// that the data of the hook's own repository still goes out.
	fileTimeout = 100 * time.Millisecond * timescale.Factor
)

// folderStores is what StoreFor knows, for the life of the process.
type folderStores struct {
	mu      sync.Mutex
	folders map[string]answered
	repos   []*stored        // those that were found, the event's own first
	took    time.Duration    // for the looks, of FoldersTimeout
	asked   map[string]error // why data waits, or nil, by the slugs that a request was sent for (AskFor)
	over    error            // why nothing more goes out in this process (NothingMore): errFoldersMoved or errLoginOver
}

// answered is what was found for a folder.
type answered struct {
	repo *stored
	err  error
}

// stored is the store for the data of a repository.
type stored struct {
	state *State
	cfg   session.Config
	store session.Store // over the open one, nil until it is asked for
	links *links.Scanner
}

// SendByFolder has what svc sends beside the hook's own event, the waiting events and
// the lines of the transcripts and of Codex's files, go out under the settings of its own
// repository. Without an identity of the server nothing is set for any.
func (p *Process) SendByFolder(svc *ingest.Service) {
	if _, linked := reposettings.IdentityOf(p.Config()); linked {
		svc.StoreFor, svc.LinksFor, svc.Over = p.StoreFor, p.LinksFor, p.NothingMore
	}
}

// StoreFor is the store for data that came from the folder cwd: that of the hook's own
// event inside the top folder of its repository, and else the open one with what the
// settings of the folder's repository say of redaction, content and excluded folders. A
// repository without an answer of the server is asked for first. For a folder in no
// repository those are the machine's own configuration with the folders that Clued Cloud
// excludes. Where nothing will ever tell the repository, without a folder or of one that is
// gone, masked or of another system, they are the strictest of all (reposettings.Strictest).
// The error is ErrUntold, and never one of a context.
func (p *Process) StoreFor(ctx context.Context, cwd string) (session.Store, error) {
	p.repos.mu.Lock()
	defer p.repos.mu.Unlock()
	r, err := p.storedFor(ctx, cwd)
	if err != nil {
		return nil, err
	}
	own, err := p.host.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: the store is not open", ErrUntold)
	}
	if r.state == p.Repo {
		return own, nil
	}
	if r.store == nil {
		r.store = p.host.Capturing(p.host.Opened(), r.cfg)
	}
	return r.store, nil
}

// NothingMore is why nothing more goes out in this process, also of what StoreFor is not
// asked for, or nil: StoreFor found that the login or the excluded folders changed since
// the call began. What was sent until then stays sent.
func (p *Process) NothingMore() error {
	p.repos.mu.Lock()
	defer p.repos.mu.Unlock()
	return p.repos.over
}

// LinksFor is the scanner for the links of an event that StoreFor has a store for.
func (p *Process) LinksFor(ctx context.Context, cwd string) *links.Scanner {
	p.repos.mu.Lock()
	defer p.repos.mu.Unlock()
	r, err := p.storedFor(ctx, cwd)
	if err != nil {
		return nil
	}
	return r.links
}

// storedFor finds the repository of the folder cwd, once in a process also when it
// cannot be told. The caller holds the lock.
func (p *Process) storedFor(ctx context.Context, cwd string) (*stored, error) {
	known := &p.repos
	if known.over != nil {
		return nil, known.over
	}
	if p.Repo != nil && len(known.repos) == 0 {
		known.repos = append(known.repos, &stored{state: p.Repo, cfg: p.Config(), links: links.ScannerFor(p.Config())})
	}
	if found, ok := known.folders[cwd]; ok {
		return found.repo, found.err
	}
	began := p.host.Now()
	r, err := p.findStored(ctx, cwd)
	known.took += p.host.Now().Sub(began)
	if err == nil && r.links == nil {
		r.links = links.ScannerFor(r.cfg)
	}
	if err == nil && !containsAll(p.Config().ExcludePaths, r.cfg.ExcludePaths) {
		// A session can have been in a folder that nothing in this call knows of. The
		// next call has the whole list.
		r, err, known.over = nil, errFoldersMoved, errFoldersMoved
	}
	if errors.Is(err, ErrLoginChanged) {
		err, known.over = errLoginOver, errLoginOver
	}
	if err != nil && !errors.Is(err, ErrUntold) {
		err = fmt.Errorf("%w: %v", ErrUntold, err)
	}
	if known.folders == nil {
		known.folders = map[string]answered{}
	}
	known.folders[cwd] = answered{r, err}
	return r, err
}

// ConfigFor is the configuration that the store of StoreFor goes by. Only tests call it: what
// is stored or sent goes through StoreFor, which also holds back what has to wait.
func (p *Process) ConfigFor(ctx context.Context, cwd string) (session.Config, error) {
	p.repos.mu.Lock()
	defer p.repos.mu.Unlock()
	r, err := p.storedFor(ctx, cwd)
	if err != nil {
		return session.Config{}, err
	}
	return r.cfg, nil
}

// CloseStores forgets the stores of StoreFor: they are over the one that is closed.
func (p *Process) CloseStores() {
	p.repos.mu.Lock()
	defer p.repos.mu.Unlock()
	for _, r := range p.repos.folders {
		if r.repo != nil {
			r.repo.store = nil
		}
	}
}

// errLoginOver is ErrUntold for the whole call.
var errLoginOver = fmt.Errorf("%w: %w", ErrUntold, ErrLoginChanged)

// errFoldersMoved is ErrUntold for the whole call.
var errFoldersMoved = fmt.Errorf("%w: the excluded folders changed during the call", ErrUntold)

func containsAll(list, of []string) bool {
	return !slices.ContainsFunc(of, func(s string) bool { return !slices.Contains(list, s) })
}

// findStored is storedFor for a folder that was not asked for yet.
func (p *Process) findStored(ctx context.Context, cwd string) (*stored, error) {
	known := &p.repos
	id, _ := reposettings.IdentityOf(p.Config())
	if now, linked := reposettings.IdentityOf(p.host.Own()); !linked || now != id {
		return nil, ErrLoginChanged
	}
	// The one for all that no repository can be told for.
	strictest := func() (*stored, error) {
		for _, r := range known.repos {
			if r.state.strictest {
				return r, nil
			}
		}
		state, err := p.strictest("", id)
		if err == nil && !state.isFor(id) {
			err = ErrLoginChanged
		}
		if err != nil {
			return nil, err
		}
		r := &stored{state: state, cfg: state.Applied.Config}
		known.repos = append(known.repos, r)
		return r, nil
	}
	// For a reason that no later call ends the data does not wait either.
	lasting := func(why error) (*stored, error) {
		if reposettings.Lasts(why) == nil {
			return nil, why
		}
		r, err := strictest()
		if err == nil {
			p.Problem(why)
		}
		return r, err
	}
	dir, readable := value.Folder(cwd)
	if !readable || !filepath.IsAbs(dir) || redact.Marked(dir) {
		return strictest()
	}
	left := func() time.Duration { return min(folderTimeout, FoldersTimeout-known.took) }
	began := p.host.Now()
	f, err := within(ctx, max(left(), fileTimeout), func(ctx context.Context) (folderLook, error) { return p.lookAtFolder(ctx, dir) })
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
	limit := left() - p.host.Now().Sub(began)
	if limit <= 0 {
		return nil, errUsedUp
	}
	place, err := within(ctx, limit, func(ctx context.Context) (Place, error) { return p.Place(ctx, f.dir) })
	if err != nil {
		return lasting(err)
	}
	// The request has a limit of its own, and takes nothing from the time of the looks.
	asking := p.host.Now()
	err = p.AskFor(ctx, place, id)
	took := p.host.Now().Sub(asking)
	known.took -= took
	if err != nil {
		return lasting(err)
	}
	if limit = left() - (p.host.Now().Sub(began) - took); limit <= 0 {
		return nil, errUsedUp
	}
	type outcome struct {
		state   *State
		problem error
	}
	o, err := within(ctx, limit, func(ctx context.Context) (outcome, error) {
		state, problem := p.at(ctx, place, id, reposettings.Use{Now: p.host.Now()})
		if !state.isFor(id) {
			return outcome{}, ErrLoginChanged
		}
		if err := p.unread(state, problem); err != nil {
			return outcome{}, err
		}
		return outcome{state, problem}, nil
	})
	if err != nil {
		return nil, err
	}
	if o.problem != nil {
		p.Problem(o.problem)
	}
	for _, r := range known.repos {
		if r.state.Root == o.state.Root && r.state.Project.Slug == o.state.Project.Slug {
			return r, nil
		}
	}
	r := &stored{state: o.state, cfg: o.state.Applied.Config}
	known.repos = append(known.repos, r)
	if why := o.state.notKnown; why != nil && p.HookSession != "" && !leavesOut(ctx, r.cfg, f.dir) {
		p.Problem(why)
	}
	return r, nil
}

// AskFor asks the server for the settings of another repository than the event's,
// once in a process, when no answer for the login id is there (Copy.Unanswered): a
// session can have begun there while the server was away. It is the request, with the
// limit, by which LookUp asks for the event's own, and the same outcomes make the data
// wait (waitsFor): the error says so. A copy that cannot be read is left to unread, and to
// a hook in that repository.
//
// Only what came of a request that was sent, or may have been, is remembered. A checkout
// about which nothing is asked sends none, and another one of the project still does.
//
// It is exported for the tests of cli alone. StoreFor asks by itself, and judges what came of it.
func (p *Process) AskFor(ctx context.Context, place Place, id reposettings.Identity) error {
	known, slug := &p.repos, place.Project.Slug
	c, has := p.Copies().Read(slug)
	if !c.Unanswered(has, p.host.Now(), id) || !has && p.copyThere(slug) {
		return nil
	}
	if err, done := known.asked[slug]; done {
		if err != nil && !p.waitsFor(place, id, AskedNotKept) {
			err = nil
		}
		return err
	}
	type outcome struct {
		how     Renewal
		problem error
	}
	o, err := within(ctx, RenewTimeout, func(ctx context.Context) (outcome, error) {
		ctx, cancel := context.WithTimeout(ctx, RenewTimeout-applyReserve)
		defer cancel()
		how, _, err := p.Renew(ctx, place, id)
		return outcome{how, err}, nil
	})
	if err == nil && ctx.Err() != nil {
		err = errors.New("the time of the capture is over")
	}
	if err != nil { // the request can be on its way all the same
		o = outcome{AskedNotKept, err}
	}
	if o.how.sent() {
		if known.asked == nil {
			known.asked = map[string]error{}
		}
		known.asked[slug] = nil
		if o.how == AskedNotKept {
			known.asked[slug] = o.problem
		}
	}
	if errors.Is(o.problem, ErrLoginChanged) || p.waitsFor(place, id, o.how) {
		return o.problem
	}
	if o.problem != nil {
		p.Problem(o.problem)
	}
	return nil
}
