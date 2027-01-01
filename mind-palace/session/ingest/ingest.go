// Package ingest is the hook-event bookkeeping shared by the session daemon
// and the daemon-less hook run --background: it tracks the sessions it sees, stamps each
// event with the account, host and time, stores it, and buffers it in the
// write-ahead log when the store is down.
package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/backfill"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/livestate"
	"github.com/robbiebyrd/clued/mind-palace/session/modeltrack"
	"github.com/robbiebyrd/clued/mind-palace/session/wal"
)

// DefaultTimeout bounds each store call when Service.Timeout is zero.
const DefaultTimeout = 10 * time.Second

// ErrBuffered is returned (wrapped) by Handle when the store rejected the
// event and it was appended to the WAL instead: the event is safe and will be
// replayed by FlushWAL, so callers may treat it as handled.
var ErrBuffered = errors.New("hook event buffered in WAL")

// Service stores hook events and keeps the session metadata they carry up to
// date. The zero value is not usable: at least Store must be set. A Service is
// safe for concurrent use.
type Service struct {
	Store     session.Store
	AccountID string
	Host      session.HostInfo
	Git       backfill.GitInfo // nil skips git lookups
	Logger    *slog.Logger     // nil selects slog.Default
	WALPath   string           // where rejected events are buffered
	Timeout   time.Duration    // per store call; zero selects DefaultTimeout

	// MayStore, when set, is asked before anything of an event is stored or
	// buffered, and before one of the WAL is replayed. codex.ErrExcluded drops
	// the event. Any other error says that it is not known yet: Handle puts the
	// event into the WAL, with nothing stored, and FlushWAL asks again. The caller
	// of Handle gets what such an event says of its session, but nothing of one
	// that is dropped.
	MayStore func(ctx context.Context, event session.Doc) error

	// Remote says that Store is a clued server: it gives every event the
	// account of the token, and refuses for good an event whose session id is
	// not a single path element.
	Remote bool

	// Links, when set, finds the tickets, pull requests and documents that an
	// event names, which are then kept on its session.
	Links *links.Scanner

	// StoreFor, when set, gives the store for what FlushWAL stores of an event that
	// came from the folder cwd, and of its session: a waiting event can be of another
	// repository than the one Store is set up for. An event that names no folder goes
	// by its wal.FolderField, without one by Store when it is of Session, and else by the
	// folder in its session's record, and by "" when there is none. After an error
	// the event stays in the WAL as it is, and the replay goes on with the next. The
	// stores read and write the same sessions as Store, which is used when nil.
	StoreFor func(ctx context.Context, cwd string) (session.Store, error)

	// Over, when set, says why nothing more may go out in this call, or nil. FlushWAL asks
	// it before each event, also one that StoreFor is not asked for: after an error that one
	// and all others stay in the WAL.
	Over func() error

	// Session is the session of the hook call that the caller is, "" for none. A waiting
	// event of it that names no folder goes through Store.
	Session string

	// Folder is the folder that the agent ran the hook in. An event of Session that names
	// none is judged by it (MayStore), and goes into the WAL with it, in wal.FolderField.
	Folder string

	// LinksFor is Links for an event that goes through a store of StoreFor.
	LinksFor func(ctx context.Context, cwd string) *links.Scanner

	// Detach, when set, runs the session bookkeeping that need not finish
	// before the event is stored (the first-sight upsert, a late git fill and
	// the last-seen touch) off the calling goroutine, with a context of the
	// caller's choosing. The daemon uses it so a slow store never stalls a
	// hook; nil runs that work inline under the context given to Handle,
	// which is what a short-lived relay wants. The writes to a session's
	// record wait for its first-sight upsert, so Detach must run each
	// function concurrently or in the order it was given.
	Detach func(run func(ctx context.Context))

	mu   sync.Mutex
	seen map[string]*sessionState
}

// sessionState is what the service remembers about a session it has seen.
type sessionState struct {
	gitOriginFound bool
	gitLookup      bool   // a late lookup is in flight
	liveState      string // the live state last recorded, "" when unknown
	liveStateAt    time.Time
	// pending is the session's live-state writes not yet made, oldest at
	// first (under the service's mu); writing serialises them, so the
	// store sees one session's states in event order.
	pending []stateWrite
	writing sync.Mutex
	// stored is closed when the first-sight upsert has returned. The writes
	// that change the session record (live state, model, last seen) wait
	// for it: run detached, they would otherwise race the upsert, find no
	// session and drop the change.
	stored chan struct{}
}

// stateWrite is one live-state write an event asked for.
type stateWrite struct {
	state, reason string
	at            time.Time
}

// Tracked reports what Handle learned about the event's session.
type Tracked struct {
	SessionID      string
	TranscriptPath string
	Cwd            string
	// FirstSeen is true when this event is the first the service has seen
	// for the session, so the caller can start capturing its files.
	FirstSeen bool
	// Event is the event decoded through its agent's adapter; nil for a
	// record clued wrote itself or one no adapter decodes.
	Event *agenthook.Event
}

// Handle records one hook event. On the first sight of a session it upserts
// the session with its cwd, git origin and branch, host, account and
// last-seen time; on later events it fills in git info once a cwd is known.
// Every event touches the session's last-seen time, is stamped with
// account_id, host and created_at, and is inserted. When the insert fails
// the stamped event is appended to the WAL and the error is returned wrapped
// in ErrBuffered, but an event that the store can never hold
// (session.ErrTooLarge) is dropped with a line in the log. Failures of the session bookkeeping are logged, not
// returned: the event itself is what must not be lost.
func (s *Service) Handle(ctx context.Context, event session.Doc) (Tracked, error) {
	came := time.Now() // MayStore can take a while
	sessionID, _ := event.String("session_id")
	transcriptPath, _ := event.String("transcript_path")
	cwd, _ := event.String("cwd")
	tr := Tracked{SessionID: sessionID, TranscriptPath: transcriptPath, Cwd: cwd}
	// Decoded once: the live state, the model and the caller's own triggers
	// read the neutral event. A decode error leaves them out, as an unknown
	// event always did.
	if decoded, err := agentstore.Decode(event); err == nil {
		tr.Event = decoded
	}
	ev := s.stamped(event, came)
	if s.MayStore != nil {
		if err := s.MayStore(ctx, wal.From(event, s.callFolder(event))); errors.Is(err, codex.ErrExcluded) {
			return Tracked{}, err
		} else if err != nil {
			return tr, s.buffer(ev, err)
		}
	}
	if sessionID != "" {
		tr.FirstSeen = s.track(ctx, sessionOf(event), came)
		s.run(ctx, func(ctx context.Context) {
			s.AwaitStored(ctx, sessionID)
			s.touch(ctx, s.Store, s.AccountID, sessionID, came)
		})
	}
	ictx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	if name, _ := ev.String("hook_event_name"); name == session.LimitsEventName && sessionID != "" {
		if state := s.liveStateOf(ictx, s.Store, s.AccountID, sessionID); state != "" {
			ev["live_state"] = state
		}
	}
	err := s.Store.InsertHookEvent(ictx, ev)
	if err == nil {
		if model := modelOf(tr.Event, event); model != "" && sessionID != "" {
			s.run(ctx, func(ctx context.Context) { s.observeModel(ctx, sessionID, model, time.Now()) })
		}
		if w, ok := stateOf(tr.Event, ev["created_at"].(time.Time)); ok && sessionID != "" {
			s.queueState(ctx, sessionID, w)
		}
		if off, _ := event.String(MemoryOffField); off == "off" && sessionID != "" {
			s.run(ctx, func(ctx context.Context) { s.markMemoryOff(ctx, s.Store, s.AccountID, sessionID) })
		}
		if found := linksOf(s.Links, tr.Event); len(found) > 0 && sessionID != "" {
			s.run(ctx, func(ctx context.Context) { s.link(ctx, s.Store, s.AccountID, sessionID, found, came) })
		}
		return tr, nil
	}
	if errors.Is(err, session.ErrTooLarge) {
		s.logDropped(ev)
		return tr, nil
	}
	s.logger().Warn("hook event insert failed; appending to WAL", "err", err)
	return tr, s.buffer(ev, err)
}

// stamped is a copy of the event, which came at the time at, with the fields that
// the store adds.
func (s *Service) stamped(event session.Doc, at time.Time) session.Doc {
	ev := make(session.Doc)
	for k, v := range event {
		ev[k] = v
	}
	ev["account_id"] = s.AccountID
	ev["host"] = s.Host
	ev["created_at"] = at
	return ev
}

// buffer puts a stamped event that is not stored because of err into the WAL.
func (s *Service) buffer(ev session.Doc, err error) error {
	if werr := s.append(ev); werr != nil {
		s.logger().Error("WAL append failed", "err", werr)
		return fmt.Errorf("hook event not stored: %w; WAL append failed: %w", err, werr)
	}
	return fmt.Errorf("%w: %w", ErrBuffered, err)
}

// append puts a stamped event into the WAL, which holds its time as text, and the
// folder of the call when the event names none.
func (s *Service) append(ev session.Doc) error {
	if folder := s.callFolder(ev); folder != "" {
		ev[wal.FolderField] = folder
	}
	ev["created_at"] = ev["created_at"].(time.Time).UTC().Format(time.RFC3339Nano)
	return s.AppendWAL(ev)
}

// callFolder is Folder for an event of the call that names none itself, else "".
func (s *Service) callFolder(ev session.Doc) string {
	cwd, _ := ev.String("cwd")
	if id, _ := ev.String("session_id"); cwd != "" || id != s.Session {
		return ""
	}
	return s.Folder
}

// Hold puts an event into the WAL with the stamps that Handle gives one that came now,
// and stores nothing: FlushWAL takes it once it may go out.
func (s *Service) Hold(event session.Doc) error {
	return s.append(s.stamped(event, time.Now()))
}

// modelOf is the model an event names, "" when it names none.
func modelOf(decoded *agenthook.Event, event session.Doc) string {
	if name, _ := event.String("hook_event_name"); name == session.LimitsEventName {
		return modeltrack.SampleModel(event) // a status line sample is clued's own record
	}
	return modeltrack.EventModel(decoded)
}

// stateOf is the live-state write an event of the time at asks for; ok is
// false when it asks for none.
func stateOf(decoded *agenthook.Event, at time.Time) (w stateWrite, ok bool) {
	state, reason := livestate.StateOf(decoded)
	return stateWrite{state: state, reason: reason, at: at}, state != ""
}

// AppendWAL buffers one event in the WAL. It does not wait for a FlushWAL,
// of this process or another one (package wal).
func (s *Service) AppendWAL(ev session.Doc) error {
	return wal.Append(s.WALPath, ev)
}

// logDropped is the only word on an event that can never be stored. The
// store's error is left out, because it can quote the event. It is an error
// and no warning, so that hook.log has it too.
func (s *Service) logDropped(ev session.Doc) {
	sessionID, _ := ev.String("session_id")
	name, _ := ev.String("hook_event_name")
	s.logger().Error("hook event dropped: too large to store, nested too deep or with a key the store does not take", "session_id", sessionID, "event", name)
}

// track registers a session the first time it is seen and reports whether
// this was that first time. Later events trigger one git lookup at a time
// until an origin is known.
func (s *Service) track(ctx context.Context, seen sessionSeen, at time.Time) bool {
	sessionID, cwd := seen.id, seen.cwd
	// A session id becomes a path element for the daemon's tailers and the
	// relay's catch-up state, so one that is not a single local element is
	// stored as an event but never tracked as a session.
	if !trackable(sessionID) {
		s.logger().Warn("session_id is not a single safe path element; session not tracked", "session_id", sessionID)
		return false
	}
	s.mu.Lock()
	if s.seen == nil {
		s.seen = map[string]*sessionState{}
	}
	if state, known := s.seen[sessionID]; known {
		lookup := !state.gitOriginFound && !state.gitLookup && cwd != "" && s.Git != nil
		if lookup {
			state.gitLookup = true
		}
		s.mu.Unlock()
		if lookup {
			s.run(ctx, func(ctx context.Context) { s.fillGitInfo(ctx, sessionID, cwd, state) })
		}
		return false
	}
	state := &sessionState{stored: make(chan struct{})}
	s.seen[sessionID] = state
	s.mu.Unlock()
	// Here and not in upsertSession, which can run after a later event: only the
	// first event of the session gets here, before it is stored itself.
	if st := session.AnnouncerOf(s.Store); st != nil {
		st.AnnounceSession(s.record(s.AccountID, seen, at))
	}
	s.run(ctx, func(ctx context.Context) { s.upsertSession(ctx, seen, state, at) })
	return true
}

// trackable reports whether id is a single local path element.
func trackable(id string) bool { return session.SafeID(id) }

// sessionSeen is what an event says about its session.
type sessionSeen struct {
	id, transcriptPath, cwd string
	// agent is the session's Session.Agent: "" for Claude Code.
	agent string
}

// sessionOf is what the event says about its session.
func sessionOf(event session.Doc) sessionSeen {
	seen := sessionSeen{agent: agentOf(event)}
	seen.id, _ = event.String("session_id")
	seen.transcriptPath, _ = event.String("transcript_path")
	seen.cwd, _ = event.String("cwd")
	if inside, _ := event.String("agent_id"); inside != "" && seen.agent == session.AgentCodex {
		// Codex names the subagent's file here, not the session's.
		seen.transcriptPath = ""
	}
	return seen
}

// agentOf is the Session.Agent of the event's session, from the agent the
// hook path named (clued_agent, which listenCapture sets to the adapter's
// agent before the event reaches the daemon or the relay): "" for Claude
// Code, for an event without it (clued's own records, a status line
// sample) and for an agent clued does not know.
func agentOf(event session.Doc) string {
	name, _ := event.String("clued_agent")
	return session.RecordedAgent(name)
}

// upsertSession records the session on its first sight, at the time at.
func (s *Service) upsertSession(ctx context.Context, seen sessionSeen, state *sessionState, at time.Time) {
	defer close(state.stored)
	origin, branch := s.lookupGit(ctx, seen.cwd)
	if origin != "" {
		s.mu.Lock()
		state.gitOriginFound = true
		s.mu.Unlock()
	}
	err := s.storeSession(ctx, s.Store, s.AccountID, seen, origin, branch, at, false)
	if err != nil && ctx.Err() == nil {
		s.logger().Error("upsert session failed", "session_id", seen.id, "err", err)
	}
}

// storeSession upserts into st the record of the account's session seen at the time at. With
// ifMissing a record that is there stays as it is, but that a local store gives
// it the present account.
func (s *Service) storeSession(ctx context.Context, st session.Store, account string, seen sessionSeen, origin, branch string, at time.Time, ifMissing bool) error {
	ctx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	rec := s.record(account, seen, at)
	rec.GitOrigin, rec.GitBranch, rec.IfMissing = origin, branch, ifMissing
	return st.UpsertSession(ctx, rec)
}

// record is what an event that came at the time at makes the record of its
// session, without the git info. A session of another agent than Claude Code
// (seen.agent set) has its agent and the project_path its cwd gives
// (session.AgentProjectPath); a Claude Code session has neither, so its document
// is what it always was (its project_path comes from its transcript's directory,
// in backfill).
func (s *Service) record(account string, seen sessionSeen, at time.Time) session.Session {
	rec := session.Session{
		SessionID: seen.id, TranscriptPath: seen.transcriptPath, Cwd: seen.cwd,
		AccountID: account, Host: &s.Host, LastSeen: at,
		// An event of an earlier account does not move the record back to it.
		KeepAccount: account != s.AccountID,
	}
	if seen.agent != "" {
		rec.Agent, rec.ProjectPath = seen.agent, session.AgentProjectPath(seen.cwd)
	}
	return rec
}

// fillGitInfo looks up the git info of a session first seen without it and
// sets it, after the session's first-sight upsert: run before it,
// SetGitInfoIfMissing would match no session, and as the origin is then
// marked found, the info would never be set. gitLookup stays set while it
// waits, so later events start no second lookup.
func (s *Service) fillGitInfo(ctx context.Context, sessionID, cwd string, state *sessionState) {
	s.AwaitStored(ctx, sessionID)
	origin, branch := s.lookupGit(ctx, cwd)
	s.mu.Lock()
	state.gitLookup = false
	state.gitOriginFound = state.gitOriginFound || origin != ""
	s.mu.Unlock()
	if origin == "" {
		return
	}
	sctx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	if err := s.Store.SetGitInfoIfMissing(sctx, s.AccountID, sessionID, origin, branch); err != nil && ctx.Err() == nil {
		s.logger().Error("set git info failed", "session_id", sessionID, "err", err)
	}
}

// MemoryOffField is the field hooks/event-relay adds to every event of a
// session started with CLUED_MEMORY=off; the session is then recorded
// with memory "off" and gets no memory note.
const MemoryOffField = "clued_memory"

// markMemoryOff records that the session keeps out of memory, after the
// session's first-sight upsert. A session the store does not have (that
// upsert failed and logged it) is not logged again: the mark is dropped, and
// the service does not retry the upsert.
func (s *Service) markMemoryOff(ctx context.Context, st session.Store, account, sessionID string) {
	s.awaitStored(ctx, account, sessionID)
	sctx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	if err := st.SetSessionMeta(sctx, account, sessionID, session.Doc{"memory": "off"}); err != nil && !errors.Is(err, session.ErrNotFound) && ctx.Err() == nil {
		s.logger().Error("record memory off failed", "session_id", sessionID, "err", err)
	}
}

// linksOf are the artifacts the event names, none without a scanner.
func linksOf(scanner *links.Scanner, decoded *agenthook.Event) []links.Link {
	if scanner == nil {
		return nil
	}
	return scanner.Event(decoded)
}

// link keeps on the session what an event of the time at names, after the
// session's first-sight upsert. A session the store does not have is handled
// as markMemoryOff does; a server from before the links keeps none, and one from
// before the stories and plans keeps the others.
func (s *Service) link(ctx context.Context, st session.Store, account, sessionID string, found []links.Link, at time.Time) {
	s.awaitStored(ctx, account, sessionID)
	sctx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	err := st.SetSessionMeta(sctx, account, sessionID, links.Fields(found, at))
	if rest, had := links.WithoutDocuments(found); had && len(rest) > 0 && errors.Is(err, session.ErrLinksUnsupported) {
		err = st.SetSessionMeta(sctx, account, sessionID, links.Fields(rest, at))
	}
	if err != nil && !errors.Is(err, session.ErrNotFound) && !errors.Is(err, session.ErrLinksUnsupported) && ctx.Err() == nil {
		s.logger().Error("record session links failed", "session_id", sessionID, "err", err)
	}
}

// observeModel records the model an event names (a LimitsSampled sample)
// as the session's at the time at, after the session's first-sight upsert. A session the
// store does not have (that upsert failed and logged it) is not logged
// again: the model is dropped, and the service does not retry the upsert.
func (s *Service) observeModel(ctx context.Context, sessionID, model string, at time.Time) {
	s.AwaitStored(ctx, sessionID)
	sctx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	_, err := modeltrack.Observe(sctx, s.Store, s.AccountID, sessionID, model, -1, at, modeltrack.SourceLimits)
	s.modelFailed(ctx, sessionID, err)
}

// modelFailed logs that a session's model could not be recorded.
func (s *Service) modelFailed(ctx context.Context, sessionID string, err error) {
	if err != nil && !errors.Is(err, session.ErrNotFound) && ctx.Err() == nil {
		s.logger().Error("record session model failed", "session_id", sessionID, "err", err)
	}
}

// queueState adds the live-state write an event asks for to its session's
// pending writes, in the order of at, and runs one write of the session:
// the hook path only queues, so it never waits for another event's write.
// A session the service does not track is written directly.
func (s *Service) queueState(ctx context.Context, sessionID string, w stateWrite) {
	s.mu.Lock()
	st := s.seen[sessionID]
	if st != nil {
		i := len(st.pending)
		for i > 0 && w.at.Before(st.pending[i-1].at) {
			i--
		}
		st.pending = append(st.pending, stateWrite{})
		copy(st.pending[i+1:], st.pending[i:])
		st.pending[i] = w
	}
	s.mu.Unlock()
	if st == nil {
		s.run(ctx, func(ctx context.Context) { s.observeState(ctx, s.Store, s.AccountID, sessionID, w) })
		return
	}
	s.run(ctx, func(ctx context.Context) { s.writeNextState(ctx, sessionID, st) })
}

// writeNextState makes the oldest pending live-state write of the session,
// after its first-sight upsert, one write of the session at a time. Each
// queued event runs it once, so every write is made; whichever runs first
// takes the oldest, so the writes reach the store in the order of at. A
// write queued after a newer one was made (its event was stored first but
// queued later) is stale and the store ignores it.
func (s *Service) writeNextState(ctx context.Context, sessionID string, st *sessionState) {
	s.AwaitStored(ctx, sessionID)
	st.writing.Lock()
	defer st.writing.Unlock()
	s.mu.Lock()
	if len(st.pending) == 0 {
		s.mu.Unlock()
		return
	}
	w := st.pending[0]
	st.pending = st.pending[1:]
	s.mu.Unlock()
	s.observeState(ctx, s.Store, s.AccountID, sessionID, w)
}

// observeState records the live state an event puts the session in. A
// session the store does not have (its first-sight upsert failed and
// logged it) is not logged again: the change is dropped, and the service
// does not retry the upsert. The state remembered for the session's samples
// is the newest written.
func (s *Service) observeState(ctx context.Context, st session.Store, account, sessionID string, w stateWrite) {
	sctx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	_, err := livestate.Observe(sctx, st, account, sessionID, w.state, w.reason, w.at)
	if err != nil {
		if !errors.Is(err, session.ErrNotFound) && ctx.Err() == nil {
			s.logger().Error("record session state failed", "session_id", sessionID, "err", err)
		}
		return
	}
	if account != s.AccountID {
		return
	}
	s.mu.Lock()
	if known := s.seen[sessionID]; known != nil && !w.at.Before(known.liveStateAt) {
		known.liveState, known.liveStateAt = w.state, w.at
	}
	s.mu.Unlock()
}

// AwaitStored returns once the session's first-sight upsert has returned,
// or ctx has ended; at once for a session this service does not track.
func (s *Service) AwaitStored(ctx context.Context, sessionID string) {
	s.mu.Lock()
	st := s.seen[sessionID]
	s.mu.Unlock()
	if st == nil {
		return
	}
	select {
	case <-st.stored:
	case <-ctx.Done():
	}
}

// awaitStored is AwaitStored for a session of any account: the service tracks
// those of its own.
func (s *Service) awaitStored(ctx context.Context, account, sessionID string) {
	if account == s.AccountID {
		s.AwaitStored(ctx, sessionID)
	}
}

// liveStateOf is the session's live state as last recorded by this service,
// else as stored (a short-lived relay has no memory of it); "" when unknown.
func (s *Service) liveStateOf(ctx context.Context, st session.Store, account, sessionID string) string {
	s.mu.Lock()
	seen := s.seen[sessionID]
	known := seen != nil && account == s.AccountID && seen.liveState != ""
	var state string
	if known {
		state = seen.liveState
	}
	s.mu.Unlock()
	if known {
		return state
	}
	doc, err := st.GetSession(ctx, account, sessionID)
	if err != nil {
		return ""
	}
	state, _ = doc.String("live_state")
	return state
}

func (s *Service) touch(ctx context.Context, st session.Store, account, sessionID string, at time.Time) {
	sctx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	if err := st.TouchSession(sctx, account, sessionID, at); err != nil && ctx.Err() == nil {
		s.logger().Error("touch session failed", "session_id", sessionID, "err", err)
	}
}

func (s *Service) lookupGit(ctx context.Context, cwd string) (origin, branch string) {
	if cwd == "" || s.Git == nil {
		return "", ""
	}
	return s.Git(ctx, cwd)
}

// run executes bookkeeping through Detach when one is set, inline otherwise.
func (s *Service) run(ctx context.Context, fn func(ctx context.Context)) {
	if s.Detach != nil {
		s.Detach(fn)
		return
	}
	fn(ctx)
}

func (s *Service) timeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return DefaultTimeout
}

func (s *Service) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}
