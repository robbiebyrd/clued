package repocall

import (
	"context"
	"errors"
	"fmt"

	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// State is what Clued Cloud sets for the repository of a folder, and what of it
// applies there.
type State struct {
	Dir, Root string // the folder, and its repository's top folder (reposettings.Root)
	Project   clientcfg.Project
	ID        reposettings.Identity // the login that it is for
	Copy      reposettings.Copy
	Has       bool // there is a copy
	Applied   reposettings.Applied
	// foldersErr is Process.FoldersErr, for the configuration of Applied.
	foldersErr error
	// notKnown is why Applied has nothing of the repository when the server was asked and gave no
	// answer (reposettings.Store.NotKnown), and nil otherwise.
	notKnown error
	// strictest is set when nothing tells the repository: Applied has only the
	// configuration of reposettings.Strictest then, and the rest is empty.
	strictest bool
}

// isFor reports whether r was built for a machine linked as id. Its configuration was read
// after the call began.
func (r *State) isFor(id reposettings.Identity) bool {
	built, linked := reposettings.IdentityOf(r.Applied.Config)
	return linked && built == id
}

// strictest is the state for a folder of which nothing tells the repository.
func (p *Process) strictest(dir string, id reposettings.Identity) (*State, error) {
	cfg, err := p.Copies().Strictest(p.host.ConfigPath(), id)
	if err != nil {
		return nil, err
	}
	return &State{Dir: dir, ID: id, strictest: true, Applied: reposettings.Applied{Config: cfg, Own: p.host.Own()}}, nil
}

// StateFor is the settings of the repository that dir is in, from the copy on disk,
// over the machine's own configuration. use says when they are used; Root, Allowed and Call
// are filled in here. It is nil when the machine is not linked to a server, and after
// a problem, which is in hook.log.
func (p *Process) StateFor(ctx context.Context, dir string, use reposettings.Use) *State {
	id, linked := reposettings.IdentityOf(p.host.Own())
	if !linked {
		return nil
	}
	place, err := p.Place(ctx, dir)
	if err != nil {
		p.Problem(err)
		return nil
	}
	r, err := p.at(ctx, place, id, use)
	for _, problem := range []error{err, r.foldersErr} {
		if problem != nil {
			p.Problem(problem)
		}
	}
	return r
}

// at is StateFor for the repository at place, on a machine linked as id. The folders
// that the copy excludes are kept for every other process, and theirs are in this
// configuration. The error is of the keeping alone: there is a state all the same, with
// the folders of this checkout and those that were kept before, or with foldersErr when
// these cannot be read.
func (p *Process) at(ctx context.Context, place Place, id reposettings.Identity, use reposettings.Use) (*State, error) {
	r := &State{Dir: place.Dir, Root: place.Root, Project: place.Project, ID: id}
	store := p.Copies()
	r.Copy, r.Has = store.Read(r.Project.Slug)
	if store.NotKnown(r.Project.Slug, r.Copy, r.Has, id) {
		r.notKnown = fmt.Errorf("the server gave no answer about the settings of %s, and this machine has none from before; "+
			"what a session captures there goes out under the machine's own settings until the server answers", r.Project.Slug)
	}
	use.Root, use.Call = r.Root, p.call
	use.Allowed = r.Project.Source == clientcfg.ProjectFromOrigin
	var err error
	if !use.Allowed && r.Has {
		use.Allowed, err = store.Allowed(id, r.Root, r.Project.Slug, r.Copy.Answer.Authority())
	}
	r.Applied = reposettings.Effective(p.host.ConfigPath(), r.Copy, r.Has, id, use)
	folders := r.Applied.Excluded()
	// What could not be read, a copy or a yes, retires no folder, and a copy that may not be
	// written has them for this call alone.
	if err == nil && r.Has && r.Copy.Told(id) && !r.Copy.InHand && !p.looks {
		err = store.KeepFolders(ctx, id, r.Root, r.Project.Slug, folders, func() (reposettings.Identity, bool) {
			// Asked under the lock of the copies. When another process has renewed this
			// one since, its folders are the present ones, and that process keeps them.
			if now, _ := store.Read(r.Project.Slug); now.Fetch != r.Copy.Fetch {
				return reposettings.Identity{}, false
			}
			return reposettings.IdentityOf(p.host.Own())
		})
		if errors.Is(err, reposettings.ErrNotLinked) {
			err = nil
		}
	}
	kept, foldersErr := store.Folders(id)
	if r.foldersErr = foldersErr; foldersErr != nil && errors.Is(err, reposettings.ErrFoldersUnknown) {
		err = nil // the same problem
	}
	r.Applied.Config.ExcludePaths = reposettings.JoinFolders(r.Applied.Own.ExcludePaths, append(kept, folders...))
	return r, err
}

// copyThere reports whether there is a file of a copy for slug, or that cannot be told.
func (p *Process) copyThere(slug string) bool {
	there, err := p.Copies().There(slug)
	return there || err != nil
}

// unread is why the state of a repository cannot be taken for what is set there:
// something that is there could not be read. problem is the error of at.
func (p *Process) unread(r *State, problem error) error {
	switch {
	case r.foldersErr != nil:
		return r.foldersErr
	case problem != nil && r.Applied.State == reposettings.StateUndecided:
		return problem
	case !r.Has && p.copyThere(r.Project.Slug):
		if err := p.Copies().Unreadable(r.Project.Slug); err != nil {
			return err
		}
		return errors.New("the copy of its settings came during the call")
	}
	return nil
}

func (r *State) place() Place {
	return Place{Dir: r.Dir, Root: r.Root, Project: r.Project}
}
