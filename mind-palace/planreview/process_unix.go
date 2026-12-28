//go:build unix

package planreview

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// ownGroup starts the CLI in a process group of its own.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// endGroup kills the CLI with everything in its process group.
func endGroup(cmd *exec.Cmd) error {
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

// endLeftBehind ends what a CLI that has ended left in its process group. The
// group's id stays taken for as long as the group has a process.
func endLeftBehind(cmd *exec.Cmd) { _ = endGroup(cmd) }

// readFile is a command that prints the file named after it.
var readFile = []string{"/bin/cat"}
