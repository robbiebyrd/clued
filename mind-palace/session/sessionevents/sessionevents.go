// Package sessionevents publishes a session's lifecycle as open-protocol
// events (session.started, updated, state_changed, model_changed, deleted)
// from a session.Store decorator.
//
// The decorator sits inside the redaction decorator, redact(sessionevents(
// base)), so it publishes the redacted values. It publishes only after the
// inner write succeeded, never blocks a write, and never publishes without an
// account: the account of an event is the explicit account argument of the
// write or the record's account_id, nothing else.
package sessionevents

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect/snapshot"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	defaultProjectCache = 4096
	defaultResolveWait  = 2 * time.Second
	// maxHeld bounds the events one session holds while its project is
	// resolved; the oldest is dropped past it.
	maxHeld = 64
	// maxFIFOs bounds the sessions waiting for their project at once.
	maxFIFOs    = 4096
	typeStarted = "cloud.clued.session.started"
	// retryAfter is the delay before the one retry of a failed lookup.
	retryAfter = time.Second
	// lookupTimeout bounds one background GetSession.
	lookupTimeout = 10 * time.Second
	// negativeTTL is how long a session whose project stayed unknown is
	// remembered as having none.
	negativeTTL = 60 * time.Second
	// maxHeldBytes bounds the encoded events held across all sessions.
	maxHeldBytes = 16 << 20
)

// Options tunes Wrap; the zero value is the production setting.
type Options struct {
	// ProjectCache bounds the session -> project slug cache (4096).
	ProjectCache int
	// ResolveWait is how long events wait for their session's project
	// before they are published with no project (2 s).
	ResolveWait time.Duration
	// CoalesceWindow is how long the transcript lines of a session wait
	// for more before they go out as one event (250 ms).
	CoalesceWindow time.Duration
	// Now is the clock for event times (time.Now).
	Now func() time.Time
	// AfterFunc starts a timer that runs f after d and returns its stop
	// function (time.AfterFunc); tests inject a manual one.
	AfterFunc func(d time.Duration, f func()) (stop func() bool)
	Logger    *slog.Logger
}

func (o Options) withDefaults() Options {
	if o.ProjectCache <= 0 {
		o.ProjectCache = defaultProjectCache
	}
	if o.ResolveWait <= 0 {
		o.ResolveWait = defaultResolveWait
	}
	if o.CoalesceWindow <= 0 {
		o.CoalesceWindow = defaultCoalesceWindow
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.AfterFunc == nil {
		o.AfterFunc = func(d time.Duration, f func()) func() bool {
			return time.AfterFunc(d, f).Stop
		}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return o
}

type fifoKey struct{ account, session string }

// held is what a producer publishes: an event before it is built.
type held struct {
	typ  string
	at   time.Time
	data any
	// preview and fetch are what a payload over events.MaxFullBytes
	// becomes (events.Spec); both may be nil.
	preview any
	fetch   *events.Fetch
}

// queued is an event built with no project, waiting for its project slug;
// size is its encoded data, counted against maxHeldBytes.
type queued struct {
	ev   events.CloudEvent
	size int
}

// fifo is the events of one session (of one account) waiting for the slug,
// in the order they happened.
type fifo struct {
	key       fifoKey
	items     []queued
	attempts  int
	dropped   int
	stopWait  func() bool
	stopRetry func() bool
}

type store struct {
	session.Store
	pub  events.Publisher
	opts Options

	ctx    context.Context
	cancel context.CancelFunc
	// lookups counts the running background lookups.
	lookups sync.WaitGroup
	// dropped counts the held events dropped past maxHeld.
	dropped atomic.Int64
	// heldBytes is the encoded size of every held event (under mu).
	heldBytes int

	// mu guards cache, fifos and closed. It is never held across a call
	// into the inner store.
	mu    sync.Mutex
	cache *slugCache
	fifos map[fifoKey]*fifo
	// closed is set by Close: from then on nothing is held.
	closed bool

	// ctxSeen is the comparison state of context.changed; it has its own
	// mutex.
	ctxSeen *contextLRU

	// tr is the coalescing state of the transcript topic; it has its own
	// mutex.
	tr transcriptState
}

// Wrap returns inner with session lifecycle events published to p. A nil p
// returns inner unchanged.
func Wrap(inner session.Store, p events.Publisher, o Options) session.Store {
	if p == nil {
		return inner
	}
	o = o.withDefaults()
	ctx, cancel := context.WithCancel(context.Background())
	st := &store{
		Store:  inner,
		pub:    p,
		opts:   o,
		ctx:    ctx,
		cancel: cancel,
		cache:  newSlugCache(o.ProjectCache),
		fifos:  map[fifoKey]*fifo{},

		ctxSeen: newContextLRU(maxContextEntries),
	}
	st.tr.pending = map[fifoKey]*batch{}
	st.tr.max = maxPendingSessions
	return st
}

// Close publishes the held events (each session's at the project the cache
// knows, or at account scope, as when its wait expires), then the pending
// transcript batches, so a session's events keep their order; it then stops
// the lookups and closes the inner store. Nothing is held after Close.
func (s *store) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	for _, f := range s.fifosInOrderLocked() {
		slug := s.cache.slugOf(f.key.account, f.key.session)
		s.flushLocked(f, slug)
	}
	s.mu.Unlock()
	s.flushTranscripts()
	s.cancel()
	s.lookups.Wait()
	return s.Store.Close(ctx)
}

// fifosInOrderLocked lists the FIFOs oldest first, by their first event's
// time, so Close publishes sessions in a stable order.
func (s *store) fifosInOrderLocked() []*fifo {
	out := make([]*fifo, 0, len(s.fifos))
	for _, f := range s.fifos {
		out = append(out, f)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].items, out[j].items
		if len(a) == 0 || len(b) == 0 {
			return len(a) > len(b)
		}
		return a[0].ev.Time.Before(b[0].ev.Time)
	})
	return out
}

func stopTimers(f *fifo) {
	if f.stopWait != nil {
		f.stopWait()
	}
	if f.stopRetry != nil {
		f.stopRetry()
	}
}

// UpsertSession publishes nothing; a session with a project records it in
// the cache (over a negative entry) and releases what the session held. A
// replayed upsert does the same: the slug is a fact, not an event. With
// IfMissing the store can have kept another record, so nothing is cached and
// the session is looked up again.
func (s *store) UpsertSession(ctx context.Context, sess session.Session) error {
	if err := s.Store.UpsertSession(ctx, sess); err != nil {
		return err
	}
	if slug := session.ProjectSlugOf(sess); slug != "" && sess.AccountID != "" {
		if sess.IfMissing {
			s.lookAgain(sess.AccountID, sess.SessionID)
			return nil
		}
		s.resolved(sess.AccountID, sess.SessionID, slug)
	}
	return nil
}

// SetGitInfoIfMissing publishes nothing and caches nothing: it may have been
// a no-op. It clears the negative entry of the account's session, so its
// next event is looked up again, and wakes the FIFO waiting on it, which
// re-runs its lookup; only that confirmed answer is cached.
func (s *store) SetGitInfoIfMissing(ctx context.Context, accountID, sessionID, origin, branch string) error {
	if err := s.Store.SetGitInfoIfMissing(ctx, accountID, sessionID, origin, branch); err != nil {
		return err
	}
	if sessionID != "" && projects.Slug(origin) != "" {
		s.lookAgain(accountID, sessionID)
	}
	return nil
}

// lookAgain clears the negative entry of the account's session and re-runs the
// lookup of the FIFO that waits on it.
func (s *store) lookAgain(accountID, sessionID string) {
	s.mu.Lock()
	s.cache.clearMiss(accountID, sessionID)
	f := s.fifos[fifoKey{accountID, sessionID}]
	if f != nil {
		f.attempts = 0
		if f.stopRetry != nil {
			f.stopRetry()
			f.stopRetry = nil
		}
	}
	s.mu.Unlock()
	if f != nil {
		s.startLookup(f)
	}
}

func (s *store) SetSessionMeta(ctx context.Context, accountID, sessionID string, fields session.Doc) error {
	if err := s.Store.SetSessionMeta(ctx, accountID, sessionID, fields); err != nil {
		return err
	}
	if len(fields) == 0 || replayed(ctx) {
		return nil
	}
	copied := make(map[string]any, len(fields))
	for k, v := range fields {
		copied[k] = v
	}
	s.publish(accountID, sessionID, "cloud.clued.session.updated", s.opts.Now(), map[string]any{"fields": copied})
	return nil
}

func (s *store) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	name, _ := ev["hook_event_name"].(string)
	if replayed(ctx) && name != session.StateChangedEventName {
		return s.Store.InsertHookEvent(ctx, ev)
	}
	if name == session.MemoryEventName || name == session.LimitsEventName {
		return s.insertDerived(ctx, name, ev)
	}
	if name == snapshot.EventName {
		return s.insertContext(ctx, ev)
	}
	if name != session.StateChangedEventName && name != session.ModelChangedEventName {
		hk := s.newHookEvent(ev)
		if err := s.Store.InsertHookEvent(ctx, ev); err != nil {
			return err
		}
		s.publishHook(hk)
		return nil
	}
	// Read what is published before the inner call, so a store that keeps
	// or changes ev cannot affect the event.
	account, _ := ev["account_id"].(string)
	sessionID, _ := ev["session_id"].(string)
	from, _ := ev["from"].(string)
	to, _ := ev["to"].(string)
	reason, _ := ev["reason"].(string)
	at := s.eventTime(ev["at"])
	if err := s.Store.InsertHookEvent(ctx, ev); err != nil {
		return err
	}
	switch name {
	case session.StateChangedEventName:
		if from == "" {
			s.publish(account, sessionID, typeStarted, at, map[string]any{
				"state": to, "at": at.UTC().Format(time.RFC3339Nano),
			})
		}
		s.publish(account, sessionID, "cloud.clued.session.state_changed", at, map[string]any{
			"from": from, "to": to, "reason": reason, "at": at.UTC().Format(time.RFC3339Nano),
		})
	case session.ModelChangedEventName:
		s.publish(account, sessionID, "cloud.clued.session.model_changed", at, map[string]any{
			"from": from, "to": to, "at": at.UTC().Format(time.RFC3339Nano),
		})
	}
	return nil
}

func (s *store) DeleteSessions(ctx context.Context, q session.ForgetQuery) (session.Forgotten, error) {
	out, err := s.Store.DeleteSessions(ctx, q)
	// A delete publishes even under the replay mark.
	if err != nil || q.AccountID == "" {
		return out, err
	}
	now := s.opts.Now()
	built := make(map[string]events.CloudEvent, len(out.Sessions))
	for _, id := range out.Sessions {
		if id == "" {
			continue
		}
		if ev, ok := s.build(q.AccountID, id, held{typ: "cloud.clued.session.deleted", at: now, data: map[string]any{}}); ok {
			built[id] = ev
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range out.Sessions {
		if id == "" {
			continue
		}
		slug := s.cache.slugOf(q.AccountID, id)
		if f := s.fifos[fifoKey{q.AccountID, id}]; f != nil {
			s.flushLocked(f, slug)
		}
		if ev, ok := built[id]; ok {
			s.pub.Publish(ev.InProject(slug))
		}
		s.cache.remove(q.AccountID, id)
	}
	return out, nil
}

// replayed reports whether an idempotent write (an upsert, an insert, a
// meta write) is marked session.WithReplay and publishes nothing. Only
// those honour the mark: deletes and live state changes always publish,
// so a client cannot hide them by marking them a replay.
func replayed(ctx context.Context) bool { return session.IsReplay(ctx) }

// eventTime reads the "at" of a synthetic hook event, which is a time.Time
// in-process and a string after a JSON round trip.
func (s *store) eventTime(v any) time.Time {
	switch t := v.(type) {
	case time.Time:
		if !t.IsZero() {
			return t
		}
	case string:
		if p, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return p
		}
	}
	return s.opts.Now()
}

// publish publishes the event now when the session's project is known, and
// otherwise holds it while the project is resolved. No account, no event.
func (s *store) publish(account, sessionID, typ string, at time.Time, data any) {
	s.publishWith(account, sessionID, held{typ: typ, at: at, data: data})
}

// publishWith is publish for an event that may carry a preview and fetch.
// The event is built (encoded, its tier chosen) once, before the lock; what
// is held is the built event.
func (s *store) publishWith(account, sessionID string, h held) {
	if account == "" || sessionID == "" {
		return
	}
	ev, ok := s.build(account, sessionID, h)
	if !ok {
		return
	}
	q := queued{ev: ev, size: len(ev.Data)}
	key := fifoKey{account, sessionID}
	s.mu.Lock()
	if slug, ok := s.cache.get(account, sessionID, s.opts.Now()); ok || s.closed {
		// Known (a project, or a recent miss), or closing: out now.
		s.pub.Publish(ev.InProject(slug))
		s.mu.Unlock()
		return
	}
	f := s.fifos[key]
	first := f == nil
	if first && len(s.fifos) >= maxFIFOs {
		// Too many sessions are waiting: go out at account scope now and
		// start no lookup.
		s.pub.Publish(ev)
		s.mu.Unlock()
		return
	}
	if s.heldBytes+q.size > maxHeldBytes {
		// Too many bytes are held: this session goes out at account scope
		// now, what it held first.
		if f != nil {
			s.flushLocked(f, "")
		}
		s.pub.Publish(ev)
		s.mu.Unlock()
		return
	}
	if first {
		f = &fifo{key: key}
		s.fifos[key] = f
		f.stopWait = s.opts.AfterFunc(s.opts.ResolveWait, func() { s.expire(f) })
	}
	if len(f.items) >= maxHeld {
		// Drop the oldest event that is not session.started.
		i := 0
		for i < len(f.items)-1 && f.items[i].ev.Type == typeStarted {
			i++
		}
		s.heldBytes -= f.items[i].size
		f.items = append(f.items[:i], f.items[i+1:]...)
		s.dropped.Add(1)
		f.dropped++
		if f.dropped == 1 {
			s.opts.Logger.Warn("sessionevents: held events over the cap, dropping the oldest", "session", sessionID)
		}
	}
	f.items = append(f.items, q)
	s.heldBytes += q.size
	s.mu.Unlock()
	if first {
		s.startLookup(f)
	}
}

// startLookup runs one background GetSession for the FIFO's session.
func (s *store) startLookup(f *fifo) {
	s.mu.Lock()
	if s.fifos[f.key] != f || s.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	f.attempts++
	attempt := f.attempts
	s.lookups.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.lookups.Done()
		ctx, cancel := context.WithTimeout(s.ctx, lookupTimeout)
		defer cancel()
		doc, err := s.Store.GetSession(ctx, f.key.account, f.key.session)
		if err == nil {
			if slug := slugOfDoc(doc); slug != "" {
				s.resolved(f.key.account, f.key.session, slug)
				return
			}
		} else if !errors.Is(err, session.ErrNotFound) {
			s.opts.Logger.Debug("sessionevents: project lookup failed", "session", f.key.session, "error", err)
		}
		if attempt > 1 {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.fifos[f.key] == f {
			f.stopRetry = s.opts.AfterFunc(retryAfter, func() { s.startLookup(f) })
		}
	}()
}

// resolved records the slug of the account's session and publishes what the
// session held, in order.
func (s *store) resolved(account, sessionID, slug string) {
	if sessionID == "" || slug == "" || account == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cache.put(account, sessionID, slug)
	if f := s.fifos[fifoKey{account, sessionID}]; f != nil {
		s.flushLocked(f, slug)
	}
}

// expire publishes a FIFO whose project never became known, with no
// project, and remembers the miss for negativeTTL: the session's next events
// go out at once, with no lookup, until then (or until an upsert names its
// project, or SetGitInfoIfMissing clears the miss).
func (s *store) expire(f *fifo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fifos[f.key] != f {
		return
	}
	s.cache.putMiss(f.key.account, f.key.session, s.opts.Now().Add(negativeTTL))
	s.flushLocked(f, "")
}

// flushLocked publishes the FIFO's events in order and drops it. Publish
// never blocks, so holding mu across it is safe.
func (s *store) flushLocked(f *fifo, slug string) {
	delete(s.fifos, f.key)
	stopTimers(f)
	for _, q := range f.items {
		s.heldBytes -= q.size
		s.pub.Publish(q.ev.InProject(slug))
	}
	f.items = nil
}

// build makes the event of h for the account's session (no project yet;
// InProject adds it); false when it cannot be built (logged).
func (s *store) build(account, sessionID string, h held) (events.CloudEvent, bool) {
	ev, err := events.Build(events.Spec{
		Type:    h.typ,
		Route:   events.Route{Account: account, Session: sessionID},
		Subject: sessionID,
		At:      h.at,
		Data:    h.data,
		Preview: h.preview,
		Fetch:   h.fetch,
	})
	if err != nil {
		s.opts.Logger.Warn("sessionevents: building an event", "type", h.typ, "error", err)
		return events.CloudEvent{}, false
	}
	return ev, true
}

// emit builds and publishes h now, at the given project ("" = account
// scope). It takes no lock.
func (s *store) emit(account, sessionID, slug string, h held) {
	if ev, ok := s.build(account, sessionID, h); ok {
		s.pub.Publish(ev.InProject(slug))
	}
}
