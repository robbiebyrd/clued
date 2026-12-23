package plugin_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

func TestEventRelayFallsBackToAPrivateWALWhenNothingListens(t *testing.T) {
	home := t.TempDir()
	walDir := filepath.Join(t.TempDir(), "data", "clued")
	walPath := filepath.Join(walDir, "events.wal")
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_WAL_PATH=" + walPath, "CLUED_RELEASE_URL=off"}
	body := `{"session_id":"s1","tool_name":"Bash"}`

	r := runScript(t, filepath.Join(repoRoot(t), "hooks/event-relay"), body, env)
	if r.code != 0 {
		t.Fatalf("code = %d, stderr %q", r.code, r.stderr)
	}

	data, err := os.ReadFile(walPath)
	if err != nil {
		t.Fatalf("WAL not written: %v", err)
	}
	if string(data) != body+"\n" {
		t.Errorf("WAL = %q, want the body as one line", data)
	}
	if got := strings.Count(string(data), "\n"); got != 1 {
		t.Errorf("WAL has %d lines, want 1", got)
	}
	for path, want := range map[string]os.FileMode{walPath: 0o600, walDir: 0o700} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s mode = %#o, want %#o", path, info.Mode().Perm(), want)
		}
	}
}

// The relay's own fallback (no binary) and the binary's agree on the WAL:
// the config file's walPath, its ~/ expanded, a relative one ignored for
// the default, and CLUED_WAL_PATH over it.
func TestEventRelayBuffersToTheConfiguredWAL(t *testing.T) {
	requireJq(t)
	custom := filepath.Join(t.TempDir(), "wal", "events.wal")
	fromEnv := filepath.Join(t.TempDir(), "events.wal")
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Fatal(err)
	}
	for path, dirs := range map[string]string{
		"no binary": filepath.Dir(jq) + ":/usr/bin:/bin",
		"binary":    binaryDir(t) + ":" + filepath.Dir(jq) + ":/usr/bin:/bin",
	} {
		for name, c := range map[string]struct {
			walPath, env string
			want         func(home string) string
		}{
			"absolute": {custom, "", func(string) string { return custom }},
			"home":     {"~/wal/events.wal", "", func(home string) string { return filepath.Join(home, "wal", "events.wal") }},
			"relative": {"wal/events.wal", "", func(home string) string { return dataPath(home, "events.wal") }},
			"env wins": {custom, fromEnv, func(string) string { return fromEnv }},
			"env home": {custom, "~/env/events.wal", func(home string) string { return filepath.Join(home, "env", "events.wal") }},
		} {
			t.Run(path+"/"+name, func(t *testing.T) {
				home := t.TempDir()
				if err := os.MkdirAll(dataPath(home, ""), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dataPath(home, "config.json"), []byte(`{"walPath": "`+c.walPath+`"}`), 0o600); err != nil {
					t.Fatal(err)
				}
				want := c.want(home)
				os.Remove(want)
				env := []string{"HOME=" + home, "PATH=" + dirs, "CLUED_PORT=" + closedPort(t), "CLUED_SOCKET_PATH=" + filepath.Join(home, "none.sock"), "CLUED_RELEASE_URL=off"}
				if c.env != "" {
					env = append(env, "CLUED_WAL_PATH="+c.env)
				}
				r := runScript(t, hook(t, "event-relay"), `{"session_id":"s-wal","hook_event_name":"PreToolUse","tool_name":"Bash"}`, env)
				if r.code != 0 {
					t.Fatalf("got %+v", r)
				}
				if data, err := os.ReadFile(want); err != nil || strings.Count(string(data), "s-wal") != 1 {
					t.Errorf("WAL %s = %q, %v; want the event", want, data, err)
				}
			})
		}
	}
}

// Under Git Bash the binary is a Windows one, for which a rooted path with
// no drive or share is not absolute: it ignores such a walPath, so the
// relay's fallback does too. On Linux bash takes OSTYPE from the
// environment and //x is /x, which lets the script's branch run here.
func TestEventRelayWALPathOnWindows(t *testing.T) {
	requireJq(t)
	if runtime.GOOS != "linux" {
		t.Skip("stands in for Git Bash with OSTYPE on Linux only")
	}
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(t.TempDir(), "wal", "events.wal")
	for _, ostype := range []string{"msys", "cygwin"} {
		for name, c := range map[string]struct {
			walPath string
			want    func(home string) string
		}{
			"rooted": {custom, func(home string) string { return dataPath(home, "events.wal") }},
			"share":  {"/" + custom, func(string) string { return custom }},
			"home":   {"~/wal/events.wal", func(home string) string { return filepath.Join(home, "wal", "events.wal") }},
		} {
			t.Run(ostype+"/"+name, func(t *testing.T) {
				home := t.TempDir()
				if err := os.MkdirAll(dataPath(home, ""), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dataPath(home, "config.json"), []byte(`{"walPath": "`+c.walPath+`"}`), 0o600); err != nil {
					t.Fatal(err)
				}
				want := c.want(home)
				os.Remove(want)
				env := []string{"HOME=" + home, "PATH=" + filepath.Dir(jq) + ":/usr/bin:/bin", "OSTYPE=" + ostype, "CLUED_PORT=" + closedPort(t), "CLUED_RELEASE_URL=off"}
				r := runScript(t, hook(t, "event-relay"), `{"session_id":"s-win","hook_event_name":"PreToolUse","tool_name":"Bash"}`, env)
				if r.code != 0 {
					t.Fatalf("got %+v", r)
				}
				if data, err := os.ReadFile(want); err != nil || strings.Count(string(data), "s-win") != 1 {
					t.Errorf("WAL %s = %q, %v; want the event", want, data, err)
				}
			})
		}
	}
}

func TestEventRelayNoCaptureExitsSilently(t *testing.T) {
	home := t.TempDir()
	walPath := filepath.Join(t.TempDir(), "events.wal")
	port, hits := healthProbe(t)
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_PORT=" + port, "CLUED_WAL_PATH=" + walPath, "CLUED_RELEASE_URL=off", "CLUED_NO_CAPTURE=1"}
	r := runScript(t, filepath.Join(repoRoot(t), "hooks/event-relay"), `{"session_id":"engine","hook_event_name":"SessionStart"}`, env)
	if r.code != 0 || r.stdout != "" || r.stderr != "" {
		t.Fatalf("got %+v", r)
	}
	if _, err := os.Stat(walPath); !os.IsNotExist(err) {
		t.Error("an engine run's event reached the WAL")
	}
	if *hits != 0 {
		t.Error("an engine run's event reached the daemon")
	}
	// session-start and check-setup do nothing either.
	for _, hook := range []string{"hooks/session-start", "hooks/check-setup"} {
		r := runScript(t, filepath.Join(repoRoot(t), hook), `{"session_id":"engine"}`, env)
		if r.code != 0 || r.stdout != "" || r.stderr != "" {
			t.Errorf("%s: %+v", hook, r)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); !os.IsNotExist(err) {
		t.Error("session-start started something for an engine run")
	}
}

func TestEventRelayMarksMemoryOff(t *testing.T) {
	requireJq(t)
	home := t.TempDir()
	walPath := filepath.Join(t.TempDir(), "events.wal")
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_WAL_PATH=" + walPath, "CLUED_RELEASE_URL=off", "CLUED_MEMORY=off"}
	if r := runScript(t, filepath.Join(repoRoot(t), "hooks/event-relay"), `{"session_id":"s1","tool_name":"Bash"}`, env); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	data, _ := os.ReadFile(walPath)
	if strings.TrimSpace(string(data)) != `{"session_id":"s1","tool_name":"Bash","clued_memory":"off"}` {
		t.Errorf("WAL = %q", data)
	}
}

// fakeMindPalace puts a mind-palace on PATH that appends its arguments and
// then its standard input to a log, and returns the PATH and the log.
func fakeMindPalace(t *testing.T) (path, log string) {
	t.Helper()
	bin := t.TempDir()
	log = filepath.Join(t.TempDir(), "calls.log")
	writeExecutable(t, bin, "mind-palace", "#!/bin/sh\necho \"$*\" >> \""+log+"\"\ncat >> \""+log+"\"\n")
	return bin + ":/usr/bin:/bin", log
}

// waitForLog returns the log once it holds a line, or "" after a while.
func waitForLog(t *testing.T, log string, wait time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(log); err == nil && len(data) > 0 {
			return string(data)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return ""
}

func relayEnv(t *testing.T, home, path string, extra ...string) []string {
	return append([]string{"HOME=" + home, "PATH=" + path, "CLUED_PORT=" + closedPort(t), "CLUED_WAL_PATH=" + filepath.Join(t.TempDir(), "events.wal"), "CLUED_RELEASE_URL=off"}, extra...)
}

// The wrapper hands every event, SessionEnd and PreCompact included, to
// `hook run --agent claude-code --background` with the body on stdin and
// starts nothing else: the memory run is the capture listener's now
// (cli/hook_run_test.go).
func TestEventRelayHandsTheEventToHookRun(t *testing.T) {
	requireJq(t)
	for _, event := range []string{"PostToolUse", "SessionEnd", "PreCompact"} {
		t.Run(event, func(t *testing.T) {
			path, log := fakeMindPalace(t)
			body := `{"session_id":"s1","hook_event_name":"` + event + `"}`
			r := runScript(t, filepath.Join(repoRoot(t), "hooks/event-relay"), body, relayEnv(t, t.TempDir(), path))
			if r.code != 0 || r.stdout != "" {
				t.Fatalf("got %+v", r)
			}
			got := waitForLog(t, log, 5*time.Second)
			if want := "hook run --agent claude-code --background\n" + body; strings.TrimSpace(got) != want {
				t.Errorf("calls = %q, want %q", got, want)
			}
			if strings.Contains(got, "memory") {
				t.Errorf("the wrapper started a memory run itself: %q", got)
			}
		})
	}
}

// The body reaches hook run with the memory-off stamp.
func TestEventRelayStampsMemoryOffForHookRun(t *testing.T) {
	requireJq(t)
	path, log := fakeMindPalace(t)
	env := relayEnv(t, t.TempDir(), path, "CLUED_MEMORY=off")
	if r := runScript(t, filepath.Join(repoRoot(t), "hooks/event-relay"), `{"session_id":"s1","hook_event_name":"SessionEnd"}`, env); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	if got := waitForLog(t, log, 5*time.Second); !strings.Contains(got, `"clued_memory":"off"`) {
		t.Errorf("hook run received %q", got)
	}
}

// A hook run that exits non-zero costs the event a WAL line, never the
// session a failure.
func TestEventRelayWritesTheWALWhenHookRunFails(t *testing.T) {
	bin := t.TempDir()
	writeExecutable(t, bin, "mind-palace", "#!/bin/sh\ncat >/dev/null\nexit 3\n")
	walPath := filepath.Join(t.TempDir(), "events.wal")
	env := relayEnv(t, t.TempDir(), bin+":/usr/bin:/bin", "CLUED_WAL_PATH="+walPath)
	body := `{"session_id":"s1","hook_event_name":"Stop"}`
	if r := runScript(t, filepath.Join(repoRoot(t), "hooks/event-relay"), body, env); r.code != 0 || r.stdout != "" {
		t.Fatalf("got %+v", r)
	}
	if data, _ := os.ReadFile(walPath); string(data) != body+"\n" {
		t.Errorf("WAL = %q, want the body as one line", data)
	}
}

// storedAgents is the clued_agent of each stored hook event named name (the
// daemon also stores the state change an event causes, which is not one).
func storedAgents(t *testing.T, st *memsession.Store, name string) []string {
	t.Helper()
	evs, err := st.Unenriched(context.Background(), "hook_events", "none", 100)
	if err != nil {
		t.Fatal(err)
	}
	var agents []string
	for _, ev := range evs {
		if n, _ := ev.String("hook_event_name"); n != name {
			continue
		}
		a, _ := ev.String("clued_agent")
		agents = append(agents, a)
	}
	return agents
}

// In local mode the wrapper runs the real hook run, whose capture listener
// posts to the daemon's socket: the stored event says which agent sent it.
func TestEventRelayWrapperPostsThroughHookRun(t *testing.T) {
	requireJq(t)
	sock, st := socketDaemon(t)
	home := remoteHome(t, "", "")
	walPath := filepath.Join(t.TempDir(), "events.wal")
	env := remoteEnv(t, home, closedPort(t), "CLUED_WAL_PATH="+walPath, "CLUED_SOCKET_PATH="+sock)
	body := `{"session_id":"s-wrap","hook_event_name":"PostToolUse","cwd":"/work/alpha","tool_name":"Bash","tool_input":{"command":"ls"}}`
	if r := runScript(t, hook(t, "event-relay"), body, env); r.code != 0 || r.stdout != "" {
		t.Fatalf("got %+v", r)
	}
	if got := storedAgents(t, st, "PostToolUse"); len(got) != 1 || got[0] != "claude-code" {
		t.Errorf("clued_agent = %v, want [claude-code]", got)
	}
	mustNotExist(t, walPath, "WAL")
}

// With no binary the shim cannot run, and the body is appended to the WAL
// even though a daemon is up to take it.
func TestEventRelayWrapperFallsBackToWALWithoutBinary(t *testing.T) {
	sock, st := socketDaemon(t)
	walPath := filepath.Join(t.TempDir(), "events.wal")
	env := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_WAL_PATH=" + walPath, "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off"}
	body := `{"session_id":"s-nobin","hook_event_name":"PostToolUse"}`
	if r := runScript(t, hook(t, "event-relay"), body, env); r.code != 0 || r.stdout != "" {
		t.Fatalf("got %+v", r)
	}
	if data, _ := os.ReadFile(walPath); string(data) != body+"\n" {
		t.Errorf("WAL = %q, want the body as one line", data)
	}
	if got := storedAgents(t, st, "PostToolUse"); len(got) != 0 {
		t.Errorf("the daemon stored %v without a binary", got)
	}
}
