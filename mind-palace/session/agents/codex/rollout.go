package codex

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/limits"
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
)

// Root is the folder Codex keeps its rollout files in (config key
// codexSessionsDir). Nothing outside it is ever opened.
type Root string

// File is a rollout file of a Root: its path below the root, the thread that
// its name gives ("" for none), and what the file system says of it.
type File struct {
	Rel     string
	Thread  string
	Size    int64
	ModTime time.Time
}

// rolloutName is the name of a rollout: the local time it was begun, the id
// of its thread, and for a later file of the same thread an id of its own.
// The names of one thread sort by time.
var rolloutName = regexp.MustCompile(`^rollout-\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d-([0-9A-Za-z-]+)(_[0-9A-Za-z-]+)?\.jsonl$`)

// ThreadOf is the thread that a rollout's name says it belongs to.
func ThreadOf(name string) (thread string, ok bool) {
	m := rolloutName.FindStringSubmatch(name)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// resolve is path without symlinks. What does not exist yet is kept as it is
// below the deepest folder that does.
func resolve(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return real, err
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path, nil
	}
	// A link to nothing is no path that may come to exist.
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("a link to a file that does not exist: %w", fs.ErrNotExist)
	}
	if parent, err = resolve(parent); err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

// Rel is the path of a file below the root. A path that is not absolute, or
// that leaves the root by ".." or by a symlink, is refused.
func (r Root) Rel(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("the path is not absolute")
	}
	root, err := resolve(filepath.Clean(string(r)))
	if err != nil {
		return "", err
	}
	real, err := resolve(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", errors.New("the path is outside the Codex sessions folder")
	}
	return rel, nil
}

// Open opens the regular file at rel. A symlink cannot lead out of the root,
// also not one that is put there after Rel.
func (r Root) Open(rel string) (*os.File, error) {
	if !filepath.IsLocal(rel) {
		return nil, errors.New("the path is outside the Codex sessions folder")
	}
	root, err := os.OpenRoot(string(r))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() { // opening a pipe would wait for its writer
		return nil, &fs.PathError{Op: "open", Path: rel, Err: errors.New("not a regular file")}
	}
	return root.Open(rel)
}

// List is every rollout file of the root, by path. It reads folders only and
// opens no file. A root that does not exist has none.
func (r Root) List() ([]File, error) {
	all, err := r.ListAll()
	return all.Files, err
}

// Listing is what a root holds.
type Listing struct {
	Files []File
	// Compressed is the rollout files that Codex has compressed, which are
	// not read.
	Compressed []File
	// Unread is the folders and files below the root that could not be looked
	// at.
	Unread []Unread
	// Gone says that the root is not there, or went away meanwhile. It can be
	// away for now, so this says nothing of the files that it has.
	Gone bool
}

// Unread is a folder or a file, by its path below the root, and why it could
// not be looked at.
type Unread struct {
	Rel string
	Err error
}

// ListAll is List with what List leaves out.
func (r Root) ListAll() (all Listing, err error) {
	root, err := filepath.EvalSymlinks(string(r))
	if errors.Is(err, fs.ErrNotExist) {
		return Listing{Gone: true}, nil
	}
	if err != nil {
		return all, err
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil && path == root {
			return err
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		var info fs.FileInfo
		if err == nil {
			name := d.Name()
			if !d.Type().IsRegular() || !strings.HasPrefix(name, "rollout-") {
				return nil
			}
			if !strings.HasSuffix(name, ".jsonl") && !strings.HasSuffix(name, ".jsonl.zst") {
				return nil
			}
			info, err = d.Info()
		}
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) { // else it went away
				all.Unread = append(all.Unread, Unread{rel, err})
			}
			return nil
		}
		name, compressed := strings.CutSuffix(d.Name(), ".zst")
		thread, _ := ThreadOf(name)
		into := &all.Files
		if compressed {
			into = &all.Compressed
		}
		*into = append(*into, File{Rel: rel, Thread: thread, Size: info.Size(), ModTime: info.ModTime()})
		return nil
	})
	if _, gone := os.Lstat(root); errors.Is(gone, fs.ErrNotExist) {
		return Listing{Gone: true}, nil // during the walk, which then missed files
	}
	return all, err
}

// filesOf is others.Files for what the session's other files decide: a place, or
// whether anything may be stored. That cannot be told while the root is away.
func filesOf(others Others, changed time.Time) (Listing, error) {
	all, err := others.Files(changed)
	if err == nil && all.Gone {
		err = fmt.Errorf("the Codex sessions folder is not there: %w", fs.ErrNotExist)
	}
	return all, err
}

// still is an error when the file at rel is not the one that was opened. The root
// went away then, or another one took its place, so that a file which was not found
// can be there all the same. An open file can be read even so.
func (r Root) still(rel string, opened fs.FileInfo) error {
	info, err := os.Lstat(filepath.Join(string(r), rel))
	if err == nil && !os.SameFile(info, opened) {
		return ErrWait
	}
	return err
}

// EachLine visits the complete lines of the file at rel that are before an
// offset, with their numbers. text is only valid during the visit, and nil for
// a line that is too long for any store.
func (r Root) EachLine(rel string, to int64, visit func(n int, text []byte)) error {
	f, err := r.Open(rel)
	if err != nil {
		return err
	}
	defer f.Close()
	n := 0
	return eachLine(f, 0, to, func(l rawLine) error {
		visit(n, l.text)
		n++
		return nil
	})
}

// OfThread is the paths of a thread's files, oldest first.
func OfThread(files []File, thread string) []string {
	var out []string
	for _, f := range files {
		if f.Thread == thread {
			out = append(out, f.Rel)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(cmp.Compare(filepath.Base(a), filepath.Base(b)), cmp.Compare(a, b))
	})
	return out
}

// Meta is what a rollout's first line says about it.
type Meta struct {
	// SessionID is the session the lines are stored under: the thread itself,
	// or for a subagent the thread at its root.
	SessionID string `json:"session_id"`
	ThreadID  string `json:"thread_id"`
	Subagent  bool   `json:"subagent,omitempty"`
	// Created is when the file was begun. It differs between two files of one
	// thread.
	Created string `json:"created,omitempty"`
	Cwd     string `json:"first_cwd"`

	gitOrigin, gitBranch string
}

// metaOf reads a session_meta line. ok is false for any other line, and for
// one without a folder or with an id that is no plain name.
func metaOf(line session.Doc) (m Meta, ok bool) {
	p := line.Map("payload")
	if line["type"] != "session_meta" || p == nil {
		return Meta{}, false
	}
	m.ThreadID, _ = p.String("id")
	m.SessionID, _ = p.String("session_id")
	m.Created, _ = p.String("timestamp")
	m.Cwd, _ = p.String("cwd")
	origin, _ := p.Map("git").String("repository_url")
	m.gitOrigin = gitinfo.WithoutLogin(origin)
	m.gitBranch, _ = p.Map("git").String("branch")
	if m.SessionID == "" {
		m.SessionID = m.ThreadID
	}
	if source := p.Map("source"); m.SessionID == m.ThreadID && source["subagent"] != nil {
		// A subagent that does not name its root goes under its parent.
		parent, _ := p.String("parent_thread_id")
		if parent == "" {
			parent, _ = source.Map("subagent").Map("thread_spawn").String("parent_thread_id")
		}
		if parent != "" {
			m.SessionID = parent
		}
	}
	m.Subagent = m.SessionID != m.ThreadID
	return m, plainName(m.ThreadID) && plainName(m.SessionID) && m.Cwd != ""
}

// Meta is what the first line of the file at rel says. A file whose first line
// is no session_meta that can be used is Stopped with NotARollout.
func (r Root) Meta(rel string) (Meta, error) {
	f, err := r.Open(rel)
	if err != nil {
		return Meta{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Meta{}, err
	}
	first, err := firstLine(f, info.Size())
	if err != nil {
		return Meta{}, err
	}
	line, _ := decodeLine(string(first)).(map[string]any)
	m, ok := metaOf(line)
	if !ok {
		return m, &Stopped{NotARollout}
	}
	return m, nil
}

// plainName reports whether an id is safe as one element of a path.
func plainName(id string) bool {
	return id != "" && id != "." && filepath.IsLocal(id) && !strings.ContainsAny(id, `/\`)
}

// Cursor is how far a file is stored.
type Cursor struct {
	// Offset is the byte after the last line, and Lines how many lines are
	// before it, empty ones included.
	Offset int64 `json:"offset"`
	Lines  int   `json:"lines"`
	// Cwd and Model are what the last turn_context named. Before the first
	// one, Cwd is the first line's.
	Cwd   string `json:"cwd,omitempty"`
	Model string `json:"model,omitempty"`
	// LastStart and LastHash are the first byte and the hash of the last
	// line. A file whose line there is another one was written anew.
	LastStart int64  `json:"last_start"`
	LastHash  string `json:"last_hash,omitempty"`
}

// Rollout is one file and how far it is stored. The zero value with a path is
// a file nothing is known about yet: its place then comes from the store.
type Rollout struct {
	Rel string `json:"rel"`
	Meta
	// Head is the hash of the first line, "" until the file has its place.
	Head string `json:"head,omitempty"`
	// ListHead is the head that the list of files has instead: that of the file
	// Codex wrote, when this one was restored with marks in its first line.
	ListHead string `json:"list_head,omitempty"`
	// FirstSeq is the seq of the file's first line: line n, from 0, has the
	// seq FirstSeq + n.
	FirstSeq int `json:"first_seq"`
	Cursor
	// Next is the seq of the next file's first line, 0 when there is none.
	Next int `json:"next,omitempty"`
	// Unresolved is what FolderRule.Now was when the lines before the cursor were judged.
	Unresolved string `json:"unresolved,omitempty"`
	// LastAt is, with Capture.Past, when the last stored line was written.
	LastAt time.Time `json:"-"`
}

// NewRollout is the file at rel, which Pull gives its place.
func NewRollout(rel string) *Rollout { return &Rollout{Rel: rel} }

// Placed reports whether the seqs of the file's lines are known.
func (r *Rollout) Placed() bool { return r.Head != "" }

// entry is the file as rollout_files names it.
func (r *Rollout) entry() session.RolloutFile {
	return session.RolloutFile{ThreadID: r.ThreadID, Name: filepath.Base(r.Rel), FirstSeq: r.FirstSeq, Head: cmp.Or(r.ListHead, r.Head)}
}

// Line is one line of a rollout: its number in the file, its exact text, what
// it decodes to, and the folder and model it was written with.
type Line struct {
	N     int
	Text  string
	Value any
	Cwd   string
	Model string
}

// Time is when Codex wrote the line, zero when it does not say so.
func (l Line) Time() time.Time { return session.LineTime(session.Doc{"line": l.Value}) }

// Batch is what was just stored: the lines, the same as transcript lines
// (none for a subagent), and the seqs of those too large for the store.
type Batch struct {
	Lines      []Line
	Transcript []session.TranscriptLine
	TooLarge   []int
}

// Others is what Pull needs to know of the other files.
type Others interface {
	// Files is what the root holds, as Root.ListAll has it. A caller can keep it,
	// but not from before the time changed.
	Files(changed time.Time) (Listing, error)
	// End stores the file at rel to its end and is the seq after its last
	// line.
	End(ctx context.Context, rel string) (int, error)
}

// Stopped says why nothing more of a file is stored. It holds no content.
type Stopped struct{ Reason string }

func (s *Stopped) Error() string { return "the rollout file is not stored further: " + s.Reason }

// The reasons of Stopped. PROTOCOL.md, "Codex rollout files", explains them.
// Pull gives all but the last two: they are for a caller to report that Pull
// has returned another error for some time.
const (
	NotARollout  = "not-a-rollout" // the first line is no session_meta that can be used
	UnknownName  = "unknown-name"  // the name does not give the thread of the first line
	Rewritten    = "rewritten"     // a stored line is another one now
	Shorter      = "shorter"       // the file has fewer lines than are stored
	OtherLines   = "other-lines"   // other lines are stored where these would go
	Copied       = "copy"          // the same file is there under another name or folder
	PreviousFile = "previous-file" // the file before it in the thread is not stored
	NotTaken     = "not-taken"     // the store did not keep the file's entry
	Unreadable   = "unreadable"    // the file or its folder cannot be read, or not be judged by excludePaths; it is tried again
	StoreError   = "store-error"   // the store fails; it is tried again
)

// Failure is the reason to report for an error that is none of the package's.
func Failure(err error) string {
	var file *fs.PathError
	if errors.As(err, &file) || errors.Is(err, errUnchecked) || errors.Is(err, ErrFolderUntold) {
		return Unreadable
	}
	return StoreError
}

var (
	// ErrUnfinished means that the first line has no end yet.
	ErrUnfinished = errors.New("the first line is unfinished")
	// ErrExcluded means that the session was in an excluded folder. Nothing
	// more of it is stored.
	ErrExcluded = errors.New("the session is in an excluded folder")
	// ErrWait means that the file changed while it was looked at.
	ErrWait = errors.New("the file is changing")
	// ErrFolderUntold means that it cannot be told whether a folder is excluded: its
	// file system does not say where the symlinks of its name lead.
	ErrFolderUntold = errors.New("it cannot be told whether a folder is excluded: its file system does not answer")
)

// FolderRule is the rule of excludePaths for folders; nil excludes none.
type FolderRule struct {
	// Judge reports whether a folder is excluded from capture. After an error, such as
	// ErrFolderUntold, that is not told: nothing of the session may be stored then, and
	// nothing be kept that takes the folder for one outside.
	Judge func(ctx context.Context, folder string) (bool, error)
	// Unresolved is the patterns that Judge knows by the written name only until their
	// file system answers: their places in excludePaths, with a space between, "" for
	// none. It never gets more in one process. nil is for a rule that has none.
	Unresolved func() string
}

// Among is those of the folders that are excluded. The error is for one that is not
// told. The first of those is waited for only, so that many cost no more time.
func (r *FolderRule) Among(ctx context.Context, folders ...string) (excluded []string, err error) {
	for _, folder := range folders {
		is, untold := r.Judge(ctx, folder)
		if is {
			excluded = append(excluded, folder)
		} else if untold != nil && err == nil {
			err = untold
			ended, cancel := context.WithCancel(ctx)
			cancel()
			ctx = ended
		}
	}
	return excluded, err
}

// Now is Unresolved. Who keeps that a session was in no excluded folder keeps with it
// what Now was before the look, and asks Holds later.
func (r *FolderRule) Now() string {
	if r == nil || r.Unresolved == nil {
		return ""
	}
	return r.Unresolved()
}

// Holds reports whether it still goes that a folder is outside which was judged while
// these patterns were unresolved: each of them is so now. Else the look has to be made
// again.
func (r *FolderRule) Holds(unresolved string) bool {
	if unresolved == "" {
		return true
	}
	now := strings.Fields(r.Now())
	return !slices.ContainsFunc(strings.Fields(unresolved), func(at string) bool { return !slices.Contains(now, at) })
}

// Capture stores rollout files. It holds what the live capture of the daemon,
// the relay's catch-up and the backfill share. One goroutine uses it.
type Capture struct {
	Store session.Store
	// StoreFor, when set, gives the store for the lines that were written in the folder
	// cwd, by Line.Cwd. Lines that follow each other and have one store, which can be
	// compared, go together. While they are written, and during Stored, Store is that
	// one; the session's record goes to the Store that Pull began with. After an error
	// Pull returns it, and nothing is stored from the line on.
	StoreFor  func(ctx context.Context, cwd string) (session.Store, error)
	AccountID string
	Host      *session.HostInfo
	Root      Root
	// Excluded is the rule of excludePaths; nil means that no folder is excluded.
	// While it cannot tell a folder of a session, nothing of the session is stored,
	// and the line or event that names the folder counts as not looked at.
	Excluded *FolderRule
	// Git is a folder's repository and branch, for a session whose first line
	// names none; nil leaves them out.
	Git func(ctx context.Context, dir string) (origin, branch string)
	// Past says that the files are history: a session was last seen at the
	// time of its last line, not at that of its file, which can be a copy.
	Past bool
	// Sending is called before each batch, with how many lines and bytes of the
	// file it has, and with none before the file is recorded with its session.
	// After an error nothing is sent, and Pull returns it. nil is allowed.
	Sending func(r *Rollout, lines int, size int64) error
	// Stored is called after each batch; nil is allowed.
	Stored func(r *Rollout, b Batch)
	// Chunk is about how many bytes of a file make a batch, chunkBytes when it
	// is 0. Stored may change it for the next one.
	Chunk int64
	// Looked is how far each file was looked through for an excluded folder, by
	// its path. A caller that keeps it for the next process, which has to have
	// the same Excluded, spares that one the reads.
	Looked map[string]Looked
	// Left is called when a session is found to be in an excluded folder, once by
	// each Capture; nil is allowed.
	Left func(sessionID string)
	// Known reports whether something other than the files says that a session was in
	// an excluded folder, which is asked once for each session. An error means that
	// it cannot be told, and nothing of the session is stored. nil knows nothing.
	Known func(sessionID string) (bool, error)

	asked map[string]string // sessions of which Known knew nothing, with unresolved
	// unresolved is what Excluded.Now was when the present look began.
	unresolved string
	excluded   map[string]bool      // sessions seen in an excluded folder
	began      map[string]time.Time // when sessions began, for sessionExcluded
}

// Looked says that a file has no excluded folder in the lines before Offset.
type Looked struct {
	// SessionID is the session that its first line names.
	SessionID string `json:"session_id"`
	// Size and ModTime are those of the file at the last look. While it has
	// them, nothing in it is new.
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mtime"`
	// Partial says that there were lines after Offset that were not looked at:
	// the look was for another session, or was cut off.
	Partial bool  `json:"partial,omitempty"`
	Offset  int64 `json:"offset,omitempty"`
	// Cwd, LastStart and LastHash are as in Cursor.
	Cwd       string `json:"cwd,omitempty"`
	LastStart int64  `json:"last_start,omitempty"`
	LastHash  string `json:"last_hash,omitempty"`
	// Unresolved is what FolderRule.Now was before the look.
	Unresolved string `json:"unresolved,omitempty"`
}

// cursor is where the look ended. The lines before it are not counted.
func (l Looked) cursor() Cursor {
	return Cursor{Offset: l.Offset, Cwd: l.Cwd, LastStart: l.LastStart, LastHash: l.LastHash}
}

// chunkBytes is about how much of a file is held at once.
const chunkBytes = 2 << 20

// Pull stores the complete lines that the file has and the store lacks. A
// file without a place gets one first. The error is one of the package's own,
// or one of the file system or the store, after which Pull can be called
// again with the same Rollout.
func (c *Capture) Pull(ctx context.Context, r *Rollout, others Others) error {
	defer c.begin()()
	f, err := c.Root.Open(r.Rel)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	size := info.Size()

	var doc session.Doc
	if r.Placed() {
		if err := c.mayStore(ctx, r.SessionID); err != nil {
			return err
		}
		if doc, err = c.session(ctx, r.SessionID); err != nil {
			return err
		}
		// Without the entry an import put another list there, or the session
		// was forgotten.
		known := slices.Contains(RecordedFiles(doc), r.entry())
		if known {
			err := r.unchanged(f, size)
			var stopped *Stopped
			if errors.As(err, &stopped) {
				restored, d, ok := c.restored(ctx, r, f, info, others)
				if !ok {
					return err
				}
				*r, doc = *restored, d
			} else if err != nil {
				return err
			}
			if size > r.Offset {
				if known, err = c.free(ctx, r, f, size); err != nil {
					return err
				}
				if err := c.unsentExcluded(ctx, r, f, size); err != nil {
					return err
				}
				if err := c.sessionExcluded(ctx, r, info, others); err != nil {
					return err
				}
			}
		}
		if !known {
			*r = Rollout{Rel: r.Rel}
		}
	}
	if !r.Placed() {
		placed, d, err := c.place(ctx, r.Rel, f, info, others)
		if err != nil {
			r.Meta = placed.Meta // so that a report can name the session
			return err
		}
		*r, doc = *placed, d
	}
	r.Next = nextFile(RecordedFiles(doc), r, r.Next)
	if err := c.store(ctx, r, f, size); err != nil {
		return err
	}
	c.lookedThrough(r.Rel, r.SessionID, r.Cursor, info, true)
	at := info.ModTime()
	if c.Past {
		at = cmp.Or(r.lastTime(f), at)
		r.LastAt = at
	}
	if seen, _ := doc["last_seen"].(time.Time); at.After(seen) {
		return c.Store.TouchSession(ctx, c.AccountID, r.SessionID, at)
	}
	return nil
}

// restored gives a file its place again that changed since it was read, when
// it is now the copy that session restore wrote, with marks of redaction where
// Codex had other text. Any other first line without marks is a file that Codex
// wrote anew, which is told without reading more of it.
func (c *Capture) restored(ctx context.Context, r *Rollout, f *os.File, info fs.FileInfo, others Others) (*Rollout, session.Doc, bool) {
	first, err := firstLine(f, info.Size())
	if err != nil || hash(first) != r.Head && !mask.Match(first) {
		return nil, nil, false
	}
	placed, doc, err := c.place(ctx, r.Rel, f, info, others)
	return placed, doc, err == nil
}

// lastTime is when Codex wrote the last line that is stored, or for one that
// does not say so the last one near it that does; zero when none does.
func (r *Rollout) lastTime(f *os.File) (at time.Time) {
	for _, from := range []int64{r.LastStart, max(0, r.Offset-maxFolderTail)} {
		// The first line of a part that begins in the middle does not decode.
		_ = eachLine(f, from, r.Offset, func(l rawLine) error {
			if t := (Line{Value: decodeLine(string(l.text))}).Time(); !t.IsZero() {
				at = t
			}
			return nil
		})
		if !at.IsZero() {
			break
		}
	}
	return at
}

// free looks at what is stored after the file's last line. The first line of
// the thread's next file, which the list can lack after an import, is where
// this file has to end. The file's own line there is one of a write whose
// answer did not come, or of another process, and is written again. ok is
// false when it is anything else, and the file gets its place anew.
func (c *Capture) free(ctx context.Context, r *Rollout, f *os.File, size int64) (ok bool, err error) {
	past, more, err := c.lines(r).from(ctx, r.FirstSeq+r.Lines)
	if err != nil || !more || r.Next > 0 && past.Seq >= r.Next {
		return err == nil, err
	}
	line, _ := decodeLine(past.Original).(map[string]any)
	if m, is := metaOf(line); !is || m.ThreadID != r.ThreadID || m.Created == r.Created {
		return r.holds(f, size, past)
	}
	r.Next = past.Seq
	return true, nil
}

// holds reports whether a line stored after the cursor is the file's line of
// that number. It looks no further than one batch can reach.
func (r *Rollout) holds(f *os.File, size int64, stored session.OriginalLine) (ok bool, err error) {
	n, errDone := r.FirstSeq+r.Lines, errors.New("done")
	if stored.Original == "" || stored.Seq >= n+linebatch.MaxLines {
		return false, nil
	}
	err = eachLine(f, r.Offset, size, func(l rawLine) error {
		if n == stored.Seq {
			ok = sameLine(stored.Original, string(l.text))
			return errDone
		}
		n++
		return nil
	})
	if err == errDone {
		err = nil
	}
	return ok, err
}

// session is the session's record, nil when there is none.
func (c *Capture) session(ctx context.Context, id string) (session.Doc, error) {
	d, err := c.Store.GetSession(ctx, c.AccountID, id)
	if errors.Is(err, session.ErrNotFound) {
		return nil, nil
	}
	return d, err
}

// RecordedFiles is the rollout_files of a session's record.
func RecordedFiles(d session.Doc) []session.RolloutFile {
	var out []session.RolloutFile
	for _, e := range d.Docs("rollout_files") {
		f := session.RolloutFile{FirstSeq: e.Int("first_seq")}
		f.ThreadID, _ = e.String("thread_id")
		f.Name, _ = e.String("name")
		f.Head, _ = e.String("head")
		out = append(out, f)
	}
	return out
}

// nextFile is the lowest seq at which a later file of r's thread begins, or
// known when the list has none.
func nextFile(files []session.RolloutFile, r *Rollout, known int) int {
	for _, e := range files {
		if e.ThreadID == r.ThreadID && e.FirstSeq > r.FirstSeq && (known == 0 || e.FirstSeq < known) {
			known = e.FirstSeq
		}
	}
	return known
}

// unchanged checks that the part of the file that is stored is still there:
// its first line, its length and its last line.
func (r *Rollout) unchanged(f *os.File, size int64) error {
	if size < r.Offset {
		return &Stopped{Shorter}
	}
	first, err := firstLine(f, size)
	if err != nil {
		return err
	}
	if hash(first) != r.Head {
		return &Stopped{Rewritten}
	}
	if same, err := r.lastLine(f); err != nil || same {
		return err
	}
	return &Stopped{Rewritten}
}

// lastLine reports whether the last line before the cursor is still there.
func (c *Cursor) lastLine(f io.ReaderAt) (same bool, err error) {
	if c.LastHash == "" {
		return true, nil
	}
	last := ""
	err = eachLine(f, c.LastStart, c.Offset, func(l rawLine) error {
		if l.end == c.Offset {
			last = l.hash()
		}
		return nil
	})
	return last == c.LastHash, err
}

// begin notes how far the rule can be told as a look begins, until end. Pull can call
// itself through Others.End.
func (c *Capture) begin() (end func()) {
	before := c.unresolved
	c.unresolved = c.Excluded.Now()
	return func() { c.unresolved = before }
}

// place finds the seq of the file's first line and how much of the file is
// stored, and records the file with its session. Only then may a line of it
// be stored: a file that is in no list has no lines in the store, unless the
// list was replaced. With an error, r says of the file what is known.
func (c *Capture) place(ctx context.Context, rel string, f *os.File, info fs.FileInfo, others Others) (r *Rollout, doc session.Doc, err error) {
	r = &Rollout{Rel: rel}
	size := info.Size()
	thread, ok := ThreadOf(filepath.Base(rel))
	if !ok {
		return r, nil, &Stopped{UnknownName}
	}
	first, err := firstLine(f, size)
	if err != nil {
		return r, nil, err
	}
	r.Head = hash(first)
	line, _ := decodeLine(string(first)).(map[string]any)
	m, ok := metaOf(line)
	if !ok {
		return r, nil, &Stopped{NotARollout}
	}
	r.Meta = m
	if r.ThreadID != thread {
		return r, nil, &Stopped{UnknownName}
	}
	r.Cursor.Cwd, r.Unresolved = r.Meta.Cwd, c.unresolved

	marks, err := c.index(ctx, r, f, size)
	if err == nil {
		err = c.sessionExcluded(ctx, r, info, others)
	}
	if err != nil {
		return r, nil, err
	}
	if doc, err = c.session(ctx, r.SessionID); err != nil {
		return r, nil, err
	}
	lines := c.lines(r)
	if r.FirstSeq, err = c.firstSeq(ctx, r, string(first), doc, lines, others); err == nil {
		err = c.Root.still(rel, info)
	}
	if err != nil {
		return r, nil, err
	}
	r.Next = nextFile(RecordedFiles(doc), r, 0)
	if err := r.resume(ctx, f, size, marks, lines); err != nil {
		return r, nil, err
	}
	if doc, err = c.record(ctx, r, doc, f); err != nil {
		return r, nil, err
	}
	return r, doc, nil
}

// index reads the whole file once. It gives the cursor before every
// linebatch.MaxLines-th line and the one at the end, and refuses a file that
// was ever in an excluded folder, before anything of it is stored.
func (c *Capture) index(ctx context.Context, r *Rollout, f *os.File, size int64) (marks []Cursor, err error) {
	if err := c.mayStore(ctx, r.SessionID, r.Meta.Cwd); err != nil {
		return nil, err
	}
	at := r.Cursor
	err = eachLine(f, 0, size, func(l rawLine) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if at.Lines%linebatch.MaxLines == 0 {
			marks = append(marks, at)
		}
		return c.mayStoreLine(ctx, r.SessionID, &at, l, nil)
	})
	if err == nil {
		c.lookedThrough(r.Rel, r.SessionID, at, nil, false) // for the other files of the session
	}
	return append(marks, at), err
}

// mayStore is ErrExcluded for a session that was in one of the folders, or in
// any other excluded one before, and remembers it. The store can know that of an
// event, and what it keeps nothing of does not count as stored. Any other error means
// that it cannot be told now.
func (c *Capture) mayStore(ctx context.Context, sessionID string, folders ...string) error {
	if c.Excluded == nil {
		return nil
	}
	st := session.ExcluderOf(c.Store)
	covered, untold := c.Excluded.Among(ctx, folders...)
	if len(covered) > 0 || st != nil && st.SessionExcluded(c.AccountID, sessionID) {
		c.exclude(sessionID)
	}
	if c.Known != nil && !c.excluded[sessionID] {
		if judged, asked := c.asked[sessionID]; asked && c.Excluded.Holds(judged) {
			return outside(untold)
		}
		known, err := c.Known(sessionID)
		if err != nil {
			return unchecked(err)
		}
		if known {
			c.exclude(sessionID)
		} else {
			if c.asked == nil {
				c.asked = map[string]string{}
			}
			c.asked[sessionID] = c.unresolved
		}
	}
	if c.excluded[sessionID] {
		return ErrExcluded
	}
	return outside(untold)
}

// outside is the answer for folders of which none is known to be excluded.
func outside(untold error) error {
	if untold != nil {
		return unchecked(untold)
	}
	return nil
}

// exclude remembers that nothing more of a session may be stored, and tells the
// store, which then drops what comes of it in another way.
func (c *Capture) exclude(sessionID string) {
	if c.excluded[sessionID] {
		return
	}
	if c.excluded == nil {
		c.excluded = map[string]bool{}
	}
	c.excluded[sessionID] = true
	if st := session.ExcluderOf(c.Store); st != nil {
		st.ExcludeSession(c.AccountID, sessionID)
	}
	if c.Left != nil {
		c.Left(sessionID)
	}
}

// MayStoreEvent is ErrExcluded for a hook event of Codex whose session was in an
// excluded folder, as far as the event says it, or the files of the session that
// the event names. With others it asks the session's other files too. A folder
// that cannot be read then counts only for a session that is known to have a file.
// whole says that all files of the session were looked through, and no folder was
// left out. It reads only. Any other error means that a file could not be looked
// through, or not be reached, or that a folder cannot be told.
func (c *Capture) MayStoreEvent(ctx context.Context, event session.Doc, others Others) (whole bool, err error) {
	if c.Excluded == nil {
		return false, nil
	}
	defer c.begin()()
	id, _ := event.String("session_id")
	folders, known := EventFolders(event)
	if !known {
		c.exclude(id)
	}
	if err := c.mayStore(ctx, id, folders...); err != nil || c.Root == "" {
		return false, err
	}
	named := false
	for _, key := range []string{"transcript_path", "agent_transcript_path"} {
		path, _ := event.String(key)
		rel, err := c.Root.Rel(path)
		var closed *fs.PathError
		if errors.As(err, &closed) && !errors.Is(err, fs.ErrNotExist) {
			return false, unchecked(err)
		}
		thread, ok := ThreadOf(filepath.Base(rel))
		if err != nil || !ok {
			continue
		}
		named = true
		// A first line that is still being written says nothing yet.
		if err := c.fileExcluded(ctx, id, File{Rel: rel, Thread: thread}); err != nil && !errors.Is(err, ErrWait) {
			return false, err
		}
	}
	if others != nil {
		from := &readable{Others: others, sessionID: id}
		if !named {
			others = from
		}
		err := c.sessionExcluded(ctx, &Rollout{Meta: Meta{SessionID: id}}, nil, others)
		if err != nil && !errors.Is(err, ErrWait) {
			return false, err
		}
		whole = err == nil && !from.leftOut
	}
	if named { // a file that was not found is not there only while the root is
		if _, err := os.Stat(string(c.Root)); err != nil {
			return false, unchecked(err)
		}
	}
	return whole, nil
}

// readable is Others without the folders that cannot be read, the root when it is
// away among them, when the session has no file of its own.
type readable struct {
	Others
	sessionID string
	leftOut   bool // there were such folders
}

func (r *readable) Files(changed time.Time) (Listing, error) {
	all, err := r.Others.Files(changed)
	if len(OfThread(all.Files, r.sessionID)) == 0 {
		r.leftOut = all.Gone || len(all.Unread) > 0
		all.Gone, all.Unread = false, nil
	}
	return all, err
}

// mayStoreLine moves the cursor behind a line of the session and is mayStore for
// the folders that the line names, below the one that would be sent with it. A
// folder that the line does not say in full counts as an excluded one. After an
// error the cursor stays before the line. out, when it is not nil, becomes the line.
func (c *Capture) mayStoreLine(ctx context.Context, sessionID string, at *Cursor, l rawLine, out *Line) error {
	seq, before := at.Lines, *at
	line := at.take(l, out, c.Excluded != nil)
	if c.Excluded == nil || line == nil {
		return nil
	}
	folders, known := foldersOf(seq, line, at.Cwd)
	if !known {
		c.exclude(sessionID)
	}
	err := c.mayStore(ctx, sessionID, folders...)
	if err != nil {
		*at = before // it was not looked at
	}
	return err
}

// sessionExcluded looks for an excluded folder in the other files of r's
// session, those of its own thread and those of its subagents. One is enough,
// and it may not have been read yet, or not in this process. An error means
// that a file could not be looked at. Nothing may be stored then, because it
// can be the one. opened is r's file as it was opened, nil when it is not: what it
// says then can come from any file that was there when it changed.
func (c *Capture) sessionExcluded(ctx context.Context, r *Rollout, opened fs.FileInfo, others Others) error {
	if c.Excluded == nil {
		return nil
	}
	var changed time.Time
	if opened != nil {
		changed = opened.ModTime()
	}
	all, err := filesOf(others, changed)
	if err != nil {
		return err
	}
	var wait error
	began := c.beginning(r.SessionID, all.Files)
	for _, u := range all.Unread {
		// Codex puts a file into the folder of its day, so no file of the
		// session came into a folder that did not change since it began.
		info, err := os.Lstat(filepath.Join(string(c.Root), u.Rel))
		if errors.Is(err, fs.ErrNotExist) || err == nil && info.ModTime().Before(began) {
			continue
		}
		return unchecked(u.Err)
	}
	for _, f := range all.Files {
		if f.Rel == r.Rel || f.ModTime.Before(began) {
			continue
		}
		if err := c.fileExcluded(ctx, r.SessionID, f); errors.Is(err, ErrWait) {
			wait = err
		} else if err != nil {
			return err
		}
	}
	if wait == nil && opened != nil {
		return c.Root.still(r.Rel, opened)
	}
	return wait
}

// beginning is when the session began, zero when that is not known. A
// subagent's file is not older than its session, which spares the first lines
// of most files. The minute is for a file system's coarse times. Only the first
// file of the thread, the one without an id of its own, says it.
func (c *Capture) beginning(sessionID string, files []File) time.Time {
	at, known := c.began[sessionID]
	if own := OfThread(files, sessionID); !known && len(own) > 0 && rolloutName.FindStringSubmatch(filepath.Base(own[0]))[2] == "" {
		m, _ := c.Root.Meta(own[0])
		created, err := time.Parse(time.RFC3339, m.Created)
		if err != nil {
			return time.Time{}
		}
		if c.began == nil {
			c.began = map[string]time.Time{}
		}
		at = created.Add(-time.Minute)
		c.began[sessionID] = at
	}
	return at
}

// fileExcluded looks for an excluded folder in what a file of the session has
// more than at the last look. A file that did not change since is not opened.
func (c *Capture) fileExcluded(ctx context.Context, sessionID string, file File) error {
	if err := cmp.Or(ctx.Err(), c.mayStore(ctx, sessionID)); err != nil {
		return err
	}
	last := c.Looked[file.Rel]
	if !c.Excluded.Holds(last.Unresolved) {
		last = Looked{}
	}
	known := func(size int64, at time.Time) bool { return last.Size == size && last.ModTime.Equal(at) }
	switch last.SessionID {
	case "":
	case sessionID:
		// The list can be older than the file.
		info, err := os.Lstat(filepath.Join(string(c.Root), file.Rel))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return unchecked(err)
		}
		if !last.Partial && known(info.Size(), info.ModTime()) {
			return nil
		}
	default: // a file does not go over to another session unless it is written anew
		if known(file.Size, file.ModTime) {
			return nil
		}
	}
	f, err := c.Root.Open(file.Rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // it went away
	}
	if err != nil {
		return unchecked(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return unchecked(err)
	}
	at := last.cursor()
	same := at.Offset > 0 && at.Offset <= info.Size()
	if same {
		if same, err = at.lastLine(f); err != nil {
			return unchecked(err)
		}
	}
	if !same {
		at = Cursor{}
		var stopped *Stopped
		m, err := c.Root.Meta(file.Rel)
		switch ago := time.Since(info.ModTime()); {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case errors.Is(err, ErrUnfinished):
			if ago.Abs() < firstLineTime {
				return ErrWait
			}
			return nil // it was left like that, and its end is a change
		case err != nil && !errors.As(err, &stopped):
			return unchecked(err)
		}
		last.SessionID = cmp.Or(m.SessionID, file.Thread)
		at.Cwd = m.Cwd
	}
	if last.SessionID != sessionID {
		c.lookedThrough(file.Rel, last.SessionID, at, info, false)
		return nil
	}
	err = c.lookOn(ctx, file.Rel, sessionID, f, &at, info.Size())
	if errors.Is(err, ErrExcluded) || err != nil && ctx.Err() != nil {
		return err
	} else if err != nil {
		return unchecked(err)
	}
	c.lookedThrough(file.Rel, sessionID, at, info, true)
	return nil
}

// lookOn looks for an excluded folder in the lines of a session's file from the
// cursor to the offset to. A look that is cut off goes on there the next time.
func (c *Capture) lookOn(ctx context.Context, rel, sessionID string, f *os.File, at *Cursor, to int64) error {
	err := eachLine(f, at.Offset, to, func(l rawLine) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return c.mayStoreLine(ctx, sessionID, at, l, nil)
	})
	if err != nil && !errors.Is(err, ErrExcluded) && ctx.Err() != nil {
		c.lookedThrough(rel, sessionID, *at, nil, false)
		return ctx.Err()
	}
	return err
}

// unsentExcluded looks for an excluded folder in all that r's file has and the
// store lacks, before any of it is stored. That can be more than is stored in
// one run, so a part that was looked at by an earlier one is passed.
func (c *Capture) unsentExcluded(ctx context.Context, r *Rollout, f *os.File, size int64) error {
	if c.Excluded == nil {
		return nil
	}
	at := r.Cursor
	if !c.Excluded.Holds(r.Unresolved) { // what is stored can name such a folder
		at = Cursor{Cwd: r.Meta.Cwd}
	}
	if last := c.Looked[r.Rel]; c.Excluded.Holds(last.Unresolved) && last.SessionID == r.SessionID && last.Offset > at.Offset && last.Offset <= size {
		done := last.cursor()
		if same, err := done.lastLine(f); err != nil {
			return err
		} else if same {
			at = done
		}
	}
	if err := c.lookOn(ctx, r.Rel, r.SessionID, f, &at, size); err != nil {
		return err
	}
	c.lookedThrough(r.Rel, r.SessionID, at, nil, false) // whole once it is stored
	r.Unresolved = c.unresolved
	return nil
}

var errUnchecked = errors.New("a file that can be of the session cannot be looked through for an excluded folder")

// unchecked is the error for what could not be looked through, or not be judged.
func unchecked(err error) error {
	if errors.Is(err, errUnchecked) {
		return err
	}
	return fmt.Errorf("%w: %w", errUnchecked, err)
}

// firstLineTime is how long a file whose first line has no end may be one that
// is being written.
const firstLineTime = time.Minute

// lookedThrough notes that a file has no excluded folder before the cursor.
// info is that of the file before the look, nil when the next one has to open
// it, and whole says that the look came to the end of that.
func (c *Capture) lookedThrough(rel, sessionID string, at Cursor, info fs.FileInfo, whole bool) {
	if c.Excluded == nil {
		return
	}
	l := Looked{SessionID: sessionID, Size: -1, Partial: !whole, Offset: at.Offset, LastStart: at.LastStart, LastHash: at.LastHash, Unresolved: c.unresolved}
	if at.Offset > 0 { // else its first line says it, and it can be an excluded one
		l.Cwd = at.Cwd
	}
	if info != nil {
		l.Size, l.ModTime = info.Size(), info.ModTime()
	}
	if c.Looked == nil {
		c.Looked = map[string]Looked{}
	}
	c.Looked[rel] = l
}

// firstSeq is the seq of the file's first line.
//
// The list in the session's record decides when it has the file's head. An
// import can have replaced the list by a shorter one or by one with masked
// names and heads, so a file that is not in it can have its lines stored all
// the same. The stored lines then decide: the file is where its first line
// is. A file that has no line stored goes after the thread's file before it,
// and nowhere when other lines are there.
func (c *Capture) firstSeq(ctx context.Context, r *Rollout, first string, doc session.Doc, lines *storedLines, others Others) (int, error) {
	name := filepath.Base(r.Rel)
	all, err := filesOf(others, time.Time{})
	if err != nil {
		return 0, err
	}
	rels := OfThread(all.Files, r.ThreadID)
	onDisk := map[string]bool{}
	var before []string
	for _, rel := range rels {
		base := filepath.Base(rel)
		if base == name && rel < r.Rel {
			return 0, &Stopped{Copied}
		}
		onDisk[base] = true
		if base < name {
			before = append(before, rel)
		}
	}
	files := RecordedFiles(doc)
	for _, e := range files {
		if e.Head == r.Head {
			if e.Name != name && onDisk[e.Name] {
				return 0, &Stopped{Copied}
			}
			return e.FirstSeq, nil
		}
	}
	for _, e := range files {
		if e.Name == name && isHash(e.Head) {
			// The first line as it is stored, marks and all, is that of a restored
			// file. The list keeps the head of the file that Codex wrote.
			if l, _, err := lines.from(ctx, e.FirstSeq); err != nil {
				return 0, err
			} else if l.Seq == e.FirstSeq && l.Original == first && mask.MatchString(first) {
				r.ListHead = e.Head
				return e.FirstSeq, nil
			}
			return 0, &Stopped{Rewritten}
		}
	}

	start, follows := 0, false
	for i := len(before) - 1; i >= 0 && !follows; i-- {
		end, err := others.End(ctx, before[i])
		var stopped *Stopped
		switch {
		case err == nil:
			start, follows = end, true
		case errors.Is(err, ErrUnfinished), errors.Is(err, fs.ErrNotExist), errors.As(err, &stopped) && stopped.Reason == Copied:
			// It has no lines of its own; the one before it counts.
		case errors.As(err, &stopped):
			return 0, &Stopped{PreviousFile}
		default:
			return 0, err
		}
	}
	if doc == nil {
		return start, nil
	}
	if _, taken, err := lines.from(ctx, start); err != nil {
		return 0, err
	} else if taken {
		found, err := lines.find(ctx, r.Meta, first)
		if err != nil || found.at >= 0 {
			return max(found.at, 0), err
		}
		later := slices.ContainsFunc(files, func(e session.RolloutFile) bool {
			id, ok := ThreadOf(e.Name)
			return ok && id == r.ThreadID && e.Name >= name
		})
		if follows || later || found.later {
			return 0, &Stopped{OtherLines}
		}
		start = found.end
	}
	if !follows {
		for _, e := range files { // an older file that is gone, with no line stored
			if e.ThreadID == r.ThreadID && e.Name < name {
				start = max(start, e.FirstSeq+1)
			}
		}
	}
	return start, nil
}

// storedLines reads what the store has of one transcript.
type storedLines struct {
	c                     *Capture
	sessionID, subagentID string
}

// lines is the transcript that the file belongs to.
func (c *Capture) lines(r *Rollout) *storedLines {
	s := &storedLines{c: c, sessionID: r.SessionID}
	if r.Subagent {
		s.subagentID = r.ThreadID
	}
	return s
}

func (s *storedLines) page(ctx context.Context, from, limit int) ([]session.OriginalLine, error) {
	return s.c.Store.OriginalLines(ctx, session.OriginalQuery{
		AccountID: s.c.AccountID, SessionID: s.sessionID, SubagentID: s.subagentID, FromSeq: from, Limit: limit})
}

// from is the first stored line at or after seq.
func (s *storedLines) from(ctx context.Context, seq int) (l session.OriginalLine, ok bool, err error) {
	page, err := s.page(ctx, seq, 1)
	if err != nil || len(page) == 0 {
		return l, false, err
	}
	return page[0], true, nil
}

// each visits the stored lines from seq on, index being the number of lines
// before it from there.
func (s *storedLines) each(ctx context.Context, seq int, visit func(index int, l session.OriginalLine) error) error {
	for index := 0; ; {
		page, err := s.page(ctx, seq, 0)
		if err != nil || len(page) == 0 {
			return err
		}
		for _, l := range page {
			if err := visit(index, l); err != nil {
				return err
			}
			index, seq = index+1, l.Seq+1
		}
	}
}

// line is the stored line at index, for one whose text is not stored.
func (s *storedLines) line(ctx context.Context, index int) (session.Doc, error) {
	var docs []session.Doc
	var err error
	if s.subagentID != "" {
		if docs, err = s.c.Store.SubagentLines(ctx, s.c.AccountID, s.sessionID, s.subagentID); err == nil {
			docs = docs[min(index, len(docs)):]
		}
	} else {
		docs, err = s.c.Store.TranscriptLines(ctx, session.LineQuery{AccountID: s.c.AccountID, SessionID: s.sessionID, Offset: index, Limit: 1})
	}
	if err != nil || len(docs) == 0 {
		return nil, err
	}
	return docs[0].Line(), nil
}

// foundLine is where a file's first line is stored: at is -1 when it is not.
// end is the seq after the last stored line, and later says that a file of
// the thread that was begun after this one is stored.
type foundLine struct {
	at, end int
	later   bool
}

// find looks for a file's first line among all stored lines. A line of the
// same file that says something else means that the file was written anew.
func (s *storedLines) find(ctx context.Context, m Meta, first string) (foundLine, error) {
	out, masked := foundLine{at: -1}, []int{}
	want := decodeLine(first)
	err := s.each(ctx, 0, func(index int, l session.OriginalLine) error {
		out.end = l.Seq + 1
		if out.at >= 0 || l.Original != "" && !strings.Contains(l.Original, "session_meta") {
			return nil
		}
		if l.Original == first {
			out.at = l.Seq
			return nil
		}
		var line session.Doc
		if l.Original != "" {
			line, _ = decodeLine(l.Original).(map[string]any)
		} else {
			var err error
			if line, err = s.line(ctx, index); err != nil {
				return err
			}
		}
		if line["type"] != "session_meta" {
			return nil
		}
		if sameValue(plain(line), want) {
			masked = append(masked, l.Seq)
			return nil
		}
		p := line.Map("payload")
		id, _ := p.String("id")
		created, _ := p.String("timestamp")
		if id == m.ThreadID && created == m.Created {
			return &Stopped{Rewritten}
		}
		out.later = out.later || id == m.ThreadID && created > m.Created
		return nil
	})
	if err != nil || out.at >= 0 {
		return out, err
	}
	switch len(masked) {
	case 0:
		return out, nil
	case 1:
		out.at = masked[0]
		return out, nil
	}
	return out, &Stopped{OtherLines} // masks hide which one it is
}

// resume sets the cursor behind the last line that needs no writing, after a
// check that the stored lines are those of the file.
func (r *Rollout) resume(ctx context.Context, f *os.File, size int64, marks []Cursor, lines *storedLines) error {
	total := marks[len(marks)-1].Lines
	past, more, err := lines.from(ctx, r.FirstSeq+total)
	if err != nil {
		return err
	}
	if more && (r.Next == 0 || past.Seq < r.Next) {
		if !strings.Contains(past.Original, `"session_meta"`) {
			if info, err := f.Stat(); err != nil || info.Size() != size {
				return cmp.Or(err, ErrWait) // another process stored what came since
			}
			return &Stopped{Shorter}
		}
		r.Next = past.Seq // a file that the list does not name
	}
	end := r.FirstSeq + total
	if r.Next > 0 {
		end = min(end, r.Next)
	}
	// Mostly nothing of the file is stored.
	if l, found, err := lines.from(ctx, r.FirstSeq); err != nil || !found || l.Seq >= end {
		return err
	}
	// The highest stored seq below end, by halving: low is stored or before
	// the file, and nothing is stored from high on.
	low, high := r.FirstSeq-1, end
	for low+1 < high {
		l, found, err := lines.from(ctx, low+1+(high-low-1)/2)
		if err != nil {
			return err
		}
		if found && l.Seq < high {
			low = l.Seq
		} else {
			high = low + 1 + (high-low-1)/2
		}
	}
	if low < r.FirstSeq {
		return nil
	}

	// A write that was cut off can have left holes in its last batch.
	stored := low - r.FirstSeq + 1
	r.Cursor = marks[max(0, stored-linebatch.MaxLines)/linebatch.MaxLines]
	texts := map[int]string{}
	errDone := errors.New("done")
	err = lines.each(ctx, r.FirstSeq+r.Lines, func(_ int, l session.OriginalLine) error {
		if l.Seq > low {
			return errDone
		}
		texts[l.Seq] = l.Original
		return nil
	})
	if err != nil && err != errDone {
		return err
	}
	at, hole := r.Cursor, false
	err = eachLine(f, at.Offset, size, func(l rawLine) error {
		if at.Lines == stored {
			return errDone
		}
		text, has := texts[r.FirstSeq+at.Lines]
		if has && text != "" && !sameLine(text, string(l.text)) {
			return &Stopped{Rewritten}
		}
		at.take(l, nil, false)
		if hole = hole || !has && !l.blank(); !hole {
			r.Cursor = at
		}
		return nil
	})
	if err == errDone {
		err = nil
	}
	return err
}

// record puts the file into the session's record and fills in what the record
// lacks. It returns the record as the store has it then.
func (c *Capture) record(ctx context.Context, r *Rollout, doc session.Doc, f *os.File) (session.Doc, error) {
	files, own := RecordedFiles(doc), r.entry()
	in := session.Session{SessionID: r.SessionID, AccountID: c.AccountID, Agent: session.AgentCodex}
	if !r.Subagent {
		path, _ := doc.String("transcript_path")
		name := filepath.Base(path)
		if thread, _ := ThreadOf(name); path == "" || thread == r.ThreadID && name < own.Name {
			in.TranscriptPath = filepath.Join(string(c.Root), r.Rel)
		}
	}
	if slices.Contains(files, own) && in.TranscriptPath == "" {
		return doc, nil
	}
	in.RolloutFiles = withFile(files, own)
	if doc == nil {
		in.LastSeen, _ = time.Parse(time.RFC3339, r.Created) // becomes started_at
		in.Host = c.Host
	} else {
		in.LastSeen, _ = doc["last_seen"].(time.Time)
	}
	if in.LastSeen.IsZero() {
		info, err := f.Stat()
		if err != nil {
			return nil, err
		}
		in.LastSeen = info.ModTime()
	}
	if cwd, _ := doc.String("cwd"); cwd == "" {
		in.Cwd, in.ProjectPath = r.Meta.Cwd, session.AgentProjectPath(r.Meta.Cwd)
	}
	if origin, _ := doc.String("git_origin"); origin == "" && in.Cwd != "" {
		in.GitOrigin, in.GitBranch = r.gitOrigin, r.gitBranch
		if in.GitOrigin == "" && c.Git != nil {
			in.GitOrigin, in.GitBranch = c.Git(ctx, r.Meta.Cwd)
			in.GitOrigin = gitinfo.WithoutLogin(in.GitOrigin)
		}
	}
	if c.Sending != nil {
		if err := c.Sending(r, 0, 0); err != nil {
			return nil, err
		}
	}
	if err := c.Store.UpsertSession(ctx, in); err != nil {
		return nil, err
	}
	doc, err := c.session(ctx, r.SessionID)
	if err == nil && !slices.Contains(RecordedFiles(doc), own) {
		err = &Stopped{NotTaken}
	}
	return doc, err
}

// withFile is files with own in the place of the entries for the same file:
// those with its head, its name, or its thread and first seq. When there is
// none, an entry whose thread is masked and that begins at the same seq is
// taken for it.
func withFile(files []session.RolloutFile, own session.RolloutFile) []session.RolloutFile {
	out, at := []session.RolloutFile{}, -1
	for _, e := range files {
		if e.Head != own.Head && e.Name != own.Name && (e.ThreadID != own.ThreadID || e.FirstSeq != own.FirstSeq) {
			out = append(out, e)
		} else if at < 0 {
			at = len(out)
			out = append(out, own)
		}
	}
	if at < 0 {
		at = slices.IndexFunc(out, func(e session.RolloutFile) bool {
			return e.FirstSeq == own.FirstSeq && mask.MatchString(e.ThreadID) && !isHash(e.Head)
		})
		if at < 0 {
			return append(out, own)
		}
		out[at] = own
	}
	return out
}

// store writes the file's lines from the cursor on, batch by batch. The
// cursor moves only behind lines that are stored. The first line goes alone: a
// write that is cut off can leave holes, and it is by its first line that a
// file is found again when the list of files was replaced. Lines of folders with
// different stores go in different batches (StoreFor).
func (c *Capture) store(ctx context.Context, r *Rollout, f *os.File, size int64) error {
	errFull := errors.New("full")
	defer func(own session.Store) { c.Store = own }(c.Store)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		at, lines, blocked := r.Cursor, []Line{}, false
		most := linebatch.MaxLines
		if at.Lines == 0 {
			most = 1
		}
		var tooLarge []int
		to, waits := session.Store(nil), error(nil)
		err := eachLine(f, at.Offset, size, func(l rawLine) error {
			if at.Lines-r.Lines == most || at.Offset-r.Offset >= cmp.Or(c.Chunk, chunkBytes) {
				return errFull
			}
			seq := r.FirstSeq + at.Lines
			if blocked = r.Next > 0 && seq >= r.Next; blocked {
				return errFull
			}
			var line Line
			before := at
			if err := c.mayStoreLine(ctx, r.SessionID, &at, l, &line); err != nil {
				return err
			}
			if c.StoreFor != nil {
				store, err := c.StoreFor(ctx, line.Cwd)
				if waits = err; err != nil || to != nil && store != to {
					at = before
					return errFull
				}
				to = store
			}
			switch {
			case l.long:
				tooLarge = append(tooLarge, seq)
			case !l.blank():
				lines = append(lines, line)
			}
			return nil
		})
		if err != nil && err != errFull {
			return err
		}
		if at.Offset > r.Offset {
			if to != nil {
				c.Store = to
			}
			if c.Sending != nil {
				if err := c.Sending(r, at.Lines-r.Lines, at.Offset-r.Offset); err != nil {
					return err
				}
			}
			b, err := c.write(ctx, r, lines)
			if err != nil {
				return err
			}
			if err := c.mayStore(ctx, r.SessionID); err != nil {
				return err // the store may have left them out
			}
			b.TooLarge = append(tooLarge, b.TooLarge...)
			r.Cursor = at
			if c.Stored != nil {
				c.Stored(r, b)
			}
		}
		if waits != nil {
			return waits
		}
		if blocked {
			return &Stopped{OtherLines}
		}
		if err == nil {
			return nil
		}
	}
}

// write stores lines of the file.
func (c *Capture) write(ctx context.Context, r *Rollout, lines []Line) (Batch, error) {
	b := Batch{Lines: lines}
	if r.Subagent {
		out := make([]session.SubagentLine, len(lines))
		for i, l := range lines {
			out[i] = session.SubagentLine{SessionID: r.SessionID, SubagentID: r.ThreadID, Seq: r.FirstSeq + l.N, Line: l.Value,
				AccountID: c.AccountID, Host: c.Host, Agent: session.AgentCodex, Cwd: l.Cwd, Original: original(l.Text)}
		}
		var err error
		b.TooLarge, err = writeBatches(out, func(l session.SubagentLine) int { return l.Seq },
			func(part []session.SubagentLine) error { return c.Store.UpsertSubagentLines(ctx, part) })
		return b, err
	}
	out := make([]session.TranscriptLine, len(lines))
	for i, l := range lines {
		out[i] = session.TranscriptLine{SessionID: r.SessionID, Seq: r.FirstSeq + l.N, Line: l.Value,
			AccountID: c.AccountID, Host: c.Host, Agent: session.AgentCodex, Cwd: l.Cwd, Original: original(l.Text)}
	}
	var err error
	b.Transcript = out
	b.TooLarge, err = writeBatches(out, func(l session.TranscriptLine) int { return l.Seq },
		func(part []session.TranscriptLine) error { return c.Store.UpsertTranscriptLines(ctx, part) })
	return b, err
}

// writeBatches writes lines in the batches a store takes and names those that
// are too large for it.
func writeBatches[T session.TranscriptLine | session.SubagentLine](lines []T, seq func(T) int, put func([]T) error) (tooLarge []int, err error) {
	var fit []T
	for _, l := range lines {
		if l = linebatch.Trim(l); linebatch.TooLong(l) {
			tooLarge = append(tooLarge, seq(l))
		} else {
			fit = append(fit, l)
		}
	}
	for _, part := range linebatch.Split(fit) {
		refused, err := linebatch.Refused(put(part))
		if err != nil {
			return nil, err
		}
		tooLarge = append(tooLarge, refused...)
	}
	return tooLarge, nil
}

// original is the text to keep beside a line: none when a JSON string could
// not carry it unchanged.
func original(text string) string {
	if !utf8.ValidString(text) {
		return ""
	}
	return text
}

// maxFolderTail bounds what Folder reads of the end of a file.
const maxFolderTail = 1 << 20

// Folder is the folder a session is in now: the one that the last
// turn_context near the end of its file names, or else the first line's. ok is
// false for a file that does not say it belongs to the session.
func (r Root) Folder(rel, sessionID string) (dir string, ok bool) {
	if _, ok := ThreadOf(filepath.Base(rel)); !ok {
		return "", false
	}
	f, err := r.Open(rel)
	if err != nil {
		return "", false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", false
	}
	first, err := firstLine(f, info.Size())
	if err != nil {
		return "", false
	}
	line, _ := decodeLine(string(first)).(map[string]any)
	m, ok := metaOf(line)
	if !ok || m.SessionID != sessionID {
		return "", false
	}
	at := Cursor{Cwd: m.Cwd}
	// The first line of a part that begins in the middle does not decode.
	err = eachLine(f, max(0, info.Size()-maxFolderTail), info.Size(), func(l rawLine) error {
		at.take(l, nil, false)
		return nil
	})
	return at.Cwd, err == nil
}

// LimitsSample is the newest token_count of the lines just read, with the
// session, the folder and the model it belongs to, and the time it was written
// at. ok is false when there is none, when it is older than limits.Heartbeat,
// and for a subagent, whose window is not the session's. A line can be read
// again, so a caller leaves out one that is not newer than its last sample.
func LimitsSample(r *Rollout, lines []Line, now time.Time) (in limits.Input, at time.Time, ok bool) {
	if r.Subagent {
		return limits.Input{}, at, false
	}
	for _, l := range slices.Backward(lines) {
		value, _ := l.Value.(map[string]any)
		in, ok := LimitsInput(value)
		if !ok {
			continue
		}
		at = l.Time()
		if at.IsZero() || now.Sub(at) > limits.Heartbeat {
			return limits.Input{}, at, false
		}
		in.Agent, in.SessionID, in.Cwd = session.AgentCodex, r.SessionID, l.Cwd
		if l.Model != "" {
			in.Model = map[string]any{"id": l.Model}
		}
		return in, at, true
	}
	return limits.Input{}, at, false
}

// rawLine is a complete line of a file without its newline, from start to
// end. text is only valid during the visit, and nil for a line that is too
// long for any store.
type rawLine struct {
	text       []byte
	long       bool
	start, end int64
}

func (l rawLine) blank() bool { return !l.long && len(bytes.TrimSpace(l.text)) == 0 }

func (l rawLine) hash() string {
	if l.long {
		return "long"
	}
	return hash(l.text)
}

// eachLine visits the complete lines of f between two offsets. A last line
// without a newline is left for later.
func eachLine(f io.ReaderAt, from, to int64, visit func(rawLine) error) error {
	in := bufio.NewReaderSize(io.NewSectionReader(f, from, to-from), 64<<10)
	l := rawLine{start: from, end: from}
	var parts []byte
	for {
		part, err := in.ReadSlice('\n')
		l.end += int64(len(part))
		if err == io.EOF {
			return nil
		}
		if err != nil && err != bufio.ErrBufferFull {
			return err
		}
		if l.long = l.long || len(parts)+len(part) > linebatch.MaxRequest; l.long {
			parts = nil
		} else if err != nil || len(parts) > 0 {
			parts = append(parts, part...)
			part = parts
		}
		if err != nil {
			continue
		}
		if !l.long {
			l.text = part[:len(part)-1]
		}
		if err := visit(l); err != nil {
			return err
		}
		l, parts = rawLine{start: l.end, end: l.end}, parts[:0]
	}
}

// firstLine is the file's first line.
func firstLine(f io.ReaderAt, size int64) ([]byte, error) {
	var first []byte
	errDone := errors.New("done")
	err := eachLine(f, 0, size, func(l rawLine) error {
		first = append([]byte{}, l.text...)
		return errDone
	})
	if err == nil {
		return nil, ErrUnfinished
	}
	if err != errDone {
		return nil, err
	}
	return first, nil
}

// take moves the cursor behind a line. out, when it is not nil, becomes the
// line. It returns the decoded line when folders is set and the line can name
// one, and nil otherwise.
func (c *Cursor) take(l rawLine, out *Line, folders bool) session.Doc {
	var value any
	folders = folders && namesFolder(l.text)
	if !l.long && (out != nil || folders || bytes.Contains(l.text, []byte("turn_context"))) {
		value = decodeLine(string(l.text))
	}
	line, _ := value.(map[string]any)
	if line["type"] == "turn_context" {
		payload := session.Doc(line).Map("payload")
		c.Cwd = cmp.Or(TurnFolder(line), c.Cwd)
		if model, _ := payload.String("model"); model != "" {
			c.Model = model
		}
	}
	if out != nil {
		*out = Line{N: c.Lines, Text: string(l.text), Value: value, Cwd: c.Cwd, Model: c.Model}
	}
	c.LastStart, c.LastHash = l.start, l.hash()
	c.Offset = l.end
	c.Lines++
	if !folders {
		return nil
	}
	return line
}

// decodeLine is what a line decodes to, as capture stores it: one that is not
// JSON is kept as {"raw": line}. It is tail.DecodeLine, which this package
// cannot import.
func decodeLine(text string) any {
	var line any
	if json.Unmarshal([]byte(text), &line) != nil {
		return map[string]any{"raw": text}
	}
	return line
}

func hash(line []byte) string {
	sum := sha256.Sum256(line)
	return hex.EncodeToString(sum[:])
}

// isHash reports whether a head can be compared; a masked one cannot.
func isHash(head string) bool {
	raw, err := hex.DecodeString(head)
	return err == nil && len(raw) == sha256.Size
}

// mask is what package redact leaves in the place of masked text.
var mask = regexp.MustCompile(`\[REDACTED:[^\]]*\]|\[PRIVATE\]`)

// sameLine reports whether a stored text is the written one, but for what
// was masked in it.
func sameLine(stored, written string) bool {
	if stored == written {
		return true
	}
	if !mask.MatchString(stored) {
		return false
	}
	return sameValue(decodeLine(stored), decodeLine(written))
}

func sameValue(stored, written any) bool {
	switch s := stored.(type) {
	case string:
		w, ok := written.(string)
		return ok && sameText(s, w)
	case []any:
		w, ok := written.([]any)
		return ok && slices.EqualFunc(s, w, sameValue)
	case map[string]any:
		w, ok := written.(map[string]any)
		if !ok || len(s) != len(w) {
			return false
		}
		for k, v := range s {
			if other, has := w[k]; has && !sameValue(v, other) || !has && !mask.MatchString(k) {
				return false
			}
		}
		return true
	}
	return stored == written
}

// sameText reports whether written has the text around the masks of stored,
// in order.
func sameText(stored, written string) bool {
	parts := mask.Split(stored, -1)
	if len(parts) == 1 {
		return stored == written
	}
	rest, ok := strings.CutPrefix(written, parts[0])
	for _, part := range parts[1 : len(parts)-1] {
		if !ok {
			return false
		}
		_, rest, ok = strings.Cut(rest, part)
	}
	return ok && strings.HasSuffix(rest, parts[len(parts)-1])
}

// plain is a stored document with the types that JSON decodes to, so that it
// compares with a decoded line.
func plain(d session.Doc) any {
	raw, err := json.Marshal(d)
	if err != nil {
		return nil
	}
	return decodeLine(string(raw))
}
