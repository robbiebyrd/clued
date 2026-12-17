package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
)

// socketProbeTimeout bounds the dial that tells a live daemon's socket
// from a stale one.
const socketProbeTimeout = 500 * time.Millisecond

// LockFile is the name of the one-daemon lock, in the socket's folder and
// in the WAL's.
const LockFile = "daemon.lock"

// lockRetryInterval is how often a held lock is tried again (lockFolders).
const lockRetryInterval = 100 * time.Millisecond

// openSocket makes the Unix socket at path ready and listens on it: the
// capture endpoint of local clients. It returns the held one-daemon lock
// too: release (after the listener is closed) lets go of them. It returns
// ctx's error when ctx ends during the wait.
//
//   - The path must be absolute and fit a socket address.
//   - Its folder must be a folder of this user's, not a symlink, reached
//     through no other user's symlink, and grant group and others nothing.
//     The folder Options.SocketFolder names (the config folder) is created
//     0700 when missing and tightened to 0700 when wider; any other folder
//     is created 0700 when missing but never changed: a wider one is
//     refused.
//   - The one-daemon locks (LockFile, flock) keep a second daemon out:
//     one in the socket's folder and one in the WAL's (a single lock when
//     they share a folder, the config folder by default), so a daemon is
//     alone on its socket and on its WAL even when another one is
//     configured with the same WAL and another socket, or the reverse.
//     Holding them, the daemon alone replaces the socket and replays the
//     WAL. A lock another process holds is waited for (lockFolders) while
//     nothing answers on the socket, up to Options.LockWait: a daemon
//     still shutting down. A socket that answers, or a lock still held
//     after the wait, is ErrAddrInUse.
//   - A file already at path is refused when it is a symlink, not a socket
//     or not this user's; a socket that answers is another daemon's
//     (ErrAddrInUse); one that does not is a dead daemon's and is replaced.
//   - The socket is created with umask 077 (bindPrivate) inside the
//     owner-only folder, so it is never wider than 0600; closing the
//     listener removes it.
func (d *Daemon) openSocket(ctx context.Context, path string) (ln net.Listener, release func(), err error) {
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
	folders := []string{dir}
	if wal := d.opts.Config.WalPath; wal != "" {
		folders = append(folders, filepath.Dir(filepath.Clean(wal)))
	}
	release, err = d.lockFolders(ctx, path, folders)
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (net.Listener, func(), error) {
		release()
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
	ln, err = bindPrivate(path)
	if err != nil {
		return fail(fmt.Errorf("daemon socket: %w", err))
	}
	// Already 0600 from the umask; set it outright all the same.
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return fail(fmt.Errorf("daemon socket: %w", err))
	}
	return ln, release, nil
}

// lockFolders takes LockFile in each of folders (created 0700 when missing;
// once each, in sorted order so two daemons never hold one each of the
// other's) and returns the function that releases them. A lock another
// process holds is tried again every lockRetryInterval while nothing
// answers on the socket at sock, for up to Options.LockWait: the holder is
// a daemon shutting down, which removes its socket first and lets go of
// its locks last. A socket that answers is a running daemon: the held lock
// is ErrAddrInUse at once, as it is when the wait runs out.
func (d *Daemon) lockFolders(ctx context.Context, sock string, folders []string) (func(), error) {
	for i, f := range folders {
		folders[i] = filepath.Clean(f)
	}
	slices.Sort(folders)
	folders = slices.Compact(folders)
	var held []*os.File
	release := func() {
		for i := len(held) - 1; i >= 0; i-- {
			held[i].Close()
		}
	}
	deadline := time.Now().Add(d.opts.LockWait)
	waiting := false
	for _, dir := range folders {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			release()
			return nil, fmt.Errorf("daemon lock: %w", err)
		}
		path := filepath.Join(dir, LockFile)
		for {
			f, err := lockDaemon(path)
			if err == nil {
				held = append(held, f)
				break
			}
			if !errors.Is(err, ErrAddrInUse) || socketAnswers(sock) || !time.Now().Before(deadline) {
				release()
				return nil, err
			}
			if !waiting {
				waiting = true
				d.log.Info("another clued daemon holds the lock and its socket does not answer (shutting down?): waiting for it", "lock", path, "for", d.opts.LockWait)
			}
			select {
			case <-ctx.Done():
				release()
				return nil, ctx.Err()
			case <-time.After(lockRetryInterval):
			}
		}
	}
	return release, nil
}

// socketAnswers reports whether a daemon accepts connections on the socket
// at path.
func socketAnswers(path string) bool {
	conn, err := net.DialTimeout("unix", path, socketProbeTimeout)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}
