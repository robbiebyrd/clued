package plugin_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
)

// TestHookRunBenchmark compares the old per-hook pairs (one process per
// guard, started together, wall time of the slower) with the single
// `hook run --agent claude-code` process, for a PreToolUse Edit and a
// SessionStart. It is a manual measurement, not a check: it runs only with
// CLUED_BENCH_HOOKS=1, with CLUED_BENCH_OLD_BIN naming a mind-palace built
// from before `hook run` and CLUED_BENCH_NEW_BIN naming the one under test
// (built here when unset). It prints the medians of 20 runs each.
// CLUED_BENCH_BASE_BIN names an earlier build that already has `hook run`:
// the same event then goes to both builds in turn, base and new, so that the
// load of the machine falls on both alike. No MongoDB answers here, so a
// SessionStart measures the report with its session store down.
func TestHookRunBenchmark(t *testing.T) {
	if os.Getenv("CLUED_BENCH_HOOKS") != "1" {
		t.Skip("set CLUED_BENCH_HOOKS=1 (and CLUED_BENCH_OLD_BIN) to measure")
	}
	oldBin := os.Getenv("CLUED_BENCH_OLD_BIN")
	baseBin := os.Getenv("CLUED_BENCH_BASE_BIN")
	newBin := os.Getenv("CLUED_BENCH_NEW_BIN")
	if newBin == "" {
		newBin = filepath.Join(t.TempDir(), "mind-palace")
		if out, err := exec.Command("go", "build", "-o", newBin, "../cmd/mind-palace").CombinedOutput(); err != nil {
			t.Fatalf("build: %v\n%s", err, out)
		}
	}

	home := t.TempDir()
	cfgDir := filepath.Join(home, ".claude", "plugins", "data", "clued")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", "git@github.com:o/bench.git"},
		{"-c", "user.email=a@example.com", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", "one"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	// A fresh snapshot of the repository's live agents, so peer-guard
	// answers from it in both arms and never reaches a store.
	refreshSnapshot := func() {
		snap, _ := json.Marshal(map[string]any{"origin": "git@github.com:o/bench.git", "taken_at": time.Now().UTC().Format(time.RFC3339Nano), "agents": []any{}})
		dir := filepath.Join(cfgDir, "peers")
		_ = os.MkdirAll(dir, 0o700)
		_ = os.WriteFile(filepath.Join(dir, "github.com__o__bench.json"), snap, 0o600)
	}
	env := append(os.Environ(), "HOME="+home, "CLUED_MONGO_URL=mongodb://127.0.0.1:1", "CLUED_PORT=1", "CLUED_SERVER_URL=", "CLUED_NO_CAPTURE=", "CLUED_PEER_GUARD=")
	edit, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "session_id": "bench", "cwd": repo, "tool_name": "Edit",
		"tool_input": map[string]any{"file_path": filepath.Join(repo, "a.go"), "old_string": "a", "new_string": "b"}})
	start, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "session_id": "bench", "cwd": repo, "source": "startup"})

	one := func(bin string, stdin []byte, args ...string) time.Duration {
		cmd := exec.Command(bin, args...)
		cmd.Env, cmd.Stdin = env, bytes.NewReader(stdin)
		began := time.Now()
		_ = cmd.Run()
		return time.Since(began)
	}
	pair := func(bin string, stdin []byte, a, b []string) time.Duration {
		var wg sync.WaitGroup
		began := time.Now()
		for _, args := range [][]string{a, b} {
			wg.Add(1)
			go func() { defer wg.Done(); one(bin, stdin, args...) }()
		}
		wg.Wait()
		return time.Since(began)
	}
	// medians runs every f in turn, n times, and gives the median of each.
	medians := func(n int, fs ...func() time.Duration) []time.Duration {
		ds := make([][]time.Duration, len(fs))
		for range n {
			for i, f := range fs {
				refreshSnapshot()
				ds[i] = append(ds[i], f())
			}
		}
		out := make([]time.Duration, len(fs))
		for i := range ds {
			slices.Sort(ds[i])
			out[i] = ds[i][n/2]
		}
		return out
	}
	const runs = 20
	cases := []struct {
		name  string
		stdin []byte
		old   [2][]string
	}{
		{"PreToolUse Edit", edit, [2][]string{{"hook", "write-guard"}, {"hook", "peer-guard"}}},
		{"SessionStart", start, [2][]string{{"hook", "status-review"}, {"hook", "prime"}}},
	}
	for _, c := range cases {
		hookRun := func(bin string) func() time.Duration {
			return func() time.Duration { return one(bin, c.stdin, "hook", "run", "--agent", "claude-code") }
		}
		var newMed time.Duration
		if baseBin != "" {
			m := medians(runs, hookRun(baseBin), hookRun(newBin))
			newMed = m[1]
			t.Logf("%-16s base (hook run): %v   new (hook run): %v   %.0f%% of base", c.name, m[0], newMed, 100*float64(newMed)/float64(m[0]))
		} else {
			newMed = medians(runs, hookRun(newBin))[0]
		}
		if oldBin == "" {
			if baseBin == "" {
				t.Logf("%-16s new (hook run): %v", c.name, newMed)
			}
			continue
		}
		oldMed := medians(runs, func() time.Duration { return pair(oldBin, c.stdin, c.old[0], c.old[1]) })[0]
		t.Logf("%-16s old pair: %v   new (hook run): %v   difference: %v", c.name, oldMed, newMed, newMed-oldMed)
		if strings.Contains(c.name, "Pre") && newMed-oldMed > 10*time.Millisecond {
			t.Logf("%-16s NOTE: hook run is more than 10 ms slower", c.name)
		}
	}
}

// TestEventRelayBackgroundBenchmark compares the wall time of today's
// `hooks/event-relay` (a curl post to the daemon's socket) with the wrapper
// (`hook run --agent claude-code --background` through the shim) on a
// PostToolUse payload. Manual, like TestHookRunBenchmark: it runs only with
// CLUED_BENCH_HOOKS=1, CLUED_BENCH_OLD_PLUGIN naming a checkout of main's
// plugin root and CLUED_BENCH_NEW_BIN the binary under test (built here
// when unset). It prints the medians of 20 runs each.
func TestEventRelayBackgroundBenchmark(t *testing.T) {
	if os.Getenv("CLUED_BENCH_HOOKS") != "1" {
		t.Skip("set CLUED_BENCH_HOOKS=1 and CLUED_BENCH_OLD_PLUGIN to measure")
	}
	oldRoot := os.Getenv("CLUED_BENCH_OLD_PLUGIN")
	if oldRoot == "" {
		t.Skip("set CLUED_BENCH_OLD_PLUGIN to a checkout of main")
	}
	newBin := os.Getenv("CLUED_BENCH_NEW_BIN")
	if newBin == "" {
		newBin = filepath.Join(releasedBinaryDir(t), "mind-palace")
	}
	binDir := t.TempDir()
	if err := os.Symlink(newBin, filepath.Join(binDir, "mind-palace")); err != nil {
		t.Fatal(err)
	}
	sock := socktest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	home := remoteHome(t, "", "")
	body := `{"hook_event_name":"PostToolUse","session_id":"bench","cwd":"/work/alpha","tool_name":"Bash","tool_input":{"command":"ls"},"tool_response":{"stdout":"a"}}`
	env := []string{"HOME=" + home, "PATH=" + binDir + ":/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_SOCKET_PATH=" + sock,
		"CLUED_WAL_PATH=" + filepath.Join(t.TempDir(), "events.wal"), "CLUED_RELEASE_URL=off"}
	one := func(root string) time.Duration {
		cmd := exec.Command("/bin/bash", filepath.Join(root, "hooks", "event-relay"))
		cmd.Env, cmd.Stdin = env, strings.NewReader(body)
		began := time.Now()
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		return time.Since(began)
	}
	median := func(root string) time.Duration {
		var ds []time.Duration
		for range 20 {
			ds = append(ds, one(root))
		}
		slices.Sort(ds)
		return ds[len(ds)/2]
	}
	oldMed, newMed := median(oldRoot), median(repoRoot(t))
	t.Logf("PostToolUse event-relay: old (curl) %v   wrapper (hook run --background) %v   difference %v", oldMed, newMed, newMed-oldMed)
	if newMed-oldMed > 50*time.Millisecond {
		t.Errorf("the wrapper is %v slower than today's event-relay: use the curl post for plain events", newMed-oldMed)
	}
}
