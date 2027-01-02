package repocall

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// Place is the repository that the folder dir is in.
type Place struct {
	Dir, Root string // Root is the top folder, as reposettings.Top has it
	Project   clientcfg.Project
}

// CallFolder is the folder of the event: the one it names, and else that in which the
// agent ran the hook. It is "" when that is not known either.
func CallFolder(ev *agenthook.Event) string {
	if ev.Session.CWD != "" {
		return ev.Session.CWD
	}
	dir, _ := os.Getwd()
	return dir
}

var errGitLate = errors.New("git did not answer in time")

// ErrConfig is without what the configuration's own error says, which can quote the file. The
// file can have one of the other names of config.DefaultConfigFiles.
var ErrConfig = errors.New("the repository's mind-palace.config.yaml, or the file in its place, does not load")

// Place finds the repository that dir is in and the slug of its project. It is an
// error when git did not say whether there is an origin (gitinfo.LookupOrigin), since the
// slug would be a guess. So is one where git names no top folder beside a .git, but for a
// project that needs no git (knownPlace).
func (p *Process) Place(ctx context.Context, dir string) (Place, error) {
	named, err := p.host.Project(dir)
	if err != nil {
		// Its error can quote the file, which can hold the login of a store.
		return Place{}, ErrConfig
	}
	root, hasTop := reposettings.Top(ctx, dir)
	place := Place{Dir: dir, Root: root, Project: clientcfg.ResolveProject(ctx, dir, named)}
	switch err := place.Project.OriginErr; {
	case ctx.Err() != nil, errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return Place{}, errGitLate
	case err != nil:
		return Place{}, p.gitFailed(ctx, err, dir, hasTop)
	}
	if !hasTop && place.Project.Source != clientcfg.ProjectFromOrigin {
		return p.knownPlace(ctx, place)
	}
	return place, nil
}

// knownPlace is place, the place for a folder that git names no top folder of, when there is
// no .git from it up: then it is in no repository. Else git is not there, or refuses the
// folder, and the project is known only when the repository's own configuration names it,
// which needs no git, and a decision for it confirms the top folder. The name of the
// directory does not count, whatever was decided for it, nor do the folders that were
// excluded there: an origin can have been added or changed since.
func (p *Process) knownPlace(ctx context.Context, place Place) (Place, error) {
	f, err := p.lookAtFolder(ctx, place.Dir)
	if err != nil {
		return Place{}, err
	}
	if there, err := exists(filepath.Join(f.top, ".git")); err != nil {
		return Place{}, err
	} else if !there {
		return place, nil
	}
	id, _ := reposettings.IdentityOf(p.host.Own())
	if place.Project.Source != clientcfg.ProjectFromConfig || !p.Copies().HasDecision(id, f.top, place.Project.Slug) {
		_, err := gitinfo.LookupOrigin(ctx, place.Dir) // of a project from the configuration git was not asked
		if err == nil {
			var root string
			if root, err = gitinfo.LookupRoot(ctx, place.Dir); root != "" { // it named none a moment ago
				return Place{}, errors.New("git named the repository of the folder at the second try only")
			}
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return Place{}, errGitLate
		}
		return Place{}, p.gitFailed(ctx, err, place.Dir, false)
	}
	place.Root = f.top
	return place, nil
}

// gitFailed is why the repository of dir cannot be told, for a git that did not run out of time.
func (p *Process) gitFailed(ctx context.Context, err error, dir string, named bool) error {
	top := dir
	if f, err := p.lookAtFolder(ctx, dir); err == nil {
		top = f.top
	}
	return reposettings.GitFailed(err, top, named)
}

// ownExcludes reports whether the excludePaths of own, for a request the machine's
// configuration without a repository's settings, cover one of the folders. It is the rule by which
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

// folderLook is what the file system says of a folder.
type folderLook struct {
	dir string // the folder; of one that is gone from a repository, the one above it that is there
	top string // the nearest one from it up that has a .git, without symlinks; itself when none has
	// slug is that of remote.project in the configuration for dir, "" without one.
	slug string
	gone bool // it is not there, and no folder above it has a .git
}

// lookAtFolder tells the repository of dir without git.
func (p *Process) lookAtFolder(ctx context.Context, dir string) (folderLook, error) {
	real, told := realpath.Of(ctx, dir, false)
	if !told {
		return folderLook{}, errors.New("its file system does not answer")
	}
	f := folderLook{dir: dir, top: real}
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
	named, err := p.host.Project(f.dir)
	if err != nil {
		return f, ErrConfig
	}
	f.slug = projects.Slug(named)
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
func (r *State) holds(f folderLook) bool {
	if r.Root != f.top {
		return false
	}
	switch r.Project.Source {
	case clientcfg.ProjectFromConfig:
		return f.slug == r.Project.Slug
	case clientcfg.ProjectFromDirectory:
		// The slug is after the folder itself, so one below it is another project, with settings
		// and decisions of its own.
		return f.slug == "" && projects.Slug(filepath.Base(f.dir)) == r.Project.Slug
	}
	return f.slug == ""
}

// within is look, left alone after limit: it can hang where no context reaches, and
// what it finds then goes nowhere, so it must change nothing of the Process. The error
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
