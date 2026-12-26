package ingest

import (
	"context"
	"errors"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/modeltrack"
	"github.com/robbiebyrd/clued/mind-palace/session/wal"
)

// FlushWAL replays the buffered events into the store in order and removes
// the ones that were stored. A timed-out insert means the store is down, so
// the replay stops there rather than waiting out a timeout per line. While
// another process replays the WAL it does nothing. An event that the store can
// never hold is dropped, as Handle drops it.
//
// An event is taken as Handle takes one, at its own time: it gets the account
// and the host it lacks, its session is stored when the store has none, and it
// sets the session's live state, model and memory flag. What a newer event
// said of the session stays.
func (s *Service) FlushWAL(ctx context.Context) error {
	r := &replay{s: s, sessions: map[string]*replayed{}}
	err := wal.Flush(ctx, s.WALPath, r.event)
	for id, known := range r.sessions {
		if known.touched {
			s.touch(ctx, id, known.lastSeen)
		}
	}
	return err
}

// replay is one FlushWAL.
type replay struct {
	s        *Service
	sessions map[string]*replayed
}

// replayed is what a replay knows of a session.
type replayed struct {
	err      error // the store has no record of it, and why
	lastSeen time.Time
	touched  bool // lastSeen is newer than the stored one
	hasModel bool
}

// event stores one waiting event. The store has the session first, so that an
// event is never stored without it because the store went away in between.
func (r *replay) event(ctx context.Context, ev session.Doc) error {
	s := r.s
	at := eventTime(ev)
	ev["created_at"] = at
	if account, _ := ev.String("account_id"); account == "" {
		ev["account_id"] = s.AccountID
	}
	if ev["host"] == nil {
		ev["host"] = s.Host
	}
	decoded, err := agentstore.Decode(ev)
	if err != nil {
		decoded = nil // as Handle has it
	}
	seen := sessionOf(ev)
	known := r.session(ctx, seen, at)
	if known != nil && (errors.Is(known.err, context.DeadlineExceeded) || errors.Is(known.err, context.Canceled)) {
		return known.err
	}
	usable := known != nil && known.err == nil
	newest := usable && !at.Before(known.lastSeen)

	ictx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	if name, _ := ev.String("hook_event_name"); name == session.LimitsEventName && newest && ev["live_state"] == nil {
		if state := s.liveStateOf(ictx, seen.id); state != "" {
			ev["live_state"] = state
		}
	}
	err = s.Store.InsertHookEvent(ictx, ev)
	if errors.Is(err, session.ErrTooLarge) {
		s.logDropped(ev)
		return nil
	}
	if err != nil {
		return err
	}
	if !usable {
		if known != nil {
			s.logger().Error("upsert session failed", "session_id", seen.id, "err", known.err)
		}
		return nil
	}
	if at.After(known.lastSeen) {
		known.lastSeen, known.touched = at, true
	}
	// The store judges the time of the model again, since a hook can have run
	// in between; a server from before SetModelIfNewest does not.
	if model := modelOf(decoded, ev); model != "" && (newest || !known.hasModel) {
		sctx, cancel := context.WithTimeout(ctx, s.timeout())
		_, err := modeltrack.ObserveLate(sctx, s.Store, s.AccountID, seen.id, model, at, modeltrack.SourceLimits)
		cancel()
		s.modelFailed(ctx, seen.id, err)
		known.hasModel = true
	}
	if w, ok := stateOf(decoded, at); ok {
		s.observeState(ctx, seen.id, w)
	}
	if off, _ := ev.String(MemoryOffField); off == "off" {
		s.markMemoryOff(ctx, seen.id)
	}
	return nil
}

// session is the event's session, which it stores when the store has no
// record of it: the event came by hooks/event-relay, or the store was away
// when Handle saw the session. A stored record is left as it is, since the
// event can be older. It is nil for an event of no session that is tracked.
func (r *replay) session(ctx context.Context, seen sessionSeen, at time.Time) *replayed {
	if !trackable(seen.id) {
		return nil
	}
	if known := r.sessions[seen.id]; known != nil {
		return known
	}
	known := &replayed{lastSeen: at}
	r.sessions[seen.id] = known
	s := r.s
	s.AwaitStored(ctx, seen.id)
	sctx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	doc, err := s.Store.GetSession(sctx, s.AccountID, seen.id)
	switch {
	case err == nil:
		known.lastSeen, _ = doc["last_seen"].(time.Time)
		model, _ := doc.String("model")
		known.hasModel = model != ""
	case errors.Is(err, session.ErrNotFound):
		origin, branch := s.lookupGit(ctx, seen.cwd)
		known.err = s.storeSession(ctx, seen, origin, branch, at)
	default:
		known.err = err
	}
	return known
}

// eventTime is when a waiting event came: its created_at, which the log holds
// as text, else now.
func eventTime(ev session.Doc) time.Time {
	if text, ok := ev["created_at"].(string); ok {
		if at, err := time.Parse(time.RFC3339Nano, text); err == nil {
			return at
		}
	}
	return time.Now()
}
