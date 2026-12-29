package catchup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// state is what one session's catch-up remembers between hooks, stored as
// <stateDir>/<sid>.json. A missing file is the zero state.
type state struct {
	Offset    int64                     `json:"offset"`
	Seq       int                       `json:"seq"`
	Model     string                    `json:"model,omitempty"` // the model the pushed lines last named
	Meta      map[string]any            `json:"meta,omitempty"`  // the session fields the pushed lines set (sidecar.Tracker.Known)
	Artifacts map[string]tail.FileStamp `json:"artifacts,omitempty"`
	// Refused lists artifacts the store rejected as too large; they keep
	// their stamp in Artifacts so they are retried only when the file changes.
	Refused map[string]bool `json:"refused,omitempty"`
	// Looked is Exclusion's, nil when nothing was looked through. An older clued
	// passes it over, and leaves it out of what it writes.
	Looked *looked `json:"looked,omitempty"`
}

func loadState(path string) (state, error) {
	var st state
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return state{}, fmt.Errorf("catch-up state %s: %w", path, err)
	}
	return st, nil
}

// saveEvery is how long a run goes on between two saves of its state, which
// names every file of the session, so that thousands of small files cost only a
// few writes. A run that is killed sends again what it stored since the last one.
var saveEvery = 250 * time.Millisecond

// errLockLost is the error of a run whose lock another one took over.
var errLockLost = errors.New("another run took over the lock of the catch-up; the state is left to it")

// saver writes the state of a run while the run has its lock.
type saver struct {
	lock *fileLock
	path string
	st   *state
	last time.Time
}

func (s *saver) save() error {
	if !s.lock.mine() {
		return errLockLost
	}
	err := saveState(s.path, *s.st)
	s.last = time.Now()
	return err
}

// saveDue saves when the last save is saveEvery ago. The save at the end of the
// run reports what fails here.
func (s *saver) saveDue() {
	if time.Since(s.last) >= saveEvery {
		_ = s.save()
	}
}

// saveState writes the state through a temporary file in the same directory
// and renames it over the old one, so a reader never sees a partial file.
func saveState(path string, st state) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeFile(path, data)
}

// writeFile is saveState's way to write a file, with mode 0600.
func writeFile(path string, data []byte) error {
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
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// staleAfter is how old a lock file must be before another run reclaims it:
// a hook run --background that holds a lock for longer has died.
const staleAfter = 60 * time.Second

// fileLock is a lock file that this run created, with owner as its content; nil
// is no lock.
type fileLock struct{ path, owner string }

// mine reports whether the lock file is still the one this run created. A run
// that was stopped for longer than staleAfter can have lost it.
func (l *fileLock) mine() bool {
	if l == nil {
		return false
	}
	owner, err := os.ReadFile(l.path)
	return err == nil && string(owner) == l.owner
}

func (l *fileLock) release() {
	if l.mine() {
		os.Remove(l.path)
	}
}

// acquireLock creates the lock file exclusively. held reports that another
// run holds it; a lock older than staleAfter is removed and taken once. The
// lock's release removes the file and is safe to call when held is true.
func acquireLock(path string) (lock *fileLock, held bool, err error) {
	for attempt := 0; ; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			lock := &fileLock{path: path, owner: fmt.Sprintf("%d %d", os.Getpid(), time.Now().UnixNano())}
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
		if attempt > 0 || (serr == nil && time.Since(info.ModTime()) < staleAfter) {
			return nil, true, nil
		}
		// Stale (or gone between the two calls): remove and try once more.
		if rerr := os.Remove(path); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return nil, false, rerr
		}
	}
}
