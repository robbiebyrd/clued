//go:build !unix

package wal

import "os"

// fileOwner has no answer: Windows gives a new file the rights of its folder.
func fileOwner(os.FileInfo) (uid, gid int, ok bool) { return 0, 0, false }
