//go:build unix

package otlptls

import (
	"errors"
	"os"
	"syscall"
)

// ownedByCurrentUser reports whether the file belongs to the user this
// process runs as.
func ownedByCurrentUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid()
}

// modesApply reports whether file modes keep other users out here.
func modesApply() bool { return true }

// lock takes an exclusive flock on path (created 0600, never through a
// symlink), waiting for another holder, and returns its release.
func lock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
