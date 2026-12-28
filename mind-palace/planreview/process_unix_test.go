//go:build unix

package planreview

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// detach gives a process a session of its own, and so a process group too.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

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

// cleanUp ends, after the test, each child process that a fake in dir started
// and that still runs.
func cleanUp(t *testing.T, dir string) {
	t.Cleanup(func() {
		for _, c := range calls(t, dir) {
			if c.ChildPID != 0 && syscall.Kill(c.ChildPID, 0) == nil {
				_ = syscall.Kill(c.ChildPID, syscall.SIGKILL)
			}
		}
	})
}

// A child process in a session of its own is not in the CLI's process group.
// The timeout ends it all the same.
func TestTimeoutWithADetachedChild(t *testing.T) {
	dir := fakeCLI(t, NameCodex, fakeConfig{SignedIn: true, Review: fakeAnswer{Child: true, Detached: true, Hang: true}})
	cleanUp(t, dir)
	in := input
	in.Dir = t.TempDir()
	const limit = 3 * time.Second // the fake has started by then, also with -race
	start := time.Now()
	r := mustRun(t, []Reviewer{codexReviewer{}}, in, Options{Timeout: limit}).Reviews[0]
	late := time.Since(start) - limit
	if r.Status != StatusTimeout || r.Model != codexDefaultModel {
		t.Errorf("%+v", r)
	}
	if late > cliWaitDelay+3*time.Second {
		t.Errorf("returned %s after the timeout", late)
	}
	if pid := childPID(t, dir); !ended(pid) {
		t.Errorf("process %d still runs", pid)
	}
}

// What ends one reviewer leaves another one alone, with its detached child.
func TestEndOfOneReviewerLeavesTheOther(t *testing.T) {
	dir := fakeCLI(t, NameCodex, fakeConfig{SignedIn: true, Review: fakeAnswer{Child: true, Detached: true, Hang: true}})
	cleanUp(t, dir)
	review := func() (stop func(), done chan error) {
		ctx, cancel := context.WithCancel(t.Context())
		done, req := make(chan error, 1), request(t)
		go func() {
			_, err := (codexReviewer{}).Review(ctx, req)
			done <- err
		}()
		return cancel, done
	}
	stopOne, oneDone := review()
	defer stopOne()
	one := childPID(t, dir)
	stopOther, otherDone := review()
	defer stopOther()
	other := 0
	for range 500 {
		if other = lastCall(t, dir).ChildPID; other != 0 && other != one {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if other == 0 || other == one {
		t.Fatal("the other reviewer started no child process")
	}

	stopOne()
	<-oneDone
	if !ended(one) {
		t.Errorf("process %d still runs", one)
	}
	select {
	case err := <-otherDone:
		t.Errorf("the other review ended: %v", err)
	default:
	}
	if err := syscall.Kill(other, 0); err != nil {
		t.Errorf("process %d of the other reviewer: %v", other, err)
	}
	if stat, err := os.ReadFile("/proc/" + strconv.Itoa(other) + "/stat"); err == nil && strings.Contains(string(stat), ") T ") {
		t.Errorf("process %d of the other reviewer was stopped", other)
	}
	stopOther()
	<-otherDone
	if !ended(other) {
		t.Errorf("process %d still runs", other)
	}
}

func TestStartedBy(t *testing.T) {
	const cli = 100
	table := []process{
		{pid: 1, parent: 0, group: 1},
		{pid: 50, parent: 1, group: 50},     // mind-palace
		{pid: 107, parent: 106, group: 106}, // below a detached child, listed before it
		{pid: cli, parent: 50, group: cli},  // the CLI
		{pid: 101, parent: cli, group: cli}, // its child
		{pid: 102, parent: 1, group: cli},   // its group, without a parent
		{pid: 103, parent: 102, group: 103}, // detached, below that one
		{pid: 106, parent: 101, group: 106}, // detached, below its child
		{pid: 108, parent: 1, group: 106},   // in a detached group, without a parent
		{pid: 109, parent: 1, group: 109},   // detached, without a parent: not known as the CLI's
		{pid: 200, parent: 50, group: 200},  // another reviewer
		{pid: 201, parent: 200, group: 201}, // its detached child
	}
	got := startedBy(cli, table)
	slices.Sort(got)
	if want := []int{cli, 101, 102, 103, 106, 107, 108}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// The CLI has ended and a stranger has its id.
	if got := startedBy(cli, []process{{pid: cli, parent: 1, group: 7}, {pid: 300, parent: cli, group: 7}}); len(got) != 0 {
		t.Errorf("got %v of a stranger", got)
	}
}

// Both ways to list the processes find this one; ps is the way of macOS.
func TestProcessList(t *testing.T) {
	want := process{pid: os.Getpid(), parent: os.Getppid(), group: syscall.Getpgrp()}
	if !slices.Contains(processes(t.Context()), want) {
		t.Errorf("processes: no %+v", want)
	}
	if !slices.Contains(psProcesses(t.Context()), want) {
		t.Errorf("ps: no %+v", want)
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
