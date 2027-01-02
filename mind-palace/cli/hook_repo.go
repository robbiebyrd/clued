package cli

import (
	"context"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memory"
	"github.com/robbiebyrd/clued/mind-palace/session/repocall"
)

// repoHost is what the rules for a repository's settings (session/repocall) get from this
// process. The functions read the App when they are called: the flags are not read yet when
// New makes its Process.
func (a *App) repoHost() repocall.Host {
	return repocall.Host{
		ConfigPath: func() string { return a.sess.configPath },
		Own:        a.ownSessionConfig,
		Project: func(dir string) (string, error) {
			cfg, err := a.loadConfigIn(dir)
			if err != nil {
				return "", err
			}
			return cfg.Remote.Project, nil
		},
		NoCapture:   session.NoCapture,
		RunSettings: runSettingsEnv,
		WorkingDir:  workingDir,
		Folder:      callFolder,
		Now:         time.Now,
		Sender: func(own session.Config) (repocall.Sender, bool) {
			client, ok := remote.FromConfig(own)
			return client, ok
		},
		Log: func(problem string) { hookLog{path: a.hookLogPath()}.writeOnce(problem) },
		Refresh: func(dir string) error {
			return startRepoRefresh([]string{"session", "repo-settings", "--refresh", "--cwd", dir, "--config", a.sess.configPath})
		},
		Connect: func(ctx context.Context, cfg session.Config) (session.Store, error) {
			return openSessionStore(ctx, cfg)
		},
		Open:      a.sessionStore,
		Opened:    func() session.Store { return a.sess.opened },
		Capturing: a.capturing,
		Memory:    func(store session.Store) *memory.Service { return a.memoryService(store, "") },
		Digest:    a.digestService,
	}
}

// lookUpRepo is the work of beforeListeners; a test makes it hang.
var lookUpRepo = (*repocall.Process).LookUp

// beforeListeners is the step of a hook run before its listeners
// (repocall.Process.BeforeListeners).
func (a *App) beforeListeners(ctx context.Context, ev *agenthook.Event, background bool) {
	a.proc.BeforeListeners(ctx, ev, background, lookUpRepo)
}
