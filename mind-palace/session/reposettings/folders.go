package reposettings

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

// ErrFoldersUnknown is a file of the folders that is there and cannot be read, or not all
// of it. Nobody writes over it then: what it says of other repositories would be lost.
var ErrFoldersUnknown = errors.New("the excluded folders of other repositories are not known")

// projectFolders is the folders that the copy for the project Slug adds to excludePaths
// in the checkout at Root, sorted, each once. A checkout can answer for more than one
// project, as with a configuration of its own in a subfolder.
type projectFolders struct {
	Identity Identity `json:"identity"`
	Root     string   `json:"root"` // as Root gives it
	Slug     string   `json:"slug"`
	Folders  []string `json:"folders,omitempty"`
	// Retired is the folders that it excluded once and does not now, sorted by folder.
	Retired []retired `json:"retired,omitempty"`
}

type retired struct {
	Folder string    `json:"folder"`
	Since  time.Time `json:"since"`
}

// RetiredFolder is a folder that Clued Cloud no longer excludes for the project Slug in
// the checkout at Root. It is still excluded, since a session that was in it would else be
// sent with its lines from there, until the user was told (FreeFolders).
type RetiredFolder struct {
	Root, Slug, Folder string
	Since              time.Time
}

// sound reports whether p is as KeepFolders writes one.
func (p projectFolders) sound() bool {
	return p.Identity.Server != "" && p.Identity.Credential != "" && p.Root != "" && p.Slug != "" && len(p.Folders)+len(p.Retired) > 0
}

// with is p once its copy excludes folders, which are sorted, at now.
func (p projectFolders) with(folders []string, now time.Time) projectFolders {
	var old []retired
	for _, r := range p.Retired {
		if !slices.Contains(folders, r.Folder) {
			old = append(old, r)
		}
	}
	for _, folder := range p.Folders {
		if !slices.Contains(folders, folder) {
			old = append(old, retired{folder, now})
		}
	}
	slices.SortFunc(old, func(a, b retired) int { return cmp.Compare(a.Folder, b.Folder) })
	p.Folders, p.Retired = folders, old
	return p
}

// Excluded is every folder that the copy excludes in this checkout, as its entries are
// resolved there, also one that the machine's own list has; nil without any.
func (a Applied) Excluded() []string { return slices.Clone(a.excluded) }

// Told reports whether the copy says which folders it excludes, if only that there are
// none: whether the server answered id about it. A copy that was damaged, and then written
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

// Folders is the folders that this machine keeps for the login id, of every checkout and
// project, the retired ones too, sorted, each once. It is nil without the file and for a
// file of another login, and ErrFoldersUnknown (wrapped) for one that cannot be read.
func (s Store) Folders(id Identity) ([]string, error) {
	list, err := s.known()
	var folders []string
	for _, p := range list {
		if p.Identity == id {
			folders = append(folders, p.Folders...)
			for _, r := range p.Retired {
				folders = append(folders, r.Folder)
			}
		}
	}
	return sortedOnce(folders), err
}

// Retired is those of Folders that no longer are in the answer they came with, by root,
// slug and folder. The error is that of Folders.
func (s Store) Retired(id Identity) ([]RetiredFolder, error) {
	list, err := s.known()
	var folders []RetiredFolder
	for _, p := range list {
		if p.Identity == id {
			for _, r := range p.Retired {
				folders = append(folders, RetiredFolder{Root: p.Root, Slug: p.Slug, Folder: r.Folder, Since: r.Since})
			}
		}
	}
	slices.SortFunc(folders, func(a, b RetiredFolder) int {
		return cmp.Or(cmp.Compare(a.Root, b.Root), cmp.Compare(a.Slug, b.Slug), cmp.Compare(a.Folder, b.Folder))
	})
	return folders, err
}

// KeepFolders makes folders those that the copy for the project slug excludes in the
// checkout root. One that the copy excluded before is retired, not removed. When the file
// says that already it writes nothing and takes no lock. Unless current, which it asks
// under the lock, is id, it writes nothing and returns ErrNotLinked; nor does it write
// over a file that cannot be read, which is ErrFoldersUnknown.
func (s Store) KeepFolders(ctx context.Context, id Identity, root, slug string, folders []string, current func() (Identity, bool)) error {
	folders = sortedOnce(folders)
	return s.changeFolders(ctx, id, current, func(list []projectFolders) ([]projectFolders, bool) {
		at := slices.IndexFunc(list, func(p projectFolders) bool { return p.Identity == id && p.Root == root && p.Slug == slug })
		if at < 0 {
			return append(list, projectFolders{Identity: id, Root: root, Slug: slug, Folders: folders}), len(folders) > 0
		}
		if slices.Equal(list[at].Folders, folders) {
			return list, false
		}
		list[at] = list[at].with(folders, s.now())
		return list, true
	})
}

// FreeFolders removes the folders of shown, as Retired gave them when the user was told. One that
// was excluded again since stays, also when it is retired once more. The errors are those
// of KeepFolders.
func (s Store) FreeFolders(ctx context.Context, id Identity, shown []RetiredFolder, current func() (Identity, bool)) error {
	return s.changeFolders(ctx, id, current, func(list []projectFolders) ([]projectFolders, bool) {
		changed := false
		for i, p := range list {
			if p.Identity != id {
				continue
			}
			left := slices.DeleteFunc(slices.Clone(p.Retired), func(r retired) bool {
				return slices.ContainsFunc(shown, func(f RetiredFolder) bool {
					return f.Root == p.Root && f.Slug == p.Slug && f.Folder == r.Folder && f.Since.Equal(r.Since)
				})
			})
			changed = changed || len(left) < len(p.Retired)
			list[i].Retired = left
		}
		return list, changed
	})
}

// changeFolders writes what change makes of the file's entries, unless it reports no
// change. It asks once without the lock, and then again under it. A write drops the
// entries of another login than id, and those without a folder.
func (s Store) changeFolders(ctx context.Context, id Identity, current func() (Identity, bool), change func([]projectFolders) ([]projectFolders, bool)) error {
	if err := s.checkDir(); err != nil {
		return err
	}
	list, err := s.known()
	if err != nil {
		return err
	}
	if _, changed := change(list); !changed {
		return nil
	}
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	if now, linked := current(); !linked || now != id {
		return ErrNotLinked
	}
	if list, err = s.known(); err != nil {
		return err
	}
	list, changed := change(list)
	if !changed {
		return nil
	}
	data, err := json.Marshal(slices.DeleteFunc(list, func(p projectFolders) bool { return p.Identity != id || !p.sound() }))
	if err != nil {
		return err
	}
	return statefile.WriteFile(filepath.Join(s.Dir, foldersName), data)
}

// known is the entries of the file, none without one and in a relative folder. The error
// is ErrFoldersUnknown, without the path of the file.
func (s Store) known() ([]projectFolders, error) {
	if s.checkDir() != nil {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, foldersName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		if e, ok := errors.AsType[*fs.PathError](err); ok {
			err = e.Err
		}
		return nil, fmt.Errorf("%s cannot be read (%v): %w", foldersName, err, ErrFoldersUnknown)
	}
	var list []projectFolders
	if json.Unmarshal(data, &list) != nil || list == nil || !allSound(list) {
		return nil, fmt.Errorf("%s is damaged: %w", foldersName, ErrFoldersUnknown)
	}
	return list, nil
}

func allSound(list []projectFolders) bool {
	return !slices.ContainsFunc(list, func(p projectFolders) bool { return !p.sound() })
}
