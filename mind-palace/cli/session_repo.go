package cli

import (
	"context"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// startRepoRefresh starts `session repo-settings --refresh` detached; tests replace it.
var startRepoRefresh = func(args []string) error { return detachSelf(args, nil) }

// storingAction is sessionAction for a command that stores or sends what sessions hold,
// once settled is done.
func (a *App) storingAction(settled func(context.Context) error, fn func(ctx context.Context, store session.Store, svc *query.Service) (any, error)) func(*cobra.Command, []string) error {
	run := a.sessionAction(fn)
	return func(cmd *cobra.Command, args []string) error {
		if err := settled(cmd.Context()); err != nil {
			return a.sessionFail(err)
		}
		return run(cmd, args)
	}
}

// watchedStores is stores with watch around each store, one for each.
func watchedStores(stores tail.StoreFor, watch func(session.Store) session.Store) tail.StoreFor {
	if stores == nil {
		return nil
	}
	known := map[session.Store]session.Store{}
	return func(ctx context.Context, cwd string) (session.Store, error) {
		store, err := stores(ctx, cwd)
		if err != nil {
			return nil, err
		}
		if known[store] == nil {
			known[store] = watch(store)
		}
		return known[store], nil
	}
}

// loaded is the outcome of a command that used repocall.Process.StoresByFolder: with a
// session left out its counts are printed with "ok": false, and the reason is the error.
func (a *App) loaded(result any, err error, refused func() error) (any, error) {
	if why := refused(); err == nil && why != nil {
		a.print(a.Stdout, map[string]any{"ok": false, "result": session.JSONTimes(result)})
		return result, why
	}
	return result, err
}

// storingCalls is the sessionmcp.Tools.Storing of a server that started with the login
// began: each call is a process of its own to the rules (repocall.Process.SettleCall), and all
// share the refresh of a stale copy. opened is the server's store without what capturing wraps
// around it.
func (a *App) storingCalls(began reposettings.Identity, opened func() session.Store) func(ctx context.Context, dir string, remembers bool) (session.Store, session.Config, error) {
	return func(ctx context.Context, dir string, remembers bool) (session.Store, session.Config, error) {
		call := New()
		call.Stdout, call.Stderr = a.Stdout, a.Stderr
		call.sess.configPath = a.sess.configPath
		call.proc.RefreshesWith(a.proc)
		return call.proc.SettleCall(ctx, dir, remembers, began, opened)
	}
}

// runSettingsEnv is the value of session.RunSettingsEnv, and whether it is set.
func runSettingsEnv() (string, bool) { return os.LookupEnv(session.RunSettingsEnv) }

// sessionRepoSettingsCmd is `session repo-settings`: what this machine has of the settings
// that Clued Cloud gives a repository, and the request for them.
func (a *App) sessionRepoSettingsCmd() *cobra.Command {
	var cwd string
	var refresh bool
	c := &cobra.Command{
		Use:   "repo-settings [--cwd dir] [--refresh]",
		Short: "Show whether this machine has settings of Clued Cloud for a repository, and ask for them with --refresh",
		Long: `Prints the project of the repository of --cwd (the working directory by
default), the state of the copy that this machine keeps of its settings, and
when the server last gave or confirmed them (null for never). The state is none
(no answer), other (the answer is for another server or login), undecided (a
checkout without an origin, whose settings nobody has allowed here), fresh, or
expired (older than 24 hours: only what protects still applies).

With --refresh it asks the server first, for at most 10 seconds, and refresh
says what came of it, or why nothing was asked: in local mode, on a machine that
is not linked, less than a minute after a request that brought no answer, for a
folder that the machine's own excludePaths cover, and for one in no git
repository where nobody has allowed a project. In a checkout without an origin
that nobody has allowed it asks, and says that nothing of the answer applies there. Commands and MCP servers start it in the background when the copy is
missing or older than 10 minutes. problem is there when something could not be
read. The exit code is 0 in all these cases.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a.proc.NoRefresh = true
			dir := workingDir()
			if cwd != "" {
				var err error
				if dir, err = filepath.Abs(cwd); err != nil {
					return a.sessionBadRequest(err.Error())
				}
			}
			a.ok(a.proc.Report(cmd.Context(), dir, refresh))
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&cwd, "cwd", "", "a directory of the repository (default: the working directory)")
	f.BoolVar(&refresh, "refresh", false, "ask the server for the settings first")
	return c
}
