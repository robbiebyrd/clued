package events

import "sort"

// entry is one published event as the ring keeps it. It is never changed
// after Publish stores it, so pumps read it without the hub's lock.
type entry struct {
	ev CloudEvent // stamped, Route included
	// size counts against the ring's byte cap: the event's marshalled length
	// plus room for the stamps (see Publish).
	size int64
	// highVolume is the catalogue flag of ev.Type, looked up once.
	highVolume bool
}

// ring is the replay buffer: the most recent events, capped by count and
// by bytes, oldest first. Every stamped event is pushed, so the ring holds
// the contiguous seqs evicted+1 … the hub's seq.
type ring struct {
	buf      []*entry
	head, n  int
	bytes    int64
	maxBytes int64
	// evicted is the highest seq evicted (0 when none): a resume from a seq
	// below it has lost events.
	evicted int64
}

func newRing(maxEvents int, maxBytes int64) *ring {
	return &ring{buf: make([]*entry, maxEvents), maxBytes: maxBytes}
}

func (r *ring) at(i int) *entry { return r.buf[(r.head+i)%len(r.buf)] }

// push appends e, then evicts the oldest by count, then by bytes; an event
// larger than the whole byte cap evicts everything, itself included.
func (r *ring) push(e *entry) {
	if r.n == len(r.buf) {
		r.evictOldest()
	}
	r.buf[(r.head+r.n)%len(r.buf)] = e
	r.n++
	r.bytes += e.size
	for r.n > 0 && r.bytes > r.maxBytes {
		r.evictOldest()
	}
}

func (r *ring) evictOldest() {
	e := r.buf[r.head]
	r.buf[r.head] = nil
	r.head = (r.head + 1) % len(r.buf)
	r.n--
	r.bytes -= e.size
	r.evicted = e.ev.Seq
}

// read appends to buf the entries with seqs from … to, oldest first (a
// binary search finds from); it is how a replay takes one batch.
func (r *ring) read(from, to int64, buf []*entry) []*entry {
	i := sort.Search(r.n, func(i int) bool { return r.at(i).ev.Seq >= from })
	for ; i < r.n; i++ {
		e := r.at(i)
		if e.ev.Seq > to {
			break
		}
		buf = append(buf, e)
	}
	return buf
}

// seqSet is a set of seqs kept as sorted, disjoint, non-adjacent spans.
type seqSet struct{ spans []span }

type span struct{ lo, hi int64 }

// first returns the index of the first span that ends at or after x-1.
func (s *seqSet) first(x int64) int {
	return sort.Search(len(s.spans), func(i int) bool { return s.spans[i].hi+1 >= x })
}

func (s *seqSet) add(x int64) {
	n := len(s.spans)
	if n == 0 || s.spans[n-1].hi+1 < x {
		s.spans = append(s.spans, span{x, x})
		return
	}
	i := s.first(x)
	sp := &s.spans[i]
	switch {
	case sp.lo <= x && x <= sp.hi:
	case sp.hi+1 == x:
		sp.hi = x
		if i+1 < n && s.spans[i+1].lo == x+1 {
			sp.hi = s.spans[i+1].hi
			s.spans = append(s.spans[:i+1], s.spans[i+2:]...)
		}
	case sp.lo == x+1:
		sp.lo = x
	default:
		s.spans = append(s.spans, span{})
		copy(s.spans[i+1:], s.spans[i:])
		s.spans[i] = span{x, x}
	}
}

func (s *seqSet) contains(x int64) bool {
	i := sort.Search(len(s.spans), func(i int) bool { return s.spans[i].hi >= x })
	return i < len(s.spans) && s.spans[i].lo <= x
}

// pruneBelow forgets every seq below x.
func (s *seqSet) pruneBelow(x int64) {
	i := 0
	for i < len(s.spans) && s.spans[i].hi < x {
		i++
	}
	s.spans = s.spans[i:]
	if len(s.spans) > 0 && s.spans[0].lo < x {
		s.spans[0].lo = x
	}
}
