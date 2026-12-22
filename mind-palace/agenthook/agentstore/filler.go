package agentstore

import (
	"context"
	"fmt"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	defaultFillBatch    = 500
	defaultFillInterval = 10 * time.Minute
)

// Filler gives the hook events that were stored without one (by a writer
// that predates the Wrap decorator) their agent_event, by the same rule as
// the decorator (ProjectDoc). Several fillers over one store are safe: the
// write is SetHookEventFieldIfAbsent, so each event is written once.
type Filler struct {
	Store    session.Store
	Adapters map[string]agenthook.Adapter
	// Batch is how many events one page holds (default 500).
	Batch int
	// Interval is the time between the passes of Run (default 10 minutes).
	Interval time.Duration
	// Log receives Run's error lines; nil logs nothing.
	Log func(string)
}

// Pass pages the events without agent_event, in _id order, until a page
// comes back empty, writing each projection, and returns how many events
// this call wrote (one another filler wrote first is not counted). progress,
// when set, gets the running count after each page. A failed page ends the
// pass with its error; the next pass starts over, which skips what is
// filled.
func (f *Filler) Pass(ctx context.Context, progress func(done int)) (int, error) {
	batch := f.Batch
	if batch <= 0 {
		batch = defaultFillBatch
	}
	filled := 0
	var after any
	for {
		if err := ctx.Err(); err != nil {
			return filled, err
		}
		docs, err := f.Store.HookEventsWithout(ctx, "agent_event", after, batch)
		if err != nil {
			return filled, err
		}
		if len(docs) == 0 {
			return filled, nil
		}
		for _, d := range docs {
			wrote, err := f.Store.SetHookEventFieldIfAbsent(ctx, d["_id"], "agent_event", ProjectDoc(d, f.Adapters))
			if err != nil {
				return filled, err
			}
			if wrote {
				filled++
			}
		}
		after = docs[len(docs)-1]["_id"]
		if progress != nil {
			progress(filled)
		}
	}
}

// Run makes one Pass at once, then one every Interval until ctx ends,
// logging the errors a pass returns.
func (f *Filler) Run(ctx context.Context) {
	interval := f.Interval
	if interval <= 0 {
		interval = defaultFillInterval
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		n, err := f.Pass(ctx, nil)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			f.logf("agent_event fill: %v", err)
		case n > 0:
			f.logf("agent_event fill: %d events filled", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (f *Filler) logf(format string, args ...any) {
	if f.Log != nil {
		f.Log(fmt.Sprintf(format, args...))
	}
}
