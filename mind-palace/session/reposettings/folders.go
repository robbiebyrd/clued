package reposettings

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

// ErrFoldersUnknown is a file of the folders that is there and cannot be read, or not all
// of it. Nobody writes over it then: what it says of other repositories would be lost.
var ErrFoldersUnknown = errors.New("the excluded folders of other repositories are not known")

// projectFolders is the folders that the copy for the project Slug excludes in the checkout
// at Root, sorted, each once, also one that the machine's own excludePaths has. A checkout can answer for more than one
// project, as with a configuration of its own in a subfolder.
type projectFolders struct {
	Identity Identity
	Root     string // as Root gives it
	Slug     string
	Folders  []string
	Retired  []retired // those that it excluded once and does not now, sorted by folder
}

type retired struct {
	Folder string
	Since  time.Time
	// Told is the events that told the user that it is free, none while nobody did. It is
	// excluded in the calls that go without that (Call), and its entry goes with the next
	// write once it can hold none.
	Told []Told
}

// over reports whether nothing of r is needed at now.
func (r retired) over(now time.Time) bool {
	return len(r.Told) > 0 && !slices.ContainsFunc(r.Told, func(t Told) bool { return now.Sub(t.At).Abs() < HoldFor })
}

// MarshalJSON writes each path so that it comes back byte for byte (pathText).
func (p projectFolders) MarshalJSON() ([]byte, error) {
	w := foldersOnDisk{Identity: p.Identity, Root: pathText(p.Root), Slug: p.Slug}
	for _, folder := range p.Folders {
		w.Folders = append(w.Folders, pathText(folder))
	}
	for _, r := range p.Retired {
		w.Retired = append(w.Retired, retiredOnDisk{pathText(r.Folder), r.Since, r.Told})
	}
	return json.Marshal(w)
}

// UnmarshalJSON reads what MarshalJSON writes.
func (p *projectFolders) UnmarshalJSON(data []byte) error {
	var w foldersOnDisk
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	*p = projectFolders{Identity: w.Identity, Root: string(w.Root), Slug: w.Slug}
	for _, folder := range w.Folders {
		p.Folders = append(p.Folders, string(folder))
	}
	for _, r := range w.Retired {
		p.Retired = append(p.Retired, retired{string(r.Folder), r.Since, r.Told})
	}
	return nil
}

// foldersOnDisk is projectFolders in the file.
type foldersOnDisk struct {
	Identity Identity        `json:"identity"`
	Root     pathText        `json:"root"`
	Slug     string          `json:"slug"`
	Folders  []pathText      `json:"folders,omitempty"`
	Retired  []retiredOnDisk `json:"retired,omitempty"`
}

type retiredOnDisk struct {
	Folder pathText  `json:"folder"`
	Since  time.Time `json:"since"`
	Told   []Told    `json:"told,omitempty"`
}

// pathText is a path in JSON: a string, and {"base64": "…"} for one that is no valid
// UTF-8, as JSON would change that.
type pathText string

type pathBytes struct {
	Base64 []byte `json:"base64"`
}

func (p pathText) MarshalJSON() ([]byte, error) {
	if utf8.ValidString(string(p)) {
		return json.Marshal(string(p))
	}
	return json.Marshal(pathBytes{[]byte(p)})
}

func (p *pathText) UnmarshalJSON(data []byte) error {
	if !bytes.HasPrefix(data, []byte("{")) {
		return json.Unmarshal(data, (*string)(p))
	}
	var b pathBytes
	err := json.Unmarshal(data, &b)
	*p = pathText(b.Base64)
	return err
}

// RetiredFolder is a folder that Clued Cloud no longer excludes for the project Slug in
// the checkout at Root. It is still excluded, since a session that was in it would else be
// sent with its lines from there, until the user was told (FreeFolders).
type RetiredFolder struct {
	Root, Slug, Folder string
	Since              time.Time
	// StillExcluded says that the copy of another checkout or project excludes it now, so
	// that it is not free once this one lets it go.
	StillExcluded bool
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
			old = append(old, retired{Folder: folder, Since: now})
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
// none: whether the server answered id about it. One that a request without an answer
// wrote does not, though its Fetch can be the number of another login's answer.
func (c Copy) Told(id Identity) bool {
	return c.Identity == id && c.Fetch > 0 && !c.OthersFetch
}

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
// project, the retired ones too, sorted, each once. One that was freed is among them as long
// as s.Call goes without that. It is nil without the file and for a
// file of another login, and ErrFoldersUnknown (wrapped) for one that cannot be read.
func (s Store) Folders(id Identity) ([]string, error) {
	list, err := s.known()
	var folders []string
	for _, p := range list {
		if p.Identity == id {
			folders = append(folders, p.Folders...)
			for _, r := range p.Retired {
				if len(r.Told) == 0 || s.Call.holdsAny(r.Told) {
					folders = append(folders, r.Folder)
				}
			}
		}
	}
	return sortedOnce(folders), err
}

// Retired is those of Folders that no longer are in the answer they came with and that were
// not freed, by root, slug and folder. The error is that of Folders.
func (s Store) Retired(id Identity) ([]RetiredFolder, error) {
	list, err := s.known()
	var folders []RetiredFolder
	for _, p := range list {
		if p.Identity == id {
			for _, r := range p.Retired {
				if len(r.Told) > 0 {
					continue
				}
				still := slices.ContainsFunc(list, func(o projectFolders) bool { return o.Identity == id && slices.Contains(o.Folders, r.Folder) })
				folders = append(folders, RetiredFolder{Root: p.Root, Slug: p.Slug, Folder: r.Folder, Since: r.Since, StillExcluded: still})
			}
		}
	}
	slices.SortFunc(folders, func(a, b RetiredFolder) int {
		return cmp.Or(cmp.Compare(a.Root, b.Root), cmp.Compare(a.Slug, b.Slug), cmp.Compare(a.Folder, b.Folder))
	})
	return folders, err
}

// StillExcludes gives what tells of a folder of Retired whether it is excluded all the
// same: by own, the machine's own excludePaths, or by a folder that a copy of the login id
// excludes now. It goes by the rule for the folder of a session, so an entry for a folder
// above counts. An entry for a symlink kept out what the link leads to as well, so that has
// to be excluded too. Where the file system does not say where a link leads, and for a glob
// that only a wider glob covers, it says no: a folder that is captured again has to be
// named. The error is that of Folders; what it tells is then of own alone.
func (s Store) StillExcludes(ctx context.Context, id Identity, own []string) (func(folder string) bool, error) {
	list, err := s.known()
	entries := slices.Clone(own)
	for _, p := range list {
		if p.Identity == id {
			entries = append(entries, p.Folders...)
		}
	}
	written, _ := redact.NewPaths(entries)
	rule := redact.FolderRule(entries)
	judged := func(path string) bool {
		excluded, err := rule.Judge(ctx, path)
		return err == nil && excluded
	}
	return func(folder string) bool {
		read, _ := redact.NewPaths([]string{folder})
		if rule == nil || len(read) != 1 {
			return false
		}
		if slices.Contains(written, read[0]) {
			return true
		}
		// A folder is a glob as the matcher reads it, and only one without a sign names
		// a place that can be judged: itself, or what it is below.
		for glob := read[0]; ; glob = filepath.Dir(glob) {
			if path, ok := unglob(glob); ok {
				real, told := realpath.Of(ctx, path, false)
				return told && judged(path) && judged(real)
			}
			if glob == filepath.Dir(glob) {
				return false
			}
		}
	}, err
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

// FreeFolders lets go the folders of shown, as Retired gave them when the user was told. They
// are excluded no longer but in the calls that go without what told says (Call). One that was
// excluded again since stays, also when it is retired once more. The errors are those of
// KeepFolders.
func (s Store) FreeFolders(ctx context.Context, id Identity, shown []RetiredFolder, told Told, current func() (Identity, bool)) error {
	return s.changeFolders(ctx, id, current, func(list []projectFolders) ([]projectFolders, bool) {
		changed := false
		for i, p := range list {
			if p.Identity != id {
				continue
			}
			list[i].Retired = slices.Clone(p.Retired)
			for j, r := range p.Retired {
				named := slices.ContainsFunc(shown, func(f RetiredFolder) bool {
					return f.Root == p.Root && f.Slug == p.Slug && f.Folder == r.Folder && f.Since.Equal(r.Since)
				})
				if named && !slices.ContainsFunc(r.Told, func(t Told) bool { return t.Event == told.Event }) {
					list[i].Retired[j].Told = append(slices.Clip(r.Told), told)
					changed = true
				}
			}
		}
		return list, changed
	})
}

// changeFolders writes what change makes of the file's entries, unless it reports no
// change. It asks once without the lock, and then again under it. A write drops the
// entries of another login than id, those without a folder, and the freed folders that no call
// can go without any more.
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
	now := s.now()
	for i := range list {
		list[i].Retired = slices.DeleteFunc(list[i].Retired, func(r retired) bool { return r.over(now) })
	}
	data, err := json.Marshal(slices.DeleteFunc(list, func(p projectFolders) bool { return p.Identity != id || !p.sound() }))
	if err != nil {
		return err
	}
	return cannotWrite(FoldersFile, "so the folders that are excluded here are not excluded in the other repositories until it can", statefile.WriteFile(filepath.Join(s.Dir, FoldersFile), data))
}

// known is the entries of the file, none without one and in a relative folder. The error
// is ErrFoldersUnknown, without the path of the file.
func (s Store) known() ([]projectFolders, error) {
	if s.checkDir() != nil {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, FoldersFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, unreadableFolders(why(err))
	}
	var list []projectFolders
	if json.Unmarshal(data, &list) != nil || list == nil || !allSound(list) {
		return nil, unreadableFolders("is damaged")
	}
	return list, nil
}

func allSound(list []projectFolders) bool {
	return !slices.ContainsFunc(list, func(p projectFolders) bool { return !p.sound() })
}
