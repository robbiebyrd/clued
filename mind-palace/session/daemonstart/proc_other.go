//go:build !unix

package daemonstart

import (
	"context"
	"syscall"
)

const (
	createNewProcessGroup = 0x00000200
	detachedProcess       = 0x00000008
)

// detachAttr starts the daemon away from the hook's console and process
// group, so it outlives the hook run.
func detachAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: createNewProcessGroup | detachedProcess}
}

// lockStart takes no lock where there is no flock: the daemon's TCP bind
// is the one-daemon guard there.
func lockStart(context.Context, string) (func(), error) { return func() {}, nil }
