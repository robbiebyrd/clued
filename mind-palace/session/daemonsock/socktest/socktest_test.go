//go:build unix

package socktest_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
)

// recorder keeps the cleanups and the errors a helper gives its test.
type recorder struct {
	testing.TB
	cleanups []func()
	errors   []string
}

func (r *recorder) Cleanup(f func()) { r.cleanups = append(r.cleanups, f) }

func (r *recorder) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

// end runs the cleanups as the end of a test does, the last one first.
func (r *recorder) end() {
	for i := len(r.cleanups) - 1; i >= 0; i-- {
		r.cleanups[i]()
	}
}

func TestDirIsRemovedWhenTheTestEnds(t *testing.T) {
	rec := &recorder{TB: t}
	dir := socktest.Dir(rec)
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rec.end()
	if len(rec.errors) != 0 {
		t.Errorf("errors reported: %q, want none", rec.errors)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the folder is still there: %v", err)
	}
}

func TestDirReportsAFolderThatCannotBeRemoved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes files from a read-only folder")
	}
	rec := &recorder{TB: t}
	dir := socktest.Dir(rec)
	locked := filepath.Join(dir, "locked")
	t.Cleanup(func() {
		if err := os.Chmod(locked, 0o700); err != nil {
			t.Error(err)
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	rec.end()
	if len(rec.errors) != 1 {
		t.Errorf("%d errors reported, want 1: %q", len(rec.errors), rec.errors)
	}
}
