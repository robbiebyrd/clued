//go:build unix

package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// maxLinks bounds the symlinks followed along one path.
const maxLinks = 40

// ownedByCurrentUser reports whether the file belongs to the user this
// process runs as.
func ownedByCurrentUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid()
}

// ownedByUserOrRoot reports whether only this user or root could have made
// the file.
func ownedByUserOrRoot(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && (stat.Uid == 0 || int(stat.Uid) == os.Geteuid())
}

// linksTrusted reports whether every symlink met while resolving the
// absolute path, those inside link targets included, passes trusted. A path
// that cannot be resolved does not.
func linksTrusted(path string, trusted func(os.FileInfo) bool) bool {
	const sep = string(filepath.Separator)
	resolved, rest := sep, strings.Split(filepath.Clean(path), sep)
	for links := 0; len(rest) > 0; {
		// resolved holds no symlink, so Join may apply "..".
		next := filepath.Join(resolved, rest[0])
		rest = rest[1:]
		info, err := os.Lstat(next)
		if err != nil {
			return false
		}
		if info.Mode()&os.ModeSymlink == 0 {
			resolved = next
			continue
		}
		links++
		target, err := os.Readlink(next)
		if err != nil || links > maxLinks || !trusted(info) {
			return false
		}
		if filepath.IsAbs(target) {
			resolved = sep
		}
		rest = append(strings.Split(target, sep), rest...)
	}
	return true
}
