// Package wal provides a write-ahead log for persisting session documents
// until they are successfully inserted into a store.
//
// Several processes use one log at once: the daemon, every hook of remote
// mode, the commands, and hooks/event-relay, which can take no lock. The rules
// that keep each event, also when a process ends at any point:
//
//   - Append adds a whole line to the log under a lock (<log>.lock) that is
//     held for that write only. A writer that does not get it in lockWait, or
//     that has no lock at all (hooks/event-relay), writes the event to a new
//     file of its own, <log>.<anything>.event.
//   - One process replays at a time (<log>.replay.lock). It holds the first
//     lock only to read the log and to shorten it, never while it stores an
//     event, so no writer waits for a store.
//   - An event that is stored is marked at once, by one byte in place. The
//     marked lines go when the replay is over: what is kept, with what was
//     added meanwhile, is written to a new file that is renamed over the log.
//
// The locks are the kernel's, so those of a process that ends are free again.
// A process that ends between storing an event and marking it leaves that one
// event to be stored a second time.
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
)

// Append creates the parent directory and appends one JSON line to the log,
// or writes it to an event file of its own when the log's lock is not to be
// had. It never waits for a replay's store.
func Append(path string, event session.Doc) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}

	data, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	data = append(data, '\n')

	log := resolve(path)
	l, err := waitLock(log+writeLock, lockWait)
	if err != nil {
		return writeEventFile(path, data)
	}
	defer l.release()

	f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer f.Close()

	// A writer that ended in the middle of a line must not cost this one.
	if info, err := f.Stat(); err == nil && info.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, info.Size()-1); err == nil && last[0] != '\n' {
			data = append([]byte{'\n'}, data...)
		}
	}
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("write: %w", err)
	}

	// Ensure file is 0600 in case it was previously created with different mode
	if err := os.Chmod(log, 0600); err != nil {
		return fmt.Errorf("chmod: %w", err)
	}

	return nil
}

// writeEventFile writes one event to a new file beside the log.
func writeEventFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*"+eventSuffix) // 0600
	if err != nil {
		return fmt.Errorf("event file: %w", err)
	}
	_, err = f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("event file: %w", err)
	}
	return nil
}

// Flush passes every waiting event to insert, those of the log first and then
// the event files, oldest first, and removes the ones insert took. The log is
// left empty when none remains; a line that is kept is kept as it was. When
// another process is replaying, Flush leaves the events to it and returns nil.
//
// An insert error that is context.DeadlineExceeded or context.Canceled means
// the store is unreachable: Flush stops there and keeps that event and every
// one it has not tried, rather than waiting out a timeout per event. Any other
// insert error keeps only the failed event and moves on to the next. Malformed
// lines are dropped. If nothing waits, it is a no-op.
//
// An event without created_at gets one, as text: the time its event file was
// written, or for a line, which only an older version's relay left so, the
// time of the last write to the log.
func Flush(ctx context.Context, path string, insert func(context.Context, session.Doc) error) error {
	log := resolve(path)
	if info, err := os.Stat(log); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("stat: %w", err)
	} else if err != nil || info.Size() == 0 {
		if files, err := eventFiles(path); err != nil || len(files) == 0 {
			return err
		}
	}

	l, err := tryLock(log + replayLock)
	if errors.Is(err, errHeld) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("replay lock: %w", err)
	}
	defer l.release()

	stopped, err := flushLog(ctx, log, l, insert)
	if stopped || err != nil {
		return err
	}
	return flushEventFiles(ctx, path, l, insert)
}

// unreachable reports whether an insert error ends the replay.
func unreachable(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

// flushLog replays the lines of the log; stopped says that the store is
// unreachable.
func flushLog(ctx context.Context, log string, l *lock, insert func(context.Context, session.Doc) error) (stopped bool, err error) {
	data, written, err := readLog(log)
	if err != nil || len(data) == 0 {
		return false, err
	}
	// Opened before anything is stored: what cannot be marked would be stored
	// again by every replay.
	f, err := os.OpenFile(log, os.O_RDWR, 0)
	if err != nil {
		return false, fmt.Errorf("open: %w", err)
	}
	defer f.Close()

	marked := false
	for offset := 0; offset < len(data) && !stopped; {
		line, _, whole := bytes.Cut(data[offset:], []byte{'\n'})
		at := offset
		offset += len(line) + 1
		l.refresh()
		if dropped(line) {
			marked = true
			continue
		}
		var doc session.Doc
		if json.Unmarshal(line, &doc) != nil || doc == nil {
			if !whole {
				break // perhaps being written, by an older version's relay
			}
		} else if err := insert(ctx, dated(doc, written)); err != nil {
			stopped = unreachable(err)
			continue
		}
		if err := markLine(f, int64(at), line); err != nil {
			return false, err
		}
		marked = true
	}
	if !marked {
		return stopped, nil
	}
	f.Close() // Windows renames over no open file
	return stopped, shorten(log)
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
// those added since it was read, go to a new file that is renamed over it.
func shorten(log string) error {
	l, err := waitLock(log+writeLock, lockWait)
	if err != nil {
		return fmt.Errorf("lock: %w", err)
	}
	defer l.release()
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
	if err := os.Remove(next); err != nil && !os.IsNotExist(err) { // of a process that ended here
		return fmt.Errorf("remove: %w", err)
	}
	f, err := os.OpenFile(next, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	if _, err = f.Write(kept); err == nil && len(kept) > 0 {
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
			files = append(files, eventFile{filepath.Join(filepath.Dir(path), e.Name()), info.ModTime()})
		}
	}
	slices.SortStableFunc(files, func(a, b eventFile) int {
		return cmp.Or(a.at.Compare(b.at), strings.Compare(a.path, b.path))
	})
	return files, nil
}

// flushEventFiles replays the event files. One that holds no whole event is
// still being written, until it is older than tornAfter.
func flushEventFiles(ctx context.Context, path string, l *lock, insert func(context.Context, session.Doc) error) error {
	files, err := eventFiles(path)
	if err != nil {
		return err
	}
	var failed []error
	for _, file := range files {
		l.refresh()
		data, err := os.ReadFile(file.path)
		if err != nil {
			failed = append(failed, fmt.Errorf("event file: %w", err))
			continue
		}
		var doc session.Doc
		if !bytes.HasSuffix(data, []byte{'\n'}) || json.Unmarshal(data, &doc) != nil || doc == nil {
			if time.Since(file.at) < tornAfter {
				continue
			}
		} else if err := insert(ctx, dated(doc, file.at)); err != nil {
			if unreachable(err) {
				break
			}
			continue
		}
		if err := os.Remove(file.path); err != nil {
			// Windows removes no file that is open, but it can be emptied.
			if os.Truncate(file.path, 0) != nil {
				failed = append(failed, fmt.Errorf("event file: %w", err))
			}
		}
	}
	return errors.Join(failed...)
}

// resolve follows a log that is a symlink, so that the rename replaces the
// file and not the link, and every process locks the same names.
func resolve(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}
