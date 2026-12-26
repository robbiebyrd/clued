//go:build unix

package wal

import (
	"errors"
	"os"
	"syscall"
)

// lockFile takes an exclusive flock on the file at path (created 0600, never
// through a symlink) without waiting. It is private because flock asks only for
// a file open for reading: who can open it can hold it, and the folder may let
// others in. A file that is there keeps its mode.
func lockFile(path string) (release func(), err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err == nil {
		return func() { f.Close() }, nil
	}
	f.Close()
	switch {
	case errors.Is(err, syscall.EWOULDBLOCK):
		return nil, errHeld
	case errors.Is(err, errors.ErrUnsupported), errors.Is(err, syscall.ENOLCK):
		return nil, errNoLocks
	}
	return nil, err
}
