package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonstart"
)

// daemonStarts replaces the daemon start with a recorder.
func daemonStarts(t *testing.T) *[]daemonstart.Options {
	t.Helper()
	var calls []daemonstart.Options
	prev := ensureDaemon
	ensureDaemon = func(_ context.Context, o daemonstart.Options) (daemonstart.Result, error) {
		calls = append(calls, o)
		return daemonstart.Result{Started: true}, nil
	}
	t.Cleanup(func() { ensureDaemon = prev })
	return &calls
}

// codexHome is a HOME whose default config folder holds a local-mode
// config.json (with extra keys) and, when recorded, the record of a Codex
// install. It returns the config folder.
func codexHome(t *testing.T, recorded bool, extra map[string]any) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Dir(session.DefaultConfigPath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{"port": 1, "projectsDir": t.TempDir(), "fileHistoryDir": t.TempDir()}
	for k, v := range extra {
		cfg[k] = v
	}
	raw, _ := json.Marshal(cfg)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if recorded {
		if err := os.WriteFile(filepath.Join(dir, "codex-hooks.json"), []byte(`{"hooksFile":"/x/hooks.json","entries":[]}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CLUED_WAL_PATH", filepath.Join(t.TempDir(), "events.wal"))
	memoryRuns(t)
	return dir
}

const codexSessionStart = `{"session_id":"cx-start","cwd":"/work/alpha","hook_event_name":"SessionStart","source":"startup"}`

func codexBackground(t *testing.T, payload string, args ...string) {
	t.Helper()
	r := execStdin(t, payload, append([]string{"hook", "run", "--agent", "codex", "--background"}, args...)...)
	if r.code != 0 || r.stdout != "" {
		t.Fatalf("got %+v", r)
	}
}

// With Codex's hooks installed, in local mode, a Codex session start starts
// the daemon of the default config through its launcher, before the
// capture posts the event.
func TestCodexSessionStartStartsTheDaemon(t *testing.T) {
	dir := codexHome(t, true, nil)
	calls := daemonStarts(t)

	codexBackground(t, codexSessionStart)

	if len(*calls) != 1 {
		t.Fatalf("%d daemon starts, want 1", len(*calls))
	}
	o := (*calls)[0]
	if o.Dir != dir || o.Launcher != filepath.Join(dir, "bin", "clued-hook") || o.Endpoint.Socket != filepath.Join(dir, "daemon.sock") || o.Port != 1 {
		t.Errorf("options = %+v", o)
	}
	// The event still went on to the capture (the WAL, with no daemon here).
	if wal := fileLines(t, os.Getenv("CLUED_WAL_PATH")); len(wal) != 1 {
		t.Errorf("events.wal = %q, want the session start", wal)
	}
}

// Nothing is started for another event, for Claude Code (its session-start
// script does it), in remote mode, with CLUED_NO_CAPTURE=1, in a Claude Code
// cloud container, without the Codex record, or for a --config elsewhere.
func TestCodexDaemonStartIsSkipped(t *testing.T) {
	cases := map[string]func(t *testing.T) (payload string, args []string){
		"another event": func(t *testing.T) (string, []string) {
			codexHome(t, true, nil)
			return `{"session_id":"cx-start","cwd":"/work/alpha","hook_event_name":"Stop"}`, nil
		},
		"claude code": func(t *testing.T) (string, []string) {
			codexHome(t, true, nil)
			return codexSessionStart, []string{"--agent", "claude-code"}
		},
		"remote mode": func(t *testing.T) (string, []string) {
			codexHome(t, true, map[string]any{"serverUrl": "http://127.0.0.1:1", "serverToken": "t"})
			return codexSessionStart, nil
		},
		"remote mode from the environment": func(t *testing.T) (string, []string) {
			codexHome(t, true, nil)
			t.Setenv("CLUED_SERVER_URL", "http://127.0.0.1:1")
			return codexSessionStart, nil
		},
		"CLUED_NO_CAPTURE": func(t *testing.T) (string, []string) {
			codexHome(t, true, nil)
			t.Setenv(session.NoCaptureEnv, "1")
			return codexSessionStart, nil
		},
		"cloud container": func(t *testing.T) (string, []string) {
			codexHome(t, true, nil)
			t.Setenv("CLAUDE_CODE_REMOTE", "true")
			return codexSessionStart, nil
		},
		"no codex record": func(t *testing.T) (string, []string) {
			codexHome(t, false, nil)
			return codexSessionStart, nil
		},
		"a config elsewhere": func(t *testing.T) (string, []string) {
			dir := codexHome(t, true, nil)
			other := filepath.Join(t.TempDir(), "config.json")
			raw, _ := os.ReadFile(filepath.Join(dir, "config.json"))
			if err := os.WriteFile(other, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(filepath.Dir(other), "codex-hooks.json"), []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			return codexSessionStart, []string{"--config", other}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			payload, args := setup(t)
			calls := daemonStarts(t)
			codexBackground(t, payload, args...)
			if len(*calls) != 0 {
				t.Errorf("%d daemon starts, want none", len(*calls))
			}
		})
	}
}

// A start that fails is one line of hook.log; the capture still runs.
func TestCodexDaemonStartFailureIsLogged(t *testing.T) {
	codexHome(t, true, nil)
	prev := ensureDaemon
	ensureDaemon = func(context.Context, daemonstart.Options) (daemonstart.Result, error) {
		return daemonstart.Result{Started: true}, os.ErrPermission
	}
	t.Cleanup(func() { ensureDaemon = prev })

	codexBackground(t, codexSessionStart)

	lines := hookLogLines(t)
	if len(lines) != 1 || !strings.Contains(lines[0], "background listener daemon-start: error: SessionStart session=cx-start") {
		t.Errorf("hook.log = %q", lines)
	}
	if wal := fileLines(t, os.Getenv("CLUED_WAL_PATH")); len(wal) != 1 {
		t.Errorf("events.wal = %q, want the session start", wal)
	}
}
