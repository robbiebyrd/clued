package daemon

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// codexGateBudget is how long an event waits for the look through its session's
// files, here and in transcriptGate; no event waits for both. The hook that sent
// it waits for the daemon for 2 seconds.
const codexGateBudget = time.Second

// errCodexUntold means that it is not known yet whether an event's session was in
// an excluded folder.
var errCodexUntold = errors.New("it is not known yet whether the session was in an excluded folder")

// codexGate drops the hook events of the Codex sessions that were in an excluded
// folder. It looks through the files itself, since the watch can be behind or
// busy. What either finds, the store tells the other (session.Excluder), and
// Daemon.codexGone says.
type codexGate struct {
	lock   chan struct{} // held by the event that is looked at
	look   *codex.Capture
	budget time.Duration
	// whole is the sessions of which every file was looked through. From then on
	// the files that an event names are enough: the watch has the others, until it
	// cannot look through one or a pattern is resolved that was not (FolderRule.Now).
	whole *sync.Map
	// waits is told of an event of which it is not known yet.
	waits func(sessionID string, why error)
	// left reports whether a session of Codex is known as excluded.
	left func(sessionID string) bool
	// events is what is kept on disk of the sessions that an event excluded, and
	// leave marks such a session.
	events *exclusion.Events
	leave  func(sessionID string)
}

// newCodexGate is nil without excludePaths. With codexCapture off no file is read,
// and only the events themselves say where a session was.
func (d *Daemon) newCodexGate() *codexGate {
	excluded := redact.FolderRule(d.opts.Config.ExcludePaths)
	if excluded == nil {
		return nil
	}
	g := &codexGate{lock: make(chan struct{}, 1), budget: codexGateBudget, whole: &d.codexWhole, waits: d.codexWaits, left: d.hasLeft,
		events: d.codexEvents, leave: d.leaveCodex,
		look: &codex.Capture{Store: d.opts.Store, AccountID: d.opts.AccountID, Excluded: excluded, Left: d.codexLeft}}
	if d.codex != nil {
		g.look.Root = d.codex.root
	}
	return g
}

// mayStore is the ingest.Service.MayStore. A session of Codex that is known as
// excluded is so for the events that name no agent too, which are clued's own. The
// sessions of other agents are transcriptGate's and the store's to judge: a marker of
// Codex says nothing of them. An event that names no agent can be of either, so both
// gates have to let it pass.
func (g *codexGate) mayStore(ctx context.Context, event session.Doc) error {
	id, _ := event.String("session_id")
	agent, _ := event.String("clued_agent")
	// Also for a session that is excluded already: other rules can leave only this
	// folder excluded.
	if excluded, err := g.events.Keep(event); excluded {
		g.leave(id)
		if err != nil {
			err = fmt.Errorf("%w: it cannot be kept that it was: %v", errCodexUntold, err)
			g.waits(id, err)
			return err
		}
		return codex.ErrExcluded
	} else if err != nil {
		err = fmt.Errorf("%w: %v", errCodexUntold, err)
		g.waits(id, err)
		return err
	}
	if g.left(id) {
		return codex.ErrExcluded
	}
	if id == "" || agent != "" && agent != session.AgentCodex {
		return nil
	}
	if known, err := g.events.Known(id); err != nil {
		err = fmt.Errorf("%w: %v", errCodexUntold, err)
		g.waits(id, err)
		return err
	} else if known {
		g.leave(id)
		return codex.ErrExcluded
	}
	if agent != session.AgentCodex {
		return nil
	}
	err := g.told(ctx, id, event)
	if errors.Is(err, errCodexUntold) && ctx.Err() == nil {
		g.waits(id, err)
	}
	return err
}

// told is mayStore for an event of Codex. It returns when its time is over, also
// when another event is still looked at.
func (g *codexGate) told(ctx context.Context, id string, event session.Doc) error {
	ctx, cancel := context.WithTimeout(ctx, g.budget)
	defer cancel()
	select {
	case g.lock <- struct{}{}:
		defer func() { <-g.lock }()
	case <-ctx.Done():
		return errCodexUntold
	}
	var others codex.Others
	if judged, whole := g.whole.Load(id); !whole || !g.look.Excluded.Holds(judged.(string)) {
		others = codexFolderNow{g.look.Root}
	}
	unresolved := g.look.Excluded.Now()
	whole, err := g.look.MayStoreEvent(ctx, event, others)
	if whole {
		g.whole.Store(id, unresolved)
	}
	if err != nil && !errors.Is(err, codex.ErrExcluded) {
		return fmt.Errorf("%w: %v", errCodexUntold, err)
	}
	return err
}

// codexFolderNow is the codex.Others of a look that stores nothing.
type codexFolderNow struct{ codex.Root }

func (r codexFolderNow) Files(time.Time) (codex.Listing, error) { return r.ListAll() }

func (r codexFolderNow) End(context.Context, string) (int, error) {
	return 0, errors.New("nothing is stored")
}

// codexWaits logs once for each session why its events wait in the write-ahead
// log. Each flush asks again.
func (d *Daemon) codexWaits(sessionID string, why error) {
	if _, known := d.codexHeld.LoadOrStore(sessionID, true); !known {
		d.log.Info("hook events of a Codex session wait in the write-ahead log", "session_id", sessionID, "err", why)
	}
}

// hasLeft reports whether codexLeft was told of the session.
func (d *Daemon) hasLeft(sessionID string) bool {
	_, left := d.codexGone.Load(sessionID)
	return left
}

// leaveCodex has nothing more stored of a session that an event excluded.
func (d *Daemon) leaveCodex(sessionID string) {
	if st := session.ExcluderOf(d.opts.Store); st != nil {
		st.ExcludeSession(d.opts.AccountID, sessionID)
	}
	d.codexLeft(sessionID)
}

// codexLeft logs once that a session was in an excluded folder.
func (d *Daemon) codexLeft(sessionID string) {
	if _, known := d.codexGone.LoadOrStore(sessionID, true); !known {
		d.log.Info("a Codex session is not stored further, its hook events included: it was in an excluded folder", "session_id", sessionID)
	}
}
