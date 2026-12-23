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

// PidFile is the name of the file next to each lock that names the daemon
// holding it: its pid and its socket, one per line.
const PidFile = "daemon.pid"

// AlreadyRunning starts the line `session daemon` prints before it exits 0
// because another daemon holds the lock (ErrAddrInUse).
const AlreadyRunning = "clued daemon already running"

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
		walDir, err := d.walFolder(wal, own && filepath.Dir(filepath.Clean(wal)) == dir)
		if err != nil {
			return nil, nil, err
		}
		folders = append(folders, walDir)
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

// walFolder makes the WAL's folder ready for its lock: the WAL path must
// be absolute (a relative one would put the WAL and the lock in whatever
// folder the daemon was started from), and its folder, created 0700 when
// missing, must be a folder of the user's that is not writable by
// everyone (others could plant the lock or the pid file, and stop the
// daemon). A group-writable folder is accepted: with the user-private
// groups of umask 002 systems that group is the user alone. own is the
// socket folder's rule: the default config folder, already tightened,
// needs no more.
func (d *Daemon) walFolder(wal string, own bool) (string, error) {
	if !filepath.IsAbs(wal) {
		return "", fmt.Errorf("daemon WAL path %s is not absolute; refused: set CLUED_WAL_PATH (or walPath) to an absolute path", wal)
	}
	dir := filepath.Dir(filepath.Clean(wal))
	if own {
		return dir, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("daemon WAL folder: %w", err)
	}
	info, err := os.Stat(dir)
	switch {
	case err != nil:
		return "", fmt.Errorf("daemon WAL folder: %w", err)
	case !info.IsDir():
		return "", fmt.Errorf("daemon WAL folder %s is not a folder; refused", dir)
	case !d.ownedByUser(info):
		return "", fmt.Errorf("daemon WAL folder %s is not owned by this user; refused", dir)
	case info.Mode().Perm()&0o002 != 0:
		return "", fmt.Errorf("daemon WAL folder %s has mode %#o, which lets other users write to it; refused: use a folder only you can write to for walPath or CLUED_WAL_PATH", dir, info.Mode().Perm())
	}
	return dir, nil
}

// lockFolders takes LockFile in each of folders (created 0700 when
// missing) and writes PidFile next to each lock, and returns the function
// that removes the pid files and releases the locks.
//
// The folders are resolved first (symlinks, then os.SameFile), so one
// folder reached by two paths is locked once: flock conflicts between two
// opens of one file even in one process, and the daemon would wait on
// itself. They are taken in sorted order, so two daemons never hold one
// each of the other's.
//
// A lock another process holds is a running daemon when a socket answers:
// the daemon's own (sock) or the holder's, named in the holder's PidFile
// (a daemon with another socket sharing this WAL). That is ErrAddrInUse at
// once, naming the holder. Otherwise the holder is a daemon shutting down,
// which removes its socket first and lets go of its locks last: the lock is
// tried again every lockRetryInterval for up to Options.LockWait, then
// ErrAddrInUse.
func (d *Daemon) lockFolders(ctx context.Context, sock string, folders []string) (func(), error) {
	resolved := make([]string, 0, len(folders))
	for _, f := range folders {
		if err := os.MkdirAll(f, 0o700); err != nil {
			return nil, fmt.Errorf("daemon lock: %w", err)
		}
		r, err := filepath.EvalSymlinks(f)
		if err != nil {
			return nil, fmt.Errorf("daemon lock: %w", err)
		}
		resolved = append(resolved, r)
	}
	slices.Sort(resolved)
	resolved = slices.Compact(resolved)
	var unique []string
	var seen []os.FileInfo
	for _, dir := range resolved {
		info, err := os.Stat(dir)
		if err != nil {
			return nil, fmt.Errorf("daemon lock: %w", err)
		}
		if slices.ContainsFunc(seen, func(o os.FileInfo) bool { return os.SameFile(o, info) }) {
			continue
		}
		seen = append(seen, info)
		unique = append(unique, dir)
	}

	var held []*os.File
	var pids []string
	release := func() {
		// The pid files go first: once a lock is released, the next
		// daemon writes its own.
		for _, p := range pids {
			os.Remove(p)
		}
		for i := len(held) - 1; i >= 0; i-- {
			held[i].Close()
		}
	}
	deadline := time.Now().Add(d.opts.LockWait)
	waiting := false
	for _, dir := range unique {
		path := filepath.Join(dir, LockFile)
		for {
			f, err := lockDaemon(path)
			if err == nil {
				held = append(held, f)
				break
			}
			if !errors.Is(err, ErrAddrInUse) {
				release()
				return nil, err
			}
			holder, hsock, known := readPidFile(filepath.Join(dir, PidFile))
			busy := fmt.Errorf("%w: another clued daemon holds %s", ErrAddrInUse, path)
			if known {
				busy = fmt.Errorf("%w: another clued daemon holds %s (pid %d, socket %s)", ErrAddrInUse, path, holder, hsock)
			}
			if socketAnswers(sock) || (known && socketAnswers(hsock)) || !time.Now().Before(deadline) {
				release()
				return nil, busy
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
	for _, dir := range unique {
		p := filepath.Join(dir, PidFile)
		if err := writePidFile(p, sock); err != nil {
			release()
			return nil, err
		}
		pids = append(pids, p)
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
