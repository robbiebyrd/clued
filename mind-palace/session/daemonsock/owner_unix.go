//go:build unix

package daemonsock

import (
	"os"
	"syscall"
)

// OwnedByCurrentUser reports whether the file belongs to the user this
// process runs as.
func OwnedByCurrentUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid()
}
