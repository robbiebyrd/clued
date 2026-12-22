package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

// migrateProgressEvery is how many events pass between two `filled N` lines.
const migrateProgressEvery = 10000

// requeueAfterAdapters are the enrichers whose old Matches knew only Claude
// Code's event names, so they marked Codex events skipped for good.
var requeueAfterAdapters = []string{"bash-binaries", "bash-outcome", "tool-classifier", "prompt-features"}

// sessionMigrateCmd is `session migrate`, the one-off data migrations.
func (a *App) sessionMigrateCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "migrate",
		Short: "One-off migrations of the stored data",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	c.AddCommand(a.sessionMigrateAgentEventsCmd())
	return c
}

func (a *App) sessionMigrateAgentEventsCmd() *cobra.Command {
	var requeue bool
	c := &cobra.Command{
		Use:   "agent-events [--requeue-skipped]",
		Short: "Give the stored hook events their agent_event projection now (one pass of the fill job)",
		Long: `Runs one pass of the job the daemon and the clued server run on their own:
every hook event stored without agent_event gets the neutral projection of
what the agent reported. Prints "filled N" to stderr every 10000 events and
the final count as the result. Local mode only: a remote store is filled by
the server.

--requeue-skipped also puts the events that bash-binaries, bash-outcome,
tool-classifier and prompt-features marked skipped back in their queues
(Codex events stored before those enrichers decoded through the adapters),
for the configured account.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.sessionConfig().Remote() {
				return a.sessionBadRequest("the server fills its own store")
			}
			return a.sessionAction(func(ctx context.Context, store session.Store, svc *query.Service) (any, error) {
				res := map[string]any{}
				if requeue {
					requeued := map[string]int64{}
					for _, name := range requeueAfterAdapters {
						n, err := store.RequeueSkipped(ctx, "hook_events", svc.AccountID, name)
						if err != nil {
							return nil, fmt.Errorf("requeue %s: %w", name, err)
						}
						requeued[name] = n
					}
					res["requeued"] = requeued
				}
				next := migrateProgressEvery
				f := &agentstore.Filler{Store: store, Adapters: adapters.Default()}
				n, err := f.Pass(ctx, func(done int) {
					for done >= next {
						fmt.Fprintf(a.Stderr, "filled %d\n", next)
						next += migrateProgressEvery
					}
				})
				res["filled"] = n
				if err != nil {
					return nil, fmt.Errorf("filled %d, then: %w", n, err)
				}
				return res, nil
			})(cmd, nil)
		},
	}
	c.Flags().BoolVar(&requeue, "requeue-skipped", false, "also requeue the events the Claude-Code-only enrichers skipped (bash-binaries, bash-outcome, tool-classifier, prompt-features)")
	return c
}
