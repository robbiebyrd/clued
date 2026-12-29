package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// errTranscriptUntold means that it is not known yet whether the transcript of an
// event's session names an excluded folder.
var errTranscriptUntold = errors.New("it is not known yet whether the session's transcript names an excluded folder")

const (
	// lookWorkers is how many lines of a transcript are decoded at once at most.
	lookWorkers = 4
	// lookPart is about how many bytes of lines a worker is given at a time.
	lookPart = 128 << 10
)

// transcriptGate looks through the transcript of a session that is not Codex's,
// and those of its subagents, before the daemon stores the first thing of it: the
// store forgets with each restart which sessions are excluded. What it finds it
// tells the store, which then drops all of the session, as it does when a line
// that it is given names the folder. The rule for a line is the store's own.
//
// A session is looked through once in a run. After that the marks of the store
// hold for it, since every later line and event goes through the store.
type transcriptGate struct {
	d      *Daemon
	store  *redact.Store
	budget time.Duration // how long an event waits for a look

	mu sync.Mutex
	// told is the sessions that need no look any more. Like the sessions that
	// the ingest service has seen, it is one key each for the daemon's life.
	told  map[string]struct{}
	looks map[string]*transcriptLook // those under way
	// later is the transcripts that are tailed once their session is told, by
	// session.
	later map[string]string
	noted map[string]struct{} // the sessions that are logged as waiting
}

// transcriptLook is a look at one session. It goes on when the events that wait
// for it have given up, so that the next one finds it further or done.
type transcriptLook struct {
	done chan struct{} // closed at the end; the rest is read after that
	err  error
	told bool // false when there was no file to look at, nor the name of one
}

// newTranscriptGate is nil for a store without excluded folders.
func (d *Daemon) newTranscriptGate() *transcriptGate {
	store := redact.Excluding(d.opts.Store)
	if store == nil {
		return nil
	}
	return &transcriptGate{d: d, store: store, budget: codexGateBudget, told: map[string]struct{}{},
		looks: map[string]*transcriptLook{}, later: map[string]string{}, noted: map[string]struct{}{}}
}

// mayStore is the ingest.Service.MayStore for events that are not Codex's. It has
// only two answers: nil, also for an excluded session, whose events the store
// drops, and that it is not known yet.
func (g *transcriptGate) mayStore(ctx context.Context, event session.Doc) error {
	id, _ := event.String("session_id")
	if agent, _ := event.String("clued_agent"); agent == session.AgentCodex || !session.SafeID(id) {
		return nil
	}
	cwd, _ := event.String("cwd")
	if g.store.FolderExcluded(cwd) || g.store.SessionExcluded(g.d.opts.AccountID, id) {
		return nil // the store drops it, so it need not wait in a file either
	}
	named, _ := event.String("transcript_path")
	path := g.d.transcriptFile(named)
	ctx, cancel := context.WithTimeout(ctx, g.budget)
	defer cancel()
	for {
		look := g.look(id, path, cwd)
		if look == nil {
			return nil
		}
		select {
		case <-look.done:
		case <-ctx.Done():
			return g.waits(id, fmt.Errorf("%w: the look goes on", errTranscriptUntold))
		}
		if look.err != nil {
			return g.waits(id, fmt.Errorf("%w: %v", errTranscriptUntold, look.err))
		}
		if look.told || path == "" {
			return nil
		}
		// It was the look of an event that names no file.
	}
}

// waits logs once for each session why its events wait.
func (g *transcriptGate) waits(id string, why error) error {
	g.mu.Lock()
	_, known := g.noted[id]
	g.noted[id] = struct{}{}
	g.mu.Unlock()
	if !known {
		g.d.log.Info("hook events of a session wait in the write-ahead log", "session_id", id, "err", why)
	}
	return why
}

// look is the look at the session that is under way, or a new one; nil when there
// need be none.
func (g *transcriptGate) look(id, path, cwd string) *transcriptLook {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, told := g.told[id]; told {
		return nil
	}
	if look := g.looks[id]; look != nil {
		return look
	}
	look := &transcriptLook{done: make(chan struct{})}
	g.looks[id] = look
	g.d.background(func() { // not at all once the daemon stops: the event then waits
		look.told, look.err = g.lookThrough(g.d.ctx, id, path, cwd)
		g.mu.Lock()
		defer g.mu.Unlock()
		delete(g.looks, id)
		if look.told {
			g.told[id] = struct{}{}
		}
		close(look.done)
	})
	return look
}

// lookThrough reads the session's files until a line excludes the session, and
// then tells the store.
func (g *transcriptGate) lookThrough(ctx context.Context, id, path, cwd string) (told bool, err error) {
	files, err := g.d.transcriptsOf(id, path)
	if err != nil {
		return false, err
	}
	if len(files) == 0 {
		return path != "", nil // the session has just begun: the tailer reads all of it
	}
	if cwd == "" {
		// The first event gives the record its folder. This one names none.
		sctx, cancel := context.WithTimeout(ctx, g.d.opts.StoreTimeout)
		defer cancel()
		doc, err := g.d.opts.Store.GetSession(sctx, g.d.opts.AccountID, id)
		if err != nil && !errors.Is(err, session.ErrNotFound) {
			return false, errors.New("the session's record cannot be read")
		}
		cwd, _ = doc.String("cwd")
	}
	for _, file := range files {
		excluded, err := g.namesExcluded(ctx, file, cwd)
		if err != nil {
			return false, err
		}
		if excluded {
			// An event that was stored before this look keeps its record.
			g.d.ingest.AwaitStored(ctx, id)
			g.store.ExcludeSession(g.d.opts.AccountID, id)
			g.d.log.Info("a session is not stored further: its transcript names an excluded folder", "session_id", id)
			return true, nil
		}
	}
	return true, nil
}

// namesExcluded reports whether a line of the file excludes its session.
func (g *transcriptGate) namesExcluded(ctx context.Context, path, cwd string) (bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	// Decoding is nearly all of the time, so some lines are decoded at once.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	parts := make(chan []string)
	var found atomic.Bool
	var workers sync.WaitGroup
	for range min(lookWorkers, runtime.GOMAXPROCS(0)) {
		workers.Go(func() {
			for part := range parts {
				for _, text := range part {
					if ctx.Err() != nil {
						break
					}
					if g.store.LineExcluded(tail.DecodeLine(text), cwd) {
						found.Store(true)
						stop()
					}
				}
			}
		})
	}
	var part []string
	size := 0
	send := func() error {
		select {
		case parts <- part:
			part, size = nil, 0
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	_, err = tail.EachLine(f, 0, func(l tail.Line) error {
		part, size = append(part, l.Text), size+len(l.Text)
		if size < lookPart {
			return nil
		}
		return send()
	})
	if err == nil {
		err = send()
	}
	close(parts)
	workers.Wait()
	if found.Load() {
		return true, nil
	}
	if err == nil {
		err = ctx.Err() // a worker can have passed lines then
	}
	return false, err
}

// tailLater keeps the transcript of an event that waits: no line may be stored
// before the event may.
func (g *transcriptGate) tailLater(id, path string) {
	if path == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.later[id] = path
}

// tailTold tails the transcripts whose sessions are told by now.
func (g *transcriptGate) tailTold() {
	ready := map[string]string{}
	g.mu.Lock()
	for id, path := range g.later {
		if _, told := g.told[id]; told || g.store.SessionExcluded(g.d.opts.AccountID, id) {
			ready[id] = path
			delete(g.later, id)
		}
	}
	g.mu.Unlock()
	for id, path := range ready {
		g.d.trackSession(id, path)
	}
}

// transcriptFile is the file that an event names as its transcript, "" when it
// names none or one that trackSession would not tail.
func (d *Daemon) transcriptFile(named string) string {
	path := filepath.Clean(named)
	if !filepath.IsAbs(path) || !strings.HasPrefix(path, projectsPrefix(d.opts.Config.ProjectsDir)) {
		return ""
	}
	return path
}

// transcriptsOf is the files that hold lines of the session: its transcript,
// which is path, and those of its subagents beside it. When path is not there, or
// is "", the transcript is the one with the session's name in any folder of the
// projects directory. An error means that a file cannot be read, or that there can
// be one that is not seen.
func (d *Daemon) transcriptsOf(id, path string) ([]string, error) {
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
		found, err := transcriptsNamed(d.opts.Config.ProjectsDir, id)
		if err != nil {
			return nil, err
		}
		for _, main := range found {
			if main != path {
				mains = append(mains, main)
			}
		}
	}
	var files []string
	for _, main := range mains {
		subagents, err := tail.SubagentTranscripts(filepath.Join(filepath.Dir(main), id))
		if err != nil {
			return nil, err
		}
		files = append(append(files, main), subagents...)
	}
	// Before any is read, so that one that cannot be costs no look at the others
	// each time an event asks.
	there = false
	for _, file := range files {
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
		f, err := os.Open(file)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if err == nil {
			f.Close()
			there = true
		}
	}
	if !there {
		return nil, nil
	}
	return files, nil
}

// transcriptsNamed is the transcripts with the session's name in the folders of
// the projects directory. A folder that may not be opened is passed over: nothing
// says that the session has a file there, and one such folder would hold back the
// events of every session that has just begun. Any other error can hide the file
// and is returned.
func transcriptsNamed(projects, id string) ([]string, error) {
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

// gatedTelemetry is the store of the OTLP receiver. A record of telemetry can be
// the first thing that the daemon sees of a session.
type gatedTelemetry struct {
	session.Store
	gate *transcriptGate
}

// InsertOtelEvents stores the events as they are when a session cannot be told in
// time: there is no log in which they could wait, and an exporter gives up.
func (s gatedTelemetry) InsertOtelEvents(ctx context.Context, events []session.OtelEvent) (int, error) {
	asked := map[string]bool{}
	for _, e := range events {
		if !asked[e.SessionID] {
			asked[e.SessionID] = true
			_ = s.gate.mayStore(ctx, session.Doc{"session_id": e.SessionID})
		}
	}
	return s.Store.InsertOtelEvents(ctx, events)
}
