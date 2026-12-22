package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/register"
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
as its matcher and their timeouts summed as its timeout, and the asynchronous
event-relay entry). It prints it, or writes it to --out. 'go generate ./cli'
regenerates the checked-in file; a test fails when it is stale.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if agent != "claude-code" {
				return fmt.Errorf("hook generate: --agent must be claude-code, got %q", agent)
			}
			b, err := register.ClaudeHooksJSON(a.hookRegistry(), adapters.Default()[agent], claudeStatics)
			if err != nil {
				return fmt.Errorf("hook generate: %w", err)
			}
			if out == "" {
				_, err = a.Stdout.Write(b)
				return err
			}
			return os.WriteFile(out, b, 0o644)
		},
	}
	c.Flags().StringVar(&agent, "agent", "", "the agent to generate the registration for: claude-code")
	c.Flags().StringVar(&out, "out", "", "write to this file instead of stdout")
	return c
}
