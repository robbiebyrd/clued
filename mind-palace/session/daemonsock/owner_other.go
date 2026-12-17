//go:build !unix

package daemonsock

import "os"

// OwnedByCurrentUser accepts every file: there is no user id to compare
// (and no socket is used on Windows).
func OwnedByCurrentUser(os.FileInfo) bool { return true }
