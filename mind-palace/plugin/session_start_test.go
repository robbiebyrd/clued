package plugin_test

import (
	"os"
	"os/exec"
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
}

// slowTool puts a tool called name first on a PATH that takes a second
// longer than the real one, and returns that PATH and a file the tool
// writes when it is through.
func slowTool(t *testing.T, name string) (path, finished string) {
	t.Helper()
	real, err := exec.LookPath(name)
	if err != nil {
		t.Skip(name + " not installed")
	}
	bin := t.TempDir()
	finished = filepath.Join(bin, "finished")
	writeExecutable(t, bin, name, "#!/bin/sh\nsleep 1\n\""+real+"\" \"$@\"\ncode=$?\necho >> \""+finished+"\"\nexit $code\n")
	return bin + ":/usr/bin:/bin", finished
}

// A test that runs session-start keeps its HOME until register-hooks, which
// the hook leaves running, has ended: removed earlier, the folder is still
// written to and its removal fails. Only register-hooks runs chmod here.
func TestSessionStartBackgroundWorkEndsBeforeHomeIsRemoved(t *testing.T) {
	path, finished := slowTool(t, "chmod")
	sock, _ := socketDaemon(t)
	var home string
	t.Run("run", func(t *testing.T) {
		home = t.TempDir()
		env := []string{"HOME=" + home, "PATH=" + path, "CLUED_PORT=" + closedPort(t), "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off"}
		if r := runScript(t, hook(t, "session-start"), "", env); r.code != 0 {
			t.Fatalf("got %+v", r)
		}
	})
	if _, err := os.Stat(finished); err != nil {
		t.Errorf("the test ended before register-hooks did: %v", err)
	}
	mustNotExist(t, home, "the removed HOME")
}

// Background work that does not end is an error, not an endless wait.
func TestWaitForEndReportsWorkThatNeverEnds(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := waitForEnd(r, 50*time.Millisecond); err == nil || !strings.Contains(err.Error(), "still runs after 50ms") {
		t.Errorf("with the pipe held open: %v", err)
	}
	w.Close()
	if err := waitForEnd(r, backgroundTimeout); err != nil {
		t.Errorf("with the pipe closed: %v", err)
	}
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
if [ "$1 $2" = "session daemon" ]; then exec python3 "`+filepath.Join(bin, "fake-daemon.py")+`" 3>&-; fi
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
		// The real backfill looks for MongoDB: none answers, and it gives up soon.
		mongo := "mongodb://127.0.0.1:" + closedPort(t) + "/?serverSelectionTimeoutMS=200"
		env := remoteEnv(t, home, closedPort(t), "CLUED_SOCKET_PATH="+sock, "CLUED_WAL_PATH="+filepath.Join(t.TempDir(), "events.wal"), "CLUED_MONGO_URL="+mongo)
		r, wait := runScriptBackground(t, "", hook(t, "session-start"), body, env)
		if r.code != 0 || r.stdout != "" {
			t.Fatalf("got %+v", r)
		}
		wait()
		if got := storedAgents(t, st, "SessionStart"); len(got) != 1 || got[0] != "claude-code" {
			t.Errorf("the daemon stored SessionStart events from %v, want one from claude-code", got)
		}
		mustNotExist(t, dataPath(home, "daemon.log"), "daemon.log (a second daemon was started)")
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
		r, wait := runScriptBackground(t, "", hook(t, "session-start"), body, env)
		if r.code != 0 || r.stdout != "" {
			t.Fatalf("got %+v", r)
		}
		wait()
		lines := waitForLines(t, events, 1)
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
	r, wait := runScriptBackground(t, "", hook(t, "session-start"), body, env)
	if r.code != 0 || r.stdout != "" {
		t.Fatalf("got %+v", r)
	}
	wait()
	if !srv.tracked("s-once") {
		t.Error("the session never reached the server")
	}
	if n := srv.count("POST", sessionapi.Prefix+"/hook-events"); n != 1 {
		t.Errorf("hook-events requests = %d, want 1", n)
	}
}
