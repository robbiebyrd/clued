//go:build unix

package planreview

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// detach gives a process a group of its own.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// ended waits for the end of a process that is not a child of this one. Until
// init collects it, a dead process can still be listed as a zombie.
func ended(pid int) bool {
	for range 100 {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return true
		}
		stat, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if _, state, ok := strings.Cut(string(stat), ") "); ok && strings.HasPrefix(state, "Z") {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

// childPID waits until the fake has started its child process.
func childPID(t *testing.T, dir string) int {
	t.Helper()
	for range 500 {
		for _, c := range calls(t, dir) {
			if c.ChildPID != 0 {
				return c.ChildPID
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the CLI started no child process")
	return 0
}

func TestHangEndsWithItsChildProcess(t *testing.T) {
	for _, r := range cliReviewers() {
		dir := fakeCLI(t, r.Name(), fakeConfig{SignedIn: true, Review: fakeAnswer{Child: true, Hang: true}})
		ctx, cancel := context.WithCancel(t.Context())
		done, req := make(chan error, 1), request(t)
		go func() {
			_, err := r.Review(ctx, req)
			done <- err
		}()
		pid := childPID(t, dir)
		cancel()
		start := time.Now()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", r.Name(), err)
		}
		if late := time.Since(start); late >= cliWaitDelay {
			t.Errorf("%s: returned after %s", r.Name(), late)
		}
		if !ended(pid) {
			t.Errorf("%s: process %d still runs", r.Name(), pid)
		}
	}
}

// A grandchild in another process group is not reached by the kill and holds
// the pipes; the review ends all the same.
func TestTimeoutWithADetachedChild(t *testing.T) {
	dir := fakeCLI(t, NameCodex, fakeConfig{SignedIn: true, Review: fakeAnswer{Child: true, Detached: true, Hang: true}})
	in := input
	in.Dir = t.TempDir()
	const limit = 3 * time.Second // the fake has started by then, also with -race
	start := time.Now()
	r := mustRun(t, []Reviewer{codexReviewer{}}, in, Options{Timeout: limit}).Reviews[0]
	late := time.Since(start) - limit
	_ = syscall.Kill(childPID(t, dir), syscall.SIGKILL)
	if r.Status != StatusTimeout || r.Model != codexDefaultModel {
		t.Errorf("%+v", r)
	}
	if late > cliWaitDelay+3*time.Second {
		t.Errorf("returned %s after the timeout", late)
	}
}

// A CLI that answers and leaves a process behind gave a good answer, and the
// process is ended.
func TestProcessLeftBehindIsEnded(t *testing.T) {
	answer := goodAnswer(t, NameCodex)
	answer.Child = true
	dir := fakeCLI(t, NameCodex, fakeConfig{Review: answer})
	if _, err := (codexReviewer{}).Review(t.Context(), request(t)); err != nil {
		t.Error(err)
	}
	if pid := lastCall(t, dir).ChildPID; pid == 0 || !ended(pid) {
		t.Errorf("process %d still runs", pid)
	}
}
