package plugin_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemon"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// socketDaemon serves a real daemon's socket handler over a memory store
// on a fresh socket and returns the socket and the store.
func socketDaemon(t *testing.T) (string, *memsession.Store) {
	t.Helper()
	st := memsession.New()
	d := daemon.New(daemon.Options{
		Config: session.Config{WalPath: filepath.Join(t.TempDir(), "events.wal"), ProjectsDir: t.TempDir(), FileHistoryDir: t.TempDir()},
		Store:  st,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return socktest.Serve(t, d.SocketHandler()), st
}

// stored is the session ids of the hook events in st.
func stored(t *testing.T, st *memsession.Store) []string {
	t.Helper()
	evs, err := st.Unenriched(context.Background(), "hook_events", "none", 100)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, ev := range evs {
		id, _ := ev.String("session_id")
		ids = append(ids, id)
	}
	return ids
}

// With the daemon down, a process listening on the daemon's TCP port
// receives no hook payload: the event goes to the WAL.
func TestEventRelayNeverPostsToTheTCPPort(t *testing.T) {
	port, hits := healthProbe(t)
	walPath := filepath.Join(t.TempDir(), "events.wal")
	sock := filepath.Join(socktest.Dir(t), daemonsock.FileName) // no daemon: no socket
	body := `{"session_id":"s-down","tool_name":"Bash","tool_input":{"command":"secret"}}`
	env := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "CLUED_PORT=" + port, "CLUED_WAL_PATH=" + walPath, "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off"}
	if r := runScript(t, hook(t, "event-relay"), body, env); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	if n := atomic.LoadInt32(hits); n != 0 {
		t.Errorf("the process on the daemon's port received %d requests", n)
	}
	if data, _ := os.ReadFile(walPath); string(data) != body+"\n" {
		t.Errorf("WAL = %q, want the event", data)
	}
}

// The event goes to the daemon's socket (the real handler stores it), not
// to whatever holds the port, and the WAL stays empty.
func TestEventRelayPostsOverTheSocket(t *testing.T) {
	requireJq(t)
	sock, st := socketDaemon(t)
	port, hits := healthProbe(t)
	walPath := filepath.Join(t.TempDir(), "events.wal")
	env := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "CLUED_PORT=" + port, "CLUED_WAL_PATH=" + walPath, "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off"}
	if r := runScript(t, hook(t, "event-relay"), `{"session_id":"s-sock","hook_event_name":"Stop"}`, env); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(strings.Join(stored(t, st), ","), "s-sock") {
		if time.Now().After(deadline) {
			t.Fatalf("the daemon stored %v", stored(t, st))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := atomic.LoadInt32(hits); n != 0 {
		t.Errorf("the process on the daemon's port received %d requests", n)
	}
	if _, err := os.Stat(walPath); !os.IsNotExist(err) {
		t.Errorf("the WAL was written: %v", err)
	}
}

// The socket's path from config.json (socketPath, ~/ expanded) is used too.
func TestEventRelayReadsTheSocketPathFromTheConfig(t *testing.T) {
	requireJq(t)
	sock, st := socketDaemon(t)
	home := filepath.Dir(sock)
	dir := filepath.Join(home, ".claude/plugins/data/clued")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"port": 1, "socketPath": "~/`+daemonsock.FileName+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_RELEASE_URL=off"}
	if r := runScript(t, hook(t, "event-relay"), `{"session_id":"s-cfg"}`, env); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	if got := stored(t, st); len(got) != 1 || got[0] != "s-cfg" {
		t.Errorf("the daemon stored %v", got)
	}
}

// A symlink at the socket path is never followed: the event goes to the
// WAL.
func TestEventRelayRefusesASymlinkedSocket(t *testing.T) {
	sock, st := socketDaemon(t)
	link := filepath.Join(socktest.Dir(t), daemonsock.FileName)
	if err := os.Symlink(sock, link); err != nil {
		t.Fatal(err)
	}
	walPath := filepath.Join(t.TempDir(), "events.wal")
	env := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_WAL_PATH=" + walPath, "CLUED_SOCKET_PATH=" + link, "CLUED_RELEASE_URL=off"}
	if r := runScript(t, hook(t, "event-relay"), `{"session_id":"s-link"}`, env); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	if got := stored(t, st); len(got) != 0 {
		t.Errorf("the event went through the symlink: %v", got)
	}
	if data, _ := os.ReadFile(walPath); !strings.Contains(string(data), "s-link") {
		t.Errorf("WAL = %q", data)
	}
}

// Something answering /health on the daemon's port is not the daemon:
// session-start still starts one (its log is written).
func TestSessionStartDoesNotTakeAPortAnswerForTheDaemon(t *testing.T) {
	port, _ := healthProbe(t)
	home := t.TempDir()
	sock := filepath.Join(socktest.Dir(t), daemonsock.FileName)
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_PORT=" + port, "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off"}
	r := runScript(t, hook(t, "session-start"), "", env)
	if r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude/plugins/data/clued/daemon.log")); err != nil {
		t.Errorf("session-start did not start a daemon: %v", err)
	}
	if strings.Contains(r.stderr, "restarted") {
		t.Errorf("nothing of this user's was restarted: %q", r.stderr)
	}
}

// A daemon answering on its socket is running: session-start starts none.
func TestSessionStartSeesTheDaemonOnItsSocket(t *testing.T) {
	sock, _ := socketDaemon(t)
	home := t.TempDir()
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off"}
	if r := runScript(t, hook(t, "session-start"), "", env); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude/plugins/data/clued/daemon.log")); !os.IsNotExist(err) {
		t.Errorf("session-start started a second daemon: %v", err)
	}
}

// uninstall --keep-config removes the socket a dead daemon left, and
// leaves a symlink at the socket path alone.
func TestUninstallRemovesAStaleSocket(t *testing.T) {
	requireJq(t)
	home := socktest.Dir(t)
	dir := filepath.Join(home, ".claude/plugins/data/clued")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, daemonsock.FileName)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	r := runScript(t, hook(t, "uninstall"), "", uninstallEnv(home, closedPort(t)), "--keep-config")
	if r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	mustNotExist(t, sock, "the stale socket")
	if !strings.Contains(r.stdout, "removed daemon socket") {
		t.Errorf("stdout = %q", r.stdout)
	}

	target := filepath.Join(socktest.Dir(t), "keep.sock")
	ln2, err := net.Listen("unix", target)
	if err != nil {
		t.Fatal(err)
	}
	ln2.(*net.UnixListener).SetUnlinkOnClose(false)
	ln2.Close()
	if err := os.Symlink(target, sock); err != nil {
		t.Fatal(err)
	}
	if r := runScript(t, hook(t, "uninstall"), "", uninstallEnv(home, closedPort(t)), "--keep-config"); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	if _, err := os.Lstat(target); err != nil {
		t.Errorf("the symlink's target was removed: %v", err)
	}
}

// A process squatting the daemon's TCP port does not stop capture: the
// real daemon starts on its socket alone and the hook's event reaches it
// there; the squatter receives nothing.
func TestEventRelayReachesADaemonWhosePortIsSquatted(t *testing.T) {
	port, hits := healthProbe(t)
	st := memsession.New()
	sock := filepath.Join(socktest.Dir(t), "data", daemonsock.FileName)
	d := daemon.New(daemon.Options{
		Config:       session.Config{WalPath: filepath.Join(t.TempDir(), "events.wal"), ProjectsDir: t.TempDir(), FileHistoryDir: t.TempDir()},
		Store:        st,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Socket:       sock,
		SocketFolder: filepath.Dir(sock),
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx, "127.0.0.1:"+port) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !(daemonsock.Endpoint{Socket: sock}).Healthy(context.Background()) {
		if time.Now().After(deadline) {
			t.Fatal("the daemon never answered on its socket")
		}
		time.Sleep(20 * time.Millisecond)
	}
	walPath := filepath.Join(t.TempDir(), "events.wal")
	env := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "CLUED_PORT=" + port, "CLUED_WAL_PATH=" + walPath, "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off"}
	if r := runScript(t, hook(t, "event-relay"), `{"session_id":"s-squat","hook_event_name":"Stop"}`, env); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	for !strings.Contains(strings.Join(stored(t, st), ","), "s-squat") {
		if time.Now().After(deadline) {
			t.Fatalf("the daemon stored %v", stored(t, st))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := atomic.LoadInt32(hits); n != 0 {
		t.Errorf("the process on the daemon's port received %d requests", n)
	}
	if _, err := os.Stat(walPath); !os.IsNotExist(err) {
		t.Errorf("the WAL was written: %v", err)
	}
}

// A relative socketPath is ignored, as the binary ignores it: the hook
// uses the default socket in the config folder.
func TestEventRelayIgnoresARelativeSocketPath(t *testing.T) {
	requireJq(t)
	home := socktest.Dir(t)
	dir := filepath.Join(home, ".claude/plugins/data/clued")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"port": 1, "socketPath": "run/d.sock"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st := memsession.New()
	d := daemon.New(daemon.Options{
		Config: session.Config{WalPath: filepath.Join(t.TempDir(), "events.wal")},
		Store:  st,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ln, err := net.Listen("unix", filepath.Join(dir, daemonsock.FileName))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: d.SocketHandler()}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLUED_RELEASE_URL=off"}
	if r := runScriptIn(t, t.TempDir(), hook(t, "event-relay"), `{"session_id":"s-rel"}`, env); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	if got := stored(t, st); len(got) != 1 || got[0] != "s-rel" {
		t.Errorf("the daemon stored %v", got)
	}
}

// A daemon that accepts but never answers costs the hook a bounded wait,
// and the event goes to the WAL.
func TestEventRelayBoundsAHungDaemon(t *testing.T) {
	sock := filepath.Join(socktest.Dir(t), daemonsock.FileName)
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
			defer c.Close() // held open, never answered
		}
	}()
	walPath := filepath.Join(t.TempDir(), "events.wal")
	env := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_WAL_PATH=" + walPath, "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off", "CLUED_RELAY_MAX_TIME=1"}
	start := time.Now()
	if r := runScript(t, hook(t, "event-relay"), `{"session_id":"s-hung"}`, env); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("the hook waited %v for a hung daemon", took)
	}
	if data, _ := os.ReadFile(walPath); !strings.Contains(string(data), "s-hung") {
		t.Errorf("WAL = %q, want the event", data)
	}
}

// hungSocket listens on a daemon socket that accepts connections and never
// answers; each is closed after hold.
func hungSocket(t *testing.T, hold time.Duration) string {
	t.Helper()
	sock := filepath.Join(socktest.Dir(t), daemonsock.FileName)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			time.AfterFunc(hold, func() { c.Close() })
		}
	}()
	return sock
}

// CLUED_RELAY_MAX_TIME is taken only as a whole number of seconds from 1 to
// 60: anything else (0, which curl reads as no limit at all, a word, a huge
// number) is the default 5 s, so a hung daemon never holds a hook longer.
func TestEventRelayIgnoresAnInvalidMaxTime(t *testing.T) {
	for _, value := range []string{"0", "abc", "61", "2.5", "-1"} {
		t.Run(value, func(t *testing.T) {
			t.Parallel()
			sock := hungSocket(t, 15*time.Second)
			walPath := filepath.Join(t.TempDir(), "events.wal")
			env := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_WAL_PATH=" + walPath, "CLUED_SOCKET_PATH=" + sock, "CLUED_RELEASE_URL=off", "CLUED_RELAY_MAX_TIME=" + value}
			start := time.Now()
			if r := runScript(t, hook(t, "event-relay"), `{"session_id":"s-max"}`, env); r.code != 0 {
				t.Fatalf("got %+v", r)
			}
			if took := time.Since(start); took < 4500*time.Millisecond || took > 9*time.Second {
				t.Errorf("the hook waited %v, want the default 5 s", took)
			}
			if data, _ := os.ReadFile(walPath); !strings.Contains(string(data), "s-max") {
				t.Errorf("WAL = %q, want the event", data)
			}
		})
	}
}
