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

// held is an event waiting for its project slug.
type held struct {
	typ  string
	at   time.Time
	data any
	// preview and fetch are what a payload over events.MaxFullBytes
	// becomes (events.Spec); both may be nil.
	preview any
	fetch   *events.Fetch
}

// fifo is the events of one session (of one account) waiting for the slug,
// in the order they happened.
type fifo struct {
	key       fifoKey
	items     []held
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

	// mu guards cache and fifos. It is never held across a call into the
	// inner store.
	mu    sync.Mutex
	cache *slugCache
	fifos map[fifoKey]*fifo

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

// Close publishes the pending transcript batches, stops the pending timers
// and lookups, drops the held events and closes the inner store.
func (s *store) Close(ctx context.Context) error {
	s.flushTranscripts()
	s.cancel()
	s.mu.Lock()
	for k, f := range s.fifos {
		stopTimers(f)
		delete(s.fifos, k)
	}
	s.mu.Unlock()
	s.lookups.Wait()
	return s.Store.Close(ctx)
}

func stopTimers(f *fifo) {
	if f.stopWait != nil {
		f.stopWait()
	}
	if f.stopRetry != nil {
		f.stopRetry()
	}
}

func (s *store) UpsertSession(ctx context.Context, sess session.Session) error {
	if err := s.Store.UpsertSession(ctx, sess); err != nil {
		return err
	}
	if slug := session.ProjectSlugOf(sess); slug != "" && sess.AccountID != "" {
		s.resolved(sess.AccountID, sess.SessionID, slug)
	}
	return nil
}

// SetGitInfoIfMissing carries no account, so it publishes nothing and
// caches nothing (it may have been a no-op, and the slug would not be any
// account's to claim). It only wakes the FIFOs waiting on that session id:
// each re-runs its own account-scoped lookup, and only that confirmed answer
// is cached.
func (s *store) SetGitInfoIfMissing(ctx context.Context, sessionID, origin, branch string) error {
	if err := s.Store.SetGitInfoIfMissing(ctx, sessionID, origin, branch); err != nil {
		return err
	}
	if sessionID == "" || projects.Slug(origin) == "" {
		return nil
	}
	s.mu.Lock()
	var wake []*fifo
	for k, f := range s.fifos {
		if k.session == sessionID {
			f.attempts = 0
			if f.stopRetry != nil {
				f.stopRetry()
				f.stopRetry = nil
			}
			wake = append(wake, f)
		}
	}
	s.mu.Unlock()
	for _, f := range wake {
		s.startLookup(f)
	}
	return nil
}

func (s *store) SetSessionMeta(ctx context.Context, accountID, sessionID string, fields session.Doc) error {
	if err := s.Store.SetSessionMeta(ctx, accountID, sessionID, fields); err != nil {
		return err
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
	if err != nil || q.AccountID == "" {
		return out, err
	}
	now := s.opts.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range out.Sessions {
		if id == "" {
			continue
		}
		slug, _ := s.cache.get(q.AccountID, id)
		if f := s.fifos[fifoKey{q.AccountID, id}]; f != nil {
			s.flushLocked(f, slug)
		}
		s.emitLocked(q.AccountID, id, slug, held{typ: "cloud.clued.session.deleted", at: now, data: map[string]any{}})
		s.cache.remove(q.AccountID, id)
	}
	return out, nil
}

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
func (s *store) publishWith(account, sessionID string, h held) {
	if account == "" || sessionID == "" {
		return
	}
	key := fifoKey{account, sessionID}
	s.mu.Lock()
	if slug, ok := s.cache.get(account, sessionID); ok {
		s.emitLocked(account, sessionID, slug, h)
		s.mu.Unlock()
		return
	}
	f := s.fifos[key]
	first := f == nil
	if first && len(s.fifos) >= maxFIFOs {
		// Too many sessions are waiting: go out at account scope now and
		// start no lookup.
		s.emitLocked(account, sessionID, "", h)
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
		for i < len(f.items)-1 && f.items[i].typ == typeStarted {
			i++
		}
		f.items = append(f.items[:i], f.items[i+1:]...)
		s.dropped.Add(1)
		f.dropped++
		if f.dropped == 1 {
			s.opts.Logger.Warn("sessionevents: held events over the cap, dropping the oldest", "session", sessionID)
		}
	}
	f.items = append(f.items, h)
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

// expire publishes a FIFO whose project never became known, with no project.
func (s *store) expire(f *fifo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fifos[f.key] != f {
		return
	}
	s.flushLocked(f, "")
}

// flushLocked publishes the FIFO's events in order and drops it. Publish
// never blocks, so holding mu across it is safe.
func (s *store) flushLocked(f *fifo, slug string) {
	delete(s.fifos, f.key)
	stopTimers(f)
	for _, h := range f.items {
		s.emitLocked(f.key.account, f.key.session, slug, h)
	}
	f.items = nil
}

func (s *store) emitLocked(account, sessionID, slug string, h held) {
	ev, err := events.Build(events.Spec{
		Type:    h.typ,
		Route:   events.Route{Account: account, Project: slug, Session: sessionID},
		Subject: sessionID,
		At:      h.at,
		Data:    h.data,
		Preview: h.preview,
		Fetch:   h.fetch,
	})
	if err != nil {
		s.opts.Logger.Warn("sessionevents: building an event", "type", h.typ, "error", err)
		return
	}
	s.pub.Publish(ev)
}
