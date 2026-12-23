package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/register"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// codexFlags are the file locations `hook install|check|uninstall` take.
type codexFlags struct {
	agent, hooksFile, configToml, recordFile, launcher string
}

func (f *codexFlags) bind(c *cobra.Command) {
	c.Flags().StringVar(&f.agent, "agent", "", "the agent whose hooks to manage: codex")
	c.Flags().StringVar(&f.hooksFile, "hooks-file", "", "Codex's hooks.json (default $CODEX_HOME or ~/.codex)")
	c.Flags().StringVar(&f.configToml, "config-toml", "", "Codex's config.toml (default $CODEX_HOME or ~/.codex)")
	c.Flags().StringVar(&f.recordFile, "record-file", "", "what clued wrote (default <config dir>/codex-hooks.json)")
	c.Flags().StringVar(&f.launcher, "launcher", "", "the hook launcher the entries run (default <config dir>/bin/clued-hook)")
}

// options resolves the flags: the record and the launcher live next to the
// config file unless given.
func (f *codexFlags) options(a *App) (register.CodexOptions, error) {
	if f.agent != "codex" {
		return register.CodexOptions{}, a.fail(&service.Error{Kind: service.KindBadRequest, Message: fmt.Sprintf("--agent must be codex, got %q", f.agent)})
	}
	path := a.sess.configPath
	if path == "" {
		path = session.DefaultConfigPath()
	}
	dir := filepath.Dir(absPath(path))
	o := register.CodexOptions{HooksFile: f.hooksFile, ConfigToml: f.configToml, RecordFile: f.recordFile, Launcher: f.launcher}
	if o.RecordFile == "" {
		o.RecordFile = filepath.Join(dir, register.CodexRecordName)
	}
	if o.Launcher == "" {
		o.Launcher = filepath.Join(dir, "bin", register.LauncherName)
	}
	return o, nil
}

func (a *App) hookInstallCmd() *cobra.Command {
	var f codexFlags
	c := &cobra.Command{
		Use:   "install --agent codex",
		Short: "Install clued's hooks into Codex's hooks.json",
		Long: `Writes one entry per event into Codex's hooks.json, after the user's own
entries (their content is kept; the file's formatting is normalised: two-space
indent, top-level keys and event names sorted), each running the launcher's
'hook run --agent codex', records what it wrote in <config dir>/codex-hooks.json
and writes Codex's trust table (config.toml) for them. Safe to run again.
Prints {"ok": true, "result": {"hooksFile": …, "entries": n, "notTrusted": n}},
notTrusted counting the entries left untrusted or modified.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			o, err := f.options(a)
			if err != nil {
				return err
			}
			if err := register.CodexInstall(a.hookRegistry(), o); err != nil {
				return a.fail(err)
			}
			res, err := register.CodexCheck(a.hookRegistry(), o)
			if err != nil {
				return a.fail(err)
			}
			r, err := o.Resolve()
			if err != nil {
				return a.fail(err)
			}
			// notTrusted counts the entries Codex will not run as written: no
			// current trust row, or edited since. An unreachable launcher
			// (register-hooks writes it after the install) is no trust
			// failure; hook check reports it.
			notTrusted := 0
			for _, e := range res {
				if e.State == register.CheckUntrusted || e.State == register.CheckModified {
					notTrusted++
				}
			}
			a.ok(map[string]any{"hooksFile": r.HooksFile, "entries": countEntries(res), "notTrusted": notTrusted})
			return nil
		},
	}
	f.bind(c)
	return c
}

func (a *App) hookCheckCmd() *cobra.Command {
	var f codexFlags
	c := &cobra.Command{
		Use:   "check --agent codex",
		Short: "Report the state of clued's Codex hook entries",
		Long: `Reports, per event, whether clued's entry is ok, missing, outdated,
unreachable (its launcher's plugin-root names no clued plugin), untrusted,
modified or foreign (an entry that runs clued's launcher without being in the
record). A current entry is ok when config.toml's trust table holds the hash
clued computes for it, else untrusted. That hash is clued's reimplementation
of Codex's: a Codex that hashes differently skips the entry while this says
ok; only /hooks in Codex listing the entries Active without a review proves
it. Exits 0 whatever the states are; the states are the answer:
{"ok": true, "result": {"entries": [{"event", "state", "reason", "next"}]}}.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			o, err := f.options(a)
			if err != nil {
				return err
			}
			res, err := register.CodexCheck(a.hookRegistry(), o)
			if err != nil {
				return a.fail(err)
			}
			rows := make([]map[string]any, 0, len(res))
			for _, r := range res {
				rows = append(rows, map[string]any{"event": r.Event, "state": r.State, "reason": r.Reason, "next": r.Next})
			}
			a.ok(map[string]any{"entries": rows})
			return nil
		},
	}
	f.bind(c)
	return c
}

func (a *App) hookUninstallCmd() *cobra.Command {
	var f codexFlags
	c := &cobra.Command{
		Use:   "uninstall --agent codex",
		Short: "Remove clued's entries from Codex's hooks.json",
		Long: `Removes the entries the record lists (those still as clued wrote them),
keeps every other entry and deletes the record. Does nothing without a record.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			o, err := f.options(a)
			if err != nil {
				return err
			}
			if err := register.CodexUninstall(o); err != nil {
				if !errors.Is(err, register.ErrTomlUnparsable) {
					return a.fail(err)
				}
				// The hooks and the record are gone; only the trust rows stay.
				a.ok(map[string]any{"uninstalled": true, "warning": err.Error() + ": clued's trust rows were left in it"})
				return nil
			}
			a.ok(map[string]any{"uninstalled": true})
			return nil
		},
	}
	f.bind(c)
	return c
}

// countEntries counts the entries a check found clued's own (all but foreign).
func countEntries(res []register.CheckResult) int {
	n := 0
	for _, r := range res {
		if r.State != register.CheckForeign && r.State != register.CheckMissing {
			n++
		}
	}
	return n
}

// codexHooksState summarises CodexCheck for the prime report: "" when clued
// installed no Codex hooks (no record), "ok" when every entry is, else the
// first state that is not ok with its next step.
func (a *App) codexHooksState() (state, next string) {
	f := codexFlags{agent: "codex"}
	o, err := f.options(a)
	if err != nil {
		return "", ""
	}
	if r, err := o.Resolve(); err != nil {
		return "", ""
	} else if _, err := os.Stat(r.RecordFile); err != nil {
		return "", ""
	}
	res, err := register.CodexCheck(a.hookRegistry(), o)
	if err != nil {
		return "unreadable", err.Error()
	}
	for _, r := range res {
		if r.State != register.CheckOK {
			return string(r.State), r.Next
		}
	}
	return "ok", ""
}
