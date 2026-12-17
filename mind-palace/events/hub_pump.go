package events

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
		// The queue has drained: report what it dropped now, without
		// waiting for the next event to be queued.
		if s.lagging {
			g := gapData{Reason: GapOverflow, Epoch: h.epoch, FirstSeq: s.lagFirst, LastSeq: s.lagLast}
			s.lagging = false
			h.mu.Unlock()
			if !s.send(h.build(control{typ: TypeStreamGap, data: g})) {
				return
			}
			continue
		}
		// Idle: nothing queued, dropped or being sent, so every event up to
		// the hub's seq is delivered.
		s.pos = h.seq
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
		s.endJob()
		h.mu.Unlock()
		return true
	}
	if j.next <= j.end && j.next <= h.ring.evicted {
		// The ring turned over under this replay: what is left is lost.
		g := gapData{Reason: GapTooOld, Epoch: h.epoch, OldestSeq: h.ring.evicted + 1}
		s.endJob()
		h.mu.Unlock()
		return s.send(h.build(control{typ: TypeStreamGap, subject: j.st.id, data: g}))
	}
	// Copy one batch of entries under the lock, then look for the next one
	// the selector takes outside it: entries never change, and the
	// selector copy only narrows later (Revoke), so skipping is final.
	var batch []*entry
	if j.next <= j.end {
		batch = h.ring.read(j.next, min(j.end, j.next+replayBatch-1), s.batch[:0])
	}
	sel := j.st.sel
	h.mu.Unlock()
	idx := 0
	for idx < len(batch) && !s.takes(sel, batch[idx]) {
		idx++
	}
	var cand *entry
	if idx < len(batch) {
		cand = batch[idx]
	}
	var last int64
	if len(batch) > 0 {
		last = batch[len(batch)-1].ev.Seq
	}
	clear(batch) // hold no entry between steps
	s.batch = batch[:0]

	h.mu.Lock()
	if s.closed {
		h.mu.Unlock()
		return false
	}
	if j.st.removed {
		h.mu.Unlock()
		return true // dropped on the next step
	}
	switch {
	case cand != nil:
		j.next = cand.ev.Seq
		if j.next <= h.ring.evicted {
			// Evicted while scanning: its sent mark may be pruned, so do
			// not send it; the next step ends the job with too_old.
			h.mu.Unlock()
			return true
		}
	case len(batch) > 0:
		j.next = last + 1
	}
	// Merge the live queue in seq order: what it holds up to the candidate,
	// up to what is decided, or up to the replay's end goes first.
	limit := j.end
	if cand != nil {
		limit = cand.ev.Seq
	} else if j.next <= j.end {
		limit = j.next - 1
	}
	if len(s.q) > 0 && s.q[0].seq <= limit {
		it := s.pop()
		h.mu.Unlock()
		return s.deliver(it)
	}
	if cand == nil {
		if j.next <= j.end {
			h.mu.Unlock()
			return true // the next batch
		}
		s.endJob()
		h.mu.Unlock()
		return s.send(h.build(control{typ: TypeStreamResumed, subject: j.st.id, data: resumedData{From: j.since, To: j.end}}))
	}
	seq := cand.ev.Seq
	j.next = seq + 1
	// Recheck under the lock: the stream may have queued it, or Revoke may
	// have narrowed the selector since the scan.
	if s.sent.contains(seq) || !s.takes(j.st.sel, cand) {
		h.mu.Unlock()
		return true
	}
	s.sent.add(seq)
	s.flight = seq
	ev := cand.ev
	h.mu.Unlock()
	ok := s.send(ev)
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
