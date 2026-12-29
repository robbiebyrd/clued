package catchup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
)

// In remote mode each hook is a new process, so a session that comes back after its
// marker went is judged by its events and its transcript, as a new one is.
func TestASessionThatComesBackAfterItsMarkerWent(t *testing.T) {
	f := newFixture(t)
	other := filepath.Join(filepath.Dir(f.transcript), "other.jsonl")
	write(t, f.transcript, inFolder("/work", 1))
	write(t, other, inFolder("/work", 1))
	judge := func(cwd string) error { return f.hook("/secret").MayStore(t.Context(), f.event(cwd)) }
	if err := judge("/secret"); !errors.Is(err, codex.ErrExcluded) {
		t.Fatal(err)
	}
	c := &exclusion.Cleaner{Dir: f.stateDir, ProjectsDir: f.projects, Waiting: func(func([]byte)) error { return nil }}
	clean := func(want int) {
		t.Helper()
		if n, err := c.Run(t.Context()); n != want || err != nil {
			t.Fatalf("%d markers went, want %d: %v", n, want, err)
		}
	}
	clean(0)
	marker := f.hook("/secret").marker(f.sid).Path
	old := func() {
		t.Helper()
		at := time.Now().Add(-31 * 24 * time.Hour)
		if err := errors.Join(os.Remove(f.transcript), os.Chtimes(marker, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	// One that goes on without a transcript keeps its marker.
	old()
	if err := judge("/work"); !errors.Is(err, codex.ErrExcluded) {
		t.Fatal(err)
	}
	clean(0)

	write(t, f.transcript, inFolder("/work", 1))
	old()
	clean(1)
	if err := judge("/work"); err != nil {
		t.Errorf("an event from another folder: %v", err)
	}
	write(t, f.transcript, inFolder("/secret", 1))
	if err := judge("/work"); !errors.Is(err, codex.ErrExcluded) {
		t.Errorf("a transcript that names the folder: %v", err)
	}
	if _, err := os.Lstat(marker); err != nil {
		t.Errorf("the session is not marked again: %v", err)
	}
}
