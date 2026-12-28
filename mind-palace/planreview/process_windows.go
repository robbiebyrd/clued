package planreview

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// ownGroup starts the CLI in a process group of its own, so that a Ctrl-C in
// the console reaches it only through the context.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// endGroup ends the CLI with every process below it. Windows can not kill a
// process group, so taskkill follows the tree from parent to child, whatever
// group a process is in; the CLI itself is ended also when that fails. A
// process whose parent has ended is not found. A job object would hold that
// one too, but os/exec can not start a process inside a job, and one put into
// it after its start may have started others by then. This file is compiled
// and vetted for Windows, not run there.
func endGroup(cmd *exec.Cmd) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	taskkill := filepath.Join(os.Getenv("SystemRoot"), "System32", "taskkill.exe")
	if exec.CommandContext(ctx, taskkill, "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run() == nil {
		return nil
	}
	return cmd.Process.Kill()
}

// endLeftBehind does nothing: once the CLI has ended, its tree can no longer
// be followed.
func endLeftBehind(*exec.Cmd) {}

// readFile is a command that prints the file named after it.
var readFile = []string{"cmd.exe", "/d", "/c", "type"}
