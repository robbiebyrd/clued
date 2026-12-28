//go:build unix

package planreview

import (
	"errors"
	"os"
	"syscall"
)

// tryRunLock takes the lock file at path, or says that it is held. On a file
// system without locks it goes on without one: a file is still replaced as a
// whole.
func tryRunLock(path string) (release func(), held bool, err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, false, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	switch {
	case err == nil, errors.Is(err, errors.ErrUnsupported), errors.Is(err, syscall.ENOLCK):
		return func() { f.Close() }, false, nil
	case errors.Is(err, syscall.EWOULDBLOCK), errors.Is(err, syscall.EINTR):
		f.Close()
		return nil, true, nil
	}
	f.Close()
	return nil, false, err
}
