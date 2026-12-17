package codeindex

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/code"
	"github.com/robbiebyrd/clued/mind-palace/codegraph"
	"github.com/robbiebyrd/clued/mind-palace/events"
)

// The graph topic of the open event protocol (plan 0023): the indexer's
// lifecycle as shared events, routed by namespace and project (the account
// is left empty). Every event of a whole run (started, completed, failed)
// names the layer "*"; progress names the layer it wrote.

const (
	typeIndexStarted   = events.TypePrefix + "graph.index_started"
	typeIndexProgress  = events.TypePrefix + "graph.index_progress"
	typeIndexCompleted = events.TypePrefix + "graph.index_completed"
	typeIndexFailed    = events.TypePrefix + "graph.index_failed"
	typeRebuilt        = events.TypePrefix + "graph.rebuilt"
	typeChecked        = events.TypePrefix + "graph.checked"
)

const (
	// allLayers is the layer of the events that cover a whole run.
	allLayers = "*"
	// ProgressInterval is the least time between two progress events of one
	// project and layer.
	ProgressInterval = time.Second
	// progressSweepAt is the throttle size past which an insert first drops
	// the entries whose interval has passed.
	progressSweepAt = 64
	// maxProgressEntries caps the throttle: past it (a burst of new layers
	// within one interval) it is cleared, which at worst lets a layer's
	// next progress out early.
	maxProgressEntries = 4096
)

type indexStarted struct {
	Layer   string `json:"layer"`
	Pending int    `json:"pending"`
}

type indexProgress struct {
	Layer   string `json:"layer"`
	Applied int    `json:"applied"`
	Pending int    `json:"pending"`
}

type indexCompleted struct {
	Layer      string `json:"layer"`
	Cursor     int64  `json:"cursor"`
	Files      int    `json:"files"`
	DurationMS int64  `json:"duration_ms"`
}

type indexFailed struct {
	Layer   string `json:"layer"`
	Error   string `json:"error"`
	RetryIn int64  `json:"retry_in_ms"`
}

type graphChecked struct {
	OK         bool     `json:"ok"`
	Mismatched []string `json:"mismatched_layers"`
	Repaired   bool     `json:"repaired"`
}

// SetEvents sets Options.Events and Options.Route after New, for a Service a
// helper built before the hub existed. Call it before Run, Sync, Rebuild or
// Check; it is not safe against a run in flight.
func (s *Service) SetEvents(pub events.Publisher, route func(project string) events.Route) {
	s.opts.Events, s.opts.Route = pub, route
}

// emit publishes one event; it does nothing without Options.Events, and a
// failure to build one is logged, never returned.
func (s *Service) emit(project, typ string, data any) {
	if s.opts.Events == nil {
		return
	}
	var route events.Route
	if s.opts.Route != nil {
		route = s.opts.Route(project)
	} else {
		route = events.Route{Namespace: project}
	}
	ev, err := events.Build(events.Spec{Type: typ, Route: route, At: s.opts.Now(), Data: data})
	if err != nil {
		s.log.Warn("codeindex: build event", "type", typ, "error", err)
		return
	}
	s.opts.Events.Publish(ev)
}

// forgetProgress drops project's throttle entries.
func (s *Service) forgetProgress(project string) {
	prefix := project + "\x00"
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.progress {
		if strings.HasPrefix(k, prefix) {
			delete(s.progress, k)
		}
	}
}

// progressDue reports whether a progress event of project's layer may go
// out now, and records it when it may. Branch layer ids change with every
// commit, so the throttle is kept bounded: once it holds progressSweepAt
// entries an insert first drops those whose interval has passed, and past
// maxProgressEntries it is cleared.
func (s *Service) progressDue(project, layer string) bool {
	now := s.opts.Now()
	key := project + "\x00" + layer
	s.mu.Lock()
	defer s.mu.Unlock()
	last, ok := s.progress[key]
	if ok && throttled(now, last) {
		return false
	}
	if !ok && len(s.progress) >= progressSweepAt {
		for k, t := range s.progress {
			if !throttled(now, t) {
				delete(s.progress, k)
			}
		}
		if len(s.progress) >= maxProgressEntries {
			clear(s.progress)
		}
	}
	s.progress[key] = now
	return true
}

// throttled reports whether a progress event recorded at last still holds
// the next one back at now (a clock that went back does not).
func throttled(now, last time.Time) bool {
	return now.Sub(last) < ProgressInterval && !now.Before(last)
}

// indexRun is the events of one consumer run (turn): started with the first
// batch, progress per batch and layer, then completed or failed.
type indexRun struct {
	s        *Service
	project  string
	retrying bool
	start    time.Time
	started  bool
	pending  int // changes known to be left, from the start
	applied  int // changes consumed
	files    int // files written
}

func (s *Service) newRun(project string, retrying bool) *indexRun {
	if s.opts.Events == nil {
		return nil
	}
	return &indexRun{s: s, project: project, retrying: retrying, start: s.opts.Now()}
}

// began is called with each batch read; the first one means the run has
// work, so it publishes index_started.
func (r *indexRun) began(ctx context.Context, store code.Store, after int64, first int) {
	if r == nil || r.started {
		return
	}
	r.started = true
	r.pending = first
	if pend, err := store.Changes(ctx, after, StatusPendingCap+1); err == nil {
		r.pending = min(len(pend), StatusPendingCap)
	}
	r.s.emit(r.project, typeIndexStarted, indexStarted{Layer: allLayers, Pending: r.pending})
}

// batch records a written batch and publishes, per layer it put, a progress
// event when the layer's throttle allows.
func (r *indexRun) batch(changes int, b Batch) {
	if r == nil {
		return
	}
	r.applied += changes
	left := max(r.pending-r.applied, 0)
	for _, ld := range b.Delta.Layers {
		r.files += len(ld.Put)
		if r.s.progressDue(r.project, ld.Layer.ID) {
			r.s.emit(r.project, typeIndexProgress, indexProgress{Layer: ld.Layer.ID, Applied: r.applied, Pending: left})
		}
	}
}

// finish publishes the run's end: completed when it had work and succeeded,
// failed when it errored (a cancelled context is a shutdown, not a failure).
func (r *indexRun) finish(res *Result, err error) {
	if r == nil {
		return
	}
	switch {
	case err != nil:
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			r.s.emit(r.project, typeIndexFailed, indexFailed{Layer: allLayers, Error: errorCode(err), RetryIn: r.s.retryIn(r.project, r.retrying)})
		}
	case r.started:
		r.s.emit(r.project, typeIndexCompleted, indexCompleted{Layer: allLayers, Cursor: res.Seq, Files: r.files,
			DurationMS: r.s.opts.Now().Sub(r.start).Milliseconds()})
	}
}

// retryIn is how long the run loop will wait before the project's next
// turn after this failure (the back-off work records); 0 when no loop
// retries it.
func (s *Service) retryIn(project string, retrying bool) int64 {
	if !retrying {
		return 0
	}
	s.mu.Lock()
	wait := s.backoff[project].wait
	s.mu.Unlock()
	return s.nextWait(wait).Milliseconds()
}

// nextWait is the back-off after a failed turn that followed a wait of prev:
// Interval at first, doubling up to MaxBackoff.
func (s *Service) nextWait(prev time.Duration) time.Duration {
	return min(max(prev*2, s.opts.Interval), s.opts.MaxBackoff)
}

// Error codes of graph.index_failed: a fixed set, never the error's text,
// which names worktrees, refs, file paths and backend addresses that every
// member of a shared namespace would otherwise read. The detail goes to the
// server log.
const (
	ErrCodeGraphUnavailable = "graph_unavailable"
	ErrCodeStoreUnavailable = "store_unavailable"
	ErrCodeParseFailed      = "parse_failed"
	ErrCodeLeaseLost        = "lease_lost"
	ErrCodeInternal         = "internal"
)

// errorCode classifies err into one of the ErrCode constants.
func errorCode(err error) string {
	switch {
	case errors.Is(err, ErrLeaseLost):
		return ErrCodeLeaseLost
	case errors.Is(err, codegraph.ErrUnavailable):
		return ErrCodeGraphUnavailable
	case errors.Is(err, code.ErrNotFound), errors.Is(err, code.ErrMissingBlob):
		return ErrCodeStoreUnavailable
	case errors.Is(err, ErrNoParser):
		return ErrCodeParseFailed
	}
	return ErrCodeInternal
}

// publishRebuilt announces a finished rebuild.
func (s *Service) publishRebuilt(res RebuildResult) {
	s.emit(res.Project, typeRebuilt, res)
}

// publishChecked announces a check that found a mismatch (and repaired it
// when the report says so); a consistent or behind check is silent.
func (s *Service) publishChecked(rep CheckReport) {
	if rep.Behind || rep.Consistent {
		return
	}
	bad := []string{}
	for _, l := range rep.Layers {
		if !l.OK {
			bad = append(bad, l.Layer)
		}
	}
	s.emit(rep.Project, typeChecked, graphChecked{OK: false, Mismatched: bad, Repaired: rep.Repaired})
}
