package reposettings

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

func TestWhatCannotBeWrittenLasts(t *testing.T) {
	denied := &fs.PathError{Op: "open", Path: "/home/u/clued/x.123.tmp", Err: fs.ErrPermission}
	for name, tc := range map[string]struct {
		err   error
		lasts bool
	}{
		"no error":         {nil, false},
		"denied":           {fmt.Errorf("lock: %w", denied), true},
		"the time is over": {fmt.Errorf("lock: %w", context.DeadlineExceeded), false},
		"a held lock":      {ErrLocked, false},
		"another login":    {ErrNotLinked, false},
	} {
		got := CannotWrite("a file", tc.err)
		if (Lasts(got) != nil) != tc.lasts || !errors.Is(got, tc.err) {
			t.Errorf("%s: %v lasts %v, want %v", name, got, Lasts(got) != nil, tc.lasts)
		}
		if got != nil && strings.Contains(got.Error(), "/home") {
			t.Errorf("%s: %v holds a path", name, got)
		}
	}
	// What stands in the place of a file is named, since the folder is not what is wrong.
	dir := t.TempDir()
	if err := (Store{Dir: dir + "/a"}).writeNumber(1); Lasts(err) == nil || !strings.Contains(err.Error(), numberName) || strings.Contains(err.Error(), dir) {
		t.Errorf("no folder: %v, want the name of the file", err)
	}
	if err := statefile.WriteFile(dir+"/b", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := (Store{Dir: dir + "/b"}).Begin(t.Context()); Lasts(err) == nil {
		t.Errorf("a file in place of the folder: %v, want it to last", err)
	}
}

func TestWhyGitFailed(t *testing.T) {
	ended := func(text string) error { return fmt.Errorf("git remote: %w: %s", &exec.ExitError{}, text) }
	for want, err := range map[string]error{
		"git cannot be started": Lasts(GitFailed(fmt.Errorf("git: %w", exec.ErrNotFound), "/src/shop", false)),
		"safe.directory …/shop": GitFailed(ended("fatal: detected dubious ownership in repository at '/src/shop'\n\tgit config --global --add safe.directory /src/shop"), "/src/shop", false),
		"refuses the owner":     GitFailed(ended("fatal: detected dubious ownership in repository at '/src/shop'"), "/src/shop", false),
		"does not name":         GitFailed(nil, "/src/shop", false),
		"has an origin":         GitFailed(ended("usage"), "/src/shop", true),
	} {
		if Lasts(err) == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "/src") {
			t.Errorf("%v, want %q without a path", err, want)
		}
	}
}
