package reposettings

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// The files beside the clued config file that stay until somebody removes them.
const (
	DecisionsFile = "repositories-allowed.json"
	FoldersFile   = "repositories-folders.json"
)

// Unreadable is a file of this package that is there and cannot be read, or not all of it, or
// the folder of the copies. It ends only when that goes, is written again, or can be read.
// Its text names it as it is called below the folder of the config file, and says what ends it.
type Unreadable struct {
	File    string // below Store.Dir, with a slash
	how     string
	unknown error
	after   string // of a file: what removing it does
}

func (u *Unreadable) Error() string {
	if u.File == copiesName {
		// A fetch of another user leaves these two files as well, and with them none can start.
		// They come first: with the folder alone mended nothing is unreadable and nobody can be
		// asked, so a hook in between would send what has no copy by the strictest settings known.
		return fmt.Sprintf("%v, because the folder %s %s; make the files %s and %s beside it this user's again and then the folder, or remove all three in that order and the copies are fetched again "+
			"(either usually needs the rights of whoever made them, such as a run as root or a container that mounts the config folder)", u.unknown, u.File, u.how, lockName, numberName)
	}
	return fmt.Sprintf("%v, because %s %s; remove the file to end this, and %s", u.unknown, u.File, u.how, u.after)
}

func (u *Unreadable) Unwrap() error { return u.unknown }

var errCopyUnknown = errors.New("the settings of a repository are not known")

func unreadableCopy(slug string) error {
	return &Unreadable{copiesName + "/" + slug + ".json", "cannot be read", errCopyUnknown, "the copy is fetched again"}
}

// unreadableCopies is for the folder of the copies, that cannot be listed or entered because
// of err. What is in it cannot be told, so no file is named.
func unreadableCopies(err error) error {
	return &Unreadable{File: copiesName, how: why(err), unknown: errCopyUnknown}
}

func unreadableFolders(how string) error {
	return &Unreadable{FoldersFile, how, ErrFoldersUnknown, "the folders are kept again at the next hook in each checkout"}
}

func unreadableDecisions(how string, unknown error) error {
	return &Unreadable{DecisionsFile, how, unknown, "the decisions must be made again"}
}

// Unreadable is the error for a copy of slug that is there and cannot be read, or nil. When
// the folder of the copies hides whether it is there, the error is for the folder.
func (s Store) Unreadable(slug string) error {
	if _, err := s.read(slug); err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	there, err := s.There(slug)
	if there {
		return unreadableCopy(slug)
	}
	return err
}

// There reports whether there is a file of a copy for slug. The error, an Unreadable, is for
// the folder of the copies, when it cannot be told.
func (s Store) There(slug string) (bool, error) {
	_, err := os.Lstat(s.Path(slug))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENAMETOOLONG): // no file has such a name
		return false, nil
	}
	return false, unreadableCopies(err)
}

// why is err, of a read, without the path in it.
func why(err error) string {
	if said := FileError(err); said != nil {
		err = said
	}
	return fmt.Sprintf("cannot be read (%v)", err)
}
