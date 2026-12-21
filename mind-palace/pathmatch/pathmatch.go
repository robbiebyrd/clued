// Package pathmatch pairs file paths recorded by different agents of one
// repository: a path relative to one worktree's project path, the same
// file relative to another's, or its absolute path in another worktree or
// clone. The peers context source and the peer-guard hook share it.
package pathmatch

import (
	"path"
	"path/filepath"
	"strings"
)

// Same reports whether a and b name the same file: after cleaning, with
// forward slashes and without case, they are equal or the longer ends in
// "/" and the shorter. A suffix must cover whole path segments, so "b.go"
// does not match "ab.go", and two absolute paths in different trees never
// match. An empty path matches nothing.
func Same(a, b string) bool {
	a, b = Clean(a), Clean(b)
	if a == "" || b == "" {
		return false
	}
	if len(a) < len(b) {
		a, b = b, a
	}
	if strings.EqualFold(a, b) {
		return true
	}
	return hasSuffixFold(a, "/"+b)
}

// Any reports whether p is the Same file as one of paths.
func Any(p string, paths []string) bool {
	for _, q := range paths {
		if Same(p, q) {
			return true
		}
	}
	return false
}

// Clean is p with forward slashes, cleaned, without a trailing "/" (git
// status names an untracked directory "dir/"); "" stays "".
func Clean(p string) string {
	if p == "" {
		return ""
	}
	return path.Clean(filepath.ToSlash(p))
}

func hasSuffixFold(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}
