package events

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Defaults of HubOptions.
const (
	DefaultRingEvents = 10000
	DefaultRingBytes  = 32 << 20
	DefaultQueueLen   = 256
	// DefaultStreamsPerAccount caps the streams Open grants one account.
	DefaultStreamsPerAccount = 64
)

// ErrTooManyStreams is returned by Open when the viewer's account already
// holds HubOptions.StreamsPerAccount open streams.
var ErrTooManyStreams = errors.New("events: too many open event streams for this account; close one first")

// Publisher takes stamped-later CloudEvents (from Build). Publish never
// blocks and returns nothing a writer can fail on; an event is refused
// (counted in Stats.Refused) when it has neither an account nor a namespace
// on a multi-tenant hub, or does not encode.
type Publisher interface {
	Publish(e CloudEvent)
}

// Hub stamps events with one sequence per process, keeps the recent ones
// in a bounded ring and fans them out to streams.
type Hub interface {
	Publisher
	// Subscribe opens a stream for a viewer; the caller must Close it.
	// It is not capped: for in-process consumers.
	Subscribe(v Viewer) *Stream
	// Open is Subscribe for a client's stream (the transports' WebSocket,
	// SSE and MCP watch): ErrTooManyStreams when the viewer's account
	// already holds HubOptions.StreamsPerAccount streams opened by Open.
	// A viewer without an account is not capped.
	Open(v Viewer) (*Stream, error)
	// Epoch is the random ID of this hub's sequence.
	Epoch() string
	// SingleTenant reports whether events without an account or namespace
	// are accepted (only `mind-palace serve`).
	SingleTenant() bool
	Stats() Stats
}

// HubOptions configures NewHub; a zero or negative value takes its default.
type HubOptions struct {
	// RingEvents and RingBytes cap the replay ring (10 000, 32 MiB).
	RingEvents int
	RingBytes  int64
	// QueueLen caps each stream's live queue (256).
	QueueLen int
	// StreamsPerAccount caps the streams Open grants one account at once
	// (DefaultStreamsPerAccount), so one account cannot hold every stream
	// of a shared hub.
	StreamsPerAccount int
	// Now stamps control events (time.Now).
	Now func() time.Time
	// Epoch overrides the random epoch (tests).
	Epoch string
	// SingleTenant accepts events routed with neither account nor namespace.
	SingleTenant bool
}

// Stats are the hub's counters. Delivered counts events sent on a stream's
// channel (replayed ones included), Replayed those of them that came from
// the ring, Dropped those a full queue refused; control events are not
// counted. The servers' /health reports them as "events".
type Stats struct {
	Published  uint64 `json:"published"`
	Delivered  uint64 `json:"delivered"`
	Dropped    uint64 `json:"dropped"`
	Replayed   uint64 `json:"replayed"`
	Refused    uint64 `json:"refused"`
	RingEvents int    `json:"ring_events"`
	RingBytes  int64  `json:"ring_bytes"`
	Streams    int    `json:"streams"`
}

// NewHub returns the in-process hub.
func NewHub(o HubOptions) Hub {
	if o.RingEvents <= 0 {
		o.RingEvents = DefaultRingEvents
	}
	if o.RingBytes <= 0 {
		o.RingBytes = DefaultRingBytes
	}
	if o.QueueLen <= 0 {
		o.QueueLen = DefaultQueueLen
	}
	if o.StreamsPerAccount <= 0 {
		o.StreamsPerAccount = DefaultStreamsPerAccount
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Epoch == "" {
		var b [4]byte
		_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
		o.Epoch = hex.EncodeToString(b[:])
	}
	h := &hub{
		epoch:    o.Epoch,
		single:   o.SingleTenant,
		qlen:     o.QueueLen,
		perAcct:  o.StreamsPerAccount,
		accounts: map[string]int{},
		now:      o.Now,
		ring:     newRing(o.RingEvents, o.RingBytes),
		streams:  map[*Stream]struct{}{},
		stampLen: int64(2*len(o.Epoch) + 1 + 2*20),
	}
	return h
}

// hub is the in-process Hub. mu guards seq, the ring, the stream set and
// every stream's queue, selectors and replay jobs; nothing slow runs under
// it (no channel send that can block, no JSON encoding).
type hub struct {
	epoch  string
	single bool
	qlen   int
	now    func() time.Time
	// perAcct caps the streams Open grants one account.
	perAcct int
	// stampLen is the most the stamps (id, cluedseq, cluedepoch) add to an
	// event's encoded length: the epoch twice, the "-" and two int64s.
	stampLen int64

	mu      sync.Mutex
	seq     int64
	ring    *ring
	streams map[*Stream]struct{}
	// accounts counts the open streams Open granted, per account.
	accounts map[string]int

	ctl                                              atomic.Uint64
	published, delivered, dropped, replayed, refused atomic.Uint64
}

func (h *hub) Epoch() string      { return h.epoch }
func (h *hub) SingleTenant() bool { return h.single }

func (h *hub) Stats() Stats {
	h.mu.Lock()
	defer h.mu.Unlock()
	return Stats{
		Published:  h.published.Load(),
		Delivered:  h.delivered.Load(),
		Dropped:    h.dropped.Load(),
		Replayed:   h.replayed.Load(),
		Refused:    h.refused.Load(),
		RingEvents: h.ring.n,
		RingBytes:  h.ring.bytes,
		Streams:    len(h.streams),
	}
}

// Publish stamps e (Seq, Epoch, ID "<epoch>-<seq>"), keeps it in the ring
// and offers it to every stream with a selector that sees and matches it.
// The hub keeps e: the caller must not change e.Data afterwards.
func (h *hub) Publish(e CloudEvent) {
	if !h.single && e.Route.Account == "" && e.Route.Namespace == "" {
		h.refused.Add(1)
		return
	}
	// Size for the byte cap: the encoded event before stamping plus the
	// most the stamps can add, so encoding stays outside the lock.
	raw, err := json.Marshal(e)
	if err != nil {
		h.refused.Add(1)
		return
	}
	ti, _ := Lookup(e.Type)
	en := &entry{size: int64(len(raw)) + h.stampLen, highVolume: ti.HighVolume}

	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	e.Seq = h.seq
	e.Epoch = h.epoch
	e.ID = h.epoch + "-" + strconv.FormatInt(h.seq, 10)
	en.ev = e
	h.ring.push(en)
	h.published.Add(1)
	for s := range h.streams {
		s.offer(en)
	}
}

// Subscribe opens a stream with no selectors; Stream.Add adds them.
func (h *hub) Subscribe(v Viewer) *Stream {
	s, _ := h.open(v, false)
	return s
}

// Open is Subscribe within the account's cap.
func (h *hub) Open(v Viewer) (*Stream, error) {
	return h.open(v, v.Account != "")
}

func (h *hub) open(v Viewer, capped bool) (*Stream, error) {
	out := make(chan CloudEvent)
	s := &Stream{
		C:      out,
		h:      h,
		v:      v,
		out:    out,
		wake:   make(chan struct{}, 1),
		done:   make(chan struct{}),
		exited: make(chan struct{}),
		sels:   map[string]*selState{},
	}
	h.mu.Lock()
	if capped {
		if h.accounts[v.Account] >= h.perAcct {
			h.mu.Unlock()
			return nil, ErrTooManyStreams
		}
		h.accounts[v.Account]++
		s.counted = true
	}
	s.pos = h.seq
	h.streams[s] = struct{}{}
	h.mu.Unlock()
	go s.pump()
	return s, nil
}

// check validates a resume position under h.mu: "" when the ring still
// holds every event after it, otherwise the gap reason.
func (h *hub) check(p Position) string {
	switch {
	case p.Epoch != h.epoch:
		return GapRestart
	case p.Seq < 0 || p.Seq > h.seq:
		return GapInvalid
	case p.Seq < h.ring.evicted:
		return GapTooOld
	}
	return ""
}
