package plugin_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestHookRunBenchmark compares the old per-hook pairs (one process per
// guard, started together, wall time of the slower) with the single
// `hook run --agent claude-code` process, for a PreToolUse Edit and a
// SessionStart. It is a manual measurement, not a check: it runs only with
// CLUED_BENCH_HOOKS=1, with CLUED_BENCH_OLD_BIN naming a mind-palace built
// from before `hook run` and CLUED_BENCH_NEW_BIN naming the one under test
// (built here when unset). It prints the medians of 20 runs each.
func TestHookRunBenchmark(t *testing.T) {
	if os.Getenv("CLUED_BENCH_HOOKS") != "1" {
		t.Skip("set CLUED_BENCH_HOOKS=1 (and CLUED_BENCH_OLD_BIN) to measure")
	}
	oldBin := os.Getenv("CLUED_BENCH_OLD_BIN")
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
	median := func(n int, f func() time.Duration) time.Duration {
		var ds []time.Duration
		for range n {
			refreshSnapshot()
			ds = append(ds, f())
		}
		slices.Sort(ds)
		return ds[len(ds)/2]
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
		newMed := median(runs, func() time.Duration { return one(newBin, c.stdin, "hook", "run", "--agent", "claude-code") })
		if oldBin == "" {
			t.Logf("%-16s new (hook run): %v", c.name, newMed)
			continue
		}
		oldMed := median(runs, func() time.Duration { return pair(oldBin, c.stdin, c.old[0], c.old[1]) })
		t.Logf("%-16s old pair: %v   new (hook run): %v   difference: %v", c.name, oldMed, newMed, newMed-oldMed)
		if strings.Contains(c.name, "Pre") && newMed-oldMed > 10*time.Millisecond {
			t.Logf("%-16s NOTE: hook run is more than 10 ms slower", c.name)
		}
	}
}
