package repocall

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

const (
	// LookTimeout is what git and the file system get to tell the repository of a
	// command that reads, which goes on without it then.
	LookTimeout = time.Second * timescale.Factor
	// lookAgain is after how long a process that runs on looks again at a folder of
	// which no repository could be told.
	lookAgain = time.Minute
	// refreshTimeout is for `session repo-settings --refresh`, which nobody waits for.
	refreshTimeout = 10 * time.Second
)

// command is the configuration of a process that is no hook: that of the repository
// of its working directory. The tool calls of an MCP server ask for it at the same time.
type command struct {
	mu     sync.Mutex
	cfg    *session.Config
	linked bool
	// marks is what the files that cfg came from were like, by their paths.
	marks map[string]fileMark
	until time.Time // cfg is built again then, also when they are as they were
	// repo is the repository whose copy can be asked for, nil when none can.
	repo *State
}

// refresh is when this process last started a refresh.
type refresh struct {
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

// commandConfig is Config outside a hook. In local mode it is the machine's own
// configuration, loaded once. On a linked machine it is built again when a file that it
// came from has changed, and by itself at least every RenewEvery; else a call costs the
// look at these files. No call waits for the server.
func (p *Process) commandConfig() session.Config {
	c := &p.command
	c.mu.Lock()
	defer c.mu.Unlock()
	now := p.host.Now()
	if c.cfg == nil || c.linked && (!now.Before(c.until) || c.changed()) {
		p.buildCommandConfig(now)
	}
	if c.repo != nil {
		p.refreshCopy(c.repo, now)
	}
	return *c.cfg
}

func (c *command) changed() bool {
	for path, mark := range c.marks {
		if markOf(path) != mark {
			return true
		}
	}
	return false
}

// buildCommandConfig makes the configuration of commandConfig, whose lock the caller holds.
// Whose settings apply in the working directory is told as for a hook's event from there,
// one that the agent waits for and that asks the server nothing (LookUp).
func (p *Process) buildCommandConfig(now time.Time) {
	c := &p.command
	own := p.host.Own()
	var id reposettings.Identity
	if id, c.linked = reposettings.IdentityOf(own); !c.linked {
		c.cfg, c.repo = &own, nil
		return
	}
	store, dir := p.Copies(), p.host.WorkingDir()
	marks := map[string]fileMark{}
	for _, path := range []string{p.beside(reposettings.FoldersFile), p.beside(reposettings.DecisionsFile)} {
		marks[path] = markOf(path)
	}
	type found struct {
		state    *State
		asks     bool
		problems []error // told here, since a look that is left behind must change nothing
	}
	f, err := within(context.Background(), LookTimeout, func(ctx context.Context) (found, error) {
		if !filepath.IsAbs(dir) {
			return found{}, errNoWorkingDir
		}
		o := p.LookUp(ctx, id, &agenthook.Event{Session: agenthook.Session{CWD: dir}}, false)
		if o.State == nil || o.State.strictest {
			return found{state: o.State, problems: o.Problems}, nil
		}
		why, err := p.whyNotAsked(ctx, o.State.place(), id)
		return found{o.State, err == nil && why == "", o.Problems}, nil
	})
	if err != nil {
		f.problems = []error{err}
	}
	for _, problem := range f.problems {
		p.Problem(problem)
	}
	c.marks, c.until, c.repo = marks, now.Add(lookAgain), nil
	if f.state == nil {
		cfg, foldersErr := p.machineConfig()
		if foldersErr != nil {
			p.Problem(foldersErr)
		}
		c.cfg, p.FoldersErr = &cfg, foldersErr
		return
	}
	if p.FoldersErr = f.state.foldersErr; p.FoldersErr != nil {
		p.Problem(p.FoldersErr)
	}
	c.cfg, c.until = &f.state.Applied.Config, now.Add(reposettings.RenewEvery)
	if f.asks {
		c.repo = f.state
	}
	if end := f.state.Copy.LastAnswered.Add(reposettings.Lifetime); end.After(now) && end.Before(c.until) {
		c.until = end.Add(time.Millisecond)
	}
	path := store.Path(f.state.Project.Slug)
	marks[path] = markOf(path)
	if latest, _ := store.Read(f.state.Project.Slug); latest.Fetch != f.state.Copy.Fetch || !latest.Checked.Equal(f.state.Copy.Checked) {
		c.until = now // it was written between the two looks
	}
}

var errNoWorkingDir = errors.New("the working directory cannot be told")

// refreshCopy starts the refresh of r's copy when that is missing or stale, at most once in
// RenewEvery for a process. The process does not wait for it.
func (p *Process) refreshCopy(r *State, now time.Time) {
	// Without the folder of a config file no copy can be kept.
	if p.NoRefresh || p.host.ConfigPath() == "" || p.host.NoCapture() || r.Has && !r.Copy.Stale(now, r.ID) {
		return
	}
	started := p.refresh
	started.mu.Lock()
	defer started.mu.Unlock()
	if !started.at.IsZero() && now.Sub(started.at) < reposettings.RenewEvery {
		return
	}
	started.at = now
	if err := p.host.Refresh(r.Dir); err != nil {
		p.Problem(errors.New("the refresh could not be started"))
	}
}
