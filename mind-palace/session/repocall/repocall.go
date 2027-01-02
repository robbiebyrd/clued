// Package repocall holds the rules by which one process of clued, a hook call, a command or
// an MCP server, goes by the settings that Clued Cloud gives the repositories whose data it
// handles: which repository a folder is in, what applies there, what may be stored or sent and
// what waits, what goes out under the strictest settings since nothing will ever tell its
// repository, and what a command refuses. What the settings are and how their copies are
// kept is of the package reposettings.
//
// A Process is what one process knows. Its entrypoint, cli, makes one for each process, hands
// it what it reads, opens and writes with (Host), and translates: the package reads no flag and
// no environment variable, prints nothing, and imports no entrypoint.
package repocall

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/digest"
	"github.com/robbiebyrd/clued/mind-palace/session/memory"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// Host is what an entrypoint hands over. Each function is called when a rule needs its
// answer and not before, since what it reads can change during a call. Those that read a
// folder or the config file are also called by a look that was left behind (within), beside
// the rest of the process.
type Host struct {
	// ConfigPath is the clued config file, which the copies are beside.
	ConfigPath func() string
	// Own is the machine's own configuration as it is now, without anything that Clued Cloud
	// sets for a repository.
	Own func() session.Config
	// Project is remote.project in the mind-palace configuration for the folder dir, "" for
	// none. Its error can quote the file.
	Project func(dir string) (string, error)
	// NoCapture reports whether this is the run of an engine of clued (session.NoCapture).
	NoCapture func() bool
	// RunSettings is the value of session.RunSettingsEnv, and whether it is set.
	RunSettings func() (string, bool)
	// WorkingDir is the working directory, a relative one when it cannot be told.
	WorkingDir func() string
	// Now is the clock.
	Now func() time.Time
	// Sender is the client for the server of own, false when no requests can be sent with it.
	Sender func(own session.Config) (Sender, bool)
	// Log writes a problem to hook.log, unless the end of the log has it.
	Log func(problem string)
	// Refresh starts `session repo-settings --refresh` for the folder dir, detached.
	Refresh func(dir string) error

	// Connect opens a store as cfg says, without what Capturing wraps around it.
	Connect func(ctx context.Context, cfg session.Config) (session.Store, error)
	// Open is the store of this process, opened by Process.Config and wrapped by Capturing, and
	// Opened the one inside it.
	Open   func(ctx context.Context) (session.Store, error)
	Opened func() session.Store
	// Capturing wraps a store that this machine writes to, as cfg says.
	Capturing func(store session.Store, cfg session.Config) session.Store
	// Memory and Digest are the services over store by Process.Config as it is now. They are
	// only read from here.
	Memory func(store session.Store) *memory.Service
	Digest func(store session.Store) *digest.Service
}

// Sender sends the request for the settings of a repository. Authenticate exchanges the
// login for what the requests carry, before the first of them.
type Sender interface {
	reposettings.Sender
	Authenticate(ctx context.Context) error
}

// Process is what one process knows of the settings of repositories. Of the exported fields
// only NoRefresh is the entrypoint's to set. The rules here set the others, which are exported
// for the tests of cli alone: code there may read them and must not set them, since waiting
// data could go out then, or data under other settings than its repository's.
type Process struct {
	host Host
	// Cfg is set in a hook, and by Settle; not by cli. Config reads it.
	Cfg *session.Config
	// Repo is what Clued Cloud sets for the repository that Cfg is for, nil when
	// Cfg is the machine's (LoadMachine). Not for cli to set.
	Repo *State
	// FoldersErr is reposettings.ErrFoldersUnknown when Cfg lacks the folders that Clued
	// Cloud excludes in other repositories, because their file cannot be read. Not for cli
	// to set: without it the data that waits for them goes out (HoldsBack).
	FoldersErr error
	// Untold says that the step before the listeners could not tell the repository of a
	// hook's event, on a linked machine (BeforeListeners). Not for cli to set: without it
	// the data that waits for the repository goes out (HoldsBack).
	Untold bool
	// HookSession is the session of the hook that this process is, "" for none (Problem).
	// BeforeListeners sets it, not cli.
	HookSession string
	// capture is what becomes of what this hook's event captures, and folder where that is
	// (Shown). BeforeListeners sets them.
	capture fate
	folder  string
	// call is when this hook or storing command began, and whose background run it is: what
	// its own event tells the user does not apply in it. BeforeListeners and Settle set it.
	call reposettings.Call
	// NoRefresh keeps this process from starting the refresh of a stale copy: it is that
	// refresh (Host.Refresh), or a command that is documented to contact nobody or to
	// read only what is on this machine. The entrypoint sets it.
	NoRefresh bool
	// looks keeps this process from writing anything: it only shows what there is (Report).
	looks bool
	// unkept is the answers of the server that could not be written (Copies).
	unkept reposettings.Unkept
	// repos is the stores for data of other repositories than the event's (StoreFor).
	repos folderStores
	// command is the configuration of a process that is no hook, until Settle sets Cfg.
	command command
	// refresh is shared by the calls of an MCP server.
	refresh *refresh
}

// New is a process that knows nothing yet.
func New(host Host) *Process { return &Process{host: host, refresh: &refresh{}} }

// RefreshesWith has p and q start the refresh of a stale copy as one process does. It is for
// the calls of an MCP server, which are a Process each.
func (p *Process) RefreshesWith(q *Process) { p.refresh = q.refresh }

// Config is the capture configuration. In a hook run it is that of the event's
// repository (BeforeListeners), in a command that stores that of the repository it stores
// for (Settle), and in every other process that of the working directory's, as it is now
// (commandConfig).
func (p *Process) Config() session.Config {
	if p.Cfg != nil {
		return *p.Cfg
	}
	return p.commandConfig()
}

// LoadMachine sets the configuration of a process that has no repository: the
// machine's own, on a linked machine with the folders that Clued Cloud excludes in any
// of its checkouts. Without these FoldersErr is set, which the caller tells.
func (p *Process) LoadMachine() {
	cfg, err := p.machineConfig()
	p.Cfg, p.FoldersErr = &cfg, err
}

// machineConfig is the configuration of LoadMachine. The error is FoldersErr.
func (p *Process) machineConfig() (session.Config, error) {
	cfg := p.host.Own()
	id, linked := reposettings.IdentityOf(cfg)
	if !linked {
		return cfg, nil
	}
	folders, err := p.Copies().Folders(id)
	cfg.ExcludePaths = reposettings.JoinFolders(cfg.ExcludePaths, folders)
	return cfg, err
}

// Copies keeps the copies beside the config file. It gets the folder as it is: a
// relative one, which a hook would look for in the repository, is refused there.
func (p *Process) Copies() reposettings.Store {
	return reposettings.Store{Dir: filepath.Dir(p.host.ConfigPath()), Unkept: &p.unkept, Call: p.call}
}

// Problem writes a problem with the settings of a repository to hook.log, once as long as
// it stays the same, in a hook once for a session. err must hold no credential and nothing
// of an answer.
func (p *Process) Problem(err error) {
	where := "repository settings"
	if p.HookSession != "" {
		where += " session=" + p.HookSession
	}
	p.host.Log(where + ": " + p.Plainly(err))
}

// HoldsBack reports whether this call may send nothing of what the sessions hold: it
// cannot tell the repository of its event, or not in which folders a session must not
// have been. Nothing that it knows of the excluded sessions may be written down then
// either, since it goes by a list that can be too short.
func (p *Process) HoldsBack() bool { return p.Untold || p.FoldersErr != nil }

// logoutWait is how long a logout waits for the lock of the copies, which each write holds for a
// moment: nobody removes them after it.
const logoutWait = 5 * time.Second

// Logout removes what this machine keeps of the settings of repositories, whoever they are
// for. It is for after the token was revoked and the config written, so its error says what is
// left to remove: another logout can find no server to log out of.
func (p *Process) Logout(ctx context.Context) error {
	store := p.Copies()
	store.LockWait = logoutWait
	err := store.Logout(ctx)
	if err == nil {
		return nil
	}
	return fmt.Errorf("the logout is done, but not all that is kept of the settings of repositories could be removed (%s); remove %s beside the clued config file by hand",
		p.Plainly(err), strings.Join(reposettings.LogoutFiles, ", "))
}

func (p *Process) beside(name string) string {
	return filepath.Join(filepath.Dir(p.host.ConfigPath()), name)
}

// Plainly is err in one sentence for the user or an agent: without a path of the config
// folder. What is damaged says itself how to repair it (reposettings.Unreadable).
func (p *Process) Plainly(err error) string {
	if why := reposettings.Lasts(err); why != nil {
		return why.Error() // the same, whatever it stopped
	}
	text := err.Error()
	var file *fs.PathError
	if errors.As(err, &file) {
		text = strings.ReplaceAll(text, file.Path, filepath.Base(file.Path))
	}
	var link *os.LinkError
	if errors.As(err, &link) {
		text = strings.NewReplacer(link.Old, filepath.Base(link.Old), link.New, filepath.Base(link.New)).Replace(text)
	}
	text = strings.ReplaceAll(text, filepath.Dir(p.host.ConfigPath())+string(filepath.Separator), "")
	return text
}
