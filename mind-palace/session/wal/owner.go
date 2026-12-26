package wal

import (
	"errors"
	"os"
	"path/filepath"
)

// A process that runs as root in the user's folder must leave no file there
// that the user cannot open: the files it makes go to the owner of the folder,
// and the log that it writes anew to the owner of the old one. That is done only
// through the open file that this process has just made. By a path the user
// could put another file in its place meanwhile, so a folder that root makes
// stays root's, and so does what hooks/event-relay makes.

// Tests replace these: only root can give a file away.
var (
	asRoot  = func() bool { return os.Geteuid() == 0 }
	ownerOf = fileOwner
	chown   = (*os.File).Chown
)

// giveTo gives f the owner and group of the file of info. Another user than
// root cannot, and need not: the files are that user's already. A group that
// cannot be given (one that a user namespace does not map) is no error, since
// the owner can open the file without it.
func giveTo(f *os.File, info os.FileInfo) error {
	uid, gid, ok := ownerOf(info)
	if !ok || chown(f, uid, gid) == nil || !asRoot() {
		return nil
	}
	if now, err := f.Stat(); err == nil {
		if has, _, _ := ownerOf(now); has == uid {
			return nil
		}
	}
	return chown(f, uid, -1)
}

// giveToFolder gives a file that root has just made to the owner of its
// folder. What fails here costs no event.
func giveToFolder(f *os.File) {
	if !asRoot() {
		return
	}
	if info, err := os.Stat(filepath.Dir(f.Name())); err == nil {
		_ = giveTo(f, info)
	}
}

// openOrMake opens the file at path, or makes it with the mode 0600. Only a
// file that this call makes is given away: one that is there can be a hard
// link to any other.
func openOrMake(path string, flag int) (*os.File, error) {
	if !asRoot() {
		return os.OpenFile(path, flag|os.O_CREATE, 0600)
	}
	f, err := os.OpenFile(path, flag|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) && flag&os.O_EXCL == 0 {
		return os.OpenFile(path, flag, 0600)
	}
	if err == nil {
		giveToFolder(f)
	}
	return f, err
}
