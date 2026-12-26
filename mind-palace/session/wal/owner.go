package wal

import (
	"errors"
	"os"
	"path/filepath"
)

// A process that runs as root in the user's folder must leave no file there
// that the user cannot open: the files and folders it makes go to the owner of
// the folder they are in, and the log that it writes anew to the owner of the
// old one.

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

// makeFolder is os.MkdirAll with the mode 0700. Each folder that root makes
// goes to the owner of the one it is in, so all of them to the owner of the
// nearest that was there.
func makeFolder(dir string) error {
	if _, err := os.Stat(dir); !asRoot() || !os.IsNotExist(err) {
		return os.MkdirAll(dir, 0700)
	}
	if err := makeFolder(filepath.Dir(dir)); err != nil {
		return err
	}
	parent, err := os.OpenRoot(filepath.Dir(dir)) // no link leads out of it
	if err != nil {
		return err
	}
	defer parent.Close()
	name := filepath.Base(dir)
	if err := parent.Mkdir(name, 0700); err != nil {
		return os.MkdirAll(dir, 0700) // no error when another process was first
	}
	if f, err := parent.Open(name); err == nil {
		giveToFolder(f)
		f.Close()
	}
	return nil
}
