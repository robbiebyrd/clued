package ingest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/modeltrack"
	"github.com/robbiebyrd/clued/mind-palace/session/wal"
)

const (
	// afterwards is how long a replay whose context ended may still finish
	// the insert that is under way, and write what the events it stored said
	// of their sessions: they do not come again.
	afterwards = time.Second
	// touchEvery is how often at most the replay writes the last_seen of one
	// session while the events of several alternate.
	touchEvery = time.Second
)

// FlushWAL replays the buffered events into the store in order and removes
// the ones that were stored. A timed-out insert means the store is down, so
// the replay stops there rather than waiting out a timeout per line. While
// another process replays the WAL it does nothing. An event that the store can
// never hold is dropped, as Handle drops it, and so is one of a session id
// that a clued server refuses.
//
// An event is taken as Handle takes one, at its own time and for its own
// account: it gets the account and the host it lacks, its session is stored
// when the store has none, and it sets the session's live state, model and
// memory flag. What a newer event said of the session stays. An event whose
// session cannot be read or stored now is kept.
//
// It can return up to a second after ctx has ended.
func (s *Service) FlushWAL(ctx context.Context) error {
	later, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	stop := context.AfterFunc(ctx, func() { time.AfterFunc(afterwards, cancel) })
	defer stop()
	r := &replay{s: s, later: later, sessions: map[session.SessionRef]*replayed{}, pending: map[*replayed]bool{}}
	err := wal.Flush(ctx, s.WALPath, r.event)
	for known := range r.pending {
		r.touch(known)
	}
	return err
}

// replay is one FlushWAL.
type replay struct {
	s *Service
	// later is the context of an insert and of what follows it.
	later    context.Context
	sessions map[session.SessionRef]*replayed
	pending  map[*replayed]bool // their lastSeen is newer than the stored one
	noted    bool               // a session that failed for now is in the log
}

// replayed is what a replay knows of a session.
type replayed struct {
	ref      session.SessionRef
	refused  bool // the store can never hold a record of it
	lastSeen time.Time
	touched  time.Time // when the replay last wrote lastSeen
	// lateModel says that the session has no model, or one that came late, at
	// modelAt: a newer waiting one takes its place, also when the session was
	// seen since.
	lateModel bool
	modelAt   time.Time
}

// touch writes the last_seen of a session.
func (r *replay) touch(known *replayed) {
	r.s.touch(r.later, known.ref.AccountID, known.ref.SessionID, known.lastSeen)
	known.touched = time.Now()
	delete(r.pending, known)
}

// goesOnTo writes the last_seen of the other sessions. When the process ends
// before the replay does, that of the present one is lost, and of those that
// alternated with it what is newer than touchEvery.
func (r *replay) goesOnTo(present *replayed) {
	for known := range r.pending {
		if known != present && time.Since(known.touched) >= touchEvery {
			r.touch(known)
		}
	}
}

// event stores one waiting event. The store has the session first, so that an
// event is never stored without it because the store went away in between.
func (r *replay) event(ctx context.Context, ev session.Doc) error {
	if err := ctx.Err(); err != nil {
		return err // no insert begins any more
	}
	s := r.s
	if s.MayStore != nil {
		if err := s.MayStore(ctx, ev); errors.Is(err, codex.ErrExcluded) {
			return nil
		} else if err != nil {
			return err
		}
	}
	at := eventTime(ev)
	ev["created_at"] = at
	if account, _ := ev.String("account_id"); account == "" {
		ev["account_id"] = s.AccountID
	}
	if ev["host"] == nil {
		ev["host"] = s.Host
	}
	seen := sessionOf(ev)
	name, _ := ev.String("hook_event_name")
	account, _ := ev.String("account_id")
	if s.Remote {
		account = s.AccountID // the server knows only the token's
		// A memory record can belong to no session.
		if !trackable(seen.id) && !(seen.id == "" && name == session.MemoryEventName) {
			s.logger().Error(fmt.Sprintf("%s: session_id %q is not a single safe path element; event not stored", name, seen.id))
			return nil
		}
	}
	decoded, err := agentstore.Decode(ev)
	if err != nil {
		decoded = nil // as Handle has it
	}
	known, err := r.session(ctx, account, seen, at)
	if err != nil {
		if !r.noted && ctx.Err() == nil {
			r.noted = true
			s.logger().Error("the session of a waiting event could not be read or stored; the event waits", "session_id", seen.id, "err", err)
		}
		return err
	}
	r.goesOnTo(known)
	usable := known != nil && !known.refused
	newest := usable && !at.Before(known.lastSeen)

	// The end of ctx does not cut the insert off: the store could have the
	// event, and it would come again.
	ictx, cancel := context.WithTimeout(r.later, s.timeout())
	defer cancel()
	if name == session.LimitsEventName && newest && ev["live_state"] == nil {
		if state := s.liveStateOf(ictx, account, seen.id); state != "" {
			ev["live_state"] = state
		}
	}
	if err := ctx.Err(); err != nil {
		return err // nor after what was written and read since
	}
	err = s.Store.InsertHookEvent(ictx, ev)
	if errors.Is(err, session.ErrTooLarge) {
		s.logDropped(ev)
		return nil
	}
	if err != nil || !usable {
		return err
	}
	// The event is stored and will not come again, so nothing below may
	// depend on the time that is left of ctx.
	if at.After(known.lastSeen) {
		known.lastSeen = at
		r.pending[known] = true
	}
	// The store judges the time of the model again, since a hook can have run
	// in between; a server from before SetModelIfNewest does not.
	if model := modelOf(decoded, ev); model != "" && (newest || known.lateModel && !at.Before(known.modelAt)) {
		sctx, cancel := context.WithTimeout(r.later, s.timeout())
		_, err := modeltrack.ObserveLate(sctx, s.Store, account, seen.id, model, at, modeltrack.SourceLimits)
		cancel()
		s.modelFailed(r.later, seen.id, err)
		known.lateModel, known.modelAt = true, at
	}
	if w, ok := stateOf(decoded, at); ok {
		s.observeState(r.later, account, seen.id, w)
	}
	if off, _ := ev.String(MemoryOffField); off == "off" {
		s.markMemoryOff(r.later, account, seen.id)
	}
	if found := s.linksOf(decoded); len(found) > 0 {
		s.link(r.later, account, seen.id, found, at)
	}
	return nil
}

// session is the event's session, which it stores when the store has no
// record of it: the event came by hooks/event-relay, or the store was away
// when Handle saw the session. A stored record is left as it is, since the
// event can be older. It is nil for an event of no session that is tracked.
// After an error the next event asks again; only a session that the store can
// never hold (neverStored) is remembered as such, with one line in the log.
func (r *replay) session(ctx context.Context, account string, seen sessionSeen, at time.Time) (*replayed, error) {
	if !trackable(seen.id) {
		return nil, nil
	}
	ref := session.SessionRef{AccountID: account, SessionID: seen.id}
	if known := r.sessions[ref]; known != nil {
		return known, nil
	}
	s := r.s
	s.awaitStored(ctx, account, seen.id)
	known := &replayed{ref: ref, lastSeen: at, lateModel: true}
	_, err := r.stored(ctx, known)
	if errors.Is(err, session.ErrNotFound) {
		origin, branch := s.lookupGit(ctx, seen.cwd)
		if err = s.storeSession(ctx, account, seen, origin, branch, at, true); err == nil {
			err = r.storedNow(ctx, known)
		}
	}
	if err != nil && !neverStored(err) {
		return nil, err
	}
	if err != nil {
		known.refused = true
		s.logger().Error("upsert session failed", "session_id", seen.id, "err", err)
	}
	r.sessions[ref] = known
	return known, nil
}

// storedNow reads the session after the replay stored it: a hook can have been
// first, whose record is newer. A server from before Session.IfMissing has
// then written the event's time over the hook's; started_at still has that.
func (r *replay) storedNow(ctx context.Context, known *replayed) error {
	doc, err := r.stored(ctx, known)
	if errors.Is(err, session.ErrNotFound) {
		return nil // the record is another account's, or the session is excluded
	}
	if started, _ := doc["started_at"].(time.Time); started.After(known.lastSeen) {
		known.lastSeen = started
		r.pending[known] = true
	}
	return err
}

// stored reads into known what the store has of the session.
func (r *replay) stored(ctx context.Context, known *replayed) (session.Doc, error) {
	ctx, cancel := context.WithTimeout(ctx, r.s.timeout())
	defer cancel()
	doc, err := r.s.Store.GetSession(ctx, known.ref.AccountID, known.ref.SessionID)
	if err != nil {
		return nil, err
	}
	known.lastSeen, _ = doc["last_seen"].(time.Time)
	model, _ := doc.String("model")
	late := false
	known.modelAt, late = doc["model_late_at"].(time.Time)
	known.lateModel = model == "" || late
	return doc, nil
}

// neverStored reports whether err proves that the store refuses the session
// itself: it is too large, or a clued server calls it invalid. Any other
// failure can pass.
func neverStored(err error) bool {
	var re *remote.Error
	return errors.Is(err, session.ErrTooLarge) || errors.As(err, &re) && re.Status == http.StatusBadRequest && re.Kind == "invalid"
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
