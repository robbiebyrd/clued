//go:build unix

package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// An event that names no file is stored when no folder has one of its session,
// and waits when an error can hide it.
func TestTheSearchByTheSessionsName(t *testing.T) {
	for name, c := range map[string]struct {
		make  func(projects string) error
		root  bool // root opens it
		waits bool
	}{
		"no projects directory": {make: os.Remove},
		"nothing in it":         {make: func(string) error { return nil }},
		"a plain file in it":    {make: func(p string) error { return os.WriteFile(filepath.Join(p, "notes"), nil, 0o600) }},
		"a link to a plain file": {make: func(p string) error {
			return errors.Join(os.WriteFile(p+"-file", nil, 0o600), os.Symlink(p+"-file", filepath.Join(p, "l")))
		}},
		"a link to nothing":             {make: func(p string) error { return os.Symlink("gone", filepath.Join(p, "l")) }},
		"a folder that is closed":       {root: true, make: func(p string) error { return os.Mkdir(filepath.Join(p, "q"), 0) }},
		"the directory is closed":       {root: true, waits: true, make: func(p string) error { return os.Chmod(p, 0) }},
		"the directory is a file":       {waits: true, make: func(p string) error { return errors.Join(os.Remove(p), os.WriteFile(p, nil, 0o600)) }},
		"an entry that leads to itself": {waits: true, make: func(p string) error { return os.Symlink("l", filepath.Join(p, "l")) }},
		"a file that leads to itself": {waits: true, make: func(p string) error {
			return errors.Join(os.Mkdir(filepath.Join(p, "q"), 0o700), os.Symlink("s1.jsonl", filepath.Join(p, "q", "s1.jsonl")))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			if c.root && os.Geteuid() == 0 {
				t.Skip("root opens every folder")
			}
			f := newGateFixture(t, linestore.Wrap(memsession.New()), nil)
			projects := filepath.Join(f.tmp, "projects")
			if err := errors.Join(os.Mkdir(projects, 0o700), c.make(projects)); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(projects, 0o700) })
			f.sendDoc(t, prompt("/work", "", "first"))
			if !c.waits {
				f.stores(t, "first")
				return
			}
			f.stores(t)
			if n := f.inLog(t); n != 1 {
				t.Errorf("%d events wait", n)
			}
			f.waiting(t, "s1")
		})
	}
}
