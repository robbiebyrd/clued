package wal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// A writer that does not get the lock keeps the event in a file of its own,
// which the next replay takes.
func TestAppendWithoutTheLock(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.wal")
	l, err := tryLock(log + writeLock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tryLock(log + writeLock); !errors.Is(err, errHeld) {
		t.Fatalf("the lock was given twice: %v", err)
	}
	if err := Append(log, session.Doc{"id": "a"}); err != nil {
		t.Fatal(err)
	}
	l.release()
	files, err := eventFiles(log)
	if err != nil || len(files) != 1 {
		t.Fatalf("event files: %v, %v; want one", files, err)
	}
	if info, err := os.Stat(files[0].path); err != nil || info.Mode()&0o077 != 0 {
		t.Errorf("the event file has mode %v, %v", info.Mode(), err)
	}
	if n := count(t, log); n != 1 {
		t.Errorf("stored %d events, want 1", n)
	}
}

// Where the kernel has no locks, a file that exists is the lock; one whose
// holder ended is taken over.
func TestWithoutSystemLocks(t *testing.T) {
	systemLock = func(string) (func(), error) { return nil, errNoLocks }
	t.Cleanup(func() { systemLock = lockFile })
	log := filepath.Join(t.TempDir(), "events.wal")
	if err := Append(log, session.Doc{"id": "a"}); err != nil {
		t.Fatal(err)
	}
	l, err := tryLock(log + replayLock)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, log); n != 0 {
		t.Errorf("a second replay stored %d events", n)
	}
	held := log + replayLock + ".held"
	old := time.Now().Add(-staleAfter - time.Minute)
	if err := os.Chtimes(held, old, old); err != nil {
		t.Fatal(err)
	}
	l.refresh()
	if n := count(t, log); n != 0 {
		t.Errorf("a replay over a refreshed lock stored %d events", n)
	}
	if err := os.Chtimes(held, old, old); err != nil {
		t.Fatal(err)
	}
	if n := count(t, log); n != 1 {
		t.Errorf("a replay after one that ended stored %d events, want 1", n)
	}
	entries, _ := os.ReadDir(filepath.Dir(log))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".held") {
			t.Errorf("%s is left", e.Name())
		}
	}
}

// An older version that empties the log during a replay loses no line that it
// writes after that.
func TestALogRewrittenDuringTheReplay(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.wal")
	if err := Append(log, session.Doc{"id": "a"}); err != nil {
		t.Fatal(err)
	}
	const other = "{\"id\":\"other\"}\n"
	err := Flush(context.Background(), log, func(context.Context, session.Doc) error {
		return os.WriteFile(log, []byte(other), 0o600)
	})
	if err == nil {
		t.Error("the replay did not say that the log changed")
	}
	if data, _ := os.ReadFile(log); string(data) != other {
		t.Errorf("the log holds %q, want %q", data, other)
	}
}

func count(t *testing.T, log string) int {
	t.Helper()
	n := 0
	if err := Flush(context.Background(), log, func(context.Context, session.Doc) error { n++; return nil }); err != nil {
		t.Fatal(err)
	}
	return n
}
