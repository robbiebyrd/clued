//go:build !windows

package realpath

import (
	"errors"
	"io/fs"
	"syscall"
)

// lasting reports whether an error of the system says something of the name that does
// not pass by itself.
func lasting(errno syscall.Errno) bool {
	return errors.Is(errno, fs.ErrNotExist) || errors.Is(errno, fs.ErrPermission) ||
		errno == syscall.ENOTDIR || errno == syscall.ELOOP || errno == syscall.ENAMETOOLONG
}
