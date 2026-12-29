package realpath

import (
	"errors"
	"io/fs"
	"syscall"
)

const (
	errorBadNetPath           syscall.Errno = 53 // fs.ErrNotExist for Go: the server is away
	errorInvalidName          syscall.Errno = 123
	errorBadPathname          syscall.Errno = 161
	errorFilenameExceedsRange syscall.Errno = 206
	errorDirectory            syscall.Errno = 267
	errorCantAccessFile       syscall.Errno = 1920
	errorCantResolveFilename  syscall.Errno = 1921 // a link that leads to itself
)

// lasting reports whether an error of the system says something of the name that does
// not pass by itself.
func lasting(errno syscall.Errno) bool {
	switch errno {
	case errorBadNetPath:
		return false
	case errorInvalidName, errorBadPathname, errorFilenameExceedsRange, errorDirectory, errorCantAccessFile, errorCantResolveFilename:
		return true
	}
	return errors.Is(errno, fs.ErrNotExist) || errors.Is(errno, fs.ErrPermission)
}
