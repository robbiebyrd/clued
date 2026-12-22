// Adapted from github.com/speakeasy-api/agenthooks v0.7.7 (detach.go), Copyright (c) 2026 Speakeasy, MIT licence; see LICENSE.agenthooks.

package agenthook

import (
	"fmt"
	"os"
	"os/exec"
)

// The payload write is synchronous: the parent waits until the child has
// read it all from the pipe, so a child that never reads stalls the hook.
//
// DetachSelf starts this executable with args in a new session (a new process
// group on Windows), hands it payload on stdin, sends its stdout and stderr to
// the null device and does not wait for it. The agent only waits on the
// parent, so the child can outlive a hook that must answer within seconds.
func DetachSelf(args []string, payload []byte) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer null.Close()
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = detachSysProcAttr()
	cmd.Stdout, cmd.Stderr = null, null
	// A real pipe, written before returning: a copying goroutine would end
	// with the parent and cut a large payload short.
	w, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_, werr := w.Write(payload)
	_ = w.Close()
	// Deliberately no Wait: the child is the detached worker.
	_ = cmd.Process.Release()
	if werr != nil {
		return fmt.Errorf("agenthook: forwarding payload: %w", werr)
	}
	return nil
}
