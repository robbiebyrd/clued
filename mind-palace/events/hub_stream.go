package events

import (
	"errors"
	"maps"
	"strconv"
)

// ErrStreamClosed is returned by Stream.Add after Close.
var ErrStreamClosed = errors.New("events: stream closed")

// Stream is one consumer of a hub: a set of selectors and one channel.
//
// Publish offers each event once per stream (the union of its selectors) to
// a bounded live queue and never waits; when the queue is full the event is
// dropped for this stream and the next event queued is preceded by a
// stream.gap (reason overflow). One pump goroutine per stream feeds C: it
// replays resumed selectors from the ring, in Add order, merging the live
// queue in seq order, then serves the live queue. An event is sent at most
// once per stream: a replay skips every seq the stream already queued or
// replayed.
type Stream struct {
	// C delivers events and control events; it is closed after Close.
	C <-chan CloudEvent

	h      *hub
	v      Viewer
	out    chan CloudEvent
	wake   chan struct{} // capacity 1: the pump has work
	done   chan struct{} // closed by Close
	exited chan struct{} // closed when the pump returns

	// Guarded by h.mu.
	closed            bool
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
	// seq is e's seq, or the hub's seq when ctl was queued; the replay
	// merges the queue in by it.
	seq int64
}

// job is a pending replay: the ring entries after since, up to end (the
// hub's seq at Add), for one selector.
type job struct {
	st         *selState
	since, end int64
	entries    []*entry
	next       int   // first entry not decided yet
	through    int64 // seq of the last entry decided (since before any)
}

// Add adds a selector and returns its id. With since, the ring's events
// after it that the selector sees are replayed first, then stream.resumed
// {from, to} is sent and the selector continues live with nothing lost or
// repeated; events published meanwhile wait in the live queue. A position
// the ring cannot serve yields stream.gap (restart, too_old or invalid)
// and the selector is live from now. Add never waits for the pump.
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
		}})
		return id, nil
	}
	s.jobs = append(s.jobs, &job{
		st: st, since: since.Seq, end: h.seq, through: since.Seq,
		entries: h.ring.after(since.Seq),
	})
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
	s.poke()
	return true
}

// Revoke drops a shared project from every selector's Shared and, when any
// selector had it, sends stream.revoked {project}; no shared event of that
// project is sent after it.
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
	if changed {
		s.pushControl(control{typ: TypeStreamRevoked, subject: project, data: revokedData{Project: project}})
	}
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
			lo = min(lo, j.through)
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
	h := s.h
	h.mu.Lock()
	if !s.closed {
		s.closed = true
		delete(h.streams, s)
		close(s.done)
	}
	h.mu.Unlock()
	<-s.exited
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

// pruneSent forgets the sent seqs no replay can reach any more: below the
// ring, and only while no replay is pending (a job holds older entries).
// Under h.mu.
func (s *Stream) pruneSent() {
	if len(s.jobs) == 0 {
		s.sent.pruneBelow(s.h.ring.evicted + 1)
	}
}

// pushControl queues a control event; it does not count against the
// queue's cap. Under h.mu.
func (s *Stream) pushControl(c control) {
	s.q = append(s.q, qitem{ctl: &c, seq: s.h.seq})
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
	return it
}

// send hands e to the reader, or gives up when the stream closes.
func (s *Stream) send(e CloudEvent) bool {
	select {
	case s.out <- e:
		return true
	case <-s.done:
		return false
	}
}

// pump is the stream's one goroutine feeding C. It holds h.mu only to
// decide what to send next, never while sending.
func (s *Stream) pump() {
	defer close(s.exited)
	defer close(s.out)
	h := s.h
	for {
		h.mu.Lock()
		if s.closed {
			h.mu.Unlock()
			return
		}
		if len(s.jobs) > 0 {
			if !s.replayStep() {
				return
			}
			continue
		}
		if len(s.q) > 0 {
			it := s.pop()
			h.mu.Unlock()
			if !s.deliver(it) {
				return
			}
			continue
		}
		// Idle: the queue is empty and nothing is being sent, so every
		// event up to the hub's seq is delivered, unless some were dropped
		// and their gap is not sent yet.
		if !s.lagging {
			s.pos = h.seq
		} else {
			s.pos = max(s.pos, s.lagFirst-1)
		}
		h.mu.Unlock()
		select {
		case <-s.wake:
		case <-s.done:
			return
		}
	}
}

// replayStep advances jobs[0] by one send (or ends it). Called with h.mu
// held; returns with it released, false when the stream closed.
func (s *Stream) replayStep() bool {
	h := s.h
	j := s.jobs[0]
	if j.st.removed {
		s.jobs = s.jobs[1:]
		s.pruneSent()
		h.mu.Unlock()
		return true
	}
	// Find the next entry the selector takes, outside the lock: entries
	// never change, and the selector copy only narrows later (Revoke), so
	// skipping on this copy is final.
	sel, start := j.st.sel, j.next
	h.mu.Unlock()
	idx := start
	for idx < len(j.entries) && !s.takes(sel, j.entries[idx]) {
		idx++
	}
	h.mu.Lock()
	if s.closed {
		h.mu.Unlock()
		return false
	}
	if j.st.removed {
		h.mu.Unlock()
		return true // popped on the next step
	}
	if idx > start {
		j.next = idx
		j.through = j.entries[idx-1].ev.Seq
	}
	// Merge the live queue in seq order: what it holds up to the candidate
	// (or up to the replay's end) goes first.
	limit := j.end
	if idx < len(j.entries) {
		limit = j.entries[idx].ev.Seq
	}
	if len(s.q) > 0 && s.q[0].seq <= limit {
		it := s.pop()
		h.mu.Unlock()
		return s.deliver(it)
	}
	if idx == len(j.entries) {
		s.jobs = s.jobs[1:]
		s.pruneSent()
		h.mu.Unlock()
		return s.send(h.build(control{typ: TypeStreamResumed, subject: j.st.id, data: resumedData{From: j.since, To: j.end}}))
	}
	en := j.entries[idx]
	seq := en.ev.Seq
	j.next = idx + 1
	j.through = seq
	// Recheck under the lock: the stream may have queued it, or Revoke may
	// have narrowed the selector since the scan.
	if s.sent.contains(seq) || !s.takes(j.st.sel, en) {
		h.mu.Unlock()
		return true
	}
	s.sent.add(seq)
	s.flight = seq
	h.mu.Unlock()
	ok := s.send(en.ev)
	h.mu.Lock()
	s.flight = 0
	h.mu.Unlock()
	if ok {
		h.delivered.Add(1)
		h.replayed.Add(1)
	}
	return ok
}

// deliver sends a queue item: the overflow gap first, then the event or
// the control event. Called without h.mu.
func (s *Stream) deliver(it qitem) bool {
	h := s.h
	if it.gap != nil {
		g := gapData{Reason: GapOverflow, Epoch: h.epoch, FirstSeq: it.gap.lo, LastSeq: it.gap.hi}
		if !s.send(h.build(control{typ: TypeStreamGap, data: g})) {
			return false
		}
	}
	if it.ctl != nil {
		return s.send(h.build(*it.ctl))
	}
	ok := s.send(it.e.ev)
	h.mu.Lock()
	s.n--
	if ok {
		s.pos = max(s.pos, it.seq)
	}
	h.mu.Unlock()
	if ok {
		h.delivered.Add(1)
	}
	return ok
}
