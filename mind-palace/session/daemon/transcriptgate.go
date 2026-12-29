package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// errTranscriptUntold means that it is not known yet whether the transcript of an
// event's session names an excluded folder.
var errTranscriptUntold = errors.New("it is not known yet whether the session's transcript names an excluded folder")

// transcriptGate looks through the transcript of a session that is not Codex's,
// and those of its subagents, before the daemon stores the first thing of it: the
// store forgets with each restart which sessions are excluded. What it finds it
// tells the store, which then drops all of the session, as it does when a line
// that it is given names the folder. The rule for a line is the store's own.
//
// A session is looked through once in a run, and again when a pattern is resolved that
// was not then. After that the marks of the store hold for it, since every later line
// and event goes through the store.
type transcriptGate struct {
	d      *Daemon
	store  *redact.Store
	budget time.Duration // how long an event waits for a look

	mu sync.Mutex
	// told is the sessions that need no look any more, with what codex.FolderRule.Now
	// was before theirs. Like the sessions that
	// the ingest service has seen, it is one key each for the daemon's life.
	told  map[string]string
	looks map[string]*transcriptLook // those under way
	// later is the transcripts that are tailed once their session is told, by
	// session.
	later map[string]laterTail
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
	return &transcriptGate{d: d, store: store, budget: codexGateBudget, told: map[string]string{},
		looks: map[string]*transcriptLook{}, later: map[string]laterTail{}, noted: map[string]struct{}{}}
}

// mayStore is the ingest.Service.MayStore for events that are not Codex's. It has
// only two answers: nil, also for an excluded session, whose events the store
// drops, and that it is not known yet. Of an event of Codex it asks only whether its
// folders can be told, for which the codexGate has no word.
func (g *transcriptGate) mayStore(ctx context.Context, event session.Doc) error {
	id, _ := event.String("session_id")
	if err := g.store.EventTold(ctx, event); err != nil {
		return g.waits(id, fmt.Errorf("%w: %v", errTranscriptUntold, err))
	}
	if agent, _ := event.String("clued_agent"); agent == session.AgentCodex || !session.SafeID(id) {
		return nil
	}
	if excluded, err := g.d.folderEvents.Keep(event); err != nil {
		// Nothing else would tell the next daemon, so the event waits.
		if excluded {
			g.store.ExcludeByEvent(g.d.opts.AccountID, id)
		}
		return g.waits(id, fmt.Errorf("%w: it cannot be kept that it was in an excluded folder: %v", errTranscriptUntold, err))
	}
	cwd, _ := event.String("cwd")
	if excluded, err := g.store.JudgeFolder(ctx, cwd); err != nil {
		return g.waits(id, fmt.Errorf("%w: %v", errTranscriptUntold, err))
	} else if excluded || g.store.SessionExcluded(g.d.opts.AccountID, id) {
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

// keep is for an event that waits for codexGate: its folder counts at once, and one
// that cannot be told holds up the session.
func (g *transcriptGate) keep(event session.Doc) {
	_ = g.store.EventTold(g.d.ctx, event)
	// After an error the event itself says it, in the write-ahead log.
	if excluded, _ := g.d.folderEvents.Keep(event); excluded {
		id, _ := event.String("session_id")
		g.store.ExcludeByEvent(g.d.opts.AccountID, id)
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

// isTold reports whether the session needs no look, by all patterns that are resolved
// by now. The caller has the lock.
func (g *transcriptGate) isTold(id string) bool {
	judged, told := g.told[id]
	return told && g.store.Rule().Holds(judged)
}

// look is the look at the session that is under way, or a new one; nil when there
// need be none.
func (g *transcriptGate) look(id, path, cwd string) *transcriptLook {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.isTold(id) {
		return nil
	}
	if look := g.looks[id]; look != nil {
		return look
	}
	look := &transcriptLook{done: make(chan struct{})}
	g.looks[id] = look
	g.d.background(func() { // not at all once the daemon stops: the event then waits
		unresolved := g.store.Rule().Now()
		look.told, look.err = g.lookThrough(g.d.ctx, id, path, cwd)
		g.mu.Lock()
		defer g.mu.Unlock()
		delete(g.looks, id)
		if look.told {
			g.told[id] = unresolved
		}
		close(look.done)
	})
	return look
}

// lookThrough asks what is kept of the session on disk, then reads its files until a
// line excludes it, and tells the store.
func (g *transcriptGate) lookThrough(ctx context.Context, id, path, cwd string) (told bool, err error) {
	if known, err := g.d.folderEvents.Known(id); err != nil {
		return false, err
	} else if known {
		g.exclude(ctx, id, "a hook event named an excluded folder")
		return true, nil
	}
	files, err := exclusion.Transcripts(g.d.opts.Config.ProjectsDir, id, path)
	if err == nil {
		err = readable(files)
	}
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
		_, excluded, err := exclusion.File(ctx, g.store, file, 0, cwd)
		if err != nil {
			return false, err
		}
		if excluded {
			g.exclude(ctx, id, "its transcript names an excluded folder")
			return true, nil
		}
	}
	return true, nil
}

// exclude has the store keep nothing more of the session.
func (g *transcriptGate) exclude(ctx context.Context, id, why string) {
	// An event that was stored before this look keeps its record.
	g.d.ingest.AwaitStored(ctx, id)
	g.store.ExcludeSession(g.d.opts.AccountID, id)
	g.d.log.Info("a session is not stored further: "+why, "session_id", id)
}

// laterTail is a transcript of which no line may be stored yet.
type laterTail struct {
	path string
	// codex says that codexGate could not tell of the event, which named no agent.
	codex bool
}

// tailLater keeps the transcript of an event that waits: no line may be stored
// before the event may. An event of Codex names none.
func (g *transcriptGate) tailLater(event session.Doc, id, path string, codexUntold bool) {
	if agent, _ := event.String("clued_agent"); path == "" || agent == session.AgentCodex {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.later[id] = laterTail{path, codexUntold}
}

// tailTold tails the transcripts whose sessions are told by now.
func (g *transcriptGate) tailTold() {
	ready := map[string]string{}
	g.mu.Lock()
	for id, tail := range g.later {
		if !g.store.SessionExcluded(g.d.opts.AccountID, id) {
			if !g.isTold(id) { // the next event looks again
				continue
			}
			if tail.codex {
				if excluded, err := g.d.codexEvents.Known(id); excluded || err != nil {
					continue
				}
			}
		}
		ready[id] = tail.path
		delete(g.later, id)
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

// readable is the error of the first file that cannot be opened. A look asks before
// it reads any, so that such a file costs no look at the others each time an event
// asks.
func readable(files []string) error {
	for _, file := range files {
		f, err := os.Open(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		f.Close()
	}
	return nil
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
