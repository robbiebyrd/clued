package wal_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/wal"
)

// The test binary runs again as another process of the log: with WAL_ROLE
// "writer" it appends and replays, with "crash" it ends in the middle of a
// replay. What it stores it adds to WAL_STORE, one id a line.
func TestMain(m *testing.M) {
	log, store := os.Getenv("WAL_LOG"), os.Getenv("WAL_STORE")
	var err error
	switch os.Getenv("WAL_ROLE") {
	case "":
		os.Exit(m.Run())
	case "writer":
		n, _ := strconv.Atoi(os.Getenv("WAL_EVENTS"))
		for i := range n {
			err = errors.Join(err, wal.Append(log, event(fmt.Sprintf("%s-%d", os.Getenv("WAL_NAME"), i))))
			if i%5 == 0 {
				err = errors.Join(err, wal.Flush(context.Background(), log, storeIn(store)))
			}
		}
	case "full append":
		fullDisk()
		if wal.Append(log, event("lost")) == nil {
			err = errors.New("Append said that it kept the event")
		}
	case "full replay":
		fullDisk()
		ferr := wal.Flush(context.Background(), log, func(_ context.Context, ev session.Doc) error {
			fmt.Println("stored", ev["id"])
			return nil
		})
		fmt.Println("error:", ferr)
	case "crash":
		put, left := storeIn(store), 2
		err = wal.Flush(context.Background(), log, func(ctx context.Context, ev session.Doc) error {
			if left--; left < 0 {
				os.Exit(0)
			}
			return put(ctx, ev)
		})
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// fullDisk lets this process write no byte to a file any more; nil where it
// cannot be done.
var fullDisk func()

func event(id string) session.Doc {
	return session.Doc{"id": id, "text": strings.Repeat("x", 3000)}
}

// storeIn is an insert that adds the event's id to the file.
func storeIn(path string) func(context.Context, session.Doc) error {
	return func(_ context.Context, ev session.Doc) error {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(f, ev["id"])
		return errors.Join(err, f.Close())
	}
}

func process(t *testing.T, env ...string) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v: %v\n%s", env, err, out)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// replay flushes the log and returns the ids it stored, in order.
func replay(t *testing.T, log string) string {
	t.Helper()
	var ids []string
	if err := wal.Flush(context.Background(), log, func(_ context.Context, ev session.Doc) error {
		ids = append(ids, fmt.Sprint(ev["id"]))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return strings.Join(ids, " ")
}

// Processes that append to one log and replay it at once store every event
// once.
func TestProcessesShareALog(t *testing.T) {
	dir := t.TempDir()
	log, store := filepath.Join(dir, "events.wal"), filepath.Join(dir, "store")
	const processes, events = 6, 30
	var wg sync.WaitGroup
	for i := range processes {
		wg.Go(func() {
			process(t, "WAL_ROLE=writer", "WAL_LOG="+log, "WAL_STORE="+store, "WAL_EVENTS="+strconv.Itoa(events), fmt.Sprintf("WAL_NAME=p%d", i))
		})
	}
	wg.Wait()
	if err := wal.Flush(context.Background(), log, storeIn(store)); err != nil {
		t.Fatal(err)
	}
	times := map[string]int{}
	for id := range strings.Lines(read(t, store)) {
		times[id]++
	}
	if len(times) != processes*events {
		t.Errorf("%d of %d events are stored", len(times), processes*events)
	}
	for id, n := range times {
		if n != 1 {
			t.Errorf("%q is stored %d times", id, n)
		}
	}
	if left := read(t, log); left != "" {
		t.Errorf("%d bytes are left in the log", len(left))
	}
}

// A process that ends in a replay leaves its locks free, what it had not
// stored in the log, and what it had stored out of the next replay.
func TestAReplayThatEndsHalfway(t *testing.T) {
	dir := t.TempDir()
	log, store := filepath.Join(dir, "events.wal"), filepath.Join(dir, "store")
	for _, id := range []string{"a", "b", "c", "d"} {
		if err := wal.Append(log, event(id)); err != nil {
			t.Fatal(err)
		}
	}
	process(t, "WAL_ROLE=crash", "WAL_LOG="+log, "WAL_STORE="+store)
	if got := read(t, store); got != "a\nb\n" {
		t.Fatalf("the process stored %q, want a and b", got)
	}
	if err := wal.Append(log, event("e")); err != nil {
		t.Fatal(err)
	}
	if got := replay(t, log); got != "c d e" {
		t.Errorf("the next replay stored %q, want c d e", got)
	}
	if left := read(t, log); left != "" {
		t.Errorf("the log holds %q", left)
	}
}

// What a process that ended in a write left behind costs no other event.
func TestLeftoversOfAWriteThatEnded(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.wal")
	write(t, log, "{\"id\":\"a\"}\n{\"id\":\"to")
	write(t, log+".new", "{\"id\":\"never renamed\"}\n")
	if got := replay(t, log); got != "a" {
		t.Errorf("stored %q, want a", got)
	}
	if err := wal.Append(log, session.Doc{"id": "b"}); err != nil {
		t.Fatal(err)
	}
	if got := replay(t, log); got != "b" {
		t.Errorf("stored %q, want b", got)
	}
	if left := read(t, log); left != "" {
		t.Errorf("the log holds %q", left)
	}

	// A last line that only lacks its newline is an event.
	write(t, log, "{\"id\":\"c\"}")
	if got := replay(t, log); got != "c" || read(t, log) != "" {
		t.Errorf("stored %q and left %q, want c and nothing", got, read(t, log))
	}
}

// An event added during a replay waits neither for it nor for its store, and
// the kept lines stay before it, as they were.
func TestAppendDuringAReplay(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.wal")
	write(t, log, "{\"id\":\"a\"}\n{ \"id\": \"b\" }\n")
	err := wal.Flush(context.Background(), log, func(_ context.Context, ev session.Doc) error {
		if ev["id"] == "b" {
			return errors.New("refused")
		}
		return wal.Append(log, session.Doc{"id": "late"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := read(t, log), "{ \"id\": \"b\" }\n{\"id\":\"late\"}\n"; got != want {
		t.Errorf("the log holds %q, want %q", got, want)
	}
}

// A replay that stores nothing leaves the log untouched.
func TestAReplayThatStoresNothingWritesNothing(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.wal")
	write(t, log, "{\"id\":\"a\"}\n")
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(log, old, old); err != nil {
		t.Fatal(err)
	}
	if err := wal.Flush(context.Background(), log, func(context.Context, session.Doc) error { return errors.New("down") }); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(log); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("the log was written: %v, %v", info.ModTime(), err)
	}
}

// Event files are replayed oldest first, after the log; one that is not taken
// stays, and one that holds no whole event is left to its writer for a day.
func TestEventFiles(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "events.wal")
	put := func(name, content string, age time.Duration) string {
		p := filepath.Join(dir, name)
		write(t, p, content)
		at := time.Now().Add(-age)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	put("events.wal.1-1.event", "{\"id\":\"newer\"}\n", time.Second)
	put("events.wal.9-9.event", "{\n \"id\":\"older\"\n}\n", time.Minute)
	refused := put("events.wal.2-2.event", "{\"id\":\"refused\"}\n", time.Hour)
	writing := []string{put("events.wal.3-3.event", "", time.Minute), put("events.wal.4-4.event", "{\"id\":\"half", time.Minute)}
	ended := []string{put("events.wal.5-5.event", "", 25*time.Hour), put("events.wal.6-6.event", "{\"id\":\"half", 25*time.Hour)}
	foreign := put("other.wal.7-7.event", "{\"id\":\"foreign\"}\n", time.Minute)

	flush := func() string {
		var ids []string
		if err := wal.Flush(context.Background(), log, func(_ context.Context, ev session.Doc) error {
			if ev["id"] == "refused" {
				return errors.New("refused")
			}
			ids = append(ids, fmt.Sprint(ev["id"]))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return strings.Join(ids, " ")
	}
	if got := flush(); got != "older newer" { // with no log at all
		t.Errorf("stored %q, want older newer", got)
	}
	if got := flush(); got != "" {
		t.Errorf("stored %q again", got)
	}
	for _, p := range append(writing, refused, foreign) {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s is gone: %v", filepath.Base(p), err)
		}
	}
	for _, p := range ended {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", filepath.Base(p), err)
		}
	}
	// A store that is away ends the replay at the first of them.
	put("events.wal.8-8.event", "{\"id\":\"next\"}\n", 0)
	tried := 0
	if err := wal.Flush(context.Background(), log, func(context.Context, session.Doc) error { tried++; return context.DeadlineExceeded }); err != nil || tried != 1 {
		t.Errorf("tried %d events, %v; want one", tried, err)
	}
	if got := flush(); got != "next" {
		t.Errorf("stored %q, want next", got)
	}
}

// A log that is a symlink stays one.
func TestASymlinkedLog(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "real.wal"), filepath.Join(dir, "events.wal")
	write(t, real, "{\"id\":\"a\"}\n")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	if got := replay(t, link); got != "a" || read(t, real) != "" {
		t.Errorf("stored %q and left %q", got, read(t, real))
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is %v, %v", info.Mode(), err)
	}
}

// lockedOut makes a file unreadable, as one that root made is.
func lockedOut(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open(path); err == nil {
		f.Close()
		t.Skip("this user can open every file")
	}
}

// A log that cannot be opened (root made it) costs no new event, and holds
// back no event file.
func TestALogThatCannotBeOpened(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.wal")
	write(t, log, "{\"id\":\"locked\"}\n")
	lockedOut(t, log)
	if err := wal.Append(log, session.Doc{"id": "new"}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	var ids []string
	insert := func(_ context.Context, ev session.Doc) error { ids = append(ids, fmt.Sprint(ev["id"])); return nil }
	if err := wal.Flush(context.Background(), log, insert); !errors.Is(err, os.ErrPermission) {
		t.Errorf("Flush = %v, want the log's error", err)
	}
	if got := strings.Join(ids, " "); got != "new" {
		t.Errorf("stored %q, want new", got)
	}
	if err := os.Chmod(log, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := replay(t, log); got != "locked" {
		t.Errorf("stored %q later, want locked", got)
	}
}

// Locks that cannot be opened (root made them) are as a log that cannot be:
// the new event goes to a file of its own, and the replay takes the event files
// and names the cause once. The log itself waits.
func TestLocksThatCannotBeOpened(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.wal")
	write(t, log, "{\"id\":\"waits\"}\n")
	for _, name := range []string{".lock", ".replay.lock"} {
		write(t, log+name, "")
		lockedOut(t, log+name)
	}
	for _, id := range []string{"a", "b"} {
		if err := wal.Append(log, session.Doc{"id": id}); err != nil {
			t.Fatal(err)
		}
		var ids []string
		err := wal.Flush(context.Background(), log, func(ctx context.Context, ev session.Doc) error {
			ids = append(ids, fmt.Sprint(ev["id"]))
			// Another replay leaves the events to this one.
			if err := wal.Flush(ctx, log, func(context.Context, session.Doc) error { t.Error("two replays at once"); return nil }); err != nil {
				t.Errorf("the other replay: %v", err)
			}
			return nil
		})
		if got := strings.Join(ids, " "); got != id {
			t.Errorf("stored %q, want %q", got, id)
		}
		if !errors.Is(err, os.ErrPermission) || strings.Count(err.Error(), "permission denied") != 1 || !strings.Contains(err.Error(), "events.wal.replay.lock") {
			t.Errorf("Flush = %v, want the cause once", err)
		}
	}
	if got := read(t, log); got != "{\"id\":\"waits\"}\n" {
		t.Errorf("the log holds %q, want it as it was", got)
	}
	for _, name := range []string{".lock", ".replay.lock"} {
		if err := os.Chmod(log+name, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := replay(t, log); got != "waits" {
		t.Errorf("stored %q later, want waits", got)
	}
}

// A log that cannot be shortened holds back no event file, and is emptied in
// place once nothing in it waits.
func TestALogThatCannotBeShortened(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.wal")
	write(t, log, "{\"id\":\"a\"}\n{\"id\":\"kept\"}\n")
	write(t, log+".1-1.event", "{\"id\":\"b\"}\n")
	if err := os.MkdirAll(filepath.Join(log+".new", "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	var ids []string
	insert := func(_ context.Context, ev session.Doc) error {
		if ev["id"] == "kept" {
			return errors.New("refused")
		}
		ids = append(ids, fmt.Sprint(ev["id"]))
		return nil
	}
	for range 2 { // the second time nothing is new
		if err := wal.Flush(context.Background(), log, insert); err == nil {
			t.Error("Flush did not say that the log could not be shortened")
		}
	}
	if got := strings.Join(ids, " "); got != "a b" {
		t.Errorf("stored %q, want a b", got)
	}
	if got := replay(t, log); got != "kept" {
		t.Errorf("stored %q, want kept", got)
	}
	if left := read(t, log); left != "" {
		t.Errorf("the log holds %q", left)
	}
}

// The new log that a killed process left goes also when nothing is kept: it
// holds events.
func TestALeftOverNewLogIsRemoved(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.wal")
	write(t, log, "{\"id\":\"a\"}\n")
	write(t, log+".new", "{\"id\":\"a\"}\n")
	if got := replay(t, log); got != "a" {
		t.Errorf("stored %q, want a", got)
	}
	if _, err := os.Stat(log + ".new"); !os.IsNotExist(err) {
		t.Errorf("the new log of a killed process is left: %v", err)
	}
}

// Event files that cannot be read are one error, however many they are.
func TestEventFilesThatCannotBeRead(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.wal")
	for i := range 3 {
		p := fmt.Sprintf("%s.%d.event", log, i)
		write(t, p, "{\"id\":\"locked\"}\n")
		lockedOut(t, p)
	}
	write(t, log+".3.event", "{\"id\":\"a\"}\n")
	n := 0
	err := wal.Flush(context.Background(), log, func(context.Context, session.Doc) error { n++; return nil })
	if n != 1 {
		t.Errorf("stored %d events, want the one that can be read", n)
	}
	if !errors.Is(err, os.ErrPermission) || strings.Count(err.Error(), "permission denied") != 1 || !strings.Contains(err.Error(), "3 event files") {
		t.Errorf("Flush = %v, want one error for the three", err)
	}
}

// An event file that something else removed meanwhile is as good as removed.
func TestAnEventFileRemovedMeanwhile(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.wal")
	for _, id := range []string{"1", "2"} {
		write(t, log+"."+id+".event", "{\"id\":\"a\"}\n")
	}
	if err := wal.Flush(context.Background(), log, func(context.Context, session.Doc) error {
		return errors.Join(os.Remove(log+".1.event"), os.Remove(log+".2.event"))
	}); err != nil {
		t.Error(err)
	}
}

// A full disk leaves no empty event file behind, and a log that cannot be
// marked is not replayed: each replay would store its events again.
func TestAFullDisk(t *testing.T) {
	if fullDisk == nil {
		t.Skip("no limit for the size of files here")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "events.wal")
	process(t, "WAL_ROLE=full append", "WAL_LOG="+log)
	if files, _ := filepath.Glob(log + ".*.event"); len(files) != 0 {
		t.Errorf("left behind: %v", files)
	}
	const content = "{\"id\":\"a\"}\n{\"id\":\"b\"}\n"
	write(t, log, content)
	write(t, log+".1.event", "{\"id\":\"c\"}\n")
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(log, at, at); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "WAL_ROLE=full replay", "WAL_LOG="+log)
	out, err := cmd.CombinedOutput()
	if got := string(out); err != nil || !strings.HasPrefix(got, "stored c\nerror: ") || strings.Count(got, "\n") != 2 || !strings.Contains(got, "mark") {
		t.Errorf("%v: %s; want c stored and one error about the marks", err, got)
	}
	if got := read(t, log); got != content {
		t.Errorf("the log holds %q", got)
	}
	if got := replay(t, log); got != "a b" {
		t.Errorf("stored %q later, want a b", got)
	}
}

// An event file that only lacks its newline holds a whole event, however old
// it is.
func TestAnEventFileWithoutItsNewline(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.wal")
	for i, age := range []time.Duration{0, 48 * time.Hour} {
		p := fmt.Sprintf("%s.%d.event", log, i)
		write(t, p, fmt.Sprintf("{\"id\":\"e%d\"}", i))
		at := time.Now().Add(-age)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	if got := replay(t, log); got != "e1 e0" {
		t.Errorf("stored %q, want e1 e0", got)
	}
	if got := replay(t, log); got != "" {
		t.Errorf("stored %q again", got)
	}
}

// Without a path there is no log: nothing is made in the working directory.
func TestNoLogPath(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := wal.Append("", session.Doc{"id": "a"}); err == nil {
		t.Error("Append said that it kept the event")
	}
	write(t, filepath.Join(dir, "..1.event"), "{\"id\":\"foreign\"}\n")
	if got := replay(t, ""); got != "" {
		t.Errorf("stored %q", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Errorf("the working directory holds %v, %v", entries, err)
	}
}

// Before the file that a symlinked log names exists, its locks have their
// later names already.
func TestASymlinkToALogThatIsNotThereYet(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o700); err != nil {
		t.Fatal(err)
	}
	link, middle := filepath.Join(dir, "events.wal"), filepath.Join(dir, "middle.wal")
	if err := errors.Join(os.Symlink("middle.wal", link), os.Symlink(filepath.Join("real", "log.wal"), middle)); err != nil {
		t.Skip(err)
	}
	if err := wal.Append(link, session.Doc{"id": "a"}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"events.wal.lock": false, "middle.wal.lock": false, filepath.Join("real", "log.wal.lock"): true} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
			t.Errorf("%s: %v, want it there: %v", name, err, want)
		}
	}
	if got := replay(t, link); got != "a" {
		t.Errorf("stored %q, want a", got)
	}
}

// An event so large that it never gets through in the time a hook has is tried
// last, so that it holds back no other; it stays.
func TestALargeEventIsTriedLast(t *testing.T) {
	log := filepath.Join(t.TempDir(), "events.wal")
	large := func(id string, size int) string {
		return fmt.Sprintf("{\"id\":%q,\"text\":%q}\n", id, strings.Repeat("x", size))
	}
	write(t, log, large("huge", 3<<20)+"{\"id\":\"a\"}\n"+large("big", 1<<20)+"{\"id\":\"b\"}\n")
	write(t, log+".1.event", large("bigger", 2<<20))
	write(t, log+".2.event", "{\"id\":\"c\"}\n")
	for range 2 {
		var ids []string
		if err := wal.Flush(context.Background(), log, func(_ context.Context, ev session.Doc) error {
			ids = append(ids, fmt.Sprint(ev["id"]))
			if ev["id"] == "huge" {
				return context.DeadlineExceeded
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(ids, " "); got != "a b c big bigger huge" && got != "huge" {
			t.Errorf("tried %q, want a b c big bigger huge, then huge", got)
		}
	}
	if got := read(t, log); got != large("huge", 3<<20) {
		t.Errorf("the log holds %d bytes, want the event that did not get through", len(got))
	}
}

// Making a lock changes the mode of no file that is there already: it can be a
// hard link to another one of the user's. A lock is private too, since whoever
// can open it can hold it, and the folder can be open to others.
func TestLocksArePrivateAndChangeNoOtherFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	log, other := filepath.Join(dir, "events.wal"), filepath.Join(dir, "private")
	write(t, other, "text")
	if err := os.Link(other, log+".lock"); err != nil {
		t.Skip(err)
	}
	if err := wal.Append(log, session.Doc{"id": "a"}); err != nil {
		t.Fatal(err)
	}
	if got := replay(t, log); got != "a" {
		t.Errorf("stored %q, want a", got)
	}
	if got := read(t, other); got != "text" {
		t.Errorf("the other file holds %q", got)
	}
	for _, p := range []string{other, log + ".replay.lock"} {
		if info, err := os.Stat(p); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, %v; want the mode 0600", filepath.Base(p), info.Mode(), err)
		}
	}
}
