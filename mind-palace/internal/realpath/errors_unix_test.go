//go:build !windows

package realpath

import "syscall"

const tooLong, notAFolder, circle = syscall.ENAMETOOLONG, syscall.ENOTDIR, syscall.ELOOP

var passing = []syscall.Errno{syscall.EIO, syscall.ESTALE, syscall.ETIMEDOUT, syscall.EHOSTDOWN, syscall.ENOTCONN}
