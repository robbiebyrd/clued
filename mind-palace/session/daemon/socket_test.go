//go:build unix

package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// socketClient posts over the Unix socket at path.
func socketClient(path string) *http.Client {
	return &http.Client{Timeout: 5 * time.Second, Transport: daemonsock.Transport(path)}
}

func doReq(t *testing.T, c *http.Client, method, url, body string, hdr http.Header) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header[k] = v
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// socketDaemon is a daemon with an event hub and a socket in a fresh short
// folder, not yet running.
func socketDaemon(t *testing.T) (*Daemon, Options, string) {
	t.Helper()
	logs := &syncBuffer{}
	hub := events.NewHub(events.HubOptions{})
	opts, tmp := newOptions(t, memsession.New(), logs)
	opts.Events = hub
	opts.EventsTokenPath = filepath.Join(tmp, "conf", EventsTokenFile)
	opts.Socket = filepath.Join(socktest.Dir(t), "data", daemonsock.FileName)
	opts.SocketFolder = filepath.Dir(opts.Socket)
	return New(opts), opts, opts.Socket
}

// socketDaemonWith is socketDaemon over the given options: the socket moves
// to a fresh short folder (a temp dir's path can exceed the socket path limit).
func socketDaemonWith(t *testing.T, opts Options) (*Daemon, Options, string) {
	t.Helper()
	opts.Events = events.NewHub(events.HubOptions{})
	opts.EventsTokenPath = filepath.Join(filepath.Dir(opts.Config.WalPath), "..", "conf", EventsTokenFile)
	opts.Socket = filepath.Join(socktest.Dir(t), "data", daemonsock.FileName)
	opts.SocketFolder = filepath.Dir(opts.Socket)
	return New(opts), opts, opts.Socket
}

func waitSocket(t *testing.T, path string) {
	t.Helper()
	eventually(t, "socket health", func() bool {
		return daemonsock.Endpoint{Socket: path}.Healthy(context.Background())
	})
}

// The capture routes are served on the socket, which is 0600 inside a 0700
// folder, and refused on the TCP address; the socket goes when the daemon
// stops.
func TestRunServesCaptureOnTheSocketOnly(t *testing.T) {
	d, opts, sock := socketDaemon(t)
	addr := freeAddr(t)
	cancel, done := startRun(t, d, addr)
	waitHealthy(t, addr)
	waitSocket(t, sock)

	for path, want := range map[string]os.FileMode{sock: 0o600, filepath.Dir(sock): 0o700} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s mode = %#o, want %#o", path, info.Mode().Perm(), want)
		}
	}
	if info, _ := os.Lstat(sock); info.Mode()&os.ModeSocket == 0 {
		t.Errorf("%s is not a socket", sock)
	}

	sc := socketClient(sock)
	if code, body := doReq(t, sc, http.MethodPost, "http://daemon/event", `{"session_id":"via-socket","hook_event_name":"Stop"}`, nil); code != http.StatusOK {
		t.Fatalf("POST /event on the socket = %d %s", code, body)
	}
	if code, body := doReq(t, http.DefaultClient, http.MethodPost, "http://"+addr+"/event", `{"session_id":"via-tcp"}`, nil); code != http.StatusForbidden {
		t.Errorf("POST /event on TCP = %d %s, want 403", code, body)
	}
	pub, err := os.ReadFile(PublishTokenPath(opts.EventsTokenPath))
	if err != nil {
		t.Fatal(err)
	}
	bearer := http.Header{"Authorization": {"Bearer " + strings.TrimSpace(string(pub))}}
	if code, body := doReq(t, http.DefaultClient, http.MethodPost, "http://"+addr+PathPublish, forwarded(t, "cloud.clued.memory.saved"), bearer); code != http.StatusForbidden {
		t.Errorf("POST /publish on TCP = %d %s, want 403", code, body)
	}
	// The publish token is still required on the socket (defence in depth).
	if code, _ := doReq(t, sc, http.MethodPost, "http://daemon"+PathPublish, forwarded(t, "cloud.clued.memory.saved"), nil); code != http.StatusUnauthorized {
		t.Errorf("POST /publish on the socket without the token = %d, want 401", code)
	}
	if code, body := doReq(t, sc, http.MethodPost, "http://daemon"+PathPublish, forwarded(t, "cloud.clued.memory.saved"), bearer); code != http.StatusOK || !strings.Contains(body, `"published": 1`) {
		t.Errorf("POST /publish on the socket = %d %s", code, body)
	}
	// The event routes are served on the socket too, with the same token
	// rules, so the daemon's own clients never send a token to TCP.
	if code, _ := doReq(t, sc, http.MethodGet, "http://daemon"+PathWS, "", nil); code != http.StatusUnauthorized {
		t.Errorf("GET /ws on the socket without a token = %d, want 401", code)
	}
	tok, err := os.ReadFile(opts.EventsTokenPath)
	if err != nil {
		t.Fatal(err)
	}
	stream := http.Header{"Authorization": {"Bearer " + strings.TrimSpace(string(tok))}, projectHeader: {repoProject}}
	if code, body := doReq(t, sc, http.MethodPost, "http://daemon"+PathTicket, "", stream); code != http.StatusOK || !strings.Contains(body, `"ticket"`) {
		t.Errorf("ticket mint on the socket = %d %s", code, body)
	}
	// OTLP stays on TCP.
	if code, _ := doReq(t, sc, http.MethodPost, "http://daemon/v1/logs", "{}", nil); code != http.StatusNotFound {
		t.Errorf("POST /v1/logs on the socket = %d, want 404", code)
	}
	if ok, tcp := (daemonsock.Endpoint{Socket: sock}).Health(context.Background()); !ok || tcp != daemonsock.TCPListening {
		t.Errorf("socket health = %v %q, want the TCP port listening", ok, tcp)
	}

	eventually(t, "the socket event stored", func() bool {
		evs, _ := d.opts.Store.Unenriched(context.Background(), "hook_events", "none", 10)
		for _, ev := range evs {
			if id, _ := ev.String("session_id"); id == "via-tcp" {
				t.Fatal("the TCP event was stored")
			}
			if id, _ := ev.String("session_id"); id == "via-socket" {
				return true
			}
		}
		return false
	})

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, err := os.Lstat(sock); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the socket outlived the daemon: %v", err)
	}
}

// The config folder (SocketFolder) is tightened to 0700 when it grants
// others anything.
func TestRunTightensTheSocketFolder(t *testing.T) {
	d, _, sock := socketDaemon(t)
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr(t)
	cancel, done := startRun(t, d, addr)
	waitSocket(t, sock)
	info, err := os.Stat(filepath.Dir(sock))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("folder mode = %#o, want 0700", info.Mode().Perm())
	}
	cancel()
	<-done
}

// runRefused runs d, expects Run to fail with an error containing want and
// checks that d never came to its TCP address: it recorded no try to listen on
// it (tcpState is set right after the first one, whatever its result), and
// nothing answers there, where the address is the test's own.
func runRefused(t *testing.T, d *Daemon, want string) error {
	t.Helper()
	addr := freeAddr(t)
	_, done := startRun(t, d, addr)
	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not refuse")
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Run = %v, want an error containing %q", err, want)
	}
	if state := d.tcpState.Load(); state != nil {
		t.Errorf("the daemon tried its TCP address before it refused: %v", state)
	}
	if addrIsKept {
		if conn, derr := net.DialTimeout("tcp", addr, 200*time.Millisecond); derr == nil {
			conn.Close()
			t.Error("the TCP address is still served after the refusal")
		}
	}
	return err
}

func TestRunRefusesASymlinkedSocket(t *testing.T) {
	d, _, sock := socketDaemon(t)
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(socktest.Dir(t), "elsewhere.sock")
	if err := os.Symlink(target, sock); err != nil {
		t.Fatal(err)
	}
	runRefused(t, d, "is a symlink")
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Error("a socket was made at the symlink's target")
	}
}

func TestRunRefusesASymlinkedSocketFolder(t *testing.T) {
	d, _, sock := socketDaemon(t)
	real := socktest.Dir(t)
	if err := os.Symlink(real, filepath.Dir(sock)); err != nil {
		t.Fatal(err)
	}
	runRefused(t, d, "not a folder")
}

func TestRunRefusesAFileThatIsNotASocket(t *testing.T) {
	d, _, sock := socketDaemon(t)
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sock, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	runRefused(t, d, "is not a socket")
	if b, _ := os.ReadFile(sock); string(b) != "keep" {
		t.Error("the file was replaced")
	}
}

// A socket another user owns is refused (ownership is stubbed: a test
// cannot make a file another user's).
func TestRunRefusesAForeignSocket(t *testing.T) {
	d, _, sock := socketDaemon(t)
	staleSocket(t, sock)
	d.ownedByUser = func(info os.FileInfo) bool { return info.Mode()&os.ModeSocket == 0 }
	runRefused(t, d, "not owned by this user")
	if _, err := os.Lstat(sock); err != nil {
		t.Errorf("the foreign socket was removed: %v", err)
	}
}

func TestRunRefusesAForeignSocketFolder(t *testing.T) {
	d, _, _ := socketDaemon(t)
	d.ownedByUser = func(info os.FileInfo) bool { return !info.IsDir() }
	runRefused(t, d, "not owned by this user")
}

// staleSocket leaves a socket file at path that nothing answers on, as a
// daemon that died does.
func staleSocket(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("no stale socket: %v", err)
	}
	return path
}

func TestRunReplacesAStaleSocket(t *testing.T) {
	d, _, sock := socketDaemon(t)
	staleSocket(t, sock)
	addr := freeAddr(t)
	cancel, done := startRun(t, d, addr)
	waitSocket(t, sock)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// A socket that answers belongs to a running daemon: Run reports the
// address in use and leaves it alone.
func TestRunLeavesALiveSocketAlone(t *testing.T) {
	d, _, sock := socketDaemon(t)
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	err = runRefused(t, d, sock)
	if !errors.Is(err, ErrAddrInUse) {
		t.Errorf("Run = %v, want ErrAddrInUse", err)
	}
	if _, err := os.Lstat(sock); err != nil {
		t.Errorf("the live socket was removed: %v", err)
	}
}

// A socket path too long for sun_path is refused with the override named.
func TestRunRefusesATooLongSocketPath(t *testing.T) {
	d, _, _ := socketDaemon(t)
	long := filepath.Join(socktest.Dir(t), strings.Repeat("d", 60), strings.Repeat("e", 60), daemonsock.FileName)
	d.opts.Socket = long
	runRefused(t, d, "CLUED_SOCKET_PATH")
	if _, err := os.Lstat(filepath.Dir(long)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the too-long path's folder was created")
	}
}

// Without a socket (Windows) the TCP address keeps the capture routes.
func TestHandlerKeepsCaptureOnTCPWithoutASocket(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		if code, body := f.post(t, `{"session_id":"tcp-only"}`); code != http.StatusOK {
			t.Errorf("POST /event = %d %s", code, body)
		}
	})
}

// Any other folder is never changed: wider than 0700, it is refused.
func TestRunRefusesAWideCustomSocketFolder(t *testing.T) {
	d, _, sock := socketDaemon(t)
	d.opts.SocketFolder = filepath.Join(filepath.Dir(sock), "elsewhere")
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	runRefused(t, d, "lets other users in")
	info, err := os.Stat(filepath.Dir(sock))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("the folder's mode changed to %#o", info.Mode().Perm())
	}
}

// A custom folder that is owner-only already is used as it is, and one
// that is missing is created 0700.
func TestRunUsesAnOwnerOnlyCustomSocketFolder(t *testing.T) {
	d, _, sock := socketDaemon(t)
	d.opts.SocketFolder = ""
	addr := freeAddr(t)
	cancel, done := startRun(t, d, addr)
	waitSocket(t, sock)
	if info, err := os.Stat(filepath.Dir(sock)); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("folder = %v %v", info, err)
	}
	cancel()
	<-done
}

// A process squatting the TCP port does not stop capture: the daemon
// serves its socket, reports the port unavailable, and the squatter
// receives nothing.
func TestRunKeepsCaptureWhenThePortIsTaken(t *testing.T) {
	d, _, sock := socketDaemon(t)
	logs := &syncBuffer{}
	d.log = slog.New(slog.NewTextHandler(logs, nil))
	var hits atomic.Int32
	squatter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer squatter.Close()
	addr := squatter.Listener.Addr().String()
	cancel, done := startRun(t, d, addr)
	waitSocket(t, sock)
	if ok, tcp := (daemonsock.Endpoint{Socket: sock}).Health(context.Background()); !ok || tcp != daemonsock.TCPUnavailable {
		t.Errorf("health = %v %q, want the port unavailable", ok, tcp)
	}
	if code, body := doReq(t, socketClient(sock), http.MethodPost, "http://daemon/event", `{"session_id":"squatted"}`, nil); code != http.StatusOK {
		t.Fatalf("POST /event on the socket = %d %s", code, body)
	}
	eventually(t, "the event stored", func() bool {
		evs, _ := d.opts.Store.Unenriched(context.Background(), "hook_events", "none", 10)
		return len(evs) == 1
	})
	if !strings.Contains(logs.String(), "capture continues on the socket") {
		t.Errorf("no warning logged:\n%s", logs.String())
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the squatter received %d requests", n)
	}
}

// A second daemon on the same socket is kept out by the lock, and leaves
// the first one's socket alone.
func TestRunRefusesASecondDaemon(t *testing.T) {
	d, opts, sock := socketDaemon(t)
	cancel, done := startRun(t, d, freeAddr(t))
	defer func() { cancel(); <-done }()
	waitSocket(t, sock)
	second := New(opts)
	err := runRefused(t, second, "another clued daemon holds ")
	if !errors.Is(err, ErrAddrInUse) {
		t.Errorf("Run = %v, want ErrAddrInUse", err)
	}
	if !(daemonsock.Endpoint{Socket: sock}).Healthy(context.Background()) {
		t.Error("the first daemon's socket stopped answering")
	}
}

// The lock is released when its holder closes it (or dies), and taken by
// one opener at a time.
func TestLockDaemon(t *testing.T) {
	path := filepath.Join(socktest.Dir(t), LockFile)
	first, err := lockDaemon(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockDaemon(path); !errors.Is(err, ErrAddrInUse) {
		t.Errorf("second lock = %v, want ErrAddrInUse", err)
	}
	first.Close()
	again, err := lockDaemon(path)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	again.Close()
	if info, err := os.Lstat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("lock file = %v %v", info, err)
	}
	// Never through a symlink.
	link := filepath.Join(filepath.Dir(path), "link.lock")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if f, err := lockDaemon(link); err == nil {
		f.Close()
		t.Error("the lock was taken through a symlink")
	}
}

// The socket is created 0600 by the bind itself (umask 077), with no wider
// moment before the chmod, and the umask is put back.
func TestBindPrivate(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	path := filepath.Join(socktest.Dir(t), daemonsock.FileName)
	ln, err := bindPrivate(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		t.Errorf("socket created %#o, want no group or other bits", perm)
	}
	if now := syscall.Umask(0o022); now != 0o022 {
		t.Errorf("umask left at %#o", now)
	}
}

// A daemon started while the old one is still shutting down (its socket
// gone, its lock not yet released) waits for the lock rather than exit
// "already running" and leave no daemon at all.
func TestRunWaitsForAStoppingDaemonsLock(t *testing.T) {
	d, _, sock := socketDaemon(t)
	d.opts.LockWait = 10 * time.Second
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	old, err := lockDaemon(filepath.Join(filepath.Dir(sock), LockFile))
	if err != nil {
		t.Fatal(err)
	}
	cancel, done := startRun(t, d, freeAddr(t))
	time.Sleep(300 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("Run returned while the old daemon held the lock: %v", err)
	default:
	}
	if (daemonsock.Endpoint{Socket: sock}).Healthy(context.Background()) {
		t.Fatal("the socket answers while the old daemon holds the lock")
	}
	old.Close() // the old daemon exits
	waitSocket(t, sock)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// The wait is bounded: a lock never released is ErrAddrInUse.
func TestRunGivesUpOnALockNeverReleased(t *testing.T) {
	d, _, sock := socketDaemon(t)
	d.opts.LockWait = 300 * time.Millisecond
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := lockDaemon(filepath.Join(filepath.Dir(sock), LockFile))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	start := time.Now()
	if err := runRefused(t, d, "another clued daemon holds"); !errors.Is(err, ErrAddrInUse) {
		t.Errorf("Run = %v, want ErrAddrInUse", err)
	}
	if waited := time.Since(start); waited < 250*time.Millisecond {
		t.Errorf("Run gave up after %v, before LockWait", waited)
	}
}

// One daemon per WAL: two daemons with sockets in different folders but
// the same WAL do not both run (each would replay and truncate it).
func TestRunRefusesASecondDaemonOnTheSameWAL(t *testing.T) {
	d, opts, sock := socketDaemon(t)
	cancel, done := startRun(t, d, freeAddr(t))
	defer func() { cancel(); <-done }()
	waitSocket(t, sock)
	opts.Socket = filepath.Join(socktest.Dir(t), "other", daemonsock.FileName)
	opts.SocketFolder = filepath.Dir(opts.Socket)
	// The holder runs (its socket, named in its pid file, answers): the
	// second daemon refuses at once instead of waiting for it to stop.
	opts.LockWait = 10 * time.Second
	start := time.Now()
	walLock, err := filepath.EvalSymlinks(filepath.Dir(opts.Config.WalPath))
	if err != nil {
		t.Fatal(err)
	}
	err = runRefused(t, New(opts), "another clued daemon holds "+filepath.Join(walLock, LockFile)+fmt.Sprintf(" (pid %d, socket %s)", os.Getpid(), sock))
	if !errors.Is(err, ErrAddrInUse) {
		t.Errorf("Run = %v, want ErrAddrInUse", err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("Run refused after %v, want at once", took)
	}
}

// A port held at start is retried: once it frees, the daemon takes it, so
// OTLP and the editors' event routes come back, and health says so. Each
// change of state is logged once, not every failed retry.
func TestRunTakesThePortOnceItFrees(t *testing.T) {
	d, _, sock := socketDaemon(t)
	logs := &syncBuffer{}
	d.log = slog.New(slog.NewTextHandler(logs, nil))
	d.opts.TCPRetry = 30 * time.Millisecond
	addr := freeAddr(t)
	squatter, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	cancel, done := startRun(t, d, addr)
	defer func() { cancel(); <-done }()
	waitSocket(t, sock)
	ep := daemonsock.Endpoint{Socket: sock}
	if ok, tcp := ep.Health(context.Background()); !ok || tcp != daemonsock.TCPUnavailable {
		t.Fatalf("health = %v %q, want the port unavailable", ok, tcp)
	}
	time.Sleep(200 * time.Millisecond) // several failed retries
	squatter.Close()
	eventually(t, "the port taken", func() bool {
		_, tcp := ep.Health(context.Background())
		return tcp == daemonsock.TCPListening
	})
	waitHealthy(t, addr)
	if n := strings.Count(logs.String(), "TCP address is not available"); n != 1 {
		t.Errorf("the unavailable warning was logged %d times, want once:\n%s", n, logs.String())
	}
	if n := strings.Count(logs.String(), "TCP address is listening again"); n != 1 {
		t.Errorf("the recovery was logged %d times, want once:\n%s", n, logs.String())
	}
}

// One folder reached by two paths (here the WAL's folder is a symlink to
// the socket's) is locked once: the daemon never locks itself out.
func TestRunLocksAFolderReachedTwiceOnce(t *testing.T) {
	d, _, sock := socketDaemon(t)
	d.opts.LockWait = 10 * time.Second
	dir := filepath.Dir(sock)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	d.opts.Config.WalPath = filepath.Join(link, "events.wal")
	start := time.Now()
	cancel, done := startRun(t, d, freeAddr(t))
	waitSocket(t, sock)
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("the socket came up after %v: the daemon waited on its own lock", took)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// A relative WAL path would put the lock (and the WAL) in whatever folder
// the daemon was started from: refused, and nothing is created there.
func TestRunRefusesARelativeWALPath(t *testing.T) {
	d, _, _ := socketDaemon(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	d.opts.Config.WalPath = filepath.Join("wal", "events.wal")
	runRefused(t, d, "WAL path wal/events.wal is not absolute")
	if entries, _ := os.ReadDir(cwd); len(entries) != 0 {
		t.Errorf("the working folder holds %v", entries)
	}
}

// A WAL folder other users can write to (where they could plant the lock
// or the pid file) is refused, and left as it is.
func TestRunRefusesAWALFolderOthersCanWrite(t *testing.T) {
	d, _, _ := socketDaemon(t)
	walDir := filepath.Dir(d.opts.Config.WalPath)
	if err := os.MkdirAll(walDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(walDir, 0o777); err != nil {
		t.Fatal(err)
	}
	runRefused(t, d, "lets other users write")
	if info, err := os.Stat(walDir); err != nil || info.Mode().Perm() != 0o777 {
		t.Errorf("WAL folder = %v %v, want it left as it was", info, err)
	}
}

// The daemon writes its pid and socket next to each lock (daemon.pid,
// 0600), which session-start stops it by and a second daemon reads; they
// are removed when it stops.
func TestRunWritesItsPidNextToItsLocks(t *testing.T) {
	d, _, sock := socketDaemon(t)
	cancel, done := startRun(t, d, freeAddr(t))
	waitSocket(t, sock)
	want := fmt.Sprintf("%d\n%s\n", os.Getpid(), sock)
	files := []string{filepath.Join(filepath.Dir(sock), PidFile), filepath.Join(filepath.Dir(d.opts.Config.WalPath), PidFile)}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil || string(data) != want {
			t.Errorf("%s = %q %v, want %q", f, data, err, want)
		}
		if info, err := os.Lstat(f); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v %v, want 0600", f, info, err)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, f := range files {
		if _, err := os.Lstat(f); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s left after the stop: %v", f, err)
		}
	}
}

// The pid file is never written through a symlink.
func TestRunRefusesASymlinkedPidFile(t *testing.T) {
	d, _, sock := socketDaemon(t)
	dir := filepath.Dir(sock)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Symlink(target, filepath.Join(dir, PidFile)); err != nil {
		t.Fatal(err)
	}
	runRefused(t, d, "daemon pid file")
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the symlink's target was written: %v", err)
	}
}
