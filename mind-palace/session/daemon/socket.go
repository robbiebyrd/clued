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

// listenSocket listens on the Unix socket at path, the capture endpoint of
// local clients. The path must fit a socket address. Its folder is created
// 0700 when missing; it must be a folder of this user's, not a symlink and
// reached through no other user's symlink, and is tightened to 0700 when
// it grants group or others anything. A file already at path is refused
// when it is a symlink, not a socket or not this user's; a socket that
// answers belongs to a running daemon (ErrAddrInUse); one that does not is
// a dead daemon's and is replaced. The socket is made 0600; closing the
// listener removes it.
func (d *Daemon) listenSocket(path string) (net.Listener, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("daemon socket path %s is not absolute", path)
	}
	path = filepath.Clean(path)
	if err := daemonsock.CheckPathLength(path); err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("daemon socket: %w", err)
	}
	info, err := os.Lstat(dir)
	switch {
	case err != nil:
		return nil, fmt.Errorf("daemon socket: %w", err)
	case info.Mode()&fs.ModeSymlink != 0 || !info.IsDir():
		return nil, fmt.Errorf("daemon socket folder %s is not a folder (a symlink?); refused", dir)
	case !d.ownedByUser(info):
		return nil, fmt.Errorf("daemon socket folder %s is not owned by this user; refused", dir)
	case !linksTrusted(dir, d.trustedLink):
		return nil, fmt.Errorf("daemon socket folder %s is reached through another user's symlink; refused", dir)
	}
	if info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, fmt.Errorf("daemon socket folder: %w", err)
		}
		d.log.Info("daemon socket folder tightened to 0700", "dir", dir)
	}
	switch info, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("daemon socket: %w", err)
	case info.Mode()&fs.ModeSymlink != 0:
		return nil, fmt.Errorf("daemon socket %s is a symlink; refused", path)
	case info.Mode()&fs.ModeSocket == 0:
		return nil, fmt.Errorf("daemon socket %s is not a socket; refused (remove it if it is not yours to keep)", path)
	case !d.ownedByUser(info):
		return nil, fmt.Errorf("daemon socket %s is not owned by this user; refused", path)
	default:
		conn, err := net.DialTimeout("unix", path, socketProbeTimeout)
		if err == nil {
			conn.Close()
			return nil, fmt.Errorf("%w: %s", ErrAddrInUse, path)
		}
		// Nothing answers: a dead daemon's socket.
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("daemon socket: removing the stale socket: %w", err)
		}
		d.log.Info("stale daemon socket replaced", "path", path)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("daemon socket: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, fmt.Errorf("daemon socket: %w", err)
	}
	return ln, nil
}
