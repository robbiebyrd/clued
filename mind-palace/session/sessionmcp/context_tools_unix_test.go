//go:build unix

package sessionmcp_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRenderContextKillsAChildThatOutlivesItsDeadline(t *testing.T) {
	f := newContextFixture(t, 200*time.Millisecond)
	// The pid comes from the parent as the child starts: a child slow to
	// start (a loaded machine) is killed at its deadline before it runs any
	// code of its own, so it cannot be relied on to report its pid.
	started := make(chan int, 8)
	f.tools.SetChildStarted(func(pid int) { started <- pid })
	t.Setenv(childModeEnv, "spin")
	t.Setenv(childPIDEnv, filepath.Join(t.TempDir(), "pid"))
	f.repoTemplate(t, "loop", "---\nbudget: 50ms\n---\n{{.Vars.x}}")

	start := time.Now()
	res := call(t, f.cs, "render_context", obj{"template": "loop", "cwd": f.root})
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("render took %s", elapsed)
	}
	if !res.IsError || !strings.Contains(text(t, res), "timed out") || !strings.Contains(text(t, res), `"loop"`) {
		t.Errorf("result: %v %q", res.IsError, text(t, res))
	}
	if n := len(started); n != 1 {
		t.Fatalf("%d children started, want one", n)
	}
	pid := <-started
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("child %d still exists after the tool returned (kill 0: %v)", pid, err)
	}
}

func TestRenderContextDoesNotWaitForAProcessHoldingTheOutput(t *testing.T) {
	f := newContextFixture(t, 200*time.Millisecond)
	dir := t.TempDir()
	t.Setenv(childModeEnv, "orphan")
	t.Setenv(childPIDEnv, filepath.Join(dir, "child"))
	t.Setenv(grandchildPIDEnv, filepath.Join(dir, "grandchild"))
	t.Cleanup(func() {
		if raw, err := os.ReadFile(filepath.Join(dir, "grandchild")); err == nil {
			if pid, err := strconv.Atoi(string(raw)); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	f.repoTemplate(t, "loop", "---\nbudget: 50ms\n---\n{{.Vars.x}}")

	start := time.Now()
	res := call(t, f.cs, "render_context", obj{"template": "loop", "cwd": f.root})
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("render took %s", elapsed)
	}
	if !res.IsError || !strings.Contains(text(t, res), "timed out") {
		t.Errorf("result: %v %q", res.IsError, text(t, res))
	}
}
