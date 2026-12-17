// Package fingerprint computes cheap fingerprints of what collected context
// was gathered from, so a cached value can be checked before it is used.
// A fingerprint only reads files; it never starts a process. Every function
// answers ok == false when it cannot be sure of the state it saw, and the
// caller must then collect again: a fingerprint that stays equal after a
// relevant change would put wrong context into a prompt.
package fingerprint

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"strconv"
)

// Join combines parts into one fingerprint. Each part is length-prefixed
// before hashing, so no two different lists of parts give the same result.
func Join(parts ...string) string {
	h := sha256.New()
	h.Write([]byte(strconv.Itoa(len(parts)) + ":"))
	for _, p := range parts {
		h.Write([]byte(strconv.Itoa(len(p)) + ":"))
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Files fingerprints the existence, kind, size and modification time of
// each path (links followed), directories included: a directory changes its
// modification time when an entry is added or removed. A path that does not
// exist is a state of its own; any other failure to look at a path gives
// ok == false. A file rewritten with the same size inside one timestamp
// tick of the file system is not noticed.
func Files(paths ...string) (sum string, ok bool) {
	parts := make([]string, 0, len(paths)*2)
	for _, p := range paths {
		info, err := os.Stat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			parts = append(parts, p, "missing")
		case err != nil:
			return "", false
		default:
			kind := "file"
			if info.IsDir() {
				kind = "dir"
			}
			parts = append(parts, p, kind+" "+strconv.FormatInt(info.Size(), 10)+" "+
				strconv.FormatInt(info.ModTime().UnixNano(), 10))
		}
	}
	return Join(parts...), true
}
