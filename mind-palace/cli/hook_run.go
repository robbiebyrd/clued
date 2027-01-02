package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

//go:generate go run ../cmd/mind-palace hook generate --agent claude-code --out ../../hooks/hooks.json

// hookLogName is the file under the config directory that keeps one line
// per problem of a hook run (it replaces relay.log).
const hookLogName = "hook.log"

// detachSelf starts the detached background run of a Codex hook; tests
// replace it (a test binary must never start itself).
var detachSelf = agenthook.DetachSelf

// hookRegistryHook runs before the registry is built; a test makes it panic.
var hookRegistryHook = func() {}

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
the status review, the settings of Clued Cloud and the prime report), merges
their answers and prints the agent's reply: the denial, the added context (cut
to the agent's limit), the decision to keep going. Nothing else goes to stdout.

Before the listeners run, in remote mode, the configuration is built for the
repository of the event's working directory: with what Clued Cloud sets for
it, from the copy beside the config file. A session start renews that copy
first, within 2 seconds, and so does the background run when it is missing or
older than 10 minutes, or has no answer of the server yet.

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
		// A hook never fails the agent (exit 2 blocks it): stray arguments
		// and unknown flags are logged, not errors.
		Args:               cobra.ArbitraryArgs,
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		SilenceUsage:       true,
		SilenceErrors:      true,
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			defer func() {
				// Content-free: the panic value may hold hook content.
				if recover() != nil {
					a.hookLogf("hook run: panic")
					err = nil
				}
			}()
			if a.sess.configPath == "" {
				a.sess.configPath = session.DefaultConfigPath()
			}
			// The config is loaded, and built for the event's repository
			// (beforeListeners), before any listener runs: a listener that
			// outlives its deadline must not race the next one on it.
			a.proc.LoadMachine()
			logPath := a.hookLogPath()
			log := hookLog{path: logPath}
			if len(args) > 0 {
				log.write("hook run: ignoring unknown arguments")
			}
			hookRegistryHook()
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
				Before:    a.beforeListeners,
				Detach: func(_ string, payload []byte) error {
					return detachSelf(detachArgs, payload)
				},
			}
			d.Run(cmd.Context(), agent, background, a.Stdin, a.Stdout)
			return nil
		},
	}
	c.SetFlagErrorFunc(func(cmd *cobra.Command, _ error) error {
		a.hookLogf("hook run: bad flags")
		return nil
	})
	c.Flags().StringVar(&agent, "agent", "", "the agent whose hook payload is on stdin: claude-code or codex")
	c.Flags().BoolVar(&background, "background", false, "run the background listeners (capture, cache warming) and print nothing")
	c.Flags().StringVar(&a.sess.configPath, "config", session.DefaultConfigPath(), "clued config file")
	return c
}

// hookLogPath is hook.log next to the config file.
func (a *App) hookLogPath() string {
	path := a.sess.configPath
	if path == "" {
		path = session.DefaultConfigPath()
	}
	return filepath.Join(filepath.Dir(absPath(path)), hookLogName)
}

// hookLogf writes one line to hook.log.
func (a *App) hookLogf(format string, args ...any) {
	hookLog{path: a.hookLogPath()}.write(fmt.Sprintf(format, args...))
}

// hookLog appends one timestamped line per problem to hook.log.
type hookLog struct {
	path string
}

// saidIn is how much of the end of hook.log writeOnce reads.
const saidIn = 256 << 10

// writeOnce is write for a problem that lasts. Each hook is a process of its own, so what
// was said is read from the end of the log itself: msg is not written again while it is
// there. It has to name the session, for the next one to say it again.
func (l hookLog) writeOnce(msg string) {
	_ = os.MkdirAll(filepath.Dir(l.path), 0o700)
	if f, err := os.OpenFile(l.path, os.O_RDWR|os.O_CREATE, 0o600); err == nil {
		defer f.Close()
		// An agent starts the hooks of one event at the same time.
		statefile.Alone(f, time.Now().Add(100*time.Millisecond))
		if size, err := f.Seek(0, io.SeekEnd); err == nil {
			_, _ = f.Seek(max(0, size-saidIn), io.SeekStart)
		}
		end, _ := io.ReadAll(io.LimitReader(f, saidIn))
		if bytes.Contains(end, []byte("Z "+oneLine(msg)+"\n")) {
			return
		}
	}
	l.write(msg)
}

func oneLine(msg string) string { return strings.ReplaceAll(strings.TrimSpace(msg), "\n", " ") }

func (l hookLog) write(msg string) {
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	line := time.Now().UTC().Format(time.RFC3339) + " " + oneLine(msg) + "\n"
	_, _ = f.WriteString(line)
}
