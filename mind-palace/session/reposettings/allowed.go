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

	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

// errDamagedDecisions is a file of the decisions of which not all can be read.
var errDamagedDecisions = errors.New("the decisions about checkouts cannot all be read")

// Root is the folder of a checkout that a decision is for: the top folder of the
// repository that dir is in, else dir, absolute and without symlinks. Those stay when
// the file system does not answer soon; a decision is then not found.
func Root(ctx context.Context, dir string) string {
	root, _ := Top(ctx, dir)
	return root
}

// Top is Root, and whether git named the top folder: outside a working tree it does not,
// nor when it fails.
func Top(ctx context.Context, dir string) (root string, named bool) {
	if top := gitinfo.Root(ctx, dir); top != "" {
		dir, named = top, true
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if resolved, told := realpath.Of(ctx, dir, false); told {
		dir = resolved
	}
	return dir, named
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

// complete reports whether d names all five parts of its question. Without one it would
// answer for whatever else lacks the same part.
func (d Decision) complete() bool {
	return d.Identity.Server != "" && d.Identity.Credential != "" && d.Root != "" && d.Slug != "" && d.Authority != ""
}

// Decided is what was said about a checkout; of a yes and a no to one question the no
// holds. decided is false when nothing was said, when a part of the question is empty,
// and when the decisions cannot be read.
func (s Store) Decided(id Identity, root, slug, authority string) (allowed, decided bool) {
	allowed, decided, _ = s.decided(id, root, slug, authority)
	return allowed, decided
}

// Allowed is whether there is a yes, as in Decided. The error says that there can be a
// decision which could not be read, so that false is no answer.
func (s Store) Allowed(id Identity, root, slug, authority string) (bool, error) {
	allowed, decided, err := s.decided(id, root, slug, authority)
	if decided {
		err = nil
	}
	return allowed, err
}

// MayBeAllowed reports whether there is a yes for the checkout at root and the project slug,
// whoever's settings it is for: without an answer nothing says whose they would be. It is
// true as well when the decisions cannot be read.
func (s Store) MayBeAllowed(id Identity, root, slug string) bool {
	list, err := s.decisions()
	return err != nil || slices.ContainsFunc(list, func(d Decision) bool {
		return d.Allowed && d.Identity == id && d.Root == root && d.Slug == slug
	})
}

// KnownAt is the projects that this machine wrote down for the checkout at root and the
// login id, sorted, each once: decided those with a yes or a no to their settings, and
// fromOrigin the others of which a folder is excluded there. As only a project that is not
// from the origin needs a yes, those are. The error says that it cannot be told.
func (s Store) KnownAt(id Identity, root string) (decided, fromOrigin []string, err error) {
	list, err := s.decisions()
	if err != nil {
		return nil, nil, errDamagedDecisions // without a path
	}
	for _, d := range list {
		if d.Identity == id && d.Root == root {
			decided = append(decided, d.Slug)
		}
	}
	excluding, err := s.known()
	if err != nil {
		return nil, nil, err
	}
	for _, p := range excluding {
		if p.Identity == id && p.Root == root && !slices.Contains(decided, p.Slug) {
			fromOrigin = append(fromOrigin, p.Slug)
		}
	}
	return sortedOnce(decided), sortedOnce(fromOrigin), nil
}

// decided is Decided, with the error of decisions.
func (s Store) decided(id Identity, root, slug, authority string) (allowed, decided bool, err error) {
	question := Decision{Identity: id, Root: root, Slug: slug, Authority: authority}
	if !question.complete() {
		return false, false, nil
	}
	list, err := s.decisions()
	for _, d := range list {
		if !d.about(question) {
			continue
		}
		if !d.Allowed {
			return false, true, err
		}
		decided = true
	}
	return decided, decided, err
}

// Decide records d in place of an earlier answer to the same question. d must name all
// five parts of it. Unless current, which it asks under the lock, is the identity of d,
// it writes nothing and returns ErrNotLinked: a yes that is given while the machine is
// unlinked must not hold after that.
func (s Store) Decide(ctx context.Context, d Decision, current func() (Identity, bool)) error {
	if !d.complete() {
		return errors.New("a decision needs the server, the account, the root, the slug and the authority it is for")
	}
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	if id, linked := current(); !linked || id != d.Identity {
		return ErrNotLinked
	}
	list, err := s.decisions()
	if err != nil && !errors.Is(err, errDamagedDecisions) {
		return err
	}
	data, err := json.Marshal(append(slices.DeleteFunc(list, d.about), d))
	if err != nil {
		return err
	}
	return statefile.WriteFile(filepath.Join(s.Dir, allowedName), data)
}

// decisions is each decision in the file that decodes alone and is complete: nothing
// without the file. With errDamagedDecisions there was something else in it, or no list;
// Decide then writes it anew.
func (s Store) decisions() ([]Decision, error) {
	if err := s.checkDir(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, allowedName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []json.RawMessage
	if json.Unmarshal(data, &entries) != nil {
		return nil, errDamagedDecisions
	}
	var list []Decision
	for _, entry := range entries {
		var d Decision
		if json.Unmarshal(entry, &d) != nil || !d.complete() {
			err = errDamagedDecisions
			continue
		}
		list = append(list, d)
	}
	return list, err
}
