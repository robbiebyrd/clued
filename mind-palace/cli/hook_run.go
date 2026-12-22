package cli

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// hookLogName is the file under the config directory that keeps one line
// per problem of a hook run (it replaces relay.log).
const hookLogName = "hook.log"

// detachSelf starts the detached background run of a Codex hook; tests
// replace it (a test binary must never start itself).
var detachSelf = agenthook.DetachSelf

// hookRunCmd is `mind-palace hook run --agent <a> [--background]`: the one
// entry point every agent's hooks call. It reads one hook payload on stdin,
// runs the listeners that select it (hookRegistry) and prints the agent's
// encoded reply and nothing else. It always exits 0: a problem is one line
// in <config dir>/hook.log.
func (a *App) hookRunCmd() *cobra.Command {
	var agent string
	var background bool
	c := &cobra.Command{
		Use:   "run",
		Short: "Any agent's hook: run the registered listeners for one hook payload on stdin and print the agent's reply",
		Long: `Reads one hook payload on stdin (at most 16 MiB), decodes it with the adapter
of --agent (claude-code or codex), runs the synchronous listeners that select
its event in priority order (the write guard, the peer guard, the stop guard,
the status review and the prime report), merges their answers and prints the
agent's reply: the denial, the added context (cut to the agent's limit), the
decision to keep going. Nothing else goes to stdout.

--background runs the background listeners instead and prints nothing: the
capture of the event (to the local daemon, or to the clued server in remote
mode, with the transcript delta and the code sync) and the warming of the
context cache. Claude Code's hooks call it asynchronously; for Codex, whose
hooks all run synchronously, a hook run starts the background run itself,
detached, with the same payload.

The command exits 0 whatever happened. Each problem is one timestamped line
in hook.log next to the config file (--config, default the plugin's
config.json). With CLUED_NO_CAPTURE=1 (a memory engine's own claude -p) only
the write guard runs.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.sess.configPath == "" {
				a.sess.configPath = session.DefaultConfigPath()
			}
			// Load the config before any listener runs: a listener that
			// outlives its deadline must not race the next one on it.
			_ = a.sessionConfig()
			logPath := filepath.Join(filepath.Dir(absPath(a.sess.configPath)), hookLogName)
			log := hookLog{path: logPath}
			var detachArgs []string
			detachArgs = append(detachArgs, "hook", "run", "--agent", agent, "--background")
			if cmd.Flags().Changed("config") {
				detachArgs = append(detachArgs, "--config", absPath(a.sess.configPath))
			}
			d := &agenthook.Dispatcher{
				Registry:  a.hookRegistry(),
				Adapters:  adapters.Default(),
				Log:       log.write,
				LogPath:   logPath,
				NoCapture: session.NoCapture(),
				Detach: func(_ string, payload []byte) error {
					return detachSelf(detachArgs, payload)
				},
			}
			d.Run(cmd.Context(), agent, background, a.Stdin, a.Stdout)
			return nil
		},
	}
	c.Flags().StringVar(&agent, "agent", "", "the agent whose hook payload is on stdin: claude-code or codex")
	c.Flags().BoolVar(&background, "background", false, "run the background listeners (capture, cache warming) and print nothing")
	c.Flags().StringVar(&a.sess.configPath, "config", session.DefaultConfigPath(), "clued config file")
	return c
}

// hookLog appends one timestamped line per problem to hook.log.
type hookLog struct {
	path string
}

func (l hookLog) write(msg string) {
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	line := time.Now().UTC().Format(time.RFC3339) + " " + strings.ReplaceAll(strings.TrimSpace(msg), "\n", " ") + "\n"
	_, _ = f.WriteString(line)
}
