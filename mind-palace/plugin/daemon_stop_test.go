//go:build unix

package plugin_test

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
)

// These tests run session-start and uninstall against fake daemons only:
// HOME, the config folder, the socket and the pid file are all in
// temporary folders, and the hooks stop nothing but the process the pid
// file (or, for a daemon from before it, the port) names, after checking
// it is a `mind-palace session daemon` of this user's. A decoy daemon
// under another HOME shows that nothing is stopped by name.

// fakeDaemon stands in for the mind-palace binary: `session daemon`
// records its pid in $HOME/fake-daemons and runs until SIGTERM (serving
// GET on FAKE_DAEMON_PORT when set, holding FAKE_DAEMON_LOCK open when
// set); anything else exits 0.
const fakeDaemon = `#!/usr/bin/env python3
import http.server, os, signal, sys, time
if sys.argv[1:3] != ["session", "daemon"]:
    sys.exit(0)
with open(os.path.join(os.environ["HOME"], "fake-daemons"), "a") as f:
    f.write("%d\n" % os.getpid())
os.closerange(3, 4)  # see trackBackground
signal.signal(signal.SIGTERM, lambda *a: sys.exit(0))
lock = os.environ.get("FAKE_DAEMON_LOCK")
if lock:
    held = open(lock, "a")  # a daemon of this round holds its daemon.lock open
port = os.environ.get("FAKE_DAEMON_PORT")
if port:
    class H(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            self.send_response(200)
            self.end_headers()
            self.wfile.write(b"ok")
        def log_message(self, *a):
            pass
    http.server.HTTPServer(("127.0.0.1", int(port)), H).serve_forever()
while True:
    time.sleep(0.1)
`

// fakeHome is a temporary HOME whose clued data folder holds the fake
// binary where the shim finds a manual install (bin/mind-palace). It
// returns HOME, the data folder and the binary; every fake daemon started
// under it (by the test or by a hook) is killed when the test ends.
func fakeHome(t *testing.T) (home, data, bin string) {
	t.Helper()
	return fakeHomeAt(t, socktest.Dir(t))
}

// fakeHomeAt is fakeHome with HOME at home.
func fakeHomeAt(t *testing.T, home string) (_, data, bin string) {
	t.Helper()
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("python3 not installed")
	}
	data = filepath.Join(home, ".claude", "plugins", "data", "clued")
	bin = filepath.Join(data, "bin", "mind-palace")
	if err := os.MkdirAll(filepath.Dir(bin), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte(fakeDaemon), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pids, _ := os.ReadFile(filepath.Join(home, "fake-daemons"))
		for _, line := range strings.Fields(string(pids)) {
			if pid, err := strconv.Atoi(line); err == nil {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return home, data, bin
}

// runningDaemon is a fake daemon the test started.
type runningDaemon struct {
	cmd    *exec.Cmd
	exited chan struct{}
}

func startFake(t *testing.T, bin, home string, env ...string) *runningDaemon {
	t.Helper()
	cmd := exec.Command(bin, "session", "daemon")
	cmd.Env = append([]string{"HOME=" + home, "PATH=/usr/bin:/bin"}, env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	d := &runningDaemon{cmd: cmd, exited: make(chan struct{})}
	go func() { cmd.Wait(); close(d.exited) }()
	t.Cleanup(func() { cmd.Process.Kill(); <-d.exited })
	deadline := time.Now().Add(5 * time.Second)
	for {
		pids, _ := os.ReadFile(filepath.Join(home, "fake-daemons"))
		if strings.Contains(string(pids), strconv.Itoa(cmd.Process.Pid)) {
			return d
		}
		if time.Now().After(deadline) {
			t.Fatal("the fake daemon did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (d *runningDaemon) pid() int { return d.cmd.Process.Pid }

func (d *runningDaemon) stopped(within time.Duration) bool {
	select {
	case <-d.exited:
		return true
	case <-time.After(within):
		return false
	}
}

// decoy is a `mind-palace session daemon` of this user's under another
// HOME: the hooks must never stop it.
func decoy(t *testing.T) *runningDaemon {
	t.Helper()
	other, _, bin := fakeHome(t)
	return startFake(t, bin, other)
}

func writePid(t *testing.T, dir string, pid int, sock string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "daemon.pid"), fmt.Appendf(nil, "%d\n%s\n", pid, sock), 0o600); err != nil {
		t.Fatal(err)
	}
}

func healthSocket(t *testing.T) string {
	t.Helper()
	return socktest.Serve(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
}

// A changed binary restarts the daemon the pid file next to the socket
// names, and only that one.
func TestSessionStartStopsTheDaemonItsPidFileNames(t *testing.T) {
	home, _, bin := fakeHome(t)
	old := startFake(t, bin, home)
	other := decoy(t)
	sock := healthSocket(t)
	writePid(t, filepath.Dir(sock), old.pid(), sock)
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off"}
	r := runScript(t, hook(t, "session-start"), "", env)
	if r.code != 0 || !strings.Contains(r.stderr, "daemon restarted") {
		t.Fatalf("got %+v, want the restart reported", r)
	}
	if !old.stopped(6 * time.Second) {
		t.Error("the daemon the pid file names is still running")
	}
	if other.stopped(0) {
		t.Error("session-start stopped a daemon of another HOME")
	}
}

// A pid file naming a process that is not a clued daemon (a stale pid, now
// another program's) stops nothing.
func TestSessionStartLeavesAPidThatIsNotTheDaemon(t *testing.T) {
	home, _, _ := fakeHome(t)
	sleeper := exec.Command("/bin/sleep", "30")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { sleeper.Wait(); close(exited) }()
	t.Cleanup(func() { sleeper.Process.Kill(); <-exited })
	sock := healthSocket(t)
	writePid(t, filepath.Dir(sock), sleeper.Process.Pid, sock)
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off"}
	r := runScript(t, hook(t, "session-start"), "", env)
	if r.code != 0 || strings.Contains(r.stderr, "restarted") {
		t.Errorf("got %+v, want nothing restarted", r)
	}
	select {
	case <-exited:
		t.Error("session-start stopped a process that is not the daemon")
	case <-time.After(200 * time.Millisecond):
	}
}

// A daemon from before the pid file (it answers on the port only) is found
// by its port, checked, and restarted.
func TestSessionStartStopsAnOlderDaemonOnItsPort(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof not installed")
	}
	home, _, bin := fakeHome(t)
	port := closedPort(t)
	old := startFake(t, bin, home, "FAKE_DAEMON_PORT="+port)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if c, err := net.Dial("tcp", "127.0.0.1:"+port); err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the older daemon does not listen")
		}
		time.Sleep(20 * time.Millisecond)
	}
	other := decoy(t)
	sock := filepath.Join(socktest.Dir(t), daemonsock.FileName) // none: an older daemon
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_PORT=" + port, "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off"}
	r := runScript(t, hook(t, "session-start"), "", env)
	if r.code != 0 || !strings.Contains(r.stderr, "daemon restarted") {
		t.Fatalf("got %+v, want the restart reported", r)
	}
	if !old.stopped(6 * time.Second) {
		t.Error("the older daemon on the port is still running")
	}
	if other.stopped(0) {
		t.Error("session-start stopped a daemon of another HOME")
	}
}

// uninstall stops the daemon its pid file names, and only that one.
func TestUninstallStopsTheDaemonItsPidFileNames(t *testing.T) {
	requireJq(t)
	home, data, bin := fakeHome(t)
	old := startFake(t, bin, home)
	other := decoy(t)
	sock := filepath.Join(data, daemonsock.FileName)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	writePid(t, data, old.pid(), sock)
	r := runScript(t, hook(t, "uninstall"), "", uninstallEnv(home, closedPort(t)), "--keep-config")
	if r.code != 0 || !strings.Contains(r.stdout, "clued: daemon stopped") {
		t.Fatalf("got %+v, want the daemon stopped", r)
	}
	if !old.stopped(6 * time.Second) {
		t.Error("the daemon the pid file names is still running")
	}
	if other.stopped(0) {
		t.Error("uninstall stopped a daemon of another HOME")
	}
}

// waitListening waits until something accepts on the TCP port.
func waitListening(t *testing.T, port string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if c, err := net.Dial("tcp", "127.0.0.1:"+port); err == nil {
			c.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("nothing listens on the port")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The port fallback is for a daemon from before the pid file only: a
// daemon of another config on the same port (it holds its own daemon.lock)
// is left alone.
func TestSessionStartLeavesAnotherConfigsDaemonOnThePort(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof not installed")
	}
	home, _, _ := fakeHome(t)
	other, otherData, otherBin := fakeHome(t)
	port := closedPort(t)
	theirs := startFake(t, otherBin, other, "FAKE_DAEMON_PORT="+port, "FAKE_DAEMON_LOCK="+filepath.Join(otherData, "daemon.lock"))
	waitListening(t, port)
	sock := filepath.Join(socktest.Dir(t), daemonsock.FileName) // this config has no daemon yet
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_PORT=" + port, "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off"}
	r := runScript(t, hook(t, "session-start"), "", env)
	if r.code != 0 || strings.Contains(r.stderr, "restarted") {
		t.Errorf("got %+v, want nothing restarted", r)
	}
	if theirs.stopped(500 * time.Millisecond) {
		t.Error("session-start stopped another config's daemon found on the port")
	}
}

// An exported COLUMNS does not cut the command line ps reports: a daemon
// whose command line is longer than 80 columns is still recognized.
func TestSessionStartStopsADaemonWithALongCommandLine(t *testing.T) {
	home := filepath.Join(socktest.Dir(t), "a-home-folder-with-a-long-name-so-the-command-line-runs-past-eighty-columns")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	_, _, bin := fakeHomeAt(t, home)
	old := startFake(t, bin, home)
	sock := healthSocket(t)
	writePid(t, filepath.Dir(sock), old.pid(), sock)
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "COLUMNS=80", "CLUED_PORT=" + closedPort(t), "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off"}
	r := runScript(t, hook(t, "session-start"), "", env)
	if r.code != 0 || !strings.Contains(r.stderr, "daemon restarted") {
		t.Fatalf("got %+v, want the restart reported", r)
	}
	if !old.stopped(6 * time.Second) {
		t.Error("the daemon is still running")
	}
}

// step3 is the bash block of the clued-uninstall skill's Step 3, run as written.
func step3(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "skills", "clued-uninstall", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(data), "## Step 3")
	if !ok {
		t.Fatal("no Step 3 in the clued-uninstall skill")
	}
	_, rest, ok = strings.Cut(rest, "```bash\n")
	if !ok {
		t.Fatal("no bash block in Step 3")
	}
	block, _, _ := strings.Cut(rest, "```")
	path := filepath.Join(t.TempDir(), "step3.sh")
	if err := os.WriteFile(path, []byte(block), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// /clued-uninstall Step 3 stops the daemon by the pid file next to a
// custom socket, with an exported COLUMNS, and leaves a decoy alone.
func TestUninstallCommandStopsTheDaemonNextToACustomSocket(t *testing.T) {
	home, _, bin := fakeHomeAt(t, filepath.Join(socktest.Dir(t), "a-home-folder-with-a-long-name-so-the-command-line-runs-past-eighty-columns"))
	old := startFake(t, bin, home)
	other := decoy(t)
	sock := healthSocket(t)
	writePid(t, filepath.Dir(sock), old.pid(), sock)
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "COLUMNS=80", "CLUED_PORT=" + closedPort(t), "CLUED_SOCKET_PATH=" + sock}
	r := runScript(t, step3(t), "", env)
	if r.code != 0 || !strings.Contains(r.stdout, "daemon stopped") {
		t.Fatalf("got %+v, want the daemon stopped", r)
	}
	if !old.stopped(6 * time.Second) {
		t.Error("the daemon is still running")
	}
	if other.stopped(0) {
		t.Error("Step 3 stopped a daemon of another HOME")
	}
}

// /clued-setup Step 8a restarts the daemon after it changed the config: the
// one the pid file next to the configured socket names, and no other.
func TestSkillsSetupRestartsTheDaemonForCodex(t *testing.T) {
	requireJq(t)
	home, data, bin := fakeHome(t)
	old := startFake(t, bin, home)
	other := decoy(t)
	dir := filepath.Join(home, "sock")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "config.json"), []byte(`{"socketPath":"~/sock/d.sock"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	writePid(t, dir, old.pid(), filepath.Join(dir, "d.sock"))
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "COLUMNS=80", "CLUED_PORT=" + closedPort(t), "CLUED_RELEASE_URL=off"}
	if r := runScript(t, codexSetupBlock(t, "daemon.pid"), "", env); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	if !old.stopped(6 * time.Second) {
		t.Error("the old daemon still runs after the restart")
	}
	pids, err := os.ReadFile(filepath.Join(home, "fake-daemons"))
	if err != nil || len(strings.Fields(string(pids))) != 2 {
		t.Errorf("daemons started = %q (%v), want the old one and a new one", pids, err)
	}
	if other.stopped(0) {
		t.Error("Step 8a stopped a daemon of another HOME")
	}
}

// Step 3 stops an older daemon (no pid file) found on the port, and not a
// daemon of another config that holds its own lock there.
func TestUninstallCommandStopsAnOlderDaemonOnThePortOnly(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof not installed")
	}
	t.Run("older daemon", func(t *testing.T) {
		home, _, bin := fakeHome(t)
		port := closedPort(t)
		old := startFake(t, bin, home, "FAKE_DAEMON_PORT="+port)
		waitListening(t, port)
		env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_PORT=" + port}
		if r := runScript(t, step3(t), "", env); r.code != 0 || !strings.Contains(r.stdout, "daemon stopped") {
			t.Fatalf("got %+v, want the daemon stopped", r)
		}
		if !old.stopped(6 * time.Second) {
			t.Error("the older daemon is still running")
		}
	})
	t.Run("another config's daemon", func(t *testing.T) {
		home, _, _ := fakeHome(t)
		other, otherData, otherBin := fakeHome(t)
		port := closedPort(t)
		theirs := startFake(t, otherBin, other, "FAKE_DAEMON_PORT="+port, "FAKE_DAEMON_LOCK="+filepath.Join(otherData, "daemon.lock"))
		waitListening(t, port)
		env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_PORT=" + port}
		if r := runScript(t, step3(t), "", env); r.code != 0 || strings.Contains(r.stdout, "daemon stopped") {
			t.Errorf("got %+v, want nothing stopped", r)
		}
		if theirs.stopped(500 * time.Millisecond) {
			t.Error("Step 3 stopped another config's daemon")
		}
	})
}
