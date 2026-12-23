//go:build unix

package daemonstart

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// detachAttr starts the daemon in a session of its own, so it outlives the
// hook run and the agent's process-group signals.
func detachAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }

// lockStart takes the exclusive flock at path (created 0600, never through
// a symlink), retrying until ctx ends, and returns its release. The file is
// opened close-on-exec, so the daemon started meanwhile never inherits it.
func lockStart(ctx context.Context, path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("start lock: %w", err)
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, fmt.Errorf("start lock: %w", err)
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, fmt.Errorf("start lock %s: another start still holds it: %w", path, ctx.Err())
		case <-time.After(pollInterval):
		}
	}
}
