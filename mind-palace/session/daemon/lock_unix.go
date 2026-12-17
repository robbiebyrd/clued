//go:build unix

package daemon

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// lockDaemon takes the one-daemon lock at path (created 0600, never through
// a symlink): an exclusive, non-blocking flock, released when the returned
// file is closed or the process ends, so a daemon that died leaves no lock
// behind. Held by another process it is ErrAddrInUse.
func lockDaemon(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("daemon lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w: another clued daemon holds %s", ErrAddrInUse, path)
		}
		return nil, fmt.Errorf("daemon lock: %w", err)
	}
	return f, nil
}

// bindPrivate listens on the Unix socket at path with the umask at 077 for
// the bind, so the socket is created 0600 with no wider moment.
//
// The umask belongs to the process, not the goroutine, so this is safe
// only because nothing else runs at that moment: Run calls openSocket
// before it starts any goroutine of its own (tailers, loops, Warm, the
// servers), and the CLI starts no file-writing work before Run. Something
// running meanwhile would not be made less safe (its files would only come
// out more private), but it would be wrong in a way that is hard to see:
// a file meant to be shared (0644) would come out 0600, and a command
// started in that window would keep umask 077 for its whole life and pass
// it to its own children. Keep it that way: do not move the bind after
// anything that writes files or starts commands.
func bindPrivate(path string) (net.Listener, error) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	return net.Listen("unix", path)
}

// writePidFile writes this process's pid and its socket, one per line, to
// path with the lock file's rules: created 0600, never through a symlink,
// a regular file only (a wider mode is tightened).
func writePidFile(path, sock string) error {
	if strings.ContainsAny(sock, "\n\r") {
		return fmt.Errorf("daemon pid file: the socket path holds a line break")
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return fmt.Errorf("daemon pid file: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("daemon pid file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("daemon pid file %s is not a regular file; refused", path)
	}
	if err := f.Chmod(0o600); err != nil {
		return fmt.Errorf("daemon pid file: %w", err)
	}
	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("daemon pid file: %w", err)
	}
	if _, err := fmt.Fprintf(f, "%d\n%s\n", os.Getpid(), sock); err != nil {
		return fmt.Errorf("daemon pid file: %w", err)
	}
	return nil
}

// readPidFile reads the pid and socket a daemon wrote with writePidFile;
// ok is false when the file is missing, a symlink, not a regular file or
// not in that form.
func readPidFile(path string) (pid int, sock string, ok bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, "", false
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return 0, "", false
	}
	sc := bufio.NewScanner(io.LimitReader(f, 4096))
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if len(lines) < 2 {
		return 0, "", false
	}
	pid, err = strconv.Atoi(lines[0])
	if err != nil || pid <= 0 || !filepath.IsAbs(lines[1]) {
		return 0, "", false
	}
	return pid, lines[1], true
}
