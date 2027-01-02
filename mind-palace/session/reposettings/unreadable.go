package reposettings

import (
	"errors"
	"fmt"
	"io/fs"
)

// The files beside the clued config file that stay until somebody removes them.
const (
	DecisionsFile = "repositories-allowed.json"
	FoldersFile   = "repositories-folders.json"
)

// Unreadable is a file of this package that is there and cannot be read, or not all of it.
// It ends only when the file goes or is written again. Its text names the file as it is
// called below the folder of the config file, and says what removing it does.
type Unreadable struct {
	File    string // below Store.Dir, with a slash
	how     string
	unknown error
	after   string
}

func (u *Unreadable) Error() string {
	return fmt.Sprintf("%v, because %s %s; remove the file to end this, and %s", u.unknown, u.File, u.how, u.after)
}

func (u *Unreadable) Unwrap() error { return u.unknown }

var errCopyUnknown = errors.New("the settings of a repository are not known")

func unreadableCopy(slug string) error {
	return &Unreadable{copiesName + "/" + slug + ".json", "cannot be read", errCopyUnknown, "the copy is fetched again"}
}

func unreadableFolders(how string) error {
	return &Unreadable{FoldersFile, how, ErrFoldersUnknown, "the folders are kept again at the next hook in each checkout"}
}

func unreadableDecisions(how string, unknown error) error {
	return &Unreadable{DecisionsFile, how, unknown, "the decisions must be made again"}
}

// Unreadable is the error for a copy of slug that is there and cannot be read, or nil.
func (s Store) Unreadable(slug string) error {
	if _, err := s.read(slug); err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return unreadableCopy(slug)
}

// why is err, of a read, without the path in it.
func why(err error) string {
	if said := fileError(err); said != nil {
		err = said
	}
	return fmt.Sprintf("cannot be read (%v)", err)
}
