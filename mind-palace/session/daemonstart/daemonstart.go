// Package daemonstart starts the local clued daemon from a hook when none
// answers, the way hooks/session-start does for Claude Code: the binary
// is resolved and run through the hook launcher (<config dir>/bin/clued-hook,
// which runs the plugin's scripts/clued), the path it resolves is recorded
// in daemon.binary, and a daemon of this config that runs another binary
// (a plugin update pinned a new release, a dev checkout was rebuilt) is
// stopped first. It only ever signals a process that is this user's
// `mind-palace session daemon` named by this config's pid file (or, for a
// daemon from before the pid file, the one listening on its port and
// holding no daemon.lock), never one matched by name alone.
//
// One daemon per config is the daemon's own guarantee: it takes the flock
// daemon.lock next to its socket and next to its WAL before it listens, and
// a second daemon that cannot take it exits 0 ("clued daemon already
// running") without touching the socket or the WAL. On top of that, the
// starts of this package take daemon.start.lock in the config folder, so
// two hooks that start at once launch one daemon, not one each that loses
// the race for the lock.
package daemonstart

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/daemon"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
)

// The files this package reads and writes in the config folder.
const (
	// BinaryMarker holds the path the launcher resolved when the running
	// daemon was started (the same file hooks/session-start writes).
	BinaryMarker = "daemon.binary"
	// LogFile is the started daemon's stdout and stderr.
	LogFile = "daemon.log"
	// StartLock serialises the starts of this package.
	StartLock = "daemon.start.lock"
	// RebuiltMarker is the file scripts/clued touches in the launcher's
	// folder (<config dir>/bin) when it rebuilt a dev checkout.
	RebuiltMarker = ".rebuilt"
)

// Default waits, the ones hooks/session-start uses.
const (
	DefaultStartWait = 3 * time.Second
	DefaultStopWait  = 5 * time.Second
)

const pollInterval = 100 * time.Millisecond

// Options locates the daemon of one config.
type Options struct {
	// Endpoint is the config's daemon endpoint: its socket (the pid file
	// daemon.pid is next to it) or, on Windows, its port.
	Endpoint daemonsock.Endpoint
	// Port is the daemon's TCP port: a daemon from before the socket
	// answers only there, and one from before the pid file is found by it.
	Port int
	// Dir is the config folder: daemon.binary, daemon.log and the start
	// lock live there.
	Dir string
	// Launcher is the hook launcher: `<Launcher> --locate` prints the
	// binary, `<Launcher> session daemon` runs the daemon.
	Launcher string
	// StartWait bounds the wait for a started daemon to answer (default
	// DefaultStartWait); StopWait the wait for a stopped one to exit
	// (default DefaultStopWait).
	StartWait, StopWait time.Duration
}

// Result says what Ensure did.
type Result struct {
	// Stopped: a daemon of this config running another binary (or a
	// rebuilt one) was stopped.
	Stopped bool
	// Started: a daemon was launched.
	Started bool
	// Answering: a daemon answered at the end.
	Answering bool
}

// Ensure makes sure a daemon of the config answers: it stops one that runs
// an older binary than the launcher resolves, then starts one, detached,
// when none answers, and waits up to StartWait for it to answer. A daemon
// that exits during the wait is an error naming the last line of
// daemon.log; one that is still starting when the wait ends is not (the
// capture's write-ahead log keeps the events until it replays them).
func Ensure(ctx context.Context, o Options) (Result, error) {
	var res Result
	if o.StartWait <= 0 {
		o.StartWait = DefaultStartWait
	}
	if o.StopWait <= 0 {
		o.StopWait = DefaultStopWait
	}
	if o.Dir == "" || o.Launcher == "" {
		return res, errors.New("daemon start: no config folder or launcher")
	}
	if fi, err := os.Stat(o.Launcher); err != nil || fi.IsDir() {
		return res, fmt.Errorf("daemon start: the launcher %s is missing", o.Launcher)
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return res, fmt.Errorf("daemon start: %w", err)
	}
	unlock, err := lockStart(ctx, filepath.Join(o.Dir, StartLock))
	if err != nil {
		return res, fmt.Errorf("daemon start: %w", err)
	}
	defer unlock()

	rebuilt := filepath.Join(filepath.Dir(o.Launcher), RebuiltMarker)
	_ = os.Remove(rebuilt)
	resolved := locate(ctx, o.Launcher)
	_, statErr := os.Stat(rebuilt)
	wasRebuilt := statErr == nil

	marker := filepath.Join(o.Dir, BinaryMarker)
	if wasRebuilt {
		res.Stopped = o.stop(ctx)
	} else if resolved != "" && readMarker(marker) != resolved && (o.Endpoint.Healthy(ctx) || o.tcpHealthy(ctx)) {
		res.Stopped = o.stop(ctx)
	}

	if o.Endpoint.Healthy(ctx) {
		res.Answering = true
		return res, nil
	}
	if err := os.WriteFile(marker, []byte(resolved+"\n"), 0o600); err != nil {
		return res, fmt.Errorf("daemon start: %w", err)
	}
	exited, err := o.launch()
	if err != nil {
		return res, fmt.Errorf("daemon start: %w", err)
	}
	res.Started = true
	deadline := time.Now().Add(o.StartWait)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return res, nil
		case <-exited:
			return res, fmt.Errorf("daemon exited on startup: %s", lastLine(filepath.Join(o.Dir, LogFile)))
		case <-time.After(200 * time.Millisecond):
		}
		if o.Endpoint.Healthy(ctx) {
			res.Answering = true
			return res, nil
		}
	}
	return res, nil
}

// locate is the binary the launcher resolves, "" when it resolves none.
func locate(ctx context.Context, launcher string) string {
	cmd := exec.CommandContext(ctx, launcher, "--locate")
	cmd.Stderr = io.Discard
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// readMarker is the path daemon.binary records.
func readMarker(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// launch starts `<Launcher> session daemon` in a new session with its
// output to daemon.log (truncated, as session-start does) and returns a
// channel closed when it exits. Nothing ties it to the caller: it outlives
// the hook run.
func (o Options) launch() (<-chan struct{}, error) {
	logf, err := os.OpenFile(filepath.Join(o.Dir, LogFile), os.O_WRONLY|os.O_CREATE|os.O_TRUNC|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer logf.Close()
	cmd := exec.Command(o.Launcher, "session", "daemon")
	cmd.SysProcAttr = detachAttr()
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	return exited, nil
}

// lastLine is the last non-empty line of the file at path.
func lastLine(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "(no " + filepath.Base(path) + ")"
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// tcpHealthy reports whether something answers GET /health on the daemon's
// port. That may be another user's process, so it never counts as the
// daemon; it only says an older daemon (no socket) may need stopping, and
// stop still finds it only by its pid rules.
func (o Options) tcpHealthy(ctx context.Context) bool {
	if o.Port <= 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(o.Port)+"/health", nil)
	if err != nil {
		return false
	}
	resp, err := (&http.Client{Timeout: time.Second}).Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// stop stops this config's daemon (Pid) and waits up to StopWait for it to
// exit, so the daemon started next finds its lock free. It reports whether
// it signalled one.
func (o Options) stop(ctx context.Context) bool {
	pid, ok := o.Pid(ctx)
	if !ok {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil || p.Signal(syscall.SIGTERM) != nil {
		return false
	}
	for deadline := time.Now().Add(o.StopWait); time.Now().Before(deadline); {
		if !IsDaemon(ctx, pid) {
			break
		}
		select {
		case <-ctx.Done():
			return true
		case <-time.After(pollInterval):
		}
	}
	return true
}

// Pid is the pid of this config's daemon: the first line of daemon.pid
// next to its socket (a regular file of this user's, not a symlink, that
// the daemon writes next to its lock), or, without one, the process
// listening on its port when it holds no daemon.lock open (a daemon that
// does belongs to another config). Either way the process must be this
// user's `mind-palace session daemon` (IsDaemon). These are the rules of
// daemon_pid in hooks/session-start.
func (o Options) Pid(ctx context.Context) (int, bool) {
	var pid int
	if pidfile, ok := o.pidFile(); ok {
		pid = firstLinePid(pidfile)
	} else {
		var lsof bool
		if pid, lsof = listenerPid(ctx, o.Port); !lsof {
			return 0, false
		}
		if !IsDaemon(ctx, pid) || holdsLock(ctx, pid) {
			return 0, false
		}
	}
	if !IsDaemon(ctx, pid) {
		return 0, false
	}
	return pid, true
}

// pidFile is daemon.pid next to the socket when it is a regular file of
// this user's and not a symlink.
func (o Options) pidFile() (string, bool) {
	if o.Endpoint.Socket == "" {
		return "", false
	}
	path := filepath.Join(filepath.Dir(o.Endpoint.Socket), daemon.PidFile)
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&fs.ModeType != 0 || !daemonsock.OwnedByCurrentUser(info) {
		return "", false
	}
	return path, true
}

// firstLinePid is the number on the first line of path, 0 when there is none.
func firstLinePid(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, 4096))
	if !sc.Scan() {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(sc.Text()))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

// IsDaemon reports whether pid is a process of this user's whose command
// line ends in "mind-palace session daemon" (what the launcher runs), so a
// stale pid that now belongs to another program is never signalled. It
// reads ps (-ww keeps the command line whole); where there is none
// (Windows) nothing is a daemon.
func IsDaemon(ctx context.Context, pid int) bool {
	if pid <= 0 {
		return false
	}
	uid, err := psField(ctx, pid, "uid=")
	if err != nil || strings.TrimSpace(uid) != strconv.Itoa(os.Getuid()) {
		return false
	}
	args, err := psField(ctx, pid, "args=")
	if err != nil {
		return false
	}
	args = strings.TrimRight(args, "\r\n")
	return strings.HasSuffix(args, "/mind-palace session daemon") || args == "mind-palace session daemon"
}

func psField(ctx context.Context, pid int, field string) (string, error) {
	out, err := exec.CommandContext(ctx, "ps", "-ww", "-o", field, "-p", strconv.Itoa(pid)).Output()
	return string(out), err
}

// listenerPid is the first process lsof finds listening on port; lsof is
// false when there is no lsof or no port.
func listenerPid(ctx context.Context, port int) (pid int, lsof bool) {
	if port <= 0 {
		return 0, false
	}
	if _, err := exec.LookPath("lsof"); err != nil {
		return 0, false
	}
	out, _ := exec.CommandContext(ctx, "lsof", "-nP", "-t", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN").Output()
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	pid, _ = strconv.Atoi(strings.TrimSpace(first))
	return pid, true
}

// holdsLock reports whether pid has a daemon.lock open.
func holdsLock(ctx context.Context, pid int) bool {
	out, _ := exec.CommandContext(ctx, "lsof", "-a", "-p", strconv.Itoa(pid), "-Fn").Output()
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasSuffix(strings.TrimSpace(l), "/"+daemon.LockFile) {
			return true
		}
	}
	return false
}
