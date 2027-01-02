package reposettings

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

// What can pass by itself does not last, whatever the file system calls it.
func TestWhatCannotBeWrittenLasts(t *testing.T) {
	of := func(no error) error {
		return fmt.Errorf("lock: %w", &fs.PathError{Op: "open", Path: "/home/u/clued/x.123.tmp", Err: no})
	}
	for name, tc := range map[string]struct {
		err   error
		lasts bool
	}{
		"no error":                 {nil, false},
		"no permission":            {of(syscall.EACCES), true},
		"not permitted":            {of(syscall.EPERM), true},
		"a read-only file system":  {of(syscall.EROFS), true},
		"a file as a folder":       {of(syscall.ENOTDIR), true},
		"a folder as a file":       {of(syscall.EISDIR), true},
		"a rename over a folder":   {&os.LinkError{Op: "rename", Old: "/home/a", New: "/home/b", Err: syscall.EEXIST}, true},
		"a name that is too long":  {of(syscall.ENAMETOOLONG), true},
		"a loop of links":          {of(syscall.ELOOP), true},
		"a full disk":              {of(syscall.ENOSPC), false},
		"too many open files":      {of(syscall.EMFILE), false},
		"try again":                {of(syscall.EAGAIN), false},
		"an interrupted call":      {of(syscall.EINTR), false},
		"an input or output error": {of(syscall.EIO), false},
		"a folder that is gone":    {of(syscall.ENOENT), false}, // the store makes its folders itself
		"the time is over":         {fmt.Errorf("lock: %w", context.DeadlineExceeded), false},
		"a held lock":              {ErrLocked, false},
		"another login":            {ErrNotLinked, false},
	} {
		got := cannotWrite("a file", "so nothing is kept", tc.err)
		if (Lasts(got) != nil) != tc.lasts || !errors.Is(got, tc.err) {
			t.Errorf("%s: %v lasts %v, want %v", name, got, Lasts(got) != nil, tc.lasts)
		}
		if got != nil && (strings.Contains(got.Error(), "/home") || strings.Contains(got.Error(), ".tmp")) {
			t.Errorf("%s: %v holds a path", name, got)
		}
	}
	// What stands in the place of a file is named, since the folder is not what is wrong.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, numberName), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := (Store{Dir: dir}).writeNumber(1); Lasts(err) == nil || !strings.Contains(err.Error(), numberName) || strings.Contains(err.Error(), dir) {
		t.Errorf("a folder in place of the number: %v, want it to last, with the name of the file", err)
	}
	if err := statefile.WriteFile(dir+"/b", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := (Store{Dir: dir + "/b"}).Begin(t.Context()); Lasts(err) == nil {
		t.Errorf("a file in place of the folder: %v, want it to last", err)
	}
}

func TestWhyGitFailed(t *testing.T) {
	ended := func(text string) error {
		err := exec.Command(os.Args[0], "-test.run=NoSuchTest", "-no-such-flag").Run() // ends with a code of its own
		if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() <= 0 {
			t.Fatal(err)
		}
		return fmt.Errorf("git remote: %w: %s", err, text)
	}
	for want, err := range map[string]error{
		"git cannot be started": Lasts(GitFailed(fmt.Errorf("git: %w", exec.ErrNotFound), "/src/shop", false)),
		"cannot be started, so": GitFailed(fmt.Errorf("git: %w", &fs.PathError{Op: "fork/exec", Path: "/src/git", Err: syscall.EACCES}), "/src/shop", false),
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

// A git that could not run this time, or that something ended, has said nothing.
func TestAGitThatCanWorkTheNextTimeDoesNotLast(t *testing.T) {
	for name, err := range map[string]error{
		"no fork":          fmt.Errorf("git: %w", &fs.PathError{Op: "fork/exec", Path: "/src/git", Err: syscall.EAGAIN}),
		"no memory":        fmt.Errorf("git: %w", &fs.PathError{Op: "fork/exec", Path: "/src/git", Err: syscall.ENOMEM}),
		"ended by another": fmt.Errorf("git: %w: fatal: detected dubious ownership", exec.Command("sh", "-c", "kill -KILL $$").Run()),
	} {
		if exit, ok := errors.AsType[*exec.ExitError](err); name == "ended by another" && (!ok || exit.ExitCode() >= 0) {
			continue // a system without signals
		}
		if got := GitFailed(err, "/src/shop", true); Lasts(got) != nil || strings.Contains(got.Error(), "/src") {
			t.Errorf("%s: %v, want it to wait, without a path", name, got)
		}
	}
}
