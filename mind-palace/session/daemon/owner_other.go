//go:build !unix

package daemon

import "os"

// ownedByCurrentUser accepts every file: there is no user id to compare.
func ownedByCurrentUser(os.FileInfo) bool { return true }
