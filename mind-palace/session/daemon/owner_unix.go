//go:build unix

package daemon

import (
	"os"
	"syscall"
)

// ownedByCurrentUser reports whether the file belongs to the user this
// process runs as.
func ownedByCurrentUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid()
}
