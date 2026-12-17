package events

import (
	"errors"
	"maps"
	"slices"
	"strconv"
)

// Per-stream caps on what does not go through the live queue's QueueLen.
const (
	// MaxPendingResumes caps the resumes (Add with since) whose outcome,
	// stream.resumed or stream.gap, has not been sent yet.
	MaxPendingResumes = 8
	// MaxPendingControl caps the control events queued and not sent yet.
	MaxPendingControl = 16
	// replayBatch is how many ring entries a replay copies per step.
	replayBatch = 64
)

var (
	// ErrStreamClosed is returned by Stream.Add after Close.
	ErrStreamClosed = errors.New("events: stream closed")
	// ErrTooManyResumes is returned by Stream.Add with since when the
	// stream already has MaxPendingResumes resumes (or MaxPendingControl
	// control events) waiting.
	ErrTooManyResumes = errors.New("events: too many pending resumes on this stream")
)

// Stream is one consumer of a hub: a set of selectors and one channel.
//
// Publish offers each event once per stream (the union of its selectors) to
// a bounded live queue and never waits; when the queue is full the event is
// dropped for this stream, and one stream.gap (reason overflow) reports the
// dropped seqs once the queue drains or before the next event queued. One
// pump goroutine per stream feeds C: it replays resumed selectors from the
// ring, in Add order and a batch at a time, merging the live queue in seq
// order, then serves the live queue. An event is sent at most once per
// stream: a replay skips every seq the stream already queued or replayed.
// Every buffer is capped: the live queue by QueueLen, pending resumes by
// MaxPendingResumes and queued control events by MaxPendingControl; a
// replay holds no ring entry between steps.
type Stream struct {
	// C delivers events and control events; it is closed after Close, or
	// when a Revoke finds MaxPendingControl control events unsent (the
	// reader is too far behind to be told what it lost).
	C <-chan CloudEvent

	h      *hub
	v      Viewer
	out    chan CloudEvent
	wake   chan struct{} // capacity 1: the pump has work
	done   chan struct{} // closed by Close
	exited chan struct{} // closed when the pump returns

	// Guarded by h.mu.
	closed            bool
	counted           bool // Open counted it in h.accounts
	sels              map[string]*selState
	nsel              int
	q                 []qitem // live queue, seq order
	n                 int     // real events in q or being sent (capped by QueueLen)
	lagging           bool
	lagFirst, lagLast int64  // seqs dropped since the queue was last open
	jobs              []*job // pending replays, Add order; jobs[0] runs
	sent              seqSet // seqs queued or replayed on this stream
	pos               int64  // live path delivered through pos (see Last)
	flight            int64  // seq of the replayed event being sent, 0 when none
	nctl              int    // control items in q
	ngap              int    // of them, gaps answering an Add with since

	// limit is the last set Restrict applied (limited: one was applied);
	// a selector added later is narrowed to it. Guarded by h.mu.
	limit   map[string]bool
	limited bool

	// batch is the pump's replay buffer; only the pump touches it.
	batch []*entry
}

// selState is a selector on a stream. sel is replaced, never changed in
// place (Revoke copies Shared), so a copy read under h.mu stays valid
// outside it.
type selState struct {
	id      string
	sel     Selector
	removed bool
}

// qitem is an entry of the live queue: an event, possibly preceded by an
// overflow gap, or a control event.
type qitem struct {
	e   *entry
	gap *span
	ctl *control
	// resume marks a gap answering an Add with since.
	resume bool
	// seq is e's seq, or the hub's seq when ctl was queued; the replay
	// merges the queue in by it.
	seq int64
}

// job is a pending replay of the seqs after since up to end (the hub's
// seq at Add) for one selector. It holds no entry: the pump reads the ring
// by seq, a batch per step, and ends the job with stream.gap too_old when
// the ring has evicted next.
type job struct {
	st         *selState
	since, end int64
	next       int64 // first seq not decided yet
}

// Add adds a selector and returns its id. With since, the ring's events
// after it that the selector sees are replayed first, then stream.resumed
// {from, to} is sent and the selector continues live with nothing lost or
// repeated; events published meanwhile wait in the live queue. A position
// the ring cannot serve yields stream.gap (restart, too_old or invalid)
// and the selector is live from now. Add never waits for the pump. Past
// MaxPendingResumes pending resumes, Add with since returns
// ErrTooManyResumes and adds nothing.
func (s *Stream) Add(sel Selector, since *Position) (string, error) {
	if err := sel.Validate(); err != nil {
		return "", err
	}
	sel = sel.clone()
	h := s.h
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.closed {
		return "", ErrStreamClosed
	}
	if since != nil && (s.pendingResumes() >= MaxPendingResumes || s.nctl >= MaxPendingControl) {
		return "", ErrTooManyResumes
	}
	if s.limited {
		sel.Allowed, sel.Shared = narrow(sel.Allowed, sel.Shared, s.limit)
	}
	s.nsel++
	id := "s" + strconv.Itoa(s.nsel)
	st := &selState{id: id, sel: sel}
	s.sels[id] = st
	if since == nil {
		return id, nil
	}
	if reason := h.check(*since); reason != "" {
		s.pushControl(control{typ: TypeStreamGap, subject: id, data: gapData{
			Reason: reason, Epoch: h.epoch, OldestSeq: h.ring.evicted + 1,
		}}, true)
		return id, nil
	}
	s.jobs = append(s.jobs, &job{st: st, since: since.Seq, end: h.seq, next: since.Seq + 1})
	s.poke()
	return id, nil
}

// Remove removes a selector; a replay of it still pending stops. Events
// already queued for the stream are still delivered.
func (s *Stream) Remove(id string) bool {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	st, ok := s.sels[id]
	if !ok {
		return false
	}
	delete(s.sels, id)
	st.removed = true
	// A waiting job goes now; the running one (jobs[0], which the pump may
	// hold outside the lock) is dropped by the pump.
	for i := 1; i < len(s.jobs); i++ {
		if s.jobs[i].st == st {
			s.jobs = slices.Delete(s.jobs, i, i+1)
			break
		}
	}
	s.poke()
	return true
}

// pendingResumes counts resumes whose outcome is not sent yet. Under h.mu.
func (s *Stream) pendingResumes() int {
	n := len(s.jobs) + s.ngap
	if n > s.ngap && s.jobs[0].st.removed {
		n--
	}
	return n
}

// Revoke drops a shared project from every selector's Shared and, when any
// selector had it, sends stream.revoked {project}; no shared event of that
// project is sent after it. When MaxPendingControl control events are
// already waiting, the stream is closed instead.
func (s *Stream) Revoke(project string) {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	changed := false
	for _, st := range s.sels {
		if _, ok := st.sel.Shared[project]; ok {
			shared := maps.Clone(st.sel.Shared)
			delete(shared, project)
			st.sel.Shared = shared
			changed = true
		}
	}
	if !changed {
		return
	}
	if s.nctl >= MaxPendingControl {
		s.shut()
		return
	}
	s.pushControl(control{typ: TypeStreamRevoked, subject: project, data: revokedData{Project: project}}, false)
}

// Restrict narrows every selector to the projects in allowed (nil: every
// project) after the viewer's token changed: Allowed becomes allowed (within
// what the selector had), Shared loses the projects outside it, and each
// project the stream loses (in a selector's Allowed or Shared before, not in
// allowed now) gets one stream.revoked {project}, sorted by project. A
// selector added later is narrowed the same way. When MaxPendingControl
// control events are already waiting, the stream is closed instead.
func (s *Stream) Restrict(allowed map[string]bool) {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	if s.closed {
		return
	}
	s.limit, s.limited = maps.Clone(allowed), true
	if allowed == nil {
		return
	}
	lost := map[string]bool{}
	for _, st := range s.sels {
		for p := range st.sel.Allowed {
			if !allowed[p] {
				lost[p] = true
			}
		}
		for p := range st.sel.Shared {
			if !allowed[p] {
				lost[p] = true
			}
		}
		st.sel.Allowed, st.sel.Shared = narrow(st.sel.Allowed, st.sel.Shared, allowed)
	}
	for _, p := range slices.Sorted(maps.Keys(lost)) {
		if s.nctl >= MaxPendingControl {
			s.shut()
			return
		}
		s.pushControl(control{typ: TypeStreamRevoked, subject: p, data: revokedData{Project: p}}, false)
	}
}

// narrow is a selector's Allowed and Shared within limit (not nil): new
// maps, so a copy read under h.mu stays valid.
func narrow(allowed map[string]bool, shared map[string]string, limit map[string]bool) (map[string]bool, map[string]string) {
	if limit == nil {
		return allowed, shared
	}
	out := map[string]bool{}
	for p := range limit {
		if allowed == nil || allowed[p] {
			out[p] = true
		}
	}
	var sh map[string]string
	for p, ns := range shared {
		if limit[p] {
			if sh == nil {
				sh = map[string]string{}
			}
			sh[p] = ns
		}
	}
	return out, sh
}

// Shared returns, per selector id, a copy of the selector's current Shared
// map (selectors with none are left out), read under the hub's lock. It is
// the live state: Revoke has removed what it revoked. A transport rechecks
// access against it, not against its own copy of what it passed to Add.
func (s *Stream) Shared() map[string]map[string]string {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	out := map[string]map[string]string{}
	for id, st := range s.sels {
		if len(st.sel.Shared) > 0 {
			out[id] = maps.Clone(st.sel.Shared)
		}
	}
	return out
}

// Last is a position this stream is complete through: every event with a
// seq up to it that the stream will send has been received from C (or
// reported by a gap). It may trail the last event received by a moment and
// falls back while a replay runs; a single-selector consumer may resume
// from the larger of Last and the last cluedseq it received.
func (s *Stream) Last() Position {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	lo := s.pos
	for _, j := range s.jobs {
		if !j.st.removed {
			lo = min(lo, j.next-1)
		}
	}
	if s.flight != 0 {
		lo = min(lo, s.flight-1)
	}
	return Position{Epoch: s.h.epoch, Seq: lo}
}

// Close ends the stream: the pump stops and C is closed. It may be called
// more than once and returns after the pump has exited.
func (s *Stream) Close() {
	s.h.mu.Lock()
	s.shut()
	s.h.mu.Unlock()
	<-s.exited
}

// shut stops the stream without waiting for the pump. Under h.mu.
func (s *Stream) shut() {
	if !s.closed {
		s.closed = true
		delete(s.h.streams, s)
		if s.counted {
			if s.h.accounts[s.v.Account] <= 1 {
				delete(s.h.accounts, s.v.Account)
			} else {
				s.h.accounts[s.v.Account]--
			}
		}
		close(s.done)
	}
}

// offer queues en for the stream if a selector sees and matches it. Under
// h.mu; never blocks.
func (s *Stream) offer(en *entry) {
	if !s.wants(en) {
		return
	}
	seq := en.ev.Seq
	if s.n >= s.h.qlen {
		if !s.lagging {
			s.lagging = true
			s.lagFirst = seq
		}
		s.lagLast = seq
		s.h.dropped.Add(1)
		return
	}
	it := qitem{e: en, seq: seq}
	if s.lagging {
		it.gap = &span{s.lagFirst, s.lagLast}
		s.lagging = false
	}
	s.q = append(s.q, it)
	s.n++
	s.sent.add(seq)
	s.pruneSent()
	s.poke()
}

func (s *Stream) wants(en *entry) bool {
	for _, st := range s.sels {
		if s.takes(st.sel, en) {
			return true
		}
	}
	return false
}

func (s *Stream) takes(sel Selector, en *entry) bool {
	return visible(en.ev.Route, sel, s.v, s.h.single) && sel.matches(&en.ev, en.highVolume)
}

// pruneSent forgets the sent seqs no replay can reach any more: those below
// both the ring and every pending job's next undecided seq. Under h.mu.
func (s *Stream) pruneSent() {
	bound := s.h.ring.evicted + 1
	for _, j := range s.jobs {
		if !j.st.removed {
			bound = min(bound, j.next)
		}
	}
	s.sent.pruneBelow(bound)
}

// pushControl queues a control event; it counts against MaxPendingControl,
// not QueueLen (callers check the cap). Under h.mu.
func (s *Stream) pushControl(c control, resume bool) {
	s.q = append(s.q, qitem{ctl: &c, seq: s.h.seq, resume: resume})
	s.nctl++
	if resume {
		s.ngap++
	}
	s.poke()
}

func (s *Stream) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// pop takes the head of the queue. Under h.mu.
func (s *Stream) pop() qitem {
	it := s.q[0]
	s.q[0] = qitem{}
	s.q = s.q[1:]
	if it.ctl != nil {
		s.nctl--
		if it.resume {
			s.ngap--
		}
	}
	return it
}

// endJob drops jobs[0] once its outcome is decided. Under h.mu.
func (s *Stream) endJob() {
	s.jobs[0] = nil
	s.jobs = s.jobs[1:]
	s.pruneSent()
}
