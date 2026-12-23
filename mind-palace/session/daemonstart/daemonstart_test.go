//go:build unix

package daemonstart_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/daemon"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonstart"
)

// fakeSockEnv, set by the test launcher only, makes this test binary a
// stand-in daemon: it serves GET /health on the socket the variable names,
// writes daemon.pid next to it as the daemon does, and exits on SIGTERM.
const fakeSockEnv = "DAEMONSTART_FAKE_SOCK"

func TestMain(m *testing.M) {
	if sock := os.Getenv(fakeSockEnv); sock != "" {
		fakeDaemon(sock)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeDaemon(sock string) {
	if d := os.Getenv("DAEMONSTART_FAKE_DELAY"); d != "" {
		delay, _ := time.ParseDuration(d)
		time.Sleep(delay)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake daemon:", err)
		os.Exit(1)
	}
	pidfile := filepath.Join(filepath.Dir(sock), daemon.PidFile)
	_ = os.WriteFile(pidfile, []byte(fmt.Sprintf("%d\n%s\n", os.Getpid(), sock)), 0o600)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM)
	go func() {
		<-stop
		ln.Close()
		os.Remove(pidfile)
		os.Exit(0)
	}()
	_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	select {}
}

// fixture is a config folder with a launcher whose `--locate` prints
// `located` (or what the file "located" holds) and whose `session daemon`
// appends a line to "launches" and runs this test binary as the daemon
// through a copy named mind-palace, so its command line ends in
// "mind-palace session daemon" as a real one does.
type fixture struct {
	dir, sock, bin string
	opts           daemonstart.Options
}

func newFixture(t *testing.T, daemonScript string) *fixture {
	t.Helper()
	dir := socktest.Dir(t)
	f := &fixture{dir: dir, sock: filepath.Join(dir, daemonsock.FileName), bin: filepath.Join(dir, "bin", "mind-palace")}
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A copy, not a link: a test dates it as a rebuild would.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.bin, raw, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "located"), []byte(f.bin+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if daemonScript == "" {
		daemonScript = `` + fakeSockEnv + `="$D/daemon.sock" exec "$D/bin/mind-palace" session daemon`
	}
	launcher := filepath.Join(dir, "bin", "clued-hook")
	script := "#!/bin/sh\nD=" + strconv.Quote(dir) + "\n" +
		`case "$1" in
--locate) [ -f "$D/slow" ] && sleep 2; [ -f "$D/unresolved" ] && { echo "clued: downloading mind-palace v9 (x)" >&2; echo "clued: mind-palace binary not found for x" >&2; echo "more help" >&2; exit 1; }; cat "$D/located" ;;
session) echo launch >> "$D/launches"; ` + daemonScript + ` ;;
esac
`
	if err := os.WriteFile(launcher, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f.opts = daemonstart.Options{
		Endpoint: daemonsock.Endpoint{Socket: f.sock}, Dir: dir, Launcher: launcher,
		StartWait: 5 * time.Second, StopWait: 5 * time.Second,
	}
	t.Cleanup(func() { f.killDaemon() })
	return f
}

// killDaemon stops whatever daemon.pid names (a fake of this test's).
func (f *fixture) killDaemon() {
	b, err := os.ReadFile(filepath.Join(f.dir, daemon.PidFile))
	if err != nil {
		return
	}
	first, _, _ := strings.Cut(string(b), "\n")
	if pid, err := strconv.Atoi(first); err == nil && pid > 0 {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func (f *fixture) launches(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.dir, "launches"))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "launch\n")
}

func (f *fixture) pid(t *testing.T) int {
	t.Helper()
	pid, ok := f.opts.Pid(context.Background())
	if !ok {
		t.Fatal("no daemon of this config found by its pid file")
	}
	return pid
}

func TestEnsureStartsADaemonWhenNoneAnswers(t *testing.T) {
	f := newFixture(t, "")
	res, err := daemonstart.Ensure(context.Background(), f.opts)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Started || !res.Answering || res.Stopped {
		t.Errorf("result = %+v, want started and answering", res)
	}
	if n := f.launches(t); n != 1 {
		t.Errorf("%d launches, want 1", n)
	}
	if got, _ := os.ReadFile(filepath.Join(f.dir, daemonstart.BinaryMarker)); strings.TrimSpace(string(got)) != f.bin {
		t.Errorf("daemon.binary = %q, want %q", got, f.bin)
	}
	if _, err := os.Stat(filepath.Join(f.dir, daemonstart.LogFile)); err != nil {
		t.Errorf("daemon.log: %v", err)
	}
	if !daemonstart.IsDaemon(context.Background(), f.pid(t)) {
		t.Error("the started daemon is not recognised as one")
	}

	// A second start finds it answering and launches nothing.
	res, err = daemonstart.Ensure(context.Background(), f.opts)
	if err != nil || res.Started || res.Stopped || !res.Answering {
		t.Errorf("second start: %+v, %v; want the daemon left alone", res, err)
	}
	if n := f.launches(t); n != 1 {
		t.Errorf("%d launches after the second start, want 1", n)
	}
}

// Starts that run at once launch one daemon between them: the start lock
// holds the others until it answers.
func TestConcurrentEnsuresLaunchOneDaemon(t *testing.T) {
	f := newFixture(t, `DAEMONSTART_FAKE_DELAY=300ms `+fakeSockEnv+`="$D/daemon.sock" exec "$D/bin/mind-palace" session daemon`)
	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := daemonstart.Ensure(context.Background(), f.opts)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	if n := f.launches(t); n != 1 {
		t.Errorf("%d launches, want 1", n)
	}
}

// A daemon of this config started from another binary is stopped and a new
// one started; one started from the same binary is kept.
func TestEnsureReplacesADaemonOfAnotherBinary(t *testing.T) {
	f := newFixture(t, "")
	if _, err := daemonstart.Ensure(context.Background(), f.opts); err != nil {
		t.Fatal(err)
	}
	old := f.pid(t)
	if err := os.WriteFile(filepath.Join(f.dir, daemonstart.BinaryMarker), []byte("/old/release/mind-palace\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := daemonstart.Ensure(context.Background(), f.opts)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Stopped || !res.Started || !res.Answering {
		t.Errorf("result = %+v, want the old daemon stopped and a new one answering", res)
	}
	if daemonstart.IsDaemon(context.Background(), old) {
		t.Errorf("the old daemon %d still runs", old)
	}
	if now := f.pid(t); now == old {
		t.Errorf("daemon.pid still names the old daemon %d", old)
	}
	if n := f.launches(t); n != 2 {
		t.Errorf("%d launches, want 2", n)
	}
}

// A binary written after the daemon started (a dev checkout rebuilt by any
// run of the shim, so at the same path) replaces the daemon, once: the next
// start finds a daemon newer than its binary. bin/.rebuilt is
// session-start's signal: it decides nothing here and stays.
func TestEnsureReplacesADaemonOlderThanItsBinary(t *testing.T) {
	f := newFixture(t, "")
	if _, err := daemonstart.Ensure(context.Background(), f.opts); err != nil {
		t.Fatal(err)
	}
	old := f.pid(t)
	rebuilt := filepath.Join(f.dir, "bin", ".rebuilt")
	if err := os.WriteFile(rebuilt, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// The marker alone, of a build the daemon already runs, replaces nothing.
	if res, err := daemonstart.Ensure(context.Background(), f.opts); err != nil || res.Stopped || res.Started {
		t.Fatalf("without a newer binary: %+v, %v; want the daemon kept", res, err)
	}

	time.Sleep(20 * time.Millisecond)
	now := time.Now()
	if err := os.Chtimes(f.bin, now, now); err != nil {
		t.Fatal(err)
	}
	res, err := daemonstart.Ensure(context.Background(), f.opts)
	if err != nil || !res.Stopped || !res.Started || !res.Answering {
		t.Fatalf("result = %+v, %v; want the daemon replaced", res, err)
	}
	if daemonstart.IsDaemon(context.Background(), old) {
		t.Errorf("the old daemon %d still runs", old)
	}
	if res, err := daemonstart.Ensure(context.Background(), f.opts); err != nil || res.Stopped || res.Started {
		t.Errorf("the start after: %+v, %v; want the daemon kept", res, err)
	}
	if n := f.launches(t); n != 2 {
		t.Errorf("%d launches, want 2", n)
	}
	if _, err := os.Stat(rebuilt); err != nil {
		t.Errorf("session-start's marker: %v", err)
	}
}

// A rebuild between a daemon's launch and its daemon.pid (written once its
// store answers) still replaces it: daemon.binary dates the launch.
func TestEnsureSeesARebuildWhileTheDaemonStarts(t *testing.T) {
	f := newFixture(t, "")
	if _, err := daemonstart.Ensure(context.Background(), f.opts); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for name, at := range map[string]time.Time{
		daemonstart.BinaryMarker: now.Add(-3 * time.Second),
		"bin/mind-palace":        now.Add(-2 * time.Second),
		daemon.PidFile:           now.Add(-time.Second),
	} {
		if err := os.Chtimes(filepath.Join(f.dir, name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	if res, err := daemonstart.Ensure(context.Background(), f.opts); err != nil || !res.Stopped || !res.Started {
		t.Fatalf("result = %+v, %v; want the daemon replaced", res, err)
	}
	if res, err := daemonstart.Ensure(context.Background(), f.opts); err != nil || res.Stopped || res.Started {
		t.Errorf("the start after: %+v, %v; want the daemon kept", res, err)
	}
}

// A launch empties a daemon.log past its limit and keeps a smaller one.
func TestEnsureTrimsTheLog(t *testing.T) {
	for size, kept := range map[int]bool{100: true, 1<<20 + 1: false} {
		f := newFixture(t, "")
		log := filepath.Join(f.dir, daemonstart.LogFile)
		if err := os.WriteFile(log, []byte(strings.Repeat("x", size)), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := daemonstart.Ensure(context.Background(), f.opts); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(log); err != nil || strings.HasPrefix(string(b), "xxx") != kept {
			t.Errorf("log of %d bytes: %d left, %v; kept = %v wanted", size, len(b), err, kept)
		}
	}
}

// A binary dated in the future does not restart the daemon at every start.
func TestEnsureIgnoresABinaryFromTheFuture(t *testing.T) {
	f := newFixture(t, "")
	if _, err := daemonstart.Ensure(context.Background(), f.opts); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(f.bin, later, later); err != nil {
		t.Fatal(err)
	}
	if res, err := daemonstart.Ensure(context.Background(), f.opts); err != nil || res.Stopped || res.Started {
		t.Errorf("result = %+v, %v; want the daemon kept", res, err)
	}
}

// A context that ends while the launcher resolves the binary says nothing
// about the daemon: nothing is launched or stopped and daemon.binary stays,
// with a daemon answering or without one.
func TestEnsureDoesNothingOnceItsContextEnds(t *testing.T) {
	for _, running := range []bool{true, false} {
		t.Run(fmt.Sprintf("daemon running %v", running), func(t *testing.T) {
			f := newFixture(t, "")
			launches := 0
			if running {
				if _, err := daemonstart.Ensure(context.Background(), f.opts); err != nil {
					t.Fatal(err)
				}
				launches = 1
			}
			marker := filepath.Join(f.dir, daemonstart.BinaryMarker)
			if err := os.WriteFile(marker, []byte("/recorded/mind-palace\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(f.dir, "slow"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			begun := time.Now()
			res, err := daemonstart.Ensure(ctx, f.opts)
			if !errors.Is(err, context.DeadlineExceeded) || res.Started || res.Stopped {
				t.Errorf("result = %+v, %v; want nothing done and the deadline's error", res, err)
			}
			if d := time.Since(begun); d > 1500*time.Millisecond {
				t.Errorf("Ensure took %v: it waited for the launcher past its context", d)
			}
			if n := f.launches(t); n != launches {
				t.Errorf("%d launches, want %d", n, launches)
			}
			if b, _ := os.ReadFile(marker); string(b) != "/recorded/mind-palace\n" {
				t.Errorf("daemon.binary = %q, want it as it was", b)
			}
			if running && !f.opts.Endpoint.Healthy(context.Background()) {
				t.Error("the running daemon no longer answers")
			}
		})
	}
}

// An older daemon is not stopped when too little time is left to start the
// next one.
func TestEnsureKeepsAnOlderDaemonItHasNoTimeToReplace(t *testing.T) {
	f := newFixture(t, "")
	if _, err := daemonstart.Ensure(context.Background(), f.opts); err != nil {
		t.Fatal(err)
	}
	old := f.pid(t)
	marker := filepath.Join(f.dir, daemonstart.BinaryMarker)
	if err := os.WriteFile(marker, []byte("/old/mind-palace\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second) // under StopWait
	defer cancel()
	res, err := daemonstart.Ensure(ctx, f.opts)
	if err == nil || res.Stopped || res.Started {
		t.Errorf("result = %+v, %v; want an error and the daemon kept", res, err)
	}
	if f.pid(t) != old {
		t.Error("the daemon was replaced")
	}
	if b, _ := os.ReadFile(marker); string(b) != "/old/mind-palace\n" {
		t.Errorf("daemon.binary = %q: the next start would not replace the daemon", b)
	}
}

// A launcher that resolves no binary launches nothing; the error is the
// shim's reason. A daemon that answers is kept, without an error.
func TestEnsureWithoutABinary(t *testing.T) {
	f := newFixture(t, "")
	unresolved := filepath.Join(f.dir, "unresolved")
	if err := os.WriteFile(unresolved, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := daemonstart.Ensure(context.Background(), f.opts)
	if err == nil || err.Error() != "daemon start: mind-palace binary not found for x" || res.Started {
		t.Errorf("result = %+v, %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, daemonstart.BinaryMarker)); err == nil {
		t.Error("daemon.binary written without a binary")
	}

	os.Remove(unresolved)
	if _, err := daemonstart.Ensure(context.Background(), f.opts); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unresolved, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if res, err := daemonstart.Ensure(context.Background(), f.opts); err != nil || !res.Answering || res.Stopped {
		t.Errorf("with a daemon answering: %+v, %v", res, err)
	}
	if n := f.launches(t); n != 1 {
		t.Errorf("%d launches, want 1", n)
	}
}

// A daemon launched next to one still starting loses the lock: that is no
// error, and the log keeps what the other one wrote.
func TestEnsureNextToADaemonStillStarting(t *testing.T) {
	f := newFixture(t, `echo "clued daemon already running (another clued daemon holds x)" >&2; echo "late line of the other daemon" >&2`)
	logPath := filepath.Join(f.dir, daemonstart.LogFile)
	if err := os.WriteFile(logPath, []byte("connecting to the store\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := daemonstart.Ensure(context.Background(), f.opts); err != nil {
		t.Errorf("err = %v, want none", err)
	}
	if b, _ := os.ReadFile(logPath); !strings.HasPrefix(string(b), "connecting to the store\n") {
		t.Errorf("daemon.log = %q, want the first daemon's output kept", b)
	}

	// The line of an earlier start says nothing about this one.
	g := newFixture(t, `exit 1`)
	if err := os.WriteFile(filepath.Join(g.dir, daemonstart.LogFile), []byte("clued daemon already running (x)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := daemonstart.Ensure(context.Background(), g.opts); err == nil || !strings.Contains(err.Error(), "daemon exited on startup: no output in daemon.log") {
		t.Errorf("err = %v, want the silent exit reported", err)
	}
}

// The daemon runs in the config folder, not in the project the hook ran in.
func TestTheDaemonRunsInTheConfigFolder(t *testing.T) {
	f := newFixture(t, `pwd -P > "$D/cwd"; exit 1`)
	_, _ = daemonstart.Ensure(context.Background(), f.opts)
	want, err := filepath.EvalSymlinks(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.dir, "cwd")); strings.TrimSpace(string(b)) != want {
		t.Errorf("the daemon ran in %q, want %q", b, want)
	}
}

// A pid file naming a process that is not a `mind-palace session daemon`
// (a stale pid reused by another program) is never signalled, and the
// socket that answers is left to its owner.
func TestEnsureNeverSignalsAProcessThatIsNotTheDaemon(t *testing.T) {
	f := newFixture(t, "")
	ln, err := net.Listen("unix", f.sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	other := exec.Command("sleep", "30")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })
	if err := os.WriteFile(filepath.Join(f.dir, daemon.PidFile), []byte(fmt.Sprintf("%d\n%s\n", other.Process.Pid, f.sock)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, daemonstart.BinaryMarker), []byte("/old/mind-palace\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := daemonstart.Ensure(context.Background(), f.opts)
	if err != nil || res.Stopped || res.Started || !res.Answering {
		t.Errorf("result = %+v, %v; want nothing stopped or started", res, err)
	}
	if err := other.Process.Signal(syscall.Signal(0)); err != nil {
		t.Errorf("the other process was signalled: %v", err)
	}
	// Remove the fake pid file so the cleanup kills nothing of ours.
	_ = os.Remove(filepath.Join(f.dir, daemon.PidFile))
}

func TestEnsureReportsADaemonThatExitsOnStartup(t *testing.T) {
	f := newFixture(t, `echo "clued: mind-palace binary not found" >&2; exit 1`)
	res, err := daemonstart.Ensure(context.Background(), f.opts)
	if err == nil || !strings.Contains(err.Error(), "daemon exited on startup: clued: mind-palace binary not found") {
		t.Errorf("err = %v, want the log's last line", err)
	}
	if !res.Started || res.Answering {
		t.Errorf("result = %+v", res)
	}
}

func TestEnsureNeedsTheLauncher(t *testing.T) {
	dir := t.TempDir()
	_, err := daemonstart.Ensure(context.Background(), daemonstart.Options{Dir: dir, Launcher: filepath.Join(dir, "bin", "clued-hook")})
	if err == nil || !strings.Contains(err.Error(), "launcher") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, daemonstart.BinaryMarker)); err == nil {
		t.Error("daemon.binary written without a launcher")
	}
}
