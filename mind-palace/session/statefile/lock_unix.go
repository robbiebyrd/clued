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
func TryLock(path string) (release func(), held bool, err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, true, nil
		}
		return nil, false, err
	}
	return func() { f.Close() }, false, nil
}
