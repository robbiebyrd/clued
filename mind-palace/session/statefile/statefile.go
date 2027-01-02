// Package statefile writes the small files that clued's processes keep beside the
// config file, and holds the locks under which they write them.
package statefile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

var rename atomic.Pointer[func(from, to string) error]

// ReplaceRename has WriteFile call with in place of os.Rename, until restore. It is for tests,
// of a file that can never be replaced, which only another user can make.
func ReplaceRename(with func(from, to string) error) (restore func()) {
	old := rename.Swap(&with)
	return func() { rename.Store(old) }
}

// WriteFile writes a file with mode 0600 through a temporary one in the same
// directory and renames it over the old one, so a reader never sees a partial file.
func WriteFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	move := os.Rename
	if with := rename.Load(); with != nil {
		move = *with
	}
	if err := move(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// StaleAfter is how old a lock file must be before another run reclaims it:
// a hook run --background that holds a lock for longer has died.
const StaleAfter = 60 * time.Second

// File is a lock file that this run created, with owner as its content; nil
// is no lock.
type File struct{ path, owner string }

// Mine reports whether the lock file is still the one this run created. A run
// that was stopped for longer than StaleAfter can have lost it.
func (l *File) Mine() bool {
	if l == nil {
		return false
	}
	owner, err := os.ReadFile(l.path)
	return err == nil && string(owner) == l.owner
}

func (l *File) Release() {
	if l.Mine() {
		os.Remove(l.path)
	}
}

// Acquire creates the lock file exclusively. held reports that another
// run holds it; a lock older than StaleAfter is removed and taken once. The
// lock's release removes the file and is safe to call when held is true.
func Acquire(path string) (lock *File, held bool, err error) {
	for attempt := 0; ; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			lock := &File{path: path, owner: fmt.Sprintf("%d %d", os.Getpid(), time.Now().UnixNano())}
			_, err := f.WriteString(lock.owner)
			if err = errors.Join(err, f.Close()); err != nil {
				os.Remove(path)
				return nil, false, err
			}
			return lock, false, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, false, err
		}
		info, serr := os.Stat(path)
		if serr != nil && !errors.Is(serr, os.ErrNotExist) {
			return nil, false, serr
		}
		if attempt > 0 || (serr == nil && time.Since(info.ModTime()) < StaleAfter) {
			return nil, true, nil
		}
		// Stale (or gone between the two calls): remove and try once more.
		if rerr := os.Remove(path); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return nil, false, rerr
		}
	}
}

// WaitLock takes the lock at path, waiting for it until the time given, or
// until leave, which can be nil, says so.
func WaitLock(ctx context.Context, path string, until time.Time, leave func() bool) (release func(), held bool, err error) {
	for {
		release, held, err = TryLock(path)
		if err != nil || !held || !time.Now().Before(until) || ctx.Err() != nil || leave != nil && leave() {
			return release, held, err
		}
		select {
		case <-ctx.Done():
		case <-time.After(20 * time.Millisecond):
		}
	}
}
