package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/repocall"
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

// sayLeftOut writes a line on stderr when a load left out content, as the settings say. The
// command succeeds then, and nothing but this line and its counts tells that the files still
// are the only place of it. keep names them.
func (a *App) sayLeftOut(n redact.ContentLeftOut, keep string) {
	if n == (redact.ContentLeftOut{}) {
		return
	}
	where, whose := "in the store", "the machine's own configuration"
	if a.sessionConfig().Remote() {
		where, whose = "on the server", whose+" or in the settings that Clued Cloud gives a repository"
	}
	fmt.Fprintf(a.Stderr, "mind-palace: content was left out and is not %s (transcript lines: %d, subagent lines: %d, blobs: %d), because the settings that apply on this machine store no content: captureContent is off in %s. Keep %s.\n",
		where, n.Lines, n.SubagentLines, n.Blobs, whose, keep)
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

// sessionRepoSettingsCmd is `session repo-settings`: what Clued Cloud sets for a repository and
// what of it applies, and what a person decides about it. The rules are repocall.Process.Report's.
func (a *App) sessionRepoSettingsCmd() *cobra.Command {
	var cwd string
	var ask repocall.Ask
	var deny bool
	c := &cobra.Command{
		Use:   "repo-settings [--cwd dir] [--refresh] [--allow | --deny] [--accept]",
		Short: "Show what Clued Cloud sets for a repository and what of it applies here, and decide about it",
		Long: `Prints what Clued Cloud sets for the repository of --cwd (the working directory
by default), from the copy on this machine. settings has each key with its
value, the machine's own, where it is from, whether it applies, and why not.
notes and guidance are the texts of the workspace and the project (none with
cloudContext off). folders are the ones that Clued Cloud excludes here, and
those of any repository that it no longer excludes and that stay excluded until
you were told. capture is there when what a session captures here waits, or
goes out under stricter settings, and capture_reason says why. problem is there
when something could not be read.

state is local (local mode), none (no answer), other (the answer is for another
server or login), undecided (a checkout whose project is not that of its git
origin, and nobody has allowed its settings here), fresh, or expired (older
than 24 hours: only what protects still applies).

Without another flag it changes nothing and asks no server.

--refresh asks the server first, for at most 10 seconds; refresh says what came
of it, or why nothing was asked. Commands and MCP servers start it in the
background when the copy is missing or older than 10 minutes.

--allow and --deny record whether the settings may apply in a checkout whose
project is not that of its git origin. They hold for the whole checkout, for
the project, and for the workspace or account that the settings are from
(authority). When no copy names one the server is asked first.

--accept is for an agent without clued's hooks, which tells you nothing at the
start of a session. It prints, in accepted, the values that let more leave this
machine and the folders that are captured again, ten at most, and then records
that you were told: from the next call on they apply. What could not be printed
is not recorded as accepted; a yes of --allow stands. In a checkout that needs a
yes and has none the folders are accepted alone, and not_accepted says why the
values are not.

The exit code is 0 whatever the state is, 2 when a flag makes no sense here, and
10 when something could not be recorded or printed.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a.proc.NoRefresh = true
			if ask.Allow && deny {
				return a.sessionBadRequest("--allow and --deny exclude each other")
			}
			ask.Decide = ask.Allow || deny
			dir := workingDir()
			if cwd != "" {
				var err error
				if dir, err = filepath.Abs(cwd); err != nil {
					return a.sessionBadRequest(err.Error())
				}
			}
			res, told, err := a.proc.Report(cmd.Context(), dir, ask)
			if refusal, ok := errors.AsType[*repocall.Refusal](err); ok {
				return a.sessionBadRequest(refusal.Error())
			} else if err != nil {
				return a.sessionFail(errors.New(a.proc.Plainly(err)))
			}
			if err := a.write(a.Stdout, map[string]any{"ok": true, "result": session.JSONTimes(res)}); err != nil {
				if ask.Accept {
					err = fmt.Errorf("nothing was recorded as accepted, because it could not be printed: %w", err)
				}
				if ask.Decide {
					answer := "yes"
					if deny {
						answer = "no"
					}
					err = fmt.Errorf("the %s for this checkout is recorded, and stands; %w", answer, err)
				}
				return a.sessionFail(err)
			}
			if err := a.proc.KeepAccepted(cmd.Context(), told); err != nil {
				return a.sessionFail(fmt.Errorf("what was printed in accepted could not be recorded, or not all of it, and what was not does not apply: %s", a.proc.Plainly(err)))
			}
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&cwd, "cwd", "", "a directory of the repository (default: the working directory)")
	f.BoolVar(&ask.Refresh, "refresh", false, "ask the server for the settings first")
	f.BoolVar(&ask.Allow, "allow", false, "let the settings apply in this checkout, whose project is not that of its git origin")
	f.BoolVar(&deny, "deny", false, "refuse them in this checkout")
	f.BoolVar(&ask.Accept, "accept", false, "record that you were told of the values and folders it prints in accepted, so that they apply")
	return c
}
