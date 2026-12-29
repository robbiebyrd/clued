//go:build unix

package statefile

import (
	"errors"
	"os"
	"syscall"
)

// TryLock takes the exclusive flock at path (created 0600, never through a
// symlink). The system releases it when the process ends, also when it is
// killed, so no lock is left behind. held reports that another run has it.
//
// A holder may remove the file (Unlink). One who opened it before has then locked a
// file that nobody else finds, and takes the one that is there now instead.
func TryLock(path string) (release func(), held bool, err error) {
	for attempt := 1; ; attempt++ {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return nil, false, err
		}
		opened()
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			f.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return nil, true, nil
			}
			return nil, false, err
		}
		if attempt == maxReplaced || !replaced(f, path) {
			return func() { f.Close() }, false, nil
		}
		f.Close()
	}
}

// maxReplaced bounds the tries on a file system that gives one file several numbers.
// Such a lock is as good as one of a clued that does not look.
const maxReplaced = 10

// replaced reports whether another file than f is at the path now, or none.
func replaced(f *os.File, path string) bool {
	mine, err := f.Stat()
	if err != nil {
		return false
	}
	there, err := os.Lstat(path)
	return errors.Is(err, os.ErrNotExist) || err == nil && !os.SameFile(mine, there)
}

// opened is called between the opening of a lock file and its lock; tests replace it.
var opened = func() {}

// Unlink removes the file of a lock that the caller holds, and releases after that.
func Unlink(path string) { _ = os.Remove(path) }
