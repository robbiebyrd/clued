//go:build unix

package daemon

import (
	"errors"
	"fmt"
	"net"
	"os"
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
