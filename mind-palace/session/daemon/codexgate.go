package daemon

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// codexGateBudget is how long an event waits for the look through its session's
// files. The hook that sent it waits for the daemon for 2 seconds.
const codexGateBudget = time.Second

// errCodexUntold means that it is not known yet whether an event's session was in
// an excluded folder.
var errCodexUntold = errors.New("it is not known yet whether the session was in an excluded folder")

// codexGate drops the hook events of the Codex sessions that were in an excluded
// folder. It looks through the files itself, since the watch can be behind or
// busy. What either finds, the store tells the other (session.Excluder).
type codexGate struct {
	mu     sync.Mutex
	look   *codex.Capture
	budget time.Duration
	// whole is the sessions of which every file was looked through. From then on
	// the files that an event names are enough: the watch has the others.
	whole map[string]bool
}

// newCodexGate is nil without excludePaths. With codexCapture off no file is read,
// and only the events themselves say where a session was.
func (d *Daemon) newCodexGate() *codexGate {
	excluded := redact.ExcludedFolder(d.opts.Config.ExcludePaths)
	if excluded == nil {
		return nil
	}
	g := &codexGate{budget: codexGateBudget, whole: map[string]bool{},
		look: &codex.Capture{Store: d.opts.Store, AccountID: d.opts.AccountID, Excluded: excluded, Left: d.codexLeft}}
	if d.codex != nil {
		g.look.Root = d.codex.root
	}
	return g
}

// mayStore is the ingest.Service.MayStore.
func (g *codexGate) mayStore(ctx context.Context, event session.Doc) error {
	id, _ := event.String("session_id")
	if agent, _ := event.String("clued_agent"); id == "" || agent != session.AgentCodex {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, g.budget)
	defer cancel()
	g.mu.Lock()
	defer g.mu.Unlock()
	var others codex.Others
	if !g.whole[id] {
		others = codexFolderNow{g.look.Root}
	}
	err := g.look.MayStoreEvent(ctx, event, others)
	switch {
	case err == nil:
		g.whole[id] = true
	case !errors.Is(err, codex.ErrExcluded):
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

// codexLater puts an event of which it is not known yet whether it may be stored
// into the write-ahead log. The next flush asks again.
func (d *Daemon) codexLater(event session.Doc) {
	event["account_id"], event["host"] = d.opts.AccountID, d.opts.Host
	event["created_at"] = time.Now().UTC().Format(time.RFC3339Nano)
	if err := d.appendWAL(event); err != nil {
		d.log.Error("WAL append failed", "err", err)
	}
}

// codexLeft logs once that a session was in an excluded folder.
func (d *Daemon) codexLeft(sessionID string) {
	if _, known := d.codexGone.LoadOrStore(sessionID, true); !known {
		d.log.Info("a Codex session is not stored further, its hook events included: it was in an excluded folder", "session_id", sessionID)
	}
}
