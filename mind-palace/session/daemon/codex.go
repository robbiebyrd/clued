package daemon

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/limits"
	"github.com/robbiebyrd/clued/mind-palace/session/modeltrack"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

const (
	// codexRecent is how long after its last change a rollout is followed.
	// One that changes again later is found by the next sweep.
	codexRecent = 24 * time.Hour
	// codexSweep is how often the sessions folder is listed.
	codexSweep = 30 * time.Second
	// codexGrace is how long a session may be captured without a hook event
	// before it is reported.
	codexGrace = time.Minute
	// codexPatience is how long a file may fail before it is reported.
	codexPatience = 3 * time.Minute
	// codexRetry is the first wait after a failure, doubled up to
	// codexMaxRetry.
	codexRetry    = 2 * time.Second
	codexMaxRetry = time.Minute
	// codexRecheck is how long a file that is not stored further is left
	// alone when it changes, and codexRecheckIdle times that when it does not.
	codexRecheck     = time.Minute
	codexRecheckIdle = 10
	// maxCodexHints bounds the paths of hook events that wait, and the
	// refused ones that are remembered.
	maxCodexHints = 256
)

// codexWatch captures the rollout files of Codex. One goroutine reads and
// stores them; hook events only leave a path and wake it.
type codexWatch struct {
	d       *Daemon
	root    codex.Root
	capture *codex.Capture
	wake    chan struct{}
	started time.Time

	sweep, grace, patience, retry, recheck time.Duration // tests shorten them

	// Only the goroutine uses these.
	files     map[string]*codexFile
	known     map[string]bool // every path a sweep has seen, nil before the first
	listed    []codex.File
	listedAt  time.Time
	nextSweep time.Time
	tick      time.Time
	refused   map[string]bool
	active    map[string]time.Time // sessions not known to have hooks, by first activity
	samples   map[string]codexSample
	sampled   map[string]*limits.Sample

	mu      sync.Mutex
	hints   map[string]time.Time // paths that hook events named, and since when
	hooked  map[string]bool      // sessions with a hook event
	missing map[string]bool
	stopped map[string]daemonsock.CodexStopped
}

// codexSample is a sample to record, and when Codex wrote it.
type codexSample struct {
	limits.Input
	at time.Time
}

// codexFile is one file that is followed.
type codexFile struct {
	*codex.Rollout
	size  int64
	mtime time.Time
	model string // the model its lines last named
	// It is read when it changed, but not before notBefore, and at again,
	// when that is set, without a change.
	notBefore, again time.Time
	delay            time.Duration
	failing          time.Time // since when it cannot be read or stored
}

func (d *Daemon) newCodexWatch() *codexWatch {
	w := &codexWatch{
		d: d, root: codex.Root(d.opts.Config.CodexSessionsDir), wake: make(chan struct{}, 1),
		sweep: codexSweep, grace: codexGrace, patience: codexPatience, retry: codexRetry, recheck: codexRecheck,
		files: map[string]*codexFile{}, refused: map[string]bool{}, active: map[string]time.Time{},
		samples: map[string]codexSample{}, sampled: map[string]*limits.Sample{},
		hints: map[string]time.Time{}, hooked: map[string]bool{}, missing: map[string]bool{},
		stopped: map[string]daemonsock.CodexStopped{},
	}
	w.capture = &codex.Capture{
		Store: d.opts.Store, AccountID: d.opts.AccountID, Host: &d.opts.Host, Root: w.root,
		Git: d.opts.Git, Stored: w.stored, Excluded: excludedFolder(d.opts.Config.ExcludePaths),
	}
	return w
}

// excludedFolder reports whether excludePaths covers a folder, as it is named
// or as the folder that its symlinks lead to. As in the store, a folder can be
// a file: address, and one that cannot be decoded counts as covered. Bad
// patterns are reported where the store is opened.
func excludedFolder(patterns []string) func(string) bool {
	paths, _ := redact.NewPaths(patterns)
	if len(paths) == 0 {
		return nil
	}
	paths = paths.Real()
	return func(dir string) bool {
		dir, ok := redact.Folder(dir)
		if !ok || paths.Excludes(filepath.Clean(dir)) {
			return true
		}
		real, err := filepath.EvalSymlinks(dir)
		return err == nil && paths.Excludes(real)
	}
}

// watchCodexRoot stores the lines of the rollouts that were modified in the
// last 24 hours, of new ones, and of those that a hook event names, until stop
// is called. With codexCapture off it does nothing.
func (d *Daemon) watchCodexRoot() (stop func()) {
	w := d.codex
	if w == nil {
		return func() {}
	}
	interval := d.opts.Tail.Interval
	if interval <= 0 {
		interval = 2 * time.Second
	}
	ctx, cancel := context.WithCancel(d.ctx)
	done := make(chan struct{})
	w.started = time.Now().Add(-time.Second) // a file system's clock can be behind
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			w.step(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-w.wake:
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// codexEvent takes a hook event of Codex and reports whether it was one. Its
// paths are only looked at by the watch. With capture off it takes none, and
// the event goes the way of every other.
func (d *Daemon) codexEvent(event session.Doc, sessionID string) bool {
	w := d.codex
	agent, _ := event.String("clued_agent")
	if w == nil || session.RecordedAgent(agent) != session.AgentCodex {
		return false
	}
	w.mu.Lock()
	w.hooked[sessionID] = true
	delete(w.missing, sessionID)
	// An event inside a subagent names the subagent's file, and its last
	// one both files.
	for _, key := range []string{"transcript_path", "agent_transcript_path"} {
		if path, _ := event.String(key); path != "" && len(w.hints) < maxCodexHints {
			if _, waiting := w.hints[path]; !waiting {
				w.hints[path] = time.Now()
			}
		}
	}
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
	return true
}

// codexReport is what GET /health and GET /status say of Codex.
func (d *Daemon) codexReport() daemonsock.CodexReport {
	out := daemonsock.CodexReport{HooksMissing: []string{}, Stopped: []daemonsock.CodexStopped{}}
	w := d.codex
	if w == nil {
		return out
	}
	out.Capture, out.SessionsDir = true, string(w.root)
	w.mu.Lock()
	defer w.mu.Unlock()
	out.HooksMissing = slices.AppendSeq(out.HooksMissing, maps.Keys(w.missing))
	slices.Sort(out.HooksMissing)
	for _, rel := range slices.Sorted(maps.Keys(w.stopped)) {
		out.Stopped = append(out.Stopped, w.stopped[rel])
	}
	return out
}

// step looks once at every file that is followed, and stores what is new.
func (w *codexWatch) step(ctx context.Context) {
	w.tick = time.Now()
	w.takeHints()
	if !w.tick.Before(w.nextSweep) {
		w.nextSweep = w.tick.Add(w.sweep)
		w.look()
	}
	for _, rel := range slices.Sorted(maps.Keys(w.files)) {
		if ctx.Err() != nil {
			return
		}
		f := w.files[rel]
		info, err := os.Lstat(filepath.Join(string(w.root), rel))
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			w.drop(rel)
			continue
		}
		now := time.Now()
		if now.Before(f.notBefore) {
			continue
		}
		if err != nil {
			w.fail(f, now, err)
			continue
		}
		changed := info.Size() != f.size || !info.ModTime().Equal(f.mtime)
		if changed || !f.again.IsZero() && !now.Before(f.again) {
			_ = w.pull(ctx, f, info)
		} else if f.again.IsZero() && now.Sub(info.ModTime()) > codexRecent {
			w.drop(rel)
		}
	}
	w.checkHooks(ctx)
}

// follow is the state of the file at rel.
func (w *codexWatch) follow(rel string) *codexFile {
	f := w.files[rel]
	if f == nil {
		f = &codexFile{Rollout: codex.NewRollout(rel), size: -1}
		w.files[rel] = f
	}
	return f
}

func (w *codexWatch) drop(rel string) {
	id := w.files[rel].SessionID
	delete(w.files, rel)
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.stopped, rel)
	for _, f := range w.files {
		if f.SessionID == id {
			return
		}
	}
	delete(w.missing, id)
	delete(w.active, id)
	delete(w.sampled, id)
}

// takeHints follows the files that hook events named. A file can come a
// little later than the event.
func (w *codexWatch) takeHints() {
	w.mu.Lock()
	hints := maps.Clone(w.hints)
	w.mu.Unlock()
	for path, since := range hints {
		rel, err := w.root.Rel(path)
		if err == nil {
			if _, ok := codex.ThreadOf(filepath.Base(rel)); !ok {
				err = errors.New("the name is not a rollout's")
			}
		}
		done := true
		switch {
		case err != nil && !w.refused[path]:
			if len(w.refused) >= maxCodexHints {
				clear(w.refused)
			}
			w.refused[path] = true
			w.d.log.Warn("the transcript path of a Codex hook event is not a rollout file in the Codex sessions folder; not read", "transcript_path", path, "err", err)
		case err == nil:
			if _, err := os.Lstat(filepath.Join(string(w.root), rel)); err == nil {
				w.follow(rel)
			} else {
				done = w.tick.Sub(since) > time.Minute
			}
		}
		if done {
			w.mu.Lock()
			delete(w.hints, path)
			w.mu.Unlock()
		}
	}
}

// look lists the folder and follows the files that changed lately and those
// that were not there before.
func (w *codexWatch) look() {
	files, err := w.Files()
	if err != nil {
		if !w.refused[""] {
			w.refused[""] = true
			w.d.log.Warn("the Codex sessions folder cannot be read", "dir", string(w.root), "err", err)
		}
		return
	}
	first := w.known == nil
	known := make(map[string]bool, len(files))
	for _, f := range files {
		known[f.Rel] = true
		if w.tick.Sub(f.ModTime) <= codexRecent || !first && !w.known[f.Rel] {
			w.follow(f.Rel)
		}
	}
	w.known = known
}

// Files is a part of codex.Others. The root is listed at most once in a step.
func (w *codexWatch) Files() ([]codex.File, error) {
	if w.listedAt.Before(w.tick) {
		files, err := w.root.List()
		if err != nil {
			return nil, err
		}
		w.listed, w.listedAt = files, w.tick
	}
	return w.listed, nil
}

// End is a part of codex.Others.
func (w *codexWatch) End(ctx context.Context, rel string) (int, error) {
	info, err := os.Lstat(filepath.Join(string(w.root), rel))
	if err != nil {
		return 0, err
	}
	f := w.follow(rel)
	if err := w.pull(ctx, f, info); err != nil {
		return 0, err
	}
	return f.FirstSeq + f.Lines, nil
}

// pull stores what the file has more than the store, and decides when it is
// looked at next. info is of before the read, so that what is written during
// it is a change.
func (w *codexWatch) pull(ctx context.Context, f *codexFile, info os.FileInfo) error {
	f.size, f.mtime = info.Size(), info.ModTime()
	err := w.capture.Pull(ctx, f.Rollout, w)
	w.sample(ctx, time.Now())
	if ctx.Err() != nil {
		return ctx.Err()
	}
	now := time.Now()
	f.notBefore, f.again = time.Time{}, time.Time{}
	var stopped *codex.Stopped
	switch {
	case err == nil:
	case errors.As(err, &stopped):
		f.notBefore, f.again = now.Add(w.recheck), now.Add(codexRecheckIdle*w.recheck)
	case errors.Is(err, codex.ErrWait):
		f.again = now
	case errors.Is(err, codex.ErrUnfinished), errors.Is(err, codex.ErrExcluded), errors.Is(err, fs.ErrNotExist):
	default:
		w.fail(f, now, err)
		return err
	}
	f.delay, f.failing = 0, time.Time{}
	w.report(f, stopped)
	return err
}

// fail has a file that could not be read or stored tried again later, and
// reports it when that lasts. Until then what was reported of it before holds.
func (w *codexWatch) fail(f *codexFile, now time.Time, err error) {
	if f.failing.IsZero() {
		f.failing = now
		w.d.log.Error("a Codex rollout could not be stored; it is tried again", "file", f.Rel, "err", err)
	}
	f.delay = min(max(2*f.delay, w.retry), codexMaxRetry)
	f.notBefore, f.again = now.Add(f.delay), now.Add(f.delay)
	if now.Sub(f.failing) >= w.patience {
		w.report(f, &codex.Stopped{Reason: failure(err)})
	}
}

// failure is the reason to report for an error that lasts.
func failure(err error) string {
	var file *fs.PathError
	if errors.As(err, &file) {
		return codex.Unreadable
	}
	return codex.StoreError
}

// report keeps what is said of the file, and logs a new reason once.
func (w *codexWatch) report(f *codexFile, stopped *codex.Stopped) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if stopped == nil {
		delete(w.stopped, f.Rel)
		return
	}
	s := daemonsock.CodexStopped{SessionID: f.SessionID, ThreadID: f.ThreadID, File: f.Rel, Reason: stopped.Reason}
	if s.ThreadID == "" {
		s.ThreadID, _ = codex.ThreadOf(filepath.Base(f.Rel))
	}
	if w.stopped[f.Rel].Reason != s.Reason {
		w.d.log.Warn("a Codex rollout file is not stored further", "file", s.File, "session_id", s.SessionID, "reason", s.Reason)
	}
	w.stopped[f.Rel] = s
}

// stored is called with each batch that is in the store.
func (w *codexWatch) stored(r *codex.Rollout, b codex.Batch) {
	if len(b.TooLarge) > 0 {
		w.d.log.Warn("transcript lines too large to store, nested too deep or with a key the store does not take; skipped", "session_id", r.SessionID, "file", r.Rel, "seqs", b.TooLarge)
	}
	now := time.Now()
	if in, at, ok := codex.LimitsSample(r, b.Lines, now); ok {
		w.samples[r.SessionID] = codexSample{in, at}
	}
	// A file that was only touched, or copied here, has no such line.
	if slices.ContainsFunc(b.Lines, func(l codex.Line) bool { return !l.Time().Before(w.started) }) {
		w.sawActivity(r.SessionID, now)
	}
	f := w.follow(r.Rel)
	model, err := modeltrack.Lines(w.d.ctx, w.d.opts.Store, w.d.opts.AccountID, b.Transcript, f.model)
	f.model = model
	if err != nil && w.d.ctx.Err() == nil {
		w.d.log.Error("record session model failed", "session_id", r.SessionID, "err", err)
	}
}

// sample records the samples of what was just read that are due, as the
// status line of Claude Code does.
func (w *codexWatch) sample(ctx context.Context, now time.Time) {
	defer clear(w.samples)
	for id, in := range w.samples {
		last, known := w.sampled[id]
		if !known {
			var err error
			if last, err = w.lastSample(ctx, id); err != nil {
				continue // the next token_count gives one
			}
			w.sampled[id] = last
		}
		if last != nil && !in.at.After(last.At) {
			continue // that sample was made of this line or of a later one
		}
		if s := in.Sample(now); limits.Due(last, s) {
			w.sampled[id] = &s
			// A failed insert is in the write-ahead log and logged.
			_, _ = w.d.ingest.Handle(ctx, in.Event(now))
		}
	}
}

// lastSample is the newest sample that the store has of a session, from an
// earlier daemon, nil when it has none.
func (w *codexWatch) lastSample(ctx context.Context, id string) (*limits.Sample, error) {
	docs, err := w.d.opts.Store.LimitSamples(ctx, session.LimitQuery{AccountID: w.d.opts.AccountID, SessionIDs: []string{id}, Limit: 1})
	if err != nil || len(docs) == 0 {
		return nil, err
	}
	at, _ := docs[0]["created_at"].(time.Time)
	s := limits.Input{ContextWindow: docs[0].Map("context_window"), RateLimits: docs[0].Map("rate_limits")}.Sample(at)
	return &s, nil
}

// sawActivity notes that a session goes on while this daemon runs.
func (w *codexWatch) sawActivity(id string, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, waits := w.active[id]; !waits && !w.hooked[id] {
		w.active[id] = now
	}
}

// checkHooks reports the sessions that were captured for the grace period
// without any hook event. The store has those of an earlier daemon and those
// that waited in the write-ahead log, also after the session was reported.
func (w *codexWatch) checkHooks(ctx context.Context) {
	for id, since := range w.active {
		w.mu.Lock()
		hooked := w.hooked[id]
		w.mu.Unlock()
		if !hooked && time.Since(since) < w.grace {
			continue
		}
		if !hooked {
			var err error
			if hooked, err = w.hadHooks(ctx, id); err != nil {
				w.active[id] = time.Now() // asked again after another period
				continue
			}
		}
		delete(w.active, id)
		w.mu.Lock()
		if hooked {
			w.hooked[id] = true
			delete(w.missing, id)
		} else if !w.hooked[id] { // an event can have come since
			w.missing[id] = true
		}
		w.mu.Unlock()
	}
}

// hadHooks reports whether the store knows of a hook event of the session.
// Only one gives a session a live state, but the daemon sets none for an event
// from the write-ahead log.
func (w *codexWatch) hadHooks(ctx context.Context, id string) (bool, error) {
	st, account := w.d.opts.Store, w.d.opts.AccountID
	doc, err := st.GetSession(ctx, account, id)
	if err != nil && !errors.Is(err, session.ErrNotFound) || doc["live_state"] != nil {
		return err == nil, err
	}
	return st.HasHookEvent(ctx, account, id, session.AgentCodex)
}

// codexFolder is the folder a Codex session is in, from the rollout file that
// its event named.
func (d *Daemon) codexFolder(sessionID, path string) (string, bool) {
	if d.codex == nil || path == "" {
		return "", false
	}
	rel, err := d.codex.root.Rel(path)
	if err != nil {
		return "", false
	}
	dir, ok := d.codex.root.Folder(rel, sessionID)
	if !ok || !filepath.IsAbs(dir) {
		return "", false
	}
	return filepath.Clean(dir), true
}
