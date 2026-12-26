package wal

import (
	"context"
	"errors"
	"maps"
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

// What root makes belongs to the owner of the folder, and the log that a
// replay writes anew to the owner of the old one. A file that is there is
// given to nobody: it can be a hard link to any other.
func TestFilesThatRootMakes(t *testing.T) {
	type owner struct{ uid, gid int }
	folder, file := owner{1234, 56}, owner{77, 88}
	given := map[string]owner{}
	root := true
	asRoot = func() bool { return root }
	ownerOf = func(info os.FileInfo) (int, int, bool) {
		if info.IsDir() {
			return folder.uid, folder.gid, true
		}
		return file.uid, file.gid, true
	}
	chown = func(f *os.File, uid, gid int) error {
		name := filepath.Base(f.Name())
		if strings.HasSuffix(name, eventSuffix) {
			name = eventSuffix
		}
		given[name] = owner{uid, gid}
		return nil
	}
	t.Cleanup(func() {
		asRoot, ownerOf, chown = func() bool { return os.Geteuid() == 0 }, fileOwner, (*os.File).Chown
	})
	log := filepath.Join(t.TempDir(), "events.wal")
	add := func(id string) {
		t.Helper()
		if err := Append(log, session.Doc{"id": id}); err != nil {
			t.Fatal(err)
		}
	}
	replay := func() {
		t.Helper()
		if err := Flush(context.Background(), log, func(_ context.Context, ev session.Doc) error {
			if ev["id"] == "kept" {
				return errors.New("refused")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what string, want map[string]owner) {
		t.Helper()
		if !maps.Equal(given, want) {
			t.Errorf("%s: given %v, want %v", what, given, want)
		}
		clear(given)
	}
	add("kept")
	check("the first event", map[string]owner{"events.wal": folder, "events.wal.lock": folder})
	add("a")
	check("the second event", map[string]owner{})
	l, err := tryLock(log + writeLock)
	if err != nil {
		t.Fatal(err)
	}
	add("b")
	l.release()
	check("an event file", map[string]owner{eventSuffix: folder})
	replay()
	check("a replay", map[string]owner{"events.wal.replay.lock": folder, "events.wal.new": file})
	root = false
	add("c")
	replay()
	check("a user's replay", map[string]owner{"events.wal.new": file})

	// The folders that root makes go to the owner of the nearest one that was
	// there, and what is in them too.
	root = true
	top := t.TempDir()
	ownerOf = func(info os.FileInfo) (int, int, bool) {
		o := given[info.Name()] // root's without an entry
		if info.Name() == filepath.Base(top) {
			o = folder
		}
		return o.uid, o.gid, true
	}
	if err := Append(filepath.Join(top, "a", "b", "events.wal"), session.Doc{"id": "a"}); err != nil {
		t.Fatal(err)
	}
	check("new folders", map[string]owner{"a": folder, "b": folder, "events.wal": folder, "events.wal.lock": folder})

	// The group alone can be one that root cannot give (a user namespace).
	ownerOf = func(info os.FileInfo) (int, int, bool) {
		if strings.HasSuffix(info.Name(), newLog) {
			return 0, 0, true
		}
		return file.uid, file.gid, true
	}
	chown = func(f *os.File, uid, gid int) error {
		if gid != -1 {
			return errors.New("no such group here")
		}
		given[filepath.Base(f.Name())] = owner{uid, gid}
		return nil
	}
	add("d")
	replay()
	check("a group that cannot be given", map[string]owner{"events.wal.new": {file.uid, -1}})

	// Where nothing can be given, a log that has its owner already is no error.
	chown = func(*os.File, int, int) error { return errors.New("not here") }
	same := ownerOf
	ownerOf = func(os.FileInfo) (int, int, bool) { return file.uid, file.gid, true }
	add("e")
	replay()
	ownerOf = same

	// A log that root cannot give back is left as it is.
	add("f")
	if err := Flush(context.Background(), log, func(_ context.Context, ev session.Doc) error {
		if ev["id"] == "kept" {
			return errors.New("refused")
		}
		return nil
	}); err == nil {
		t.Error("the replay did not say that the log keeps its size")
	}
	if n := count(t, log); n != 1 {
		t.Errorf("%d events are left, want the kept one", n)
	}
}
