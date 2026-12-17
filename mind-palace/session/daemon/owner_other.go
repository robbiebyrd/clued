//go:build !unix

package daemon

import "os"

// ownedByCurrentUser accepts every file: there is no user id to compare.
func ownedByCurrentUser(os.FileInfo) bool { return true }

// ownedByUserOrRoot accepts every file, for the same reason.
func ownedByUserOrRoot(os.FileInfo) bool { return true }

// linksTrusted accepts every path: link owners are not checked.
func linksTrusted(string, func(os.FileInfo) bool) bool { return true }
