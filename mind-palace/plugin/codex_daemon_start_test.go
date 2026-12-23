package plugin_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
)

// codexDaemonHome is a local-mode HOME with Codex's hooks installed the way
// a user installs them (hooks/register-hooks --codex: the launcher, its
// plugin-root and the record codex-hooks.json), with path first on PATH.
// It returns the environment of a Codex hook and the launcher.
func codexDaemonHome(t *testing.T, path string, extra ...string) (env []string, launcher string) {
	t.Helper()
	requireJq(t)
	home := remoteHome(t, "", "")
	codexHome := filepath.Join(home, "codex")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(socktest.Dir(t), daemonsock.FileName)
	env = remoteEnv(t, home, closedPort(t), append([]string{
		"CODEX_HOME=" + codexHome, "CLAUDE_CONFIG_DIR=" + filepath.Join(home, ".claude"),
		"CLUED_SOCKET_PATH=" + sock, "CLUED_WAL_PATH=" + filepath.Join(t.TempDir(), "events.wal"),
		"CLUED_OTLP_PORT=" + closedPort(t),
	}, extra...)...)
	for i, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			env[i] = "PATH=" + path + ":/usr/bin:/bin"
		}
	}
	if r := runScript(t, hook(t, "register-hooks"), "", env, "--codex", "--quiet"); r.code != 0 {
		t.Fatalf("register-hooks --codex: %+v", r)
	}
	if _, err := os.Stat(dataPath(home, "codex-hooks.json")); err != nil {
		t.Fatalf("no Codex record: %v", err)
	}
	return env, dataPath(home, "bin/clued-hook")
}

func envValue(env []string, name string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, name+"="); ok {
			return v
		}
	}
	return ""
}

// launchingDaemon is recordingDaemon that also counts its launches
// ($CLUED_FAKE_LAUNCHES, one line each) and writes each daemon's pid to
// $CLUED_FAKE_PIDS; every subcommand but `session daemon` is the real
// binary (register-hooks installs the Codex hooks through it). The daemons
// are killed when the test ends.
func launchingDaemon(t *testing.T) (path, events, launches string) {
	t.Helper()
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("python3 not installed")
	}
	bin := t.TempDir()
	dir := t.TempDir()
	events, launches = filepath.Join(dir, "events.jsonl"), filepath.Join(dir, "launches")
	pids := filepath.Join(dir, "pids")
	writeExecutable(t, bin, "fake-daemon.py", `#!/usr/bin/env python3
import http.server, os, socketserver
with open(os.environ["CLUED_FAKE_PIDS"], "a") as f:
    f.write("%d\n" % os.getpid())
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
if [ "$1 $2" = "session daemon" ]; then
  echo launch >> "`+launches+`"
  CLUED_FAKE_PIDS="`+pids+`" exec python3 "`+filepath.Join(bin, "fake-daemon.py")+`"
fi
exec "`+filepath.Join(binaryDir(t), "mind-palace")+`" "$@"
`)
	t.Cleanup(func() {
		b, _ := os.ReadFile(pids)
		for _, l := range strings.Fields(string(b)) {
			if pid, err := strconv.Atoi(l); err == nil && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return bin, events, launches
}

func countLines(path string) int {
	b, _ := os.ReadFile(path)
	return len(strings.Fields(string(b)))
}

// A Codex SessionStart, with Codex's hooks installed, local mode and no
// daemon, starts one daemon through the launcher (the binary it resolves
// recorded in daemon.binary) and the session start reaches it, not the WAL.
func TestCodexSessionStartStartsTheDaemon(t *testing.T) {
	path, events, launches := launchingDaemon(t)
	env, launcher := codexDaemonHome(t, path, "CLUED_FAKE_EVENTS="+events)
	body := `{"session_id":"cx-daemon","cwd":"/work/alpha","hook_event_name":"SessionStart","source":"startup"}`

	// The entry Codex runs: the synchronous run, which detaches the
	// background run with the payload.
	if r := runScript(t, launcher, body, env, "hook", "run", "--agent", "codex"); r.code != 0 {
		t.Fatalf("hook run: %+v", r)
	}
	lines := waitForLines(t, events, 1)
	time.Sleep(500 * time.Millisecond) // a second copy or launch would show by now
	lines = waitForLines(t, events, 1)
	if len(lines) != 1 || !strings.Contains(lines[0], `"session_id":"cx-daemon"`) || !strings.Contains(lines[0], `"clued_agent":"codex"`) {
		t.Errorf("the daemon received %q, want the one SessionStart from codex", lines)
	}
	if n := countLines(launches); n != 1 {
		t.Errorf("%d daemon launches, want 1", n)
	}
	home := envValue(env, "HOME")
	marker, _ := os.ReadFile(dataPath(home, "daemon.binary"))
	if got := strings.TrimSpace(string(marker)); got != filepath.Join(path, "mind-palace") {
		t.Errorf("daemon.binary = %q, want the binary the launcher resolves (%s)", got, filepath.Join(path, "mind-palace"))
	}
	if b, _ := os.ReadFile(envValue(env, "CLUED_WAL_PATH")); len(b) != 0 {
		t.Errorf("events.wal = %q, want nothing: the started daemon took the event", b)
	}

	// The next session start finds it answering and starts no other.
	body2 := strings.Replace(body, "cx-daemon", "cx-daemon-2", 1)
	if r := runScript(t, launcher, body2, env, "hook", "run", "--agent", "codex"); r.code != 0 {
		t.Fatalf("hook run: %+v", r)
	}
	waitForLines(t, events, 2)
	if n := countLines(launches); n != 1 {
		t.Errorf("%d daemon launches after a second session start, want 1", n)
	}
}

// Session starts that run at once launch one daemon between them.
func TestConcurrentCodexSessionStartsLaunchOneDaemon(t *testing.T) {
	path, events, launches := launchingDaemon(t)
	env, _ := codexDaemonHome(t, path, "CLUED_FAKE_EVENTS="+events)
	bin := filepath.Join(binaryDir(t), "mind-palace")
	var wg sync.WaitGroup
	for i := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(bin, "hook", "run", "--agent", "codex", "--background")
			cmd.Env = env
			cmd.Stdin = strings.NewReader(fmt.Sprintf(`{"session_id":"cx-%d","cwd":"/work/alpha","hook_event_name":"SessionStart","source":"startup"}`, i))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("hook run %d: %v %s", i, err, out)
			}
		}()
	}
	wg.Wait()
	if lines := waitForLines(t, events, 3); len(lines) != 3 {
		t.Errorf("the daemon received %d events, want 3", len(lines))
	}
	if n := countLines(launches); n != 1 {
		t.Errorf("%d daemon launches, want 1", n)
	}
}

// Remote mode, CLUED_NO_CAPTURE=1 or no Codex record: a Codex session start
// starts no daemon.
func TestCodexSessionStartStartsNoDaemon(t *testing.T) {
	body := `{"session_id":"cx-none","cwd":"/work/alpha","hook_event_name":"SessionStart","source":"startup"}`
	cases := map[string]func(t *testing.T, env []string, launcher string) []string{
		"remote mode": func(t *testing.T, env []string, _ string) []string {
			return append(env, "CLUED_SERVER_URL=http://127.0.0.1:"+closedPort(t), "CLUED_SERVER_TOKEN=t")
		},
		"CLUED_NO_CAPTURE": func(t *testing.T, env []string, _ string) []string {
			return append(env, "CLUED_NO_CAPTURE=1")
		},
		"no codex record": func(t *testing.T, env []string, launcher string) []string {
			if err := os.Remove(filepath.Join(filepath.Dir(filepath.Dir(launcher)), "codex-hooks.json")); err != nil {
				t.Fatal(err)
			}
			return env
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			path, events, launches := launchingDaemon(t)
			env, launcher := codexDaemonHome(t, path, "CLUED_FAKE_EVENTS="+events)
			env = change(t, env, launcher)
			// The background run itself, waited for: whatever it starts, it
			// starts before it exits.
			cmd := exec.Command(filepath.Join(binaryDir(t), "mind-palace"), "hook", "run", "--agent", "codex", "--background")
			cmd.Env = env
			cmd.Stdin = strings.NewReader(body)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("hook run: %v %s", err, out)
			}
			time.Sleep(300 * time.Millisecond)
			if n := countLines(launches); n != 0 {
				t.Errorf("%d daemon launches, want none", n)
			}
			mustNotExist(t, dataPath(envValue(env, "HOME"), "daemon.binary"), "daemon.binary")
		})
	}
}

// The real daemon over MongoDB: a Codex session start starts it, the event
// reaches the store, and a second daemon started next to it exits 0 on the
// daemon's lock without taking over. Runs only with
// MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017.
func TestCodexSessionStartStartsTheRealDaemon(t *testing.T) {
	uri := os.Getenv("MIND_PALACE_TEST_MONGODB_URI")
	if uri == "" {
		t.Skip("set MIND_PALACE_TEST_MONGODB_URI to run the real daemon")
	}
	db := fmt.Sprintf("clued_codex_daemon_%d", time.Now().UnixNano())
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = client.Database(db).Drop(context.Background())
		_ = client.Disconnect(context.Background())
	})
	env, launcher := codexDaemonHome(t, binaryDir(t), "CLUED_MONGO_URL="+uri, "CLUED_DB_NAME="+db)
	pidfile := filepath.Join(filepath.Dir(envValue(env, "CLUED_SOCKET_PATH")), "daemon.pid")
	t.Cleanup(func() {
		b, _ := os.ReadFile(pidfile)
		first, _, _ := strings.Cut(string(b), "\n")
		if pid, err := strconv.Atoi(first); err == nil && pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGTERM)
			for i := 0; i < 100 && syscall.Kill(pid, 0) == nil; i++ {
				time.Sleep(50 * time.Millisecond)
			}
		}
	})

	body := `{"session_id":"cx-real","cwd":"/work/alpha","hook_event_name":"SessionStart","source":"startup"}`
	if r := runScript(t, launcher, body, env, "hook", "run", "--agent", "codex"); r.code != 0 {
		t.Fatalf("hook run: %+v", r)
	}
	coll := client.Database(db).Collection("hook_events")
	filter := bson.M{"session_id": "cx-real", "hook_event_name": "SessionStart", "clued_agent": "codex"}
	var n int64
	for deadline := time.Now().Add(20 * time.Second); n == 0 && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		n, _ = coll.CountDocuments(context.Background(), filter)
	}
	if n != 1 {
		log, _ := os.ReadFile(dataPath(envValue(env, "HOME"), "daemon.log"))
		hl, _ := os.ReadFile(dataPath(envValue(env, "HOME"), "hook.log"))
		t.Fatalf("%d SessionStart events stored, want 1; daemon.log:\n%s\nhook.log:\n%s", n, log, hl)
	}
	b, err := os.ReadFile(pidfile)
	if err != nil {
		t.Fatalf("daemon.pid: %v", err)
	}
	first, _, _ := strings.Cut(string(b), "\n")
	pid, _ := strconv.Atoi(first)

	// A second daemon of the same config (two starts racing past the
	// health check) finds the lock held and exits 0.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/bash", launcher, "session", "daemon")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "clued daemon already running") {
		t.Errorf("second daemon: %v\n%s", err, out)
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Errorf("the first daemon %d is gone: %v", pid, err)
	}
	if b2, _ := os.ReadFile(pidfile); string(b2) != string(b) {
		t.Errorf("daemon.pid changed to %q", b2)
	}
}
