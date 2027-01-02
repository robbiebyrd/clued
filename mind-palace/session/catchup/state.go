package catchup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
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
	// Moved says that the lines of the session, its subagents' too, were of folders with
	// more than one store (Paths.StoreFor). It stays so. An older clued passes it over, and
	// leaves it out of what it writes: a session without it has stayed when what a run sees
	// of it says so (tail.Folders).
	Moved bool `json:"moved,omitempty"`
	// Names is what the transcripts say of the files of the session, and how far they were
	// read for it (tail.Folders.Names). Without it, as an older clued leaves it, they are
	// read from the start once.
	Names *tail.Names `json:"names,omitempty"`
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
	lock *statefile.File
	path string
	st   *state
	last time.Time
}

func (s *saver) save() error {
	if !s.lock.Mine() {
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
	return statefile.WriteFile(path, data)
}
