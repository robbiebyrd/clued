package reposettings

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// errDamagedFolders is a file of the folders of which not all can be read. It is told
// once, since the file is then written anew.
var errDamagedFolders = errors.New("the excluded folders of other checkouts were damaged; each counts again after the next hook there")

// goneWait is how long KeepFolders waits for the file system to say which checkouts are
// gone.
const goneWait = 250 * time.Millisecond * timescale.Factor

// checkoutFolders is the folders that the copy for the checkout at Root adds to
// excludePaths, sorted, each once.
type checkoutFolders struct {
	Identity Identity `json:"identity"`
	Root     string   `json:"root"` // as Root gives it
	Folders  []string `json:"folders"`
}

// Excluded is the folders that the copy adds to excludePaths in this checkout, as they
// are in Config, without those that the machine's own list has; nil when it adds none.
func (a Applied) Excluded() []string {
	var folders []string
	for _, c := range a.Changes {
		if c.Key != "excludePaths" {
			continue
		}
		all, _ := c.Value.([]string)
		for _, folder := range all[max(len(all)-len(c.From), 0):] {
			if !slices.Contains(a.Own.ExcludePaths, folder) {
				folders = append(folders, folder)
			}
		}
	}
	return folders
}

// Told reports whether the copy says which folders it adds, if only that there are none:
// whether the server answered id about it. A copy that was damaged, and then written
// anew by a request without an answer, does not.
func (c Copy) Told(id Identity) bool { return c.Identity == id && c.Fetch > 0 }

// JoinFolders is the excludePaths of every process of a linked machine: own, the
// machine's entries, and then the folders that it does not hold, sorted, each once. What
// is known of a session is kept under the hash of this list, so no process may have them
// in another order.
func JoinFolders(own, folders []string) []string {
	add := slices.DeleteFunc(sortedOnce(folders), func(folder string) bool { return slices.Contains(own, folder) })
	if len(add) == 0 {
		return own
	}
	return append(slices.Clip(own), add...)
}

func sortedOnce(folders []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(folders)))
}

// Folders is the folders of every checkout that this machine keeps for the login id,
// sorted, each once. It is nil without the file, for a file of another login and for one
// that cannot be read.
func (s Store) Folders(id Identity) []string {
	list, _, _ := s.checkouts()
	var folders []string
	for _, c := range list {
		if c.Identity == id {
			folders = append(folders, c.Folders...)
		}
	}
	return sortedOnce(folders)
}

// KeepFolders makes folders those of the checkout root; none removes the checkout. When
// the file holds them already it writes nothing and takes no lock. A write drops the
// checkouts of another login and those whose folder is gone. Unless current, which it
// asks under the lock, is id, it writes nothing and returns ErrNotLinked. A file that
// cannot be read stays as it is, and is an error; so is a damaged one, which is written
// anew with what could be read of it.
func (s Store) KeepFolders(ctx context.Context, id Identity, root string, folders []string, current func() (Identity, bool)) error {
	folders = sortedOnce(folders)
	// same reports whether there is nothing to write.
	same := func(list []checkoutFolders, damaged bool) bool {
		var kept []string
		for _, c := range list {
			if c.Identity == id && c.Root == root {
				kept = c.Folders
			}
		}
		return !damaged && slices.Equal(kept, folders)
	}
	list, damaged, err := s.checkouts()
	if err != nil || same(list, damaged) {
		return err
	}
	// Before the lock, which nobody may hold while a file system does not answer.
	var others []string
	for _, c := range list {
		if c.Identity == id && c.Root != root {
			others = append(others, c.Root)
		}
	}
	gone := goneOf(ctx, others)
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	if now, linked := current(); !linked || now != id {
		return ErrNotLinked
	}
	list, damaged, err = s.checkouts()
	if err != nil || same(list, damaged) {
		return err
	}
	list = slices.DeleteFunc(list, func(c checkoutFolders) bool {
		return c.Identity != id || c.Root == root || slices.Contains(gone, c.Root)
	})
	if len(folders) > 0 {
		list = append(list, checkoutFolders{Identity: id, Root: root, Folders: folders})
	}
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err := statefile.WriteFile(filepath.Join(s.Dir, foldersName), data); err != nil {
		return err
	}
	if damaged {
		return errDamagedFolders
	}
	return nil
}

// goneOf is those of the folders that are not there any more. One of which the file
// system does not say so, or not within goneWait, is not among them.
func goneOf(ctx context.Context, folders []string) []string {
	if len(folders) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, goneWait)
	defer cancel()
	type look struct {
		folder string
		gone   bool
	}
	looks := make(chan look, len(folders)) // so that a late one holds up nothing
	for _, folder := range folders {
		go func() {
			_, err := os.Stat(folder)
			looks <- look{folder, errors.Is(err, fs.ErrNotExist)}
		}()
	}
	var gone []string
	for range folders {
		select {
		case l := <-looks:
			if l.gone {
				gone = append(gone, l.folder)
			}
		case <-ctx.Done():
			return gone
		}
	}
	return gone
}

// checkouts is each entry in the file that decodes alone and names its checkout: nothing
// without the file. damaged reports that there was something else in it.
func (s Store) checkouts() (list []checkoutFolders, damaged bool, err error) {
	if err := s.checkDir(); err != nil {
		return nil, false, err
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, foldersName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var entries []json.RawMessage
	if json.Unmarshal(data, &entries) != nil {
		return nil, true, nil
	}
	for _, entry := range entries {
		var c checkoutFolders
		if json.Unmarshal(entry, &c) != nil || c.Root == "" || c.Identity == (Identity{}) {
			damaged = true
			continue
		}
		list = append(list, c)
	}
	return list, damaged, nil
}
