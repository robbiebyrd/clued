//go:build unix

package wal

import (
	"errors"
	"os"
	"syscall"
)

// lockFile takes an exclusive flock on the file at path (never through a
// symlink) without waiting. The empty file is readable by everyone, which is
// all that flock needs: the lock that root made in one run is still one for the
// user. Who reaches it at all is up to its folder.
func lockFile(path string) (release func(), err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0644)
	if errors.Is(err, os.ErrPermission) {
		f, err = os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	} else if err == nil {
		if info, serr := f.Stat(); serr == nil && info.Mode()&0444 != 0444 {
			_ = f.Chmod(0644) // made under a umask
		}
	}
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
	case errors.Is(err, errors.ErrUnsupported), errors.Is(err, syscall.ENOLCK), errors.Is(err, syscall.EBADF): // NFS locks no file open for reading only
		return nil, errNoLocks
	}
	return nil, err
}
