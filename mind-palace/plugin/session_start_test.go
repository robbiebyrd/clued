package plugin_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/server/sessionapi"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
)

func TestSessionStartSurfacesShimErrorFromDaemonLog(t *testing.T) {
	home := t.TempDir()
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_RELEASE_URL=off"}
	r := runScript(t, filepath.Join(repoRoot(t), "hooks/session-start"), "", env)
	if r.code != 0 {
		t.Fatalf("code = %d", r.code)
	}
	logBytes, err := os.ReadFile(filepath.Join(home, ".claude/plugins/data/clued/daemon.log"))
	if err != nil {
		t.Fatalf("daemon.log missing: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(logBytes)), "\n")
	last := lines[len(lines)-1]
	if !strings.Contains(r.stderr, last) {
		t.Errorf("stderr %q should contain the log's last line %q", r.stderr, last)
	}
	if strings.Contains(r.stderr, "check MongoDB") {
		t.Errorf("misleading MongoDB message in %q", r.stderr)
	}
}

func TestSessionStartRecordsTheBinaryTheDaemonWasStartedFrom(t *testing.T) {
	home := t.TempDir()
	rel := pinnedRelease(t, "release")
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_RELEASE_URL=" + rel.url}
	r := runScript(t, filepath.Join(repoRoot(t), "hooks/session-start"), "", env)
	if r.code != 0 {
		t.Fatalf("code = %d", r.code)
	}
	marker, err := os.ReadFile(filepath.Join(home, ".claude/plugins/data/clued/daemon.binary"))
	if err != nil {
		t.Fatalf("daemon.binary missing: %v", err)
	}
	located := runScript(t, filepath.Join(repoRoot(t), "scripts/clued"), "", env, "--locate")
	if strings.TrimSpace(string(marker)) != strings.TrimSpace(located.stdout) || located.stdout == "" {
		t.Errorf("marker %q should hold the located binary %q", marker, located.stdout)
	}
	if strings.Contains(r.stderr, "restarted") {
		t.Errorf("no daemon was running, so no restart expected: %q", r.stderr)
	}
	// session-start leaves detached hooks behind (the backfill)
	// that resolve the binary through the shim; wait until none of them is
	// still downloading into this home, or the temp dir cleanup races them.
	waitForReleaseDownloads(t, home)
}

// waitForReleaseDownloads returns once no shim holds a download lock under
// home's release directory.
func waitForReleaseDownloads(t *testing.T, home string) {
	t.Helper()
	locks, _ := filepath.Glob(filepath.Join(home, ".claude/plugins/data/clued/bin/releases/*/.download.lock"))
	for i := 0; i < 100 && len(locks) > 0; i++ {
		time.Sleep(50 * time.Millisecond)
		locks, _ = filepath.Glob(filepath.Join(home, ".claude/plugins/data/clued/bin/releases/*/.download.lock"))
	}
	time.Sleep(100 * time.Millisecond)
}

// recordingDaemon is a stand-in `mind-palace` for the hook-started daemon
// case: `session daemon` serves the daemon's socket (CLUED_SOCKET_PATH),
// answers /health and appends the body of every POST /event to
// $CLUED_FAKE_EVENTS as one line; `hook run` is the real binary; every other
// subcommand (the backfill, the config pull) exits 0. The hook detaches the
// stand-in, so the test's cleanup kills it by the pid it records. It returns
// the PATH to use and the events file.
func recordingDaemon(t *testing.T) (path, events string) {
	t.Helper()
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("python3 not installed")
	}
	bin := t.TempDir()
	events = filepath.Join(t.TempDir(), "events.jsonl")
	pidFile := filepath.Join(bin, "fake-daemon.pid")
	t.Cleanup(func() { killRecorded(t, pidFile) })
	writeExecutable(t, bin, "fake-daemon.py", `#!/usr/bin/env python3
import http.server, os, socketserver
with open("`+pidFile+`", "w") as f:
    f.write(str(os.getpid()))
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200); self.end_headers(); self.wfile.write(b"ok")
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        with open(os.environ["CLUED_FAKE_EVENTS"], "ab") as f:
            f.write(body.replace(b"\n", b" ") + b"\n")
        self.send_response(200); self.end_headers()
    def log_message(self, *a):
        pass
class S(socketserver.UnixStreamServer):
    def get_request(self):
        r, _ = super().get_request()
        return r, ("local", 0)
S(os.environ["CLUED_SOCKET_PATH"], H).serve_forever()
`)
	writeExecutable(t, bin, "mind-palace", `#!/bin/sh
if [ "$1 $2" = "session daemon" ]; then exec python3 "`+filepath.Join(bin, "fake-daemon.py")+`"; fi
if [ "$1 $2" = "hook run" ]; then exec "`+filepath.Join(binaryDir(t), "mind-palace")+`" "$@"; fi
cat >/dev/null
exit 0
`)
	return bin + ":/usr/bin:/bin", events
}

// killRecorded kills the process whose pid pidFile holds, and fails the test
// when there is none: a detached stand-in would outlive the test run.
func killRecorded(t *testing.T, pidFile string) {
	t.Helper()
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Errorf("the stand-in daemon recorded no pid: %v", err)
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		t.Errorf("the stand-in daemon recorded the pid %q", b)
		return
	}
	p, err := os.FindProcess(pid)
	if err == nil {
		err = p.Kill()
	}
	if err != nil {
		t.Errorf("kill the stand-in daemon (pid %d): %v", pid, err)
	}
}

// waitForLines returns the lines of path once it holds n of them, or what
// it holds after a while.
func waitForLines(t *testing.T, path string, n int) []string {
	t.Helper()
	var lines []string
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		data, _ := os.ReadFile(path)
		lines = lines[:0]
		for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if l != "" {
				lines = append(lines, l)
			}
		}
		if len(lines) >= n {
			break
		}
	}
	return lines
}

// A SessionStart reaches the daemon exactly once through the hook run
// session-start pipes it to: with the daemon already up and with the daemon
// the hook starts itself (the payload is piped once the daemon answers).
func TestSessionStartStoredOnceLocal(t *testing.T) {
	requireJq(t)
	body := `{"session_id":"s-start","hook_event_name":"SessionStart","source":"startup","cwd":"/work/alpha"}`

	t.Run("daemon already up", func(t *testing.T) {
		sock, st := socketDaemon(t)
		home := remoteHome(t, "", "")
		env := remoteEnv(t, home, closedPort(t), "CLUED_SOCKET_PATH="+sock, "CLUED_WAL_PATH="+filepath.Join(t.TempDir(), "events.wal"))
		if r := runScript(t, hook(t, "session-start"), body, env); r.code != 0 || r.stdout != "" {
			t.Fatalf("got %+v", r)
		}
		deadline := time.Now().Add(15 * time.Second)
		for len(storedAgents(t, st, "SessionStart")) == 0 && time.Now().Before(deadline) {
			time.Sleep(25 * time.Millisecond)
		}
		time.Sleep(500 * time.Millisecond) // a second copy would arrive by now
		if got := storedAgents(t, st, "SessionStart"); len(got) != 1 || got[0] != "claude-code" {
			t.Errorf("the daemon stored SessionStart events from %v, want one from claude-code", got)
		}
		mustNotExist(t, dataPath(home, "daemon.log"), "daemon.log (a second daemon was started)")
		waitForReleaseDownloads(t, home)
	})

	t.Run("daemon started by the hook", func(t *testing.T) {
		path, events := recordingDaemon(t)
		home := remoteHome(t, "", "")
		sock := filepath.Join(socktest.Dir(t), daemonsock.FileName)
		env := remoteEnv(t, home, closedPort(t), "CLUED_SOCKET_PATH="+sock, "CLUED_FAKE_EVENTS="+events, "CLUED_WAL_PATH="+filepath.Join(t.TempDir(), "events.wal"))
		for i, kv := range env {
			if strings.HasPrefix(kv, "PATH=") {
				env[i] = "PATH=" + path
			}
		}
		if r := runScript(t, hook(t, "session-start"), body, env); r.code != 0 || r.stdout != "" {
			t.Fatalf("got %+v", r)
		}
		lines := waitForLines(t, events, 1)
		time.Sleep(500 * time.Millisecond)
		lines = waitForLines(t, events, 1)
		if len(lines) != 1 || !strings.Contains(lines[0], `"session_id":"s-start"`) || !strings.Contains(lines[0], `"clued_agent":"claude-code"`) {
			t.Errorf("the daemon received %q, want one SessionStart", lines)
		}
	})
}

// In remote mode the SessionStart reaches the server exactly once, however
// long the detached run takes to settle.
func TestSessionStartStoredOnceRemote(t *testing.T) {
	requireJq(t)
	srv := newRemoteServer(t, "*")
	home := remoteHome(t, srv.URL(), remoteToken)
	env := remoteEnv(t, home, closedPort(t))
	body := `{"session_id":"s-once","hook_event_name":"SessionStart","source":"startup","cwd":"/work/alpha"}`
	if r := runScript(t, hook(t, "session-start"), body, env); r.code != 0 || r.stdout != "" {
		t.Fatalf("got %+v", r)
	}
	srv.waitTracked(t, "s-once")
	for deadline := time.Now().Add(15 * time.Second); srv.count("POST", sessionapi.Prefix+"/hook-events") == 0 && time.Now().Before(deadline); {
		time.Sleep(25 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	if n := srv.count("POST", sessionapi.Prefix+"/hook-events"); n != 1 {
		t.Errorf("hook-events requests = %d, want 1", n)
	}
	waitForReleaseDownloads(t, home)
}
