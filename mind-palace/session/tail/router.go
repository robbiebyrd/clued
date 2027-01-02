package tail

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
)

// StoreFor gives the store for what came from the folder cwd. Folders whose data is
// treated alike have one store, which can be compared. After an error what came from
// there has to wait.
type StoreFor func(ctx context.Context, cwd string) (session.Store, error)

// Router tells through which store each line of one transcript of Claude Code goes: that
// of the folder that the line names (its cwd). A line that names none is of the folder of
// the line before it. Before the first that names one it is of the folder of that one, in
// which the session began. All go to the session's own store while none names any.
type Router struct {
	own    session.Store
	stores StoreFor
	path   string
	offset int64
	// cwd and store are those of the last line that Next gave, once begun.
	begun bool
	cwd   string
	store session.Store
	// moved says that a line that Next gave has another store than own, or that the one
	// before them does.
	moved  bool
	looked bool // at the folder before them
}

// NewRouter is the router for the lines of the file at path from offset on. Without
// stores all go to own.
func NewRouter(own session.Store, stores StoreFor, path string, offset int64) *Router {
	return &Router{own: own, stores: stores, path: path, offset: offset}
}

// Next is the store of the first of the lines, and those from it on that go there too.
// lines are the next ones of the file, at least one. The error means that the first has
// to wait.
func Next[T session.TranscriptLine | session.SubagentLine](ctx context.Context, r *Router, lines []T) (session.Store, []T, error) {
	if r.stores == nil {
		return r.own, lines, nil
	}
	var store session.Store
	for i, l := range lines {
		cwd, to, err := r.of(ctx, lineOf(l))
		if i > 0 && (err != nil || to != store) {
			return store, lines[:i:i], nil
		}
		if err != nil {
			return nil, nil, err
		}
		r.begun, r.cwd, r.store, store = true, cwd, to, to
		r.moved = r.moved || to != r.own
	}
	return store, lines, nil
}

// Moved reports whether a line that Next gave, or the folder in force before them, has
// another store than the session's own. The error means that the store of that folder
// cannot be told.
func (r *Router) Moved(ctx context.Context) (bool, error) {
	if r.stores == nil || r.moved {
		return r.moved, nil
	}
	if !r.looked {
		_, to, err := NewRouter(r.own, r.stores, r.path, r.offset).of(ctx, nil)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		r.looked, r.moved = true, err == nil && to != r.own
	}
	return r.moved, nil
}

// of is the folder and the store of the line after the last one.
func (r *Router) of(ctx context.Context, line any) (cwd string, to session.Store, err error) {
	if cwd = folderOf(line); cwd == "" {
		cwd = r.cwd
		if !r.begun {
			if cwd, err = folderBefore(r.path, r.offset); err == nil && cwd == "" {
				cwd, err = folderAfter(r.path, r.offset)
			}
			if err != nil {
				return "", nil, err
			}
		}
	}
	switch {
	case cwd == "":
		return "", r.own, nil
	case r.begun && cwd == r.cwd:
		return cwd, r.store, nil
	}
	to, err = r.stores(ctx, cwd)
	return cwd, to, err
}

func lineOf[T session.TranscriptLine | session.SubagentLine](line T) any {
	switch l := any(line).(type) {
	case session.TranscriptLine:
		return l.Line
	case session.SubagentLine:
		return l.Line
	}
	panic("unreachable: a line is one of the two")
}

func folderOf(line any) string { return value.LineFolder(value.Object(line)) }

// namesFolder is false for a line that names none, without decoding it.
func namesFolder(text string) bool {
	return strings.Contains(text, "cwd") || strings.Contains(text, "relocatedCwd")
}

// folderAfter is the folder of the first line from offset on that names one, "" without one.
func folderAfter(path string, offset int64) (cwd string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return "", err
	}
	errFound := errors.New("found")
	_, err = EachLine(f, offset, func(l Line) error {
		if namesFolder(l.Text) {
			if cwd = folderOf(DecodeLine(l.Text)); cwd != "" {
				return errFound
			}
		}
		return nil
	})
	if errors.Is(err, errFound) {
		err = nil
	}
	return cwd, err
}

// folderTail is how much of a file folderBefore reads first.
const folderTail = 256 << 10

// folderBefore is the folder of the last line before offset that names one, "" without
// one. Nearly every line does, so the end of that part is mostly enough.
func folderBefore(path string, offset int64) (string, error) {
	if offset <= 0 {
		return "", nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	for size := int64(folderTail); ; size *= 4 {
		part := make([]byte, min(size, offset))
		if _, err := f.ReadAt(part, offset-int64(len(part))); err != nil {
			return "", err
		}
		whole := int64(len(part)) == offset
		for len(part) > 0 {
			at := bytes.LastIndexByte(bytes.TrimSuffix(part, []byte("\n")), '\n') + 1
			if at == 0 && !whole {
				break // a part of a line
			}
			if line := string(part[at:]); namesFolder(line) {
				if cwd := folderOf(DecodeLine(line)); cwd != "" {
					return cwd, nil
				}
			}
			part = part[:at]
		}
		if whole {
			return "", nil
		}
	}
}
