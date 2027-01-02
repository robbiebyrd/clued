// Package wal provides a write-ahead log for persisting session documents
// until they are successfully inserted into a store.
//
// Several processes use one log at once: the daemon, every hook of remote
// mode, the commands, and hooks/event-relay, which can take no lock. The rules
// that keep each event, also when a process ends at any point:
//
//   - Append adds a whole line to the log under a lock (<log>.lock) that is
//     held for that write only. A writer that does not get it in lockWait, or
//     cannot write the log, or that has no lock at all (hooks/event-relay),
//     writes the event to a new file of its own, <log>.<anything>.event.
//   - One process replays at a time (<log>.replay.lock). It holds the first
//     lock only to read the log and to shorten it, never while it stores an
//     event, so no writer waits for a store.
//   - An event that is stored is marked at once, by one byte in place. The
//     marked lines go when the replay is over: what is kept, with what was
//     added meanwhile, is written to a new file that is renamed over the log,
//     or the log is emptied in place when nothing is.
//
// The locks are the kernel's, so those of a process that ends are free again.
// An event is stored a second time when the process ends after the store took
// it and before it is marked, or when insert fails though the store took it: a
// connection that breaks, an answer that does not come in time.
package wal

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	// The names beside the log, each after the log's own.
	writeLock   = ".lock"
	replayLock  = ".replay.lock"
	heldLock    = ".held" // after a lock's name: a lock without the kernel
	newLog      = ".new"
	eventSuffix = ".event"

	// mark is the first byte of a line that is done with. No JSON object
	// starts with it, so an older version drops such a line as malformed.
	mark = '#'

	// lockWait is how long a write or a shortening of the log waits for
	// another one: each takes milliseconds.
	lockWait = time.Second

	// tornAfter is the age at which an event file that holds no whole event
	// is one whose writer ended, not one that is being written. It is long
	// because a machine can sleep in the middle of a write.
	tornAfter = 24 * time.Hour

	// largeSize is the size from which an event waits for the end of the
	// replay: over a slow line it can need more than the seconds that a hook
	// has, at every try, and would hold back all events after it.
	largeSize = 256 << 10
)

var errNoPath = errors.New("no path for the write-ahead log")

// Append creates the parent directory and appends one JSON line to the log,
// or writes it to an event file of its own when the log or its lock is not to
// be had. It never waits for a replay's store. Without a path it is an error.
func Append(path string, event session.Doc) error {
	if path == "" {
		return errNoPath
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}

	data, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	data = append(data, '\n')

	if err := appendLine(resolve(path), data); err != nil {
		if ferr := writeEventFile(path, data); ferr != nil {
			return errors.Join(err, ferr)
		}
	}
	return nil
}

// appendLine adds a line to the log.
func appendLine(log string, line []byte) error {
	l, err := waitLock(log+writeLock, lockWait)
	if err != nil {
		return fmt.Errorf("lock: %w", err)
	}
	defer l.release()

	f, err := openOrMake(log, os.O_APPEND|os.O_RDWR)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer f.Close()

	// A writer that ended in the middle of a line must not cost this one.
	if info, err := f.Stat(); err == nil && info.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, info.Size()-1); err == nil && last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	if _, err := f.Write(line); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	// An earlier version can have made the log with another mode. The event is
	// kept by now, so that a failure here is none of the append.
	_ = os.Chmod(log, 0600)
	return nil
}

// writeEventFile writes one event to a new file beside the log.
func writeEventFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*"+eventSuffix) // 0600
	if err != nil {
		return fmt.Errorf("event file: %w", err)
	}
	giveToFolder(f)
	_, err = f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		os.Remove(f.Name()) // the caller says that the event is not kept
		return fmt.Errorf("event file: %w", err)
	}
	return nil
}

// Flush passes every waiting event to insert, those of the log first and then
// the event files, oldest first, and removes the ones insert took. The large
// ones come after all others, the smallest first. The log is left empty when
// none remains; a line that is kept is kept as it was. When another process is
// replaying, Flush leaves the events to it and returns nil.
//
// An insert error that is context.DeadlineExceeded or context.Canceled means
// the store is unreachable: Flush stops there and keeps that event and every
// one it has not tried, rather than waiting out a timeout per event. Any other
// insert error keeps only the failed event and moves on to the next. Malformed
// lines are dropped. If nothing waits, or without a path, it is a no-op.
//
// A log or an event file that cannot be read or changed holds back no other:
// the errors are joined. When the replay's lock cannot be opened, the log waits
// and only the event files are replayed.
//
// An event without created_at gets one, as text: the time its event file was
// written, or for a line, which only an older version's relay left so, the
// time of the last write to the log.
func Flush(ctx context.Context, path string, insert func(context.Context, session.Doc) error) error {
	if path == "" {
		return nil
	}
	log := resolve(path)
	if info, err := os.Stat(log); os.IsNotExist(err) || err == nil && info.Size() == 0 {
		if files, err := eventFiles(path); err != nil || len(files) == 0 {
			return err
		}
	}

	r := &replay{ctx: ctx, insert: insert}
	l, err := tryLock(log + replayLock)
	lockedOut := errors.Is(err, os.ErrPermission)
	if lockedOut {
		// Root made the lock, in one run as root. The user's own replays keep
		// each other away with another one, and leave the log to root's.
		r.failed(fmt.Errorf("replay lock: %w; the log waits until root gives that file and the log back to the user (chown)", err))
		l, err = existsLock(log + replayLock + heldLock)
	}
	if errors.Is(err, errHeld) {
		return nil
	}
	if err != nil {
		return errors.Join(append(r.errs, fmt.Errorf("replay lock: %w", err))...)
	}
	defer l.release()
	r.lock = l

	if !lockedOut {
		r.failed(r.log(log))
	}
	r.failed(r.eventFiles(path))
	slices.SortStableFunc(r.large, func(a, b largeEvent) int { return cmp.Compare(a.size, b.size) })
	for _, e := range r.large {
		if r.stopped {
			break
		}
		r.failed(e.store())
	}
	if r.file != nil {
		r.file.Close() // Windows renames over no open file
	}
	if r.marked {
		r.failed(shorten(log))
	}
	if r.unreadable > 0 {
		r.failed(fmt.Errorf("%d event files cannot be read or removed, the first: %w", r.unreadable, r.unreadableErr))
	}
	return errors.Join(r.errs...)
}

// replay is one Flush.
type replay struct {
	ctx     context.Context
	lock    *lock
	insert  func(context.Context, session.Doc) error
	file    *os.File // the log, open for the marks
	marked  bool     // the log has lines that are done with
	stopped bool     // the store is unreachable
	large   []largeEvent
	errs    []error

	unmarkable    bool // the log takes no marks: it is left for this replay
	unreadable    int  // the event files that cannot be read or removed
	unreadableErr error
}

// largeEvent is an event that waits for the end of the replay.
type largeEvent struct {
	size  int64
	store func() error
}

func (r *replay) failed(err error) {
	if err != nil {
		r.errs = append(r.errs, err)
	}
}

// take passes an event to insert and reports whether it took it.
func (r *replay) take(doc session.Doc, at time.Time) bool {
	r.lock.refresh()
	err := r.insert(r.ctx, dated(doc, at))
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		r.stopped = true
	}
	return err == nil
}

// log replays the lines of the log but for the large ones.
func (r *replay) log(log string) error {
	data, written, err := readLog(log)
	if err != nil || len(data) == 0 {
		return err
	}
	// Opened before anything is stored: what cannot be marked would be stored
	// again by every replay.
	if r.file, err = os.OpenFile(log, os.O_RDWR, 0); err != nil {
		r.file = nil
		return fmt.Errorf("open: %w", err)
	}
	if err := tryMark(r.file, data[:1], log, written); err != nil {
		return err
	}
	for offset := 0; offset < len(data) && !r.stopped; {
		line, _, whole := bytes.Cut(data[offset:], []byte{'\n'})
		at := int64(offset)
		offset += len(line) + 1
		if dropped(line) {
			r.marked = true
			continue
		}
		if len(line) >= largeSize {
			r.large = append(r.large, largeEvent{int64(len(line)), func() error { return r.line(line, at, whole, written) }})
			continue
		}
		if err := r.line(line, at, whole, written); err != nil {
			return err
		}
	}
	return nil
}

// line replays the line of the log at offset, and marks it when it is done
// with. whole says that it ends in a newline.
func (r *replay) line(line []byte, offset int64, whole bool, written time.Time) error {
	if r.unmarkable {
		return nil
	}
	var doc session.Doc
	if json.Unmarshal(line, &doc) != nil || doc == nil {
		if !whole {
			return nil // perhaps being written, by an older version's relay
		}
	} else if !r.take(doc, written) {
		return nil
	}
	if err := markLine(r.file, offset, line); err != nil {
		r.unmarkable = true
		return err
	}
	r.marked = true
	return nil
}

// dated is doc with a created_at.
func dated(doc session.Doc, at time.Time) session.Doc {
	if doc["created_at"] == nil {
		doc["created_at"] = at.UTC().Format(time.RFC3339Nano)
	}
	return doc
}

// dropped reports whether a line is done with, or blank.
func dropped(line []byte) bool {
	return len(bytes.TrimSpace(line)) == 0 || line[0] == mark
}

// markLine marks the line at offset as done with. The log is changed in place
// by nothing else but an older version, which knows no lock; after that the
// line is not where it was, and nothing is written.
func markLine(f *os.File, offset int64, line []byte) error {
	now := make([]byte, len(line))
	if _, err := f.ReadAt(now, offset); err != nil || !bytes.Equal(now, line) {
		return errors.New("mark: the log was rewritten during the replay")
	}
	if _, err := f.WriteAt([]byte{mark}, offset); err != nil {
		return fmt.Errorf("mark: %w", err)
	}
	return nil
}

// tryMark writes the first byte of the log again as it is, before any event is
// stored. A write in place can fail too: a file system that copies on write
// needs free space for it. Then each replay would store the first event of the
// log again. The time of the log stays, since it is that of a line without one.
func tryMark(f *os.File, first []byte, log string, written time.Time) error {
	now := make([]byte, 1)
	if _, err := f.ReadAt(now, 0); err != nil || now[0] != first[0] {
		return errors.New("mark: the log was rewritten during the replay")
	}
	if _, err := f.WriteAt(first, 0); err != nil {
		return fmt.Errorf("mark: %w; the log waits", err)
	}
	_ = os.Chtimes(log, written, written)
	return nil
}

// readLog is the content of the log, with no line half written by Append, and
// the time of the last write to it.
func readLog(log string) (data []byte, written time.Time, err error) {
	l, err := waitLock(log+writeLock, lockWait)
	if err != nil {
		return nil, written, fmt.Errorf("lock: %w", err)
	}
	defer l.release()
	info, err := os.Stat(log)
	if os.IsNotExist(err) {
		return nil, written, nil
	}
	if err == nil {
		data, err = os.ReadFile(log)
	}
	if err != nil {
		return nil, written, fmt.Errorf("read: %w", err)
	}
	return data, info.ModTime(), nil
}

// shorten takes the lines that are done with out of the log: the others, with
// those added since it was read, go to a new file that is renamed over it and
// has the same owner. When none is left the log is emptied in place, which needs
// no other file: not all can be renamed over (one mounted by itself).
func shorten(log string) error {
	l, err := waitLock(log+writeLock, lockWait)
	if err != nil {
		return fmt.Errorf("lock: %w", err)
	}
	defer l.release()
	info, err := os.Stat(log)
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	var kept []byte
	for line := range bytes.Lines(data) {
		if !dropped(line) {
			kept = append(kept, line...)
		}
	}
	next := log + newLog
	err = os.Remove(next) // of a process that ended here
	if len(kept) == 0 {
		if err := os.Truncate(log, 0); err != nil {
			return fmt.Errorf("empty: %w", err)
		}
		_ = os.Chmod(log, 0600) // an earlier version can have made it with another mode
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove: %w", err)
	}
	f, err := os.OpenFile(next, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	if err = giveTo(f, info); err == nil {
		_, err = f.Write(kept)
	}
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		os.Remove(next)
		return fmt.Errorf("write: %w", err)
	}
	if err := os.Rename(next, log); err != nil {
		os.Remove(next)
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// eventFile is an event that waits in a file of its own.
type eventFile struct {
	path string
	at   time.Time // when it was written
	size int64
}

// eventFiles lists the event files beside the log, oldest first.
func eventFiles(path string) ([]eventFile, error) {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("event files: %w", err)
	}
	var files []eventFile
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), filepath.Base(path)+".") || !strings.HasSuffix(e.Name(), eventSuffix) || !e.Type().IsRegular() {
			continue
		}
		if info, err := e.Info(); err == nil {
			files = append(files, eventFile{filepath.Join(filepath.Dir(path), e.Name()), info.ModTime(), info.Size()})
		}
	}
	slices.SortStableFunc(files, func(a, b eventFile) int {
		return cmp.Or(a.at.Compare(b.at), strings.Compare(a.path, b.path))
	})
	return files, nil
}

// eventFiles replays the event files but for the large ones.
func (r *replay) eventFiles(path string) error {
	files, err := eventFiles(path)
	for _, file := range files {
		if r.stopped {
			break
		}
		if file.size >= largeSize {
			r.large = append(r.large, largeEvent{file.size, func() error { r.eventFile(file); return nil }})
			continue
		}
		r.eventFile(file)
	}
	return err
}

// Waiting calls visit with the session and the folder (AsCalled) of each event that waits,
// as WaitingEvents finds them.
func Waiting(path string, visit func(sessionID, cwd string)) {
	_ = WaitingEvents(path, func(line []byte) {
		var event struct {
			SessionID string `json:"session_id"`
			Cwd       string `json:"cwd"`
			Folder    string `json:"clued_folder"` // FolderField
		}
		if json.Unmarshal(line, &event) == nil {
			visit(event.SessionID, cmp.Or(event.Cwd, event.Folder))
		}
	})
}

// WaitingEvents calls visit with each line of the log and of the event files that is
// not done with; not each is an event. It takes no lock, and passes what it cannot
// read: the error says that there can be more events. Flush reports that too.
func WaitingEvents(path string, visit func(line []byte)) error {
	if path == "" {
		return nil
	}
	var errs []error
	read := func(path string) []byte {
		data, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) { // else it was replayed
			errs = append(errs, err)
		}
		return data
	}
	data := read(resolve(path))
	files, err := eventFiles(path)
	errs = append(errs, err)
	for _, file := range files {
		event := read(file.path)
		data = append(append(data, '\n'), event...)
	}
	for line := range bytes.Lines(data) {
		if !dropped(line) {
			visit(line)
		}
	}
	return errors.Join(errs...)
}

// eventFile replays one event file. One that holds no whole event is still
// being written, until it is older than tornAfter. An object that parses is
// whole: no part of one does. A file that is gone is as good as removed.
func (r *replay) eventFile(file eventFile) {
	failed := func(err error) {
		if r.unreadable++; r.unreadable == 1 {
			r.unreadableErr = err
		}
	}
	data, err := os.ReadFile(file.path)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		failed(err)
		return
	}
	var doc session.Doc
	if json.Unmarshal(data, &doc) != nil || doc == nil {
		if time.Since(file.at) < tornAfter {
			return
		}
	} else if !r.take(doc, file.at) {
		return
	}
	// Windows removes no file that is open, but it can be emptied.
	if err := os.Remove(file.path); err != nil && !os.IsNotExist(err) && os.Truncate(file.path, 0) != nil {
		failed(err)
	}
}

// resolve follows a log that is a symlink, so that the rename replaces the
// file and not the link, and every process locks the same names, also before
// the file is there.
func resolve(path string) string {
	for range 40 { // links, as many as Linux follows
		if real, err := filepath.EvalSymlinks(path); err == nil {
			return real
		}
		target, err := os.Readlink(path)
		if err != nil {
			break
		}
		if !filepath.IsAbs(target) {
			dir, err := filepath.EvalSymlinks(filepath.Dir(path))
			if err != nil {
				break
			}
			target = filepath.Join(dir, target)
		}
		path = target
	}
	return path
}
