//go:build unix

package planreview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// treeLimit is the time to find what a CLI started, well below cliWaitDelay.
const treeLimit = time.Second

// ownGroup starts the CLI in a process group of its own.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// endGroup kills the CLI with everything in its process group and every
// process below it, also one in a group or session of its own. It does not
// find a process that left the group and whose parent has ended, nor can it
// end one of another user. On a system too busy to list its processes within
// treeLimit it may end the group alone.
func endGroup(cmd *exec.Cmd) error {
	if errors.Is(syscall.Kill(-cmd.Process.Pid, 0), syscall.ESRCH) {
		return os.ErrProcessDone // without the group, nothing leads to what is left
	}
	pids := stopTree(cmd.Process.Pid)
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

// endLeftBehind ends what a CLI that has ended left in its process group, and
// what is below that. The group's id stays taken for as long as the group has
// a process.
func endLeftBehind(cmd *exec.Cmd) { _ = endGroup(cmd) }

// stopTree stops every process that the CLI started and returns their ids. A
// stopped process starts no other one and does not end, so its children keep
// their parent. It looks again until it finds no new one: a process can start
// another between the look and the stop.
func stopTree(cli int) []int {
	ctx, cancel := context.WithTimeout(context.Background(), treeLimit)
	defer cancel()
	var pids []int
	stopped := map[int]bool{}
	for ctx.Err() == nil {
		before := len(pids)
		for _, pid := range startedBy(cli, processes(ctx)) {
			if !stopped[pid] {
				stopped[pid] = true
				pids = append(pids, pid)
				_ = syscall.Kill(pid, syscall.SIGSTOP)
			}
		}
		if len(pids) == before {
			break
		}
	}
	return pids
}

// process is a line of the system's process table.
type process struct{ pid, parent, group int }

// startedBy picks the processes in the CLI's process group, those below them,
// and those in a group that one of these leads. The id of the CLI alone does
// not count: once it has ended, a stranger can have it.
func startedBy(cli int, table []process) []int {
	var pids []int
	ours := map[int]bool{}
	for more := true; more; {
		more = false
		for _, p := range table {
			if !ours[p.pid] && (p.group == cli || ours[p.parent] || ours[p.group]) {
				ours[p.pid], more = true, true
				pids = append(pids, p.pid)
			}
		}
	}
	return pids
}

// processes lists the processes of this machine, or none when the system does
// not tell; then only the process group is ended.
func processes(ctx context.Context) []process {
	if runtime.GOOS != "linux" {
		return psProcesses(ctx)
	}
	var table []process
	files, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, file := range files {
		if ctx.Err() != nil {
			break
		}
		stat, _ := os.ReadFile(file) // it is gone when the process is
		// "pid (name) state parent group …", and the name can hold ") ".
		var p process
		var state string
		end := strings.LastIndex(string(stat), ") ")
		if end < 0 {
			continue
		}
		if _, err := fmt.Sscan(string(stat), &p.pid); err != nil {
			continue
		}
		if _, err := fmt.Sscan(string(stat[end+2:]), &state, &p.parent, &p.group); err == nil {
			table = append(table, p)
		}
	}
	return table
}

// psProcesses is processes for a system without /proc, such as macOS.
func psProcesses(ctx context.Context) []process {
	out, _ := exec.CommandContext(ctx, "/bin/ps", "-A", "-o", "pid=", "-o", "ppid=", "-o", "pgid=").Output()
	var table []process
	for line := range strings.Lines(string(out)) {
		var p process
		if _, err := fmt.Sscan(line, &p.pid, &p.parent, &p.group); err == nil {
			table = append(table, p)
		}
	}
	return table
}

// readFile is a command that prints the file named after it.
var readFile = []string{"/bin/cat"}
