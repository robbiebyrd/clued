package catchup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/limits"
	"github.com/robbiebyrd/clued/mind-palace/session/modeltrack"
	"github.com/robbiebyrd/clued/mind-palace/session/remotesession"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

const (
	// codexFirst is how far back the first run looks, as a daemon that starts.
	codexFirst = 24 * time.Hour
	// codexSlack is for a file system whose clock is behind.
	codexSlack = 2 * time.Second
	// codexRecheck is how long a file that is not stored further is left alone
	// when it changes, and codexRecheckIdle when it does not.
	codexRecheck     = time.Minute
	codexRecheckIdle = 10 * time.Minute
	// codexPatience is how long after its last change a file is tried again
	// whose reason can pass.
	codexPatience = codexKeep
	// codexMaxRetry is the longest wait after failures of a file that the
	// event does not name.
	codexMaxRetry = 10 * time.Minute

	// A batch begins small and grows while the server takes it fast.
	codexFirstChunk = 512 << 10
	codexMinChunk   = 32 << 10
	codexMaxChunk   = 2 << 20
	codexFast       = 500 * time.Millisecond
	codexSlow       = 1500 * time.Millisecond
)

// Codex sends the lines of Codex's rollout files that the server lacks, as the
// daemon stores them in local mode: which session and seq a line gets is the
// rule of codex.Capture. It has little time and can be ended at any moment, so
// it goes in batches and keeps after each how far it is. What is left is for
// the next run.
type Codex struct {
	Store session.Store
	// StoreFor, when set, gives the store for the lines of a file, and what they say of its
	// session, by the folder that they were written in (codex.Line.Cwd), and for the
	// session's record by the one that the file's first line names: most of the files are
	// not of the repository that Store is set up for. After an error the file is left for
	// the next run from that line on. The stores have the same sessions as Store, which is
	// used when nil. Folders with one store give the same one.
	StoreFor  func(ctx context.Context, cwd string) (session.Store, error)
	AccountID string
	Host      *session.HostInfo
	// Root is the only folder that is read.
	Root codex.Root
	// Paths are the files that the hook event names. They come first.
	Paths []string
	// ExcludePaths is the setting, and Excluded what it says of a folder
	// (redact.FolderRule).
	ExcludePaths []string
	Excluded     *codex.FolderRule
	// Waiting is the events in the write-ahead log; nil is allowed.
	Waiting *exclusion.Waiting
	Git     func(ctx context.Context, dir string) (origin, branch string)
	// Sample takes the newest limits sample of a session's lines that were just
	// sent, and the store that they went through. No other run has the session
	// meanwhile. nil is allowed.
	Sample func(ctx context.Context, st session.Store, in limits.Input, at time.Time)
	// Server is the server's address, for the note about one that is too old.
	Server   string
	StateDir string
	// Budget is how long the run goes on. The context given to Run ends later,
	// so that something is left for what comes after it; only finding a file's
	// place may take until then.
	Budget time.Duration
}

// CodexReport says what one run did.
type CodexReport struct {
	Lines    int // lines that the server took
	TooLarge int // lines too large to store, skipped
	// Notes are problems for the log, without content.
	Notes []string
}

type codexRun struct {
	Codex
	rep      CodexReport
	rules    string
	deadline time.Time
	now      func() time.Time // of goesOn; tests replace it
	all      codex.Listing
	listed   time.Time
	tooOld   bool // the server does not take lines of Codex
	late     bool // the time was over in a file

	// slow is the files that wait for a long try, as they were at the start, and
	// those that came since.
	slow map[string]*codexSlowFile
	// long is set for a long try, stuck is the error that ended it, and further
	// says that something was stored.
	long    bool
	stuck   error
	further bool
}

func (c Codex) run() *codexRun {
	return &codexRun{Codex: c, rules: rulesHash(c.ExcludePaths), deadline: time.Now().Add(c.Budget), now: time.Now}
}

// Run sends what is new of the files the event names, and then of those that
// changed since the last run.
func (c Codex) Run(ctx context.Context) CodexReport {
	r := c.run()
	if err := os.MkdirAll(c.StateDir, 0o700); err != nil {
		r.note("%v", err)
		return r.rep
	}
	if !r.accepted(ctx) {
		return r.rep
	}
	for _, rel := range r.named() {
		if r.goesOn(ctx) && r.slow[rel] == nil {
			r.file(ctx, rel, true)
		}
	}
	if r.goesOn(ctx) {
		r.sweep(ctx)
	}
	if r.tooOld {
		r.refuse()
	} else if r.late && r.rep.Lines == 0 {
		r.note("the time was over before a line was sent; the next hook goes on")
	}
	return r.rep
}

// MayStore is codex.ErrExcluded for a hook event of a session that was in an
// excluded folder: the state says it, or the event, or what is new in the files of
// the session that it names, when there is a Root. It asks the server nothing,
// waits for no other run, and keeps what it found. Any other error means that it
// could not be told before ctx ended or while the file system of a folder does not
// answer, or that the folder which the event names cannot be kept: the event has to
// wait then, since no file says it to the next hook.
func (c Codex) MayStore(ctx context.Context, event session.Doc) (CodexReport, error) {
	id, _ := event.String("session_id")
	if c.Excluded == nil || id == "" {
		return CodexReport{}, nil
	}
	r := c.run()
	r.notePatterns()
	agent, _ := event.String("clued_agent")
	if agent == session.AgentCodex {
		// Also for a session that is excluded already: other rules can leave only
		// this folder excluded.
		folders, untold, err := exclusion.CodexFolders(event, r.Excluded)
		if len(folders) > 0 || untold {
			if err := r.exclude(id, folders, untold); err != nil {
				return r.rep, fmt.Errorf("%w: the state cannot be saved: %v", ErrUntold, err)
			}
			if err == nil {
				return r.rep, codex.ErrExcluded
			}
		}
		if err != nil {
			return r.rep, err
		}
	} else if agent != "" { // one that names none is clued's own, of any session
		r.Waiting = nil
	}
	if excluded, err := r.isExcluded(id); err != nil {
		return r.rep, err
	} else if excluded {
		return r.rep, codex.ErrExcluded
	}
	if agent != session.AgentCodex {
		return r.rep, nil
	}
	looked := r.loadLooked(id)
	look := &codex.Capture{Root: r.Root, Excluded: r.Excluded, Looked: maps.Clone(looked), Left: r.left}
	_, err := look.MayStoreEvent(ctx, event, nil)
	if err != nil && !errors.Is(err, codex.ErrExcluded) {
		r.goOnFrom(id, looked, look.Looked)
		// Not wrapped: a store that does not answer looks the same.
		err = fmt.Errorf("it cannot be told whether the session was in an excluded folder: %v", err)
	}
	return r.rep, err
}

// goOnFrom keeps what a look that was cut off read, beside what another run kept
// meanwhile.
func (r *codexRun) goOnFrom(id string, before, after map[string]codex.Looked) {
	maps.DeleteFunc(after, func(rel string, l codex.Looked) bool { return l == before[rel] })
	if excluded, err := r.isExcluded(id); len(after) == 0 || excluded || err != nil {
		return
	}
	all := r.loadLooked(id)
	if all == nil {
		all = after
	}
	maps.Copy(all, after)
	if err := os.MkdirAll(r.StateDir, 0o700); err != nil { // an event comes before any run
		r.note("%v", err)
		return
	}
	r.saveLooked(id, all)
}

// notePatterns notes once which patterns of excludePaths do not resolve.
func (r *codexRun) notePatterns() {
	places := r.Excluded.Now()
	if places == "" {
		return
	}
	if err := os.MkdirAll(r.StateDir, 0o700); err != nil {
		r.note("%v", err)
		return
	}
	for _, at := range strings.Fields(places) {
		r.noteOnce("excludePaths "+r.rules+" "+at, "excludePaths[%s] counts by its written name only: its file system does not say where its symlinks lead (noted once)", at)
	}
}

func (r *codexRun) goesOn(ctx context.Context) bool {
	return !r.tooOld && ctx.Err() == nil && r.now().Before(r.deadline)
}

func (r *codexRun) note(format string, args ...any) {
	if text := fmt.Sprintf(format, args...); !slices.Contains(r.rep.Notes, text) {
		r.rep.Notes = append(r.rep.Notes, text)
	}
}

func isTooOld(err error) bool {
	var old *remotesession.ErrServerTooOld
	return errors.As(err, &old)
}

// accepted asks a server that was too old at the last run again, before any
// file is opened.
func (r *codexRun) accepted(ctx context.Context) bool {
	st, known := r.loadFolder()
	r.slow = st.Slow
	if !known { // the first run says since when files are looked after
		r.updateFolder(func(*codexState) {})
	}
	if st.Refused == nil || st.Refused.Server != r.Server {
		return true
	}
	_, err := r.Store.OriginalLines(ctx, session.OriginalQuery{AccountID: r.AccountID, SessionID: "none", Limit: 1})
	switch {
	case isTooOld(err):
		return false
	case err != nil:
		r.note("%v", err)
		return false
	}
	r.updateFolder(func(st *codexState) { st.Refused = nil })
	return true
}

// refuse keeps that the server is too old, and notes it when that is new.
// Since stays, so all that changed from now on is sent to an upgraded server.
func (r *codexRun) refuse() {
	known := false
	r.updateFolder(func(st *codexState) {
		if known = st.Refused != nil && st.Refused.Server == r.Server; !known {
			st.Refused = &codexRefusal{Server: r.Server, At: time.Now().UTC()}
		}
	})
	if !known {
		r.note("the clued server at %s does not keep the transcript lines of Codex (capability transcriptLines); none is sent until it is upgraded (noted once)", r.Server)
	}
}

// named is the files of the event, by their paths below the root. A path that
// is no rollout file of the root is not opened, and noted once.
func (r *codexRun) named() []string {
	var out []string
	for _, path := range r.Paths {
		if path == "" {
			continue
		}
		rel, err := r.Root.Rel(path)
		if err == nil {
			if _, ok := codex.ThreadOf(filepath.Base(rel)); !ok {
				err = errors.New("the name is not a rollout's")
			} else if info, e := os.Lstat(filepath.Join(string(r.Root), rel)); e == nil && !info.Mode().IsRegular() {
				err = errors.New("not a regular file")
			}
		}
		if err == nil {
			if !slices.Contains(out, rel) {
				out = append(out, rel)
			}
			continue
		}
		r.noteOnce(path, "the transcript path of a hook event is not a rollout file in the Codex sessions folder; not read: %q: %v (noted once)", path, err)
	}
	return out
}

// noteOnce is note, unless an earlier run noted something of that path.
func (r *codexRun) noteOnce(path, format string, args ...any) {
	key := shortHash(path)
	st, _ := r.loadFolder()
	known := slices.Contains(st.Noted, key)
	if !known {
		r.updateFolder(func(st *codexState) {
			if known = slices.Contains(st.Noted, key); !known {
				st.Noted = append(st.Noted[max(0, len(st.Noted)-maxCodexNoted+1):], key)
			}
		})
	}
	if !known {
		r.note(format, args...)
	}
}

// untold notes once that nothing of the session is sent until it can be told whether
// it is excluded.
func (r *codexRun) untold(id string, err error) {
	r.noteOnce(r.marker(id).Path, "nothing of the Codex session %s is sent: %v (noted once)", id, err)
}

// Files is a part of codex.Others. The root is listed once in a run, and again
// for one that changed since.
func (r *codexRun) Files(changed time.Time) (codex.Listing, error) {
	if r.listed.IsZero() || !changed.Before(r.listed.Add(-codexSlack)) {
		at := time.Now()
		all, err := r.Root.ListAll()
		if err != nil {
			return all, err
		}
		r.all, r.listed = all, at
	}
	return r.all, nil
}

// sweep sends what is new of the files that changed since the last run. One
// run at a time does that. Those that were tried longest ago come first, so
// that a large one does not hold the others, and last those that a full state
// may have dropped: most are stored, and it cannot say so. There can be more
// files than it has the time to look at, so it begins where the last one ended.
func (r *codexRun) sweep(ctx context.Context) {
	release, held, err := statefile.TryLock(filepath.Join(r.StateDir, "codex-sweep.lock"))
	if err != nil {
		r.note("%v", err)
	}
	if err != nil || held {
		return
	}
	defer release()
	all, err := r.Files(time.Time{})
	if err != nil {
		r.note("the Codex sessions folder cannot be read: %v", err)
		return
	}
	folder, _ := r.loadFolder()
	if n := len(all.Unread); n > 0 {
		rels := make([]string, n)
		for i, u := range all.Unread {
			rels[i] = u.Rel
		}
		r.noteOnce(strings.Join(rels, "\n"), "folders or files below the Codex sessions folder that cannot be read: %d; they are tried again: %v (noted once)", n, all.Unread[0].Err)
	}
	type candidate struct {
		codex.File
		tried   time.Time
		dropped int // 1 for a file that a full state may have dropped
	}
	var todo []candidate
	// Every file that changed before since is done, or need not be.
	since := r.listed.Add(-codexSlack)
	if len(all.Files) == 0 {
		since = folder.Since // the folder can be away for now
	}
	pending := func(f codex.File) {
		if f.ModTime.Before(since) {
			since = f.ModTime
		}
	}
	if oldest := time.Now().Add(-codexPatience); len(all.Unread) > 0 { // what changed there is not known
		pending(codex.File{ModTime: later(folder.Since, oldest)})
	}
	// A state names all files of its session, so it is read once, not for each.
	states := map[string]codexSessionState{}
	left, tried, next := false, false, ""
	files := slices.SortedFunc(slices.Values(all.Files), func(a, b codex.File) int {
		return cmp.Or(a.ModTime.Compare(b.ModTime), strings.Compare(a.Rel, b.Rel))
	})
	begin := max(0, slices.IndexFunc(files, func(f codex.File) bool { return f.Rel == folder.Next }))
	now := r.now()
	half := now.Add(r.deadline.Sub(now) / 2) // the rest is for those that were found
	for _, f := range slices.Concat(files[begin:], files[:begin]) {
		if f.ModTime.Before(folder.Since) {
			continue
		}
		if f.Thread == "" || r.slow[f.Rel] != nil {
			continue
		}
		if next != "" || !r.goesOn(ctx) || len(todo) > 0 && r.now().After(half) {
			left = true
			next = cmp.Or(next, f.Rel)
			pending(f)
			continue
		}
		id, ready := r.sessionOf(f.Rel)
		if !ready { // its first line comes, and is a change
			if r.gone(f.Rel) {
				pending(f)
			}
			continue
		}
		st, known := states[id]
		if !known {
			if st, err = r.loadSession(id); err != nil {
				r.untold(id, err)
				pending(f)
				continue
			}
			states[id] = st
		}
		skip, done := st.skip(f, false)
		if !skip {
			c := candidate{File: f}
			if known := st.Files[f.Rel]; known != nil {
				c.tried = known.Tried
			} else if st.dropped(f) {
				c.dropped = 1
			}
			todo = append(todo, c)
		} else if !done {
			pending(f)
		}
	}
	slices.SortStableFunc(todo, func(a, b candidate) int {
		return cmp.Or(a.dropped-b.dropped, a.tried.Compare(b.tried), a.ModTime.Compare(b.ModTime))
	})
	for _, c := range todo {
		if !r.goesOn(ctx) {
			left = true
			pending(c.File)
			continue
		}
		tried = true
		if !r.file(ctx, c.Rel, false) {
			pending(c.File)
		}
	}
	if left && !tried && !r.tooOld {
		r.note("the time was over before a changed file was tried; the next hook goes on")
	}
	prune := ago(folder.Pruned) > codexFirst
	if prune {
		r.prune()
	}
	r.updateFolder(func(st *codexState) {
		// Another run can be further already.
		if since.After(st.Since) {
			st.Since = since.UTC()
		}
		st.Next = next
		for rel, f := range r.slow {
			if st.Slow[rel] == nil { // a long try gave it back meanwhile
				st.lookBackTo(f.ModTime)
			}
		}
		if prune {
			st.Pruned = time.Now().UTC()
		}
	})
}

// ago is how long ago at was. One in the future, of a clock that was ahead, is
// as good as none.
func ago(at time.Time) time.Duration {
	if d := time.Since(at); d >= 0 {
		return d
	}
	return math.MaxInt64
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// sessionOf is the session that a file's first line names, or else the thread
// in its name. ready is false while there is no first line, or no file.
func (r *codexRun) sessionOf(rel string) (id string, ready bool) {
	m, err := r.Root.Meta(rel)
	if errors.Is(err, codex.ErrUnfinished) || errors.Is(err, fs.ErrNotExist) {
		return "", false
	}
	if err != nil {
		m.SessionID, _ = codex.ThreadOf(filepath.Base(rel))
	}
	return m.SessionID, true
}

// gone reports whether a file that was listed is not there any more. The whole
// folder can be away for now.
func (r *codexRun) gone(rel string) bool {
	_, err := os.Lstat(filepath.Join(string(r.Root), rel))
	return errors.Is(err, fs.ErrNotExist)
}

// skip reports whether the file needs no look now, and whether it is done as
// it is. named is for a file of the event.
func (st *codexSessionState) skip(file codex.File, named bool) (skip, done bool) {
	f := st.Files[file.Rel]
	if st.Excluded || f == nil {
		return st.Excluded, st.Excluded
	}
	same, tried := f.Size == file.Size && f.ModTime.Equal(file.ModTime), ago(f.Tried)
	switch {
	case f.Stopped != "" && !same:
		return tried < codexRecheck, false
	case f.Stopped != "":
		done = !f.canPass()
		return tried < codexRecheckIdle || done && !named, done
	case f.Done && same:
		return true, true
	case f.Failures > 0 && !named:
		wait := min(time.Second<<min(f.Failures, 10), codexMaxRetry)
		return tried < wait, false
	}
	return false, false
}

// file sends what is new of the file at rel, and reports whether nothing of it
// is left. A run waits for the session when the event names the file.
func (r *codexRun) file(ctx context.Context, rel string, named bool) (done bool) {
	info, err := os.Lstat(filepath.Join(string(r.Root), rel))
	if err != nil {
		return false
	}
	id, ready := r.sessionOf(rel)
	if !ready {
		return !r.gone(rel)
	}
	until, lock := time.Time{}, r.lockPath(id)
	if named {
		until = r.deadline
	}
	release, held, err := statefile.WaitLock(ctx, lock, until, func() bool { return r.heldForLong(lock) })
	if err != nil {
		r.note("%v", err)
	}
	if err != nil || held {
		return false
	}
	defer release()
	return r.send(ctx, rel, id, info, named)
}

// send is file for a session that the run has the lock of.
func (r *codexRun) send(ctx context.Context, rel, id string, info fs.FileInfo, named bool) (done bool) {
	st, err := r.loadSession(id)
	if err != nil {
		r.untold(id, err)
		return false
	}
	s := &codexSession{run: r, id: id, state: st}
	if r.long {
		if s.state.Excluded {
			return true
		}
		s.state.Chunk = codexMinChunk // the line alone, if it is that large
	} else if skip, done := s.state.skip(codex.File{Rel: rel, Size: info.Size(), ModTime: info.ModTime()}, named); skip {
		return done
	}
	pullCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.cancel = cancel
	if f := s.state.Files[rel]; r.long || f != nil && f.Placed() {
		s.limit()
	}
	s.capture = &codex.Capture{
		Store: r.Store, AccountID: r.AccountID, Host: r.Host, Root: r.Root, Excluded: r.Excluded, Git: r.Git,
		Chunk: min(max(cmp.Or(s.state.Chunk, codexFirstChunk), codexMinChunk), codexMaxChunk),
		Sending: func(_ *codex.Rollout, lines int, size int64) error {
			if excluded, err := r.isExcluded(id); err != nil {
				return err
			} else if excluded { // another hook found it meanwhile
				return codex.ErrExcluded
			}
			s.sending, s.size = lines, size
			return nil
		},
		Stored: func(f *codex.Rollout, b codex.Batch) { s.stored(pullCtx, f, b) },
		Looked: r.loadLooked(id),
		Left:   r.left,
	}
	if r.StoreFor != nil {
		s.capture.StoreFor = r.storeFor
	}
	f, _ := s.pull(pullCtx, rel)
	if s.timer != nil {
		s.timer.Stop()
	}
	excluded, _ := r.isExcluded(id) // stored ended it then
	s.state.Excluded = s.state.Excluded || excluded
	s.save()
	if s.state.Excluded {
		return true
	}
	r.saveLooked(id, s.capture.Looked)
	if s.sample != nil && r.Sample != nil {
		r.Sample(ctx, s.sample.store, s.sample.Input, s.sample.at)
	}
	return f != nil && f.Done
}

// codexSession is a session that this run has the lock of.
type codexSession struct {
	run     *codexRun
	id      string
	state   codexSessionState
	capture *codex.Capture
	cancel  context.CancelFunc
	timer   *time.Timer
	began   time.Time // when the batch that is on its way was begun
	sending int       // how many lines it has, 0 before it is sent
	size    int64     // how many bytes
	sample  *codexSample
}

type codexSample struct {
	limits.Input
	at    time.Time
	store session.Store // that of the line
}

// limit ends the work on the file when the run's time is over.
func (s *codexSession) limit() {
	if s.timer == nil {
		s.timer = time.AfterFunc(time.Until(s.run.deadline), s.cancel)
	}
}

func (s *codexSession) save() {
	s.state.Chunk = s.capture.Chunk
	s.run.saveSession(s.id, s.state)
}

// Files is a part of codex.Others.
func (s *codexSession) Files(changed time.Time) (codex.Listing, error) {
	return s.run.Files(changed)
}

// End is a part of codex.Others.
func (s *codexSession) End(ctx context.Context, rel string) (int, error) {
	f, err := s.pull(ctx, rel)
	if err != nil {
		return 0, err
	}
	return f.FirstSeq + f.Lines, nil
}

// storeOf is the store for the record of the session of the file at rel. The error is
// that of storeFor, or what is wrong with the file's first line.
func (r *codexRun) storeOf(ctx context.Context, rel string) (session.Store, error) {
	if r.StoreFor == nil {
		return r.Store, nil
	}
	m, err := r.Root.Meta(rel)
	if err != nil {
		return nil, err
	}
	return r.storeFor(ctx, m.Cwd)
}

// storeFor is StoreFor. Its error is codex.ErrWait, which is a note once in a run.
func (r *codexRun) storeFor(ctx context.Context, cwd string) (session.Store, error) {
	st, err := r.StoreFor(ctx, cwd)
	if err != nil {
		if ctx.Err() == nil {
			r.note("a rollout file of Codex waits: %v", err)
		}
		return nil, fmt.Errorf("%w: %v", codex.ErrWait, err)
	}
	return st, nil
}

// pull sends what the file has more than the server, and keeps what is to be
// known of it at the next look. The size and the time are of before the read,
// so that what is written during it is a change. Of a file that has no store now for
// its record (storeOf) nothing is kept: the next run finds it as it was.
func (s *codexSession) pull(ctx context.Context, rel string) (*codexFile, error) {
	info, err := os.Lstat(filepath.Join(string(s.run.Root), rel))
	if err != nil {
		return nil, err
	}
	st, unusable := s.run.storeOf(ctx, rel)
	if errors.Is(unusable, codex.ErrWait) {
		return nil, unusable
	}
	// It can be the file before another one, which goes on with its own store.
	defer func(before session.Store) { s.capture.Store = before }(s.capture.Store)
	s.capture.Store = st
	send := func(f *codexFile) error {
		if unusable != nil {
			return unusable
		}
		return s.capture.Pull(ctx, &f.Rollout, s)
	}
	f := s.state.Files[rel]
	if f == nil {
		f = &codexFile{Rollout: *codex.NewRollout(rel)}
		s.state.Files[rel] = f
	}
	failures := f.Failures
	f.Size, f.ModTime, f.Done, f.Tried = info.Size(), info.ModTime(), false, time.Now()
	s.began, s.sending = f.Tried, 0
	if len(f.Models) > 0 && unusable == nil {
		s.setLateModels(ctx, f)
	}
	placed, sent := f.Placed(), s.run.rep.Lines+s.run.rep.TooLarge
	err = send(f)
	var stopped *codex.Stopped
	if errors.As(err, &stopped) && placed {
		// The state can be wrong. What the server has decides.
		f.Rollout = *codex.NewRollout(rel)
		stopped, err = nil, send(f)
	}
	if errors.Is(err, fs.ErrPermission) && codex.Failure(err) == codex.Unreadable { // a connection can be refused so too
		stopped = &codex.Stopped{Reason: codex.Unreadable}
	}
	s.run.further = s.run.further || !placed && f.Placed()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		delete(s.state.Files, rel)
	case errors.Is(err, codex.ErrExcluded):
		s.state.Excluded = true
	case err == nil, errors.Is(err, codex.ErrUnfinished):
		f.Done, f.Stopped, f.Failures = true, "", 0
		if len(f.Models) > 0 {
			f.Done, f.Failures = false, failures+1 // it is tried again, but not at once
		}
	case stopped != nil || errors.As(err, &stopped):
		if f.Stopped != stopped.Reason {
			why := stopped.Reason
			if why == codex.Unreadable {
				why = fmt.Sprintf("%s: %v", why, err) // it can be another file
			}
			s.run.note("the Codex rollout file %s is not stored further: %s", rel, why)
		}
		f.Stopped, f.Failures = stopped.Reason, 0
		f.Done = !f.canPass()
	case errors.Is(err, codex.ErrWait):
	case isTooOld(err):
		s.run.tooOld = true
	case ctx.Err() != nil:
		s.run.stuck = ctx.Err()
		slow := time.Since(f.Tried) > codexSlow
		if line := f.Lines + 1; s.cutOff(f, s.run.rep.Lines+s.run.rep.TooLarge > sent) {
			if !f.Placed() {
				line = 0
			}
			s.run.markSlow(rel, line, info.ModTime())
			break
		}
		s.run.late = s.run.late || slow
		s.smaller()
	default:
		if s.sending > 1 {
			s.smaller()
		}
		f.Failures++
		f.Tried = time.Now() // the wait begins now
		if s.run.stuck = err; !s.run.long {
			s.run.note("%v", err)
		}
	}
	return f, err
}

// smaller is for a batch that failed. It may have been too large for the time,
// or for what is before the server. It soon grows again.
func (s *codexSession) smaller() {
	s.capture.Chunk = max(s.capture.Chunk/4, codexMinChunk)
}

// cutOff reports whether the time was too short for a batch that cannot be
// smaller, or to find the file's place, for which all of it is read, so that
// each hook would be cut off there. One that had only a little time left is
// given a few more, and so is a small batch or file: then it can be the server
// that hangs. sent says that the time went to lines, those of
// the file or of the one before it.
func (s *codexSession) cutOff(f *codexFile, sent bool) bool {
	size := f.Size
	if f.Placed() {
		size = s.size
	}
	small := size < codexMinChunk
	switch {
	case s.run.long, !f.Placed() && sent:
		return false
	case f.Placed() && (s.sending == 0 || s.sending > 1 && !small && s.capture.Chunk > codexMinChunk):
		return false
	}
	slow := time.Since(s.began) >= codexSlow
	if f.Cuts++; f.Cuts < codexCuts && (small || !slow) {
		if slow {
			f.Failures++
			f.Tried = time.Now()
		}
		return false
	}
	f.Cuts = 0
	return true
}

// stored is called with each batch that is on the server.
func (s *codexSession) stored(ctx context.Context, r *codex.Rollout, b codex.Batch) {
	now := time.Now()
	if excluded, _ := s.run.isExcluded(s.id); excluded { // another hook found it meanwhile
		s.cancel()
	}
	s.limit()
	if s.run.further = true; s.run.long && s.run.deadline.After(now.Add(codexAfterLong)) {
		s.run.deadline = now.Add(codexAfterLong) // the hooks can go on
		s.timer.Reset(codexAfterLong)
	}
	size := int64(0)
	for _, l := range b.Lines {
		size += int64(len(l.Text))
	}
	switch took := now.Sub(s.began); {
	case took < codexFast && size >= s.capture.Chunk/2:
		s.capture.Chunk = min(2*s.capture.Chunk, codexMaxChunk)
	case took > codexSlow:
		s.capture.Chunk = max(s.capture.Chunk/2, codexMinChunk)
	}
	s.run.rep.Lines += len(b.Lines)
	s.run.rep.TooLarge += len(b.TooLarge)
	if in, at, ok := codex.LimitsSample(r, b.Lines, now); ok {
		s.sample = &codexSample{in, at, s.capture.Store}
	}
	f := s.state.Files[r.Rel]
	f.Failures, f.Cuts = 0, 0
	// A run that ends before this sends the batch again. One that ends after it
	// leaves the models of its lines to the next.
	if changes := modeltrack.Changes(b.Transcript, f.SessionModel); len(changes) > 0 {
		f.SessionModel = changes[len(changes)-1].Model
		f.Models = append(f.Models, changes...)
		f.Models = f.Models[max(0, len(f.Models)-maxCodexModels):]
	}
	s.save()
	if len(f.Models) > 0 {
		s.setModels(ctx, f)
		s.save()
	}
	s.began, s.sending = time.Now(), 0
}

// setModels tells the server of the models that the file's lines named. What it
// does not take is left for the next run.
func (s *codexSession) setModels(ctx context.Context, f *codexFile) {
	for len(f.Models) > 0 {
		m := f.Models[0]
		_, err := modeltrack.Observe(ctx, s.capture.Store, s.run.AccountID, s.id, m.Model, m.Seq, m.At, modeltrack.SourceTranscript)
		if errors.Is(err, session.ErrNotFound) {
			f.SessionModel, f.Models = "", nil // the next line that names one tries again
			return
		}
		if err != nil {
			if ctx.Err() == nil {
				s.run.note("record the session's model: %v", err)
			}
			return
		}
		f.Models = f.Models[1:]
	}
}

// setLateModels is setModels for models that an earlier run left. One that is
// older than the model the server has is of no use: a hook event named that one.
func (s *codexSession) setLateModels(ctx context.Context, f *codexFile) {
	d, err := s.capture.Store.GetSession(ctx, s.run.AccountID, s.id)
	if err != nil && !errors.Is(err, session.ErrNotFound) {
		if ctx.Err() == nil {
			s.run.note("record the session's model: %v", err)
		}
		return
	}
	since, _ := d["model_changed_at"].(time.Time)
	f.Models = slices.DeleteFunc(f.Models, func(m modeltrack.Change) bool { return !m.At.IsZero() && m.At.Before(since) })
	s.setModels(ctx, f)
}
