package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/register"
	"github.com/robbiebyrd/clued/mind-palace/session/repocall"
)

// claudeStatics are the plugin's own bash hooks that hooks.json registers
// next to the listeners.
var claudeStatics = []register.StaticEntry{
	{Event: "SessionStart", Command: `"${CLAUDE_PLUGIN_ROOT}/hooks/check-setup"`},
	{Event: "SessionStart", Command: `"${CLAUDE_PLUGIN_ROOT}/hooks/session-start"`, Async: true},
}

// hookGenerateCmd is `hook generate --agent claude-code [--out file]`: the
// plugin's hooks/hooks.json, rendered from the listener registry.
func (a *App) hookGenerateCmd() *cobra.Command {
	var agent, out string
	c := &cobra.Command{
		Use:   "generate",
		Short: "Print the hook registration of an agent, generated from the listener registry",
		Long: `Renders the registration of --agent from the listeners of 'hook run': for
claude-code, the plugin's hooks/hooks.json (one synchronous 'hook run' entry
per event a synchronous listener selects, with the union of their tool names
as its matcher and their timeouts summed as its timeout, at a session start
with the 2 seconds of the step before them, and the asynchronous event-relay
entry). It prints it, or writes it to --out. 'go generate ./cli'
regenerates the checked-in file; a test fails when it is stale.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if agent != "claude-code" {
				if agent == "codex" {
					return errors.New("hook generate: Codex hooks are not generated; `hook install --agent codex` installs them")
				}
				return fmt.Errorf("hook generate: --agent must be claude-code, got %q", agent)
			}
			// What a session start does before its listeners takes time of its
			// entry as well, and is counted as one of them.
			reg := a.hookRegistry()
			if err := reg.Add(agenthook.Listener{
				Name: "before-listeners", Kinds: []agenthook.Kind{agenthook.KindSessionStart}, Timeout: repocall.RenewTimeout,
				Handle: func(context.Context, *agenthook.Event) (agenthook.Response, error) { return agenthook.Response{}, nil },
			}); err != nil {
				return fmt.Errorf("hook generate: %w", err)
			}
			b, err := register.ClaudeHooksJSON(reg, adapters.Default()[agent], claudeStatics)
			if err != nil {
				return fmt.Errorf("hook generate: %w", err)
			}
			if out == "" {
				_, err = a.Stdout.Write(b)
				return err
			}
			return writeFileAtomic(out, b)
		},
	}
	c.Flags().StringVar(&agent, "agent", "", "the agent to generate the registration for: claude-code")
	c.Flags().StringVar(&out, "out", "", "write to this file instead of stdout")
	return c
}

// writeFileAtomic writes b to path through a temporary file in the same
// directory and a rename, keeping the mode of an existing file (0644 else).
func writeFileAtomic(path string, b []byte) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".hooks-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
