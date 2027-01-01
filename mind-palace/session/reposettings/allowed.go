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

	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

// Root is the folder of a checkout that a decision is for: the top folder of the
// repository that dir is in, else dir, absolute and without symlinks.
func Root(ctx context.Context, dir string) string {
	if top := gitinfo.Root(ctx, dir); top != "" {
		dir = top
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return dir
}

// Decision is the yes or no to the settings of a project in a checkout whose slug is
// not from its origin. It holds for five parts alone, the server and the account of
// Identity, Root, Slug and Authority: when one differs, the client asks again.
type Decision struct {
	Identity  Identity  `json:"identity"`
	Root      string    `json:"root"` // as Root gives it
	Slug      string    `json:"slug"`
	Authority string    `json:"authority"` // as Answer.Authority names it
	Allowed   bool      `json:"allowed"`
	At        time.Time `json:"at"`
}

// about reports whether d and o answer one question.
func (d Decision) about(o Decision) bool {
	return d.Identity == o.Identity && d.Root == o.Root && d.Slug == o.Slug && d.Authority == o.Authority
}

// Decided is what was said about a checkout. decided is false when nothing was, and
// when the decisions cannot be read.
func (s Store) Decided(id Identity, root, slug, authority string) (allowed, decided bool) {
	list, _ := s.decisions()
	i := slices.IndexFunc(list, Decision{Identity: id, Root: root, Slug: slug, Authority: authority}.about)
	if i < 0 {
		return false, false
	}
	return list[i].Allowed, true
}

// Decide records d in place of an earlier answer to the same question.
func (s Store) Decide(ctx context.Context, d Decision) error {
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	list, err := s.decisions()
	if err != nil {
		return err
	}
	data, err := json.Marshal(append(slices.DeleteFunc(list, d.about), d))
	if err != nil {
		return err
	}
	return statefile.WriteFile(filepath.Join(s.Dir, allowedName), data)
}

// decisions is what the file of the decisions holds: nothing without the file, and
// nothing when it does not decode as a whole, which Decide then writes anew.
func (s Store) decisions() ([]Decision, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir, allowedName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Decision
	if json.Unmarshal(data, &list) != nil {
		return nil, nil
	}
	return list, nil
}
