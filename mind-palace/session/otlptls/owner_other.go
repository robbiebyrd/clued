//go:build !unix

package otlptls

import "os"

// ownedByCurrentUser accepts every file: there is no user id to compare.
func ownedByCurrentUser(os.FileInfo) bool { return true }

// modesApply reports whether file modes keep other users out here: not on
// Windows, where the profile folder's ACL does.
func modesApply() bool { return false }

// lock does nothing here: concurrent writers rename whole files.
func lock(string) (func(), error) { return func() {}, nil }
