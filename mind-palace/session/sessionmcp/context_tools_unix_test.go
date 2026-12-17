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
	pidFile := filepath.Join(t.TempDir(), "pid")
	t.Setenv(childModeEnv, "spin")
	t.Setenv(childPIDEnv, pidFile)
	f.repoTemplate(t, "loop", "---\nbudget: 50ms\n---\n{{.Vars.x}}")

	start := time.Now()
	res := call(t, f.cs, "render_context", obj{"template": "loop", "cwd": f.root})
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("render took %s", elapsed)
	}
	if !res.IsError || !strings.Contains(text(t, res), "timed out") || !strings.Contains(text(t, res), `"loop"`) {
		t.Errorf("result: %v %q", res.IsError, text(t, res))
	}
	raw, err := os.ReadFile(pidFile)
	must(t, err)
	pid, err := strconv.Atoi(string(raw))
	must(t, err)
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
