package daemon

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
)

// socketProbeTimeout bounds the dial that tells a live daemon's socket
// from a stale one.
const socketProbeTimeout = 500 * time.Millisecond

// LockFile is the name of the one-daemon lock next to the socket.
const LockFile = "daemon.lock"

// openSocket makes the Unix socket at path ready and listens on it: the
// capture endpoint of local clients. It returns the held one-daemon lock
// too; closing it (after the listener) releases it.
//
//   - The path must be absolute and fit a socket address.
//   - Its folder must be a folder of this user's, not a symlink, reached
//     through no other user's symlink, and grant group and others nothing.
//     The folder Options.SocketFolder names (the config folder) is created
//     0700 when missing and tightened to 0700 when wider; any other folder
//     is created 0700 when missing but never changed: a wider one is
//     refused.
//   - The lock (LockFile in the folder, flock) keeps a second daemon out:
//     held by another process, it is ErrAddrInUse. Holding it, the daemon
//     alone touches the socket.
//   - A file already at path is refused when it is a symlink, not a socket
//     or not this user's; a socket that answers is another daemon's
//     (ErrAddrInUse); one that does not is a dead daemon's and is replaced.
//   - The socket is created with umask 077 (bindPrivate) inside the
//     owner-only folder, so it is never wider than 0600; closing the
//     listener removes it.
func (d *Daemon) openSocket(path string) (net.Listener, *os.File, error) {
	if !filepath.IsAbs(path) {
		return nil, nil, fmt.Errorf("daemon socket path %s is not absolute", path)
	}
	path = filepath.Clean(path)
	if err := daemonsock.CheckPathLength(path); err != nil {
		return nil, nil, err
	}
	dir := filepath.Dir(path)
	own := d.opts.SocketFolder != "" && filepath.Clean(d.opts.SocketFolder) == dir
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("daemon socket: %w", err)
	}
	info, err := os.Lstat(dir)
	switch {
	case err != nil:
		return nil, nil, fmt.Errorf("daemon socket: %w", err)
	case info.Mode()&fs.ModeSymlink != 0 || !info.IsDir():
		return nil, nil, fmt.Errorf("daemon socket folder %s is not a folder (a symlink?); refused", dir)
	case !d.ownedByUser(info):
		return nil, nil, fmt.Errorf("daemon socket folder %s is not owned by this user; refused", dir)
	case !linksTrusted(dir, d.trustedLink):
		return nil, nil, fmt.Errorf("daemon socket folder %s is reached through another user's symlink; refused", dir)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		if !own {
			return nil, nil, fmt.Errorf("daemon socket folder %s has mode %#o, which lets other users in; refused: use a folder only you can open (chmod 700 it) for socketPath", dir, perm)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, nil, fmt.Errorf("daemon socket folder: %w", err)
		}
		d.log.Info("daemon socket folder tightened to 0700", "dir", dir)
	}
	lock, err := lockDaemon(filepath.Join(dir, LockFile))
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (net.Listener, *os.File, error) {
		lock.Close()
		return nil, nil, err
	}
	switch info, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fail(fmt.Errorf("daemon socket: %w", err))
	case info.Mode()&fs.ModeSymlink != 0:
		return fail(fmt.Errorf("daemon socket %s is a symlink; refused", path))
	case info.Mode()&fs.ModeSocket == 0:
		return fail(fmt.Errorf("daemon socket %s is not a socket; refused (remove it if it is not yours to keep)", path))
	case !d.ownedByUser(info):
		return fail(fmt.Errorf("daemon socket %s is not owned by this user; refused", path))
	default:
		conn, err := net.DialTimeout("unix", path, socketProbeTimeout)
		if err == nil {
			conn.Close()
			return fail(fmt.Errorf("%w: %s answers", ErrAddrInUse, path))
		}
		// Nothing answers: a dead daemon's socket.
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fail(fmt.Errorf("daemon socket: removing the stale socket: %w", err))
		}
		d.log.Info("stale daemon socket replaced", "path", path)
	}
	ln, err := bindPrivate(path)
	if err != nil {
		return fail(fmt.Errorf("daemon socket: %w", err))
	}
	// Already 0600 from the umask; set it outright all the same.
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return fail(fmt.Errorf("daemon socket: %w", err))
	}
	return ln, lock, nil
}
