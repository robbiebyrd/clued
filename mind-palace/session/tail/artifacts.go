package tail

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
)

// WatchDir calls onChange(name, fullPath) for every regular file in path that
// is new or whose mtime changed since the previous poll. Subdirectories are
// ignored and a missing directory is waited for. When onChange returns an
// error the file is reported again on the next poll, so a transient failure
// (a file caught mid-write) does not lose the change.
func WatchDir(path string, onChange func(name, fullPath string) error, opts Options) (stop func()) {
	opts = opts.withDefaults()
	mtimes := map[string]int64{}
	return poll(opts, func() bool {
		entries, err := os.ReadDir(path)
		if err != nil {
			return false
		}
		for _, e := range entries {
			if !e.Type().IsRegular() {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			m := info.ModTime().UnixNano()
			if seen, ok := mtimes[e.Name()]; ok && seen == m {
				continue
			}
			if err := onChange(e.Name(), filepath.Join(path, e.Name())); err != nil {
				opts.Logger.Warn("watch dir change failed, will retry", "path", filepath.Join(path, e.Name()), "err", err)
				continue
			}
			mtimes[e.Name()] = m
		}
		return true
	})
}

// FileStamp records how much of an artifact file has been mirrored: its size
// and mtime when it was last read and, for a subagent transcript, the byte
// offset and line count already stored. A file whose size and mtime both
// match its stamp is skipped by MirrorArtifacts.
type FileStamp struct {
	Size   int64 `json:"size"`
	MTime  int64 `json:"mtime"` // UnixNano
	Offset int64 `json:"offset,omitempty"`
	Seq    int   `json:"seq,omitempty"`
}

// Counts reports what one MirrorArtifacts pass wrote.
type Counts struct {
	Subagents int // subagent transcript lines upserted
	Blobs     int // subagent meta, tool result and file-history blobs upserted
	TooLarge  int // subagent transcript lines too large to store, skipped
	Dirs      int // how many of the three artifact directories exist, without those of workflows
}

// Operations named by FileError.Op.
const (
	OpRead  = "read"
	OpStore = "store"
)

// FileError is one artifact MirrorArtifacts could not mirror. The next pass
// retries it: a blob is not stamped in the returned map, and a subagent
// transcript is stamped with the lines stored before the failure and a size
// no file has (see MirrorArtifacts). Stamp is the file as it was found, with
// the offset and seq of what was stored (for a blob, none), so a caller that
// chooses not to retry until the file changes can record it. Err is the
// underlying error (for a store refusal, one for which errors.Is(err,
// session.ErrTooLarge) may hold, as it does for a file refused by its size).
type FileError struct {
	Key   string // "<dir>/<name>", with the path below <dir>: the key MirrorArtifacts uses in the stamp map
	Op    string // OpRead or OpStore
	Stamp FileStamp
	Err   error
}

func (e *FileError) Error() string { return fmt.Sprintf("%s %s: %v", e.Op, e.Key, e.Err) }
func (e *FileError) Unwrap() error { return e.Err }

// FileErrors unpacks the error MirrorArtifacts returns into its FileErrors.
func FileErrors(err error) []*FileError {
	var out []*FileError
	var walk func(error)
	walk = func(err error) {
		if err == nil {
			return
		}
		if parts := joined(err); len(parts) > 0 {
			for _, e := range parts {
				walk(e)
			}
			return
		}
		var fe *FileError
		if errors.As(err, &fe) {
			out = append(out, fe)
		}
	}
	walk(err)
	return out
}

func joined(err error) []error {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		return j.Unwrap()
	}
	return nil
}

// The artifact directories and the key prefixes their files get in the stamp map.
const (
	subagentsDir   = "subagents"
	toolResultsDir = "tool-results"
	fileHistoryKey = "file-history"
)

// MirrorArtifacts mirrors a session's side artifacts into the store once:
// <sessionDir>/subagents/*.jsonl as subagent lines (numbered per subagent from
// the stamped seq, complete lines only), *.meta.json there and every file in
// <sessionDir>/tool-results as utf8 blobs, and every file in fileHistoryDir
// as a base64 blob. The files of the agents that workflows started, in
// subagents/workflows/<run>, are mirrored as those in subagents, under the ids
// of session.WorkflowAgentID; one whose names make no such id is left out.
// Symlinks in these directories are not followed. Only files that are new or
// whose size or mtime differ from their entry in seen are read: first the
// subagent transcripts, those with the fewest new bytes ahead, then the blobs,
// the smallest ahead, so that a blob that takes long holds up only larger ones.
// The returned map holds the stamps of every file mirrored so far (seen is not
// modified) and is what the next pass receives. A subagent transcript that
// shrank is read again from the start
// with seq 0, as a resumed session rewrites it. Its new lines are stored in
// the batches of linebatch.Split, and its stamp advances after each batch. A
// line that is too large to store (session.LinesTooLarge) is counted and
// passed. Missing or empty directory paths are skipped, and so is a file that
// is removed before its turn. Files that could not be read or stored are
// reported together as FileErrors (see FileErrors); the others are still
// processed. A file whose content no store takes (session.MaxDocument) is not
// read: it fails with session.ErrTooLarge. A failed blob is left unstamped. A
// failed subagent transcript is stamped with the offset and seq of the lines
// stored before the failure and a Size of -1, so the next pass retries it from
// the first line not stored. A cancelled ctx ends the pass before the next
// file, with its error.
func MirrorArtifacts(ctx context.Context, store session.Store, accountID, sessionID, sessionDir, fileHistoryDir string, host *session.HostInfo, seen map[string]FileStamp) (map[string]FileStamp, Counts, error) {
	return MirrorArtifactsWithProgress(ctx, store, nil, accountID, sessionID, sessionDir, fileHistoryDir, host, seen, func(string, FileStamp, bool) {})
}

// Progress is told what a pass has done with a file, as soon as it is done:
// stamp is what the next pass has to find for the file. It comes after each
// batch of a subagent transcript and after each file, and with refused for one
// that failed with session.ErrTooLarge.
type Progress func(key string, stamp FileStamp, refused bool)

// MirrorArtifactsWithProgress is MirrorArtifacts for a caller that may not see
// it return. folders, when it is not nil, gives the store of each line of a subagent
// transcript (Router). One that has none fails like one that could not be stored. A blob
// goes to the store of the line that refers to it (blobLines), and waits with it. One that
// no line refers to waits when not all lines could be read, and for as long as its line can
// still come (settleFor, dueFor). Then it goes to store in a session that stayed in its
// folders, and else to the one for what no folder can be told for. In the last pass of a
// session (Folders.Last) it goes there at once. A blob that waits is not
// stamped. Of those that wait for more than a line that is not stored, one FileError tells.
func MirrorArtifactsWithProgress(ctx context.Context, store session.Store, folders *Folders, accountID, sessionID, sessionDir, fileHistoryDir string, host *session.HostInfo, seen map[string]FileStamp, progress Progress) (map[string]FileStamp, Counts, error) {
	return mirrorArtifacts(ctx, store, folders, accountID, sessionID, sessionDir, fileHistoryDir, host, seen, progress, func(string, []int) {})
}

// mirrorArtifacts is MirrorArtifactsWithProgress that tells tooLarge the file
// and the numbers of the lines it passes.
func mirrorArtifacts(ctx context.Context, store session.Store, folders *Folders, accountID, sessionID, sessionDir, fileHistoryDir string, host *session.HostInfo, seen map[string]FileStamp, progress Progress, tooLarge func(key string, seqs []int)) (map[string]FileStamp, Counts, error) {
	m := &mirror{ctx: ctx, store: store, folders: folders, sessionDir: sessionDir, routers: map[string]*Router{}, accountID: accountID, sessionID: sessionID, host: host, prev: seen, next: map[string]FileStamp{}, progress: progress, tooLarge: tooLarge}
	if seen == nil {
		m.prev = map[string]FileStamp{}
	}
	dirs := []struct {
		key, path string
		handle    handler
	}{
		{subagentsDir, join(sessionDir, subagentsDir), m.subagentFile("")},
		{toolResultsDir, join(sessionDir, toolResultsDir), m.blob("tool-result", "", "utf8", session.MaxDocument-1, utf8)},
		{fileHistoryKey, fileHistoryDir, m.blob("file-history", "", "base64", int64(base64.StdEncoding.DecodedLen(session.MaxDocument-1)), base64.StdEncoding.EncodeToString)},
	}
	for _, d := range dirs {
		if err := ctx.Err(); err != nil {
			m.keep = append(m.keep, d.key+"/")
			continue
		}
		entries, ok := m.scan(d.key, d.path, d.handle)
		if ok {
			m.counts.Dirs++
		}
		if d.key == subagentsDir {
			m.scanWorkflows(d.path, entries)
		}
	}
	slices.SortStableFunc(m.changed, func(a, b changedFile) int {
		return cmp.Or(cmp.Compare(a.turn(), b.turn()), cmp.Compare(a.st.Size-a.st.Offset, b.st.Size-b.st.Offset))
	})
	for _, f := range m.changed {
		if ctx.Err() != nil {
			m.keep = append(m.keep, subagentsDir+"/", toolResultsDir+"/", fileHistoryKey+"/")
			break
		}
		m.mirrorFile(f)
	}
	errs := m.errs
	if fe := m.waits; fe != nil {
		fe.Err = fmt.Errorf("waits, one of %d files: %w", m.waiting, fe.Err)
		errs = append(errs, fe)
	}
	if err := ctx.Err(); err != nil {
		errs = append(errs, err)
	}
	return m.result(), m.counts, errors.Join(errs...)
}

func utf8(b []byte) string { return string(b) }

func join(dir, name string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

type mirror struct {
	ctx        context.Context
	store      session.Store
	folders    *Folders // nil when all goes to store
	sessionDir string
	accountID  string
	sessionID  string
	host       *session.HostInfo
	prev, next map[string]FileStamp
	counts     Counts
	errs       []error
	keep       []string // "<dir>/" prefixes whose previous stamps are carried over as they were
	changed    []changedFile
	progress   Progress
	tooLarge   func(key string, seqs []int)

	// For the blobs, with folders (blobStore).
	routers  map[string]*Router // those that the subagents' lines went by, by the keys of their files
	cutOff   bool               // a subagent's transcript was not read to its end
	looked   bool
	again    bool      // it looked from the start, as what was kept did not fit
	named    *nameLook // what lookForNames found
	namedErr error
	// subagents is what transcripts found.
	subagents map[string]transcript
	waiting   int        // how many blobs wait for more than a line
	waits     *FileError // the first of them
}

// handler mirrors one file whose stamp changed: st is its previous stamp, zero
// when new, with the current size and mtime. It stamps the file in next on
// success.
type handler func(key, path string, st FileStamp) error

type changedFile struct {
	key, path string
	st        FileStamp
	handle    handler
}

// turn is 0 for a subagent transcript, which gets further with each batch, and
// 1 for a blob, which is stored as a whole or not at all: one that takes longer
// than a pass has would hold up for ever what comes after it.
func (f changedFile) turn() int {
	if strings.HasPrefix(f.key, subagentsDir+"/") && strings.HasSuffix(f.key, ".jsonl") {
		return 0
	}
	return 1
}

// result is next plus the previous stamps of directories that were not
// scanned to the end, so a transient listing failure or a cancelled context
// does not forget what was mirrored.
func (m *mirror) result() map[string]FileStamp {
	for k, v := range m.prev {
		for _, p := range m.keep {
			if strings.HasPrefix(k, p) {
				if _, done := m.next[k]; !done {
					m.next[k] = v
				}
			}
		}
	}
	return maps.Clone(m.next)
}

// scan visits the regular files of one directory and lists those whose stamp
// changed for handle. Unchanged files keep their stamp; files no longer present
// drop out of the map. It returns what the directory holds, and whether it
// could be listed.
func (m *mirror) scan(dirKey, dir string, handle handler) (entries []os.DirEntry, ok bool) {
	if dir == "" {
		return nil, false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			m.keep = append(m.keep, dirKey+"/")
		}
		return nil, false
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		key := dirKey + "/" + e.Name()
		st, known := m.prev[key]
		if known && st.Size == info.Size() && st.MTime == info.ModTime().UnixNano() {
			m.next[key] = st
			continue
		}
		st.Size, st.MTime = info.Size(), info.ModTime().UnixNano()
		m.changed = append(m.changed, changedFile{key: key, path: filepath.Join(dir, e.Name()), st: st, handle: handle})
	}
	return entries, true
}

// scanWorkflows scans the folder of each run of a workflow. entries is what the
// subagents directory dir holds, so a session without workflows costs nothing.
// A folder that cannot be listed keeps its own stamps and no others.
func (m *mirror) scanWorkflows(dir string, entries []os.DirEntry) {
	if !slices.ContainsFunc(entries, isWorkflows) {
		return
	}
	key, dir := subagentsDir+"/"+session.WorkflowsDir, filepath.Join(dir, session.WorkflowsDir)
	runs, _ := m.scan(key, dir, func(string, string, FileStamp) error { return nil })
	for _, run := range runs {
		if run.IsDir() {
			m.scan(key+"/"+run.Name(), filepath.Join(dir, run.Name()), m.subagentFile(run.Name()))
		}
	}
}

// mirrorFile runs the handler of one file and reports what came of it.
func (m *mirror) mirrorFile(f changedFile) {
	err := f.handle(f.key, f.path, f.st)
	if err == nil {
		if st, stamped := m.next[f.key]; stamped {
			m.progress(f.key, st, false)
		}
		return
	}
	if errors.Is(err, errLineFirst) {
		return
	}
	var fe *FileError
	if !errors.As(err, &fe) {
		fe = &FileError{Op: OpRead, Err: err}
	}
	if fe.Op == OpRead && errors.Is(fe, os.ErrNotExist) {
		delete(m.next, f.key) // gone since the listing: as if it had not been in it
		return
	}
	fe.Key = f.key
	if fe.Stamp == (FileStamp{}) {
		fe.Stamp = f.st
	}
	m.errs = append(m.errs, fe)
	if errors.Is(fe, session.ErrTooLarge) {
		m.progress(f.key, fe.Stamp, true)
	}
}

// blob mirrors one file as a blob of the given type and name, that of the file
// when name is empty, and stamps it. A file of more than most bytes is not
// read: encoded, it is too large for every store, and masking it alone can take
// longer than a hook has.
func (m *mirror) blob(blobType, name, encoding string, most int64, encode func([]byte) string) handler {
	return func(key, path string, st FileStamp) error {
		if st.Size > most {
			if _, err := os.Lstat(path); err != nil {
				return err
			}
			return &FileError{Op: OpStore, Err: fmt.Errorf("%w: a file of %d bytes", session.ErrTooLarge, st.Size)}
		}
		store, err := m.blobStore(key, path, st.MTime)
		if errors.Is(err, errLineFirst) {
			return err
		}
		if err != nil {
			if m.waiting++; m.waits == nil {
				m.waits = &FileError{Key: key, Op: OpStore, Stamp: st, Err: err}
			}
			return errLineFirst
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		b := session.Blob{SessionID: m.sessionID, BlobType: blobType, Name: cmp.Or(name, filepath.Base(path)), Content: encode(data), Encoding: encoding, AccountID: m.accountID}
		if err := store.UpsertBlob(m.ctx, b); err != nil {
			return &FileError{Op: OpStore, Err: err}
		}
		m.counts.Blobs++
		m.next[key] = FileStamp{Size: st.Size, MTime: st.MTime}
		return nil
	}
}

// subagentFile mirrors one entry of the subagents directory, or of the folder of
// a workflow's run when run is not empty: a transcript's new complete lines as
// subagent lines, a meta file as a utf8 blob. Other files are ignored and not
// stamped, and so is one in the subagents directory that has the name of a
// run's agent, as an older clued restores it: it would mix with that agent.
func (m *mirror) subagentFile(run string) handler {
	return func(key, path string, st FileStamp) error {
		id, meta, ok := subagentOf(run, filepath.Base(path))
		if !ok {
			return nil
		}
		if meta {
			return m.blob("subagent-meta", id+session.SubagentMetaExt, "utf8", session.MaxDocument-1, utf8)(key, path, st)
		}
		return m.subagentLines(id, key, path, st)
	}
}

// subagentOf is the subagent that a file in the folder of a run, or in the
// subagents directory when run is empty, belongs to by its name, and whether it is
// the meta file. ok is false for a file that is not mirrored.
func subagentOf(run, name string) (id string, meta, ok bool) {
	id, meta = strings.CutSuffix(name, session.SubagentMetaExt)
	if !meta {
		if id, ok = strings.CutSuffix(name, ".jsonl"); !ok {
			return "", false, false
		}
	}
	if run != "" {
		id, ok = session.WorkflowAgentID(run, id)
		return id, meta, ok
	}
	_, _, ofRun := session.SplitWorkflowAgentID(id)
	return id, meta, !ofRun
}

// SubagentTranscripts is the paths of the subagent transcripts that
// MirrorArtifacts reads for a session. A folder that is not there has none; one
// that cannot be listed is an error, since it can hold some.
func SubagentTranscripts(sessionDir string) ([]string, error) {
	var paths []string
	list := func(dir, run string) ([]os.DirEntry, error) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				err = nil
			}
			return nil, err
		}
		for _, e := range entries {
			if _, meta, ok := subagentOf(run, e.Name()); ok && !meta && e.Type().IsRegular() {
				paths = append(paths, filepath.Join(dir, e.Name()))
			}
		}
		return entries, nil
	}
	dir := filepath.Join(sessionDir, subagentsDir)
	entries, err := list(dir, "")
	if err != nil || !slices.ContainsFunc(entries, isWorkflows) {
		return paths, err
	}
	dir = filepath.Join(dir, session.WorkflowsDir)
	runs, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, run := range runs {
		if !run.IsDir() {
			continue
		}
		if _, err := list(filepath.Join(dir, run.Name()), run.Name()); err != nil {
			return nil, err
		}
	}
	return paths, nil
}

func isWorkflows(e os.DirEntry) bool { return e.Name() == session.WorkflowsDir && e.IsDir() }

// unmatched is the Size of a stamp no file has, so the file is read again.
const unmatched = -1

// subagentLines stores the complete lines written since the stamp's offset,
// numbered from its seq, in batches, and stamps the file after each batch
// at the offset and seq it reached. When a read or a store fails, the file is
// stamped as unmatched at the last batch stored, so the next pass starts
// from the first line not stored (upserts are idempotent by seq, so a batch
// stored in part is simply sent again), and the error carries the file's
// real stamp at that point.
func (m *mirror) subagentLines(id, key, path string, st FileStamp) error {
	if st.Size < st.Offset {
		st.Offset, st.Seq = 0, 0
	}
	fail := func(op string, err error) error {
		m.next[key] = FileStamp{Size: unmatched, Offset: st.Offset, Seq: st.Seq}
		m.cutOff = true
		return &FileError{Op: op, Stamp: st, Err: err}
	}
	lines, end, err := ReadLines(path, st.Offset)
	if err != nil {
		return fail(OpRead, err)
	}
	route := NewRouter(m.store, nil, path, st.Offset)
	if m.folders != nil {
		route.stores = m.folders.Stores
		m.routers[key] = route
	}
	// Decoded part by part: a file can be long.
	for part := range slices.Chunk(lines, linebatch.MaxLines) {
		decoded := make([]session.SubagentLine, len(part))
		for i, l := range part {
			decoded[i] = session.SubagentLine{SessionID: m.sessionID, SubagentID: id, Seq: st.Seq + i, Line: DecodeLine(l.Text), AccountID: m.accountID, Host: m.host}
		}
		for len(decoded) > 0 {
			store, run, err := Next(m.ctx, route, decoded)
			if err != nil {
				return fail(OpStore, err)
			}
			decoded = decoded[len(run):]
			for _, batch := range linebatch.Split(run) {
				tooLarge, err := linebatch.Refused(store.UpsertSubagentLines(m.ctx, batch))
				if err != nil {
					return fail(OpStore, err)
				}
				if len(tooLarge) > 0 {
					m.tooLarge(key, tooLarge)
				}
				m.counts.TooLarge += len(tooLarge)
				m.counts.Subagents += len(batch) - len(tooLarge)
				st.Seq += len(batch)
				st.Offset, part = part[len(batch)-1].End, part[len(batch):]
				m.noteMoved(route)
				m.progress(key, FileStamp{Size: unmatched, Offset: st.Offset, Seq: st.Seq}, false)
			}
		}
	}
	st.Offset = end // trailing blank lines, or none read
	m.next[key] = st
	return nil
}

// WatchArtifacts mirrors a session's side artifacts into the store as they
// appear and change, by running MirrorArtifacts on every poll: subagent JSONL
// files are tailed (each with its own seq counter), subagent meta files and
// tool results are stored as utf8 blobs, and file-history files as base64
// blobs. A file that could not be read is retried on the next poll; store
// errors are logged, never fatal, and the file is not retried until it
// changes again, nor is one that is too large for every store, which is not
// read; a subagent line too large to store is logged by its number.
// The poll runs at the wait interval until all three directories exist.
func WatchArtifacts(sessionID, sessionDir, fileHistoryPath, accountID string, host *session.HostInfo, store session.Store, opts Options) (stop func()) {
	opts = opts.withDefaults()
	ctx := context.Background()
	seen := map[string]FileStamp{}
	tooLarge := func(key string, seqs []int) {
		opts.Logger.Warn("subagent transcript lines too large to store, nested too deep or with a key the store does not take; skipped", "session_id", sessionID, "artifact", key, "lines", seqs)
	}
	return poll(opts, func() bool {
		var counts Counts
		var err error
		seen, counts, err = mirrorArtifacts(ctx, store, nil, accountID, sessionID, sessionDir, fileHistoryPath, host, seen, func(string, FileStamp, bool) {}, tooLarge)
		for _, fe := range FileErrors(err) {
			if fe.Op == OpStore {
				opts.Logger.Error("store artifact failed", "session_id", sessionID, "artifact", fe.Key, "err", fe.Err)
				seen[fe.Key] = fe.Stamp
				continue
			}
			opts.Logger.Warn("artifact read failed, will retry", "session_id", sessionID, "artifact", fe.Key, "err", fe.Err)
		}
		return counts.Dirs == 3
	})
}
