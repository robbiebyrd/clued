// Package exclusion looks through the transcripts of a Claude Code session for a
// folder of excludePaths, for a process that has not seen the session before: the
// daemon after a start, and each hook in remote mode. The rule for a line is that
// of the store that drops it (redact.Store.JudgeLine).
package exclusion

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

const (
	// workers is how many lines of a file are decoded at once at most.
	workers = 4
	// partBytes is about how many bytes of lines a worker is given at a time.
	partBytes = 128 << 10
)

// part is some lines of a file. done is written by its worker and read when that
// has ended.
type part struct {
	texts []string
	end   int64
	done  bool
}

// File looks through the complete lines of a file from the offset from on, or from
// the start when the file is shorter than that. sessionCwd is LineExcluded's. to
// is where the next look can go on: nothing before it excludes the session, also
// when ctx ended, the file could not be read further, or a line could not be judged
// (redact.ErrFolderUntold). A file that is not there has no lines.
func File(ctx context.Context, rule *redact.Store, path string, from int64, sessionCwd string) (to int64, excluded bool, err error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return from, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return from, false, err
	}
	if info.Size() < from {
		from = 0
	}
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return from, false, err
	}

	// Decoding is nearly all of the time, so some lines are decoded at once.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var found, untold atomic.Bool
	var running sync.WaitGroup
	queue := make(chan *part)
	for range min(workers, runtime.GOMAXPROCS(0)) {
		running.Go(func() {
			for p := range queue {
				p.done = true
				for _, text := range p.texts {
					if ctx.Err() != nil {
						p.done = false
						break
					}
					excluded, err := rule.JudgeLine(ctx, tail.DecodeLine(text), sessionCwd)
					if err != nil {
						p.done = false
						if ctx.Err() == nil { // else another worker stopped this one
							untold.Store(true)
						}
						stop()
						break
					}
					if excluded {
						found.Store(true)
						stop()
					}
				}
				p.texts = nil
			}
		})
	}
	var parts []*part
	next, size := &part{}, 0
	send := func() error {
		select {
		case queue <- next:
			parts = append(parts, next)
			next, size = &part{}, 0
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	end, err := tail.EachLine(f, from, func(l tail.Line) error {
		next.texts, next.end, size = append(next.texts, l.Text), l.End, size+len(l.Text)
		if size < partBytes {
			return nil
		}
		return send()
	})
	if err == nil && len(next.texts) > 0 {
		err = send()
	}
	close(queue)
	running.Wait()

	if err == nil {
		err = ctx.Err() // a worker can have passed lines then
	}
	to = from
	if err == nil {
		to = end
	} else {
		for _, p := range parts {
			if !p.done {
				break
			}
			to = p.end
		}
	}
	if found.Load() {
		return to, true, nil
	}
	if untold.Load() {
		return to, false, redact.ErrFolderUntold
	}
	return to, false, err
}

// Transcripts is the files that are there and hold lines of the session: its
// transcript, which is path, and those of its subagents beside it. When path is not
// there, or is "", the transcript is the one with the session's name in any folder
// of the projects directory. path is one below that directory; the caller has
// checked it. An error means that there can be a file that is not seen.
func Transcripts(projects, id, path string) ([]string, error) {
	if !filepath.IsLocal(id) || filepath.Base(id) != id {
		return nil, nil
	}
	var mains []string
	there := false
	if path != "" {
		_, err := os.Stat(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		mains, there = append(mains, path), err == nil
	}
	if !there {
		found, err := named(projects, id)
		if err != nil {
			return nil, err
		}
		mains = append(mains, slices.DeleteFunc(found, func(main string) bool { return main == path })...)
	}
	var files []string
	for _, main := range mains {
		subagents, err := tail.SubagentTranscripts(filepath.Join(filepath.Dir(main), id))
		if err != nil {
			return nil, err
		}
		for _, file := range append([]string{main}, subagents...) {
			info, err := os.Stat(file)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err == nil && !info.Mode().IsRegular() {
				err = fmt.Errorf("%s is no regular file", file)
			}
			if err != nil {
				return nil, err
			}
			files = append(files, file)
		}
	}
	return files, nil
}

// named is the transcripts with the session's name in the folders of
// the projects directory. A folder that may not be opened is passed over: nothing
// says that the session has a file there, and one such folder would hold back the
// events of every session that has just begun. Any other error can hide the file
// and is returned.
func named(projects, id string) ([]string, error) {
	folders, err := os.ReadDir(projects)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var found []string
	passed := func(err error) bool { return errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) }
	for _, entry := range folders {
		folder := filepath.Join(projects, entry.Name())
		info, err := os.Stat(folder) // an entry can be a link
		if err == nil && info.IsDir() {
			if _, err = os.Stat(filepath.Join(folder, id+".jsonl")); err == nil {
				found = append(found, filepath.Join(folder, id+".jsonl"))
			}
		}
		if err != nil && !passed(err) {
			return nil, err
		}
	}
	return found, nil
}
