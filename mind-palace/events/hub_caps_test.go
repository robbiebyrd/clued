package events

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"testing"
	"time"
)

// waitFlight waits (under the guard) until the pump is sending the replayed
// event seq, so a test can act while the replay is stalled on it.
func waitFlight(t *testing.T, s *Stream, seq int64) {
	t.Helper()
	deadline := time.Now().Add(guard)
	for {
		s.h.mu.Lock()
		f := s.flight
		s.h.mu.Unlock()
		if f == seq {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the pump never sent replayed seq %d (flight %d)", seq, f)
		}
		runtime.Gosched()
	}
}

func sentSpans(s *Stream) []span {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	return append([]span(nil), s.sent.spans...)
}

// A replay stalled behind its reader while the ring turns over ends with
// stream.gap too_old (no resumed), and holds no ring entry meanwhile.
func TestStalledReplayTurnedOverEndsTooOld(t *testing.T) {
	h := newTestHub(t, HubOptions{RingEvents: 10})
	publishN(t, h, typSession, routeA, 10)
	s := subscribe(t, h, viewerA)
	id := add(t, s, Selector{Topics: []string{"session"}}, since("ep", 0))
	waitFlight(t, s, 1)
	publishN(t, h, typSession, routeA, 30) // ring now 31..40

	expectSeqs(t, s, 1)
	g := expectControl(t, s, TypeStreamGap, map[string]any{"reason": "too_old", "oldest_seq": 31, "epoch": "ep"})
	if g.Subject != id {
		t.Errorf("gap subject %q, want %q", g.Subject, id)
	}
	// The live events published during the replay were queued for it.
	for seq := int64(11); seq <= 40; seq++ {
		expectSeqs(t, s, seq)
	}
	sentinel(t, h, s, routeA)
	// The pump's batch buffer keeps no entry (the reads above order this
	// check after every pump write to it).
	for i, e := range s.batch[:cap(s.batch)] {
		if e != nil {
			t.Errorf("batch slot %d still holds seq %d", i, e.ev.Seq)
		}
	}
	s.h.mu.Lock()
	jobs := len(s.jobs)
	s.h.mu.Unlock()
	if jobs != 0 {
		t.Errorf("%d jobs left", jobs)
	}
}

func TestReplayInBatches(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	// Matches only every 100th event, so most batches are skipped whole.
	for i := range 1000 {
		subject := ""
		if i%100 == 99 {
			subject = "hit"
		}
		h.Publish(event(t, typSession, routeA, subject))
	}
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}, Subjects: []string{"hit"}}, since("ep", 50))
	expectSeqs(t, s, 100, 200, 300, 400, 500, 600, 700, 800, 900, 1000)
	expectControl(t, s, TypeStreamResumed, map[string]any{"from": 50, "to": 1000})
}

func TestTooManyResumes(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	publishN(t, h, typSession, routeA, 3)
	s := subscribe(t, h, viewerA)
	sel := Selector{Topics: []string{"session"}}
	var ids []string
	for range MaxPendingResumes {
		ids = append(ids, add(t, s, sel, since("ep", 0)))
	}
	waitFlight(t, s, 1) // the first replay is stalled, none has ended
	if _, err := s.Add(sel, since("ep", 0)); !errors.Is(err, ErrTooManyResumes) {
		t.Fatalf("9th resume: err = %v", err)
	}
	if _, err := s.Add(sel, since("old", 0)); !errors.Is(err, ErrTooManyResumes) {
		t.Fatalf("9th resume with a gap: err = %v", err)
	}
	add(t, s, sel, nil) // a live selector is not a resume
	// Removing a waiting resume, or the running one, frees a place.
	s.Remove(ids[3])
	ids[3] = add(t, s, sel, since("ep", 0))
	if _, err := s.Add(sel, since("ep", 0)); !errors.Is(err, ErrTooManyResumes) {
		t.Fatalf("after refill: err = %v", err)
	}
	s.Remove(ids[0])
	add(t, s, sel, since("ep", 0))
}

// Revokes the reader does not read fill the control cap, then the stream
// ends instead of growing.
func TestControlCap(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := h.Subscribe(Viewer{Account: "a"})
	t.Cleanup(s.Close)
	shared := map[string]string{}
	for i := range 3 * MaxPendingControl {
		shared[fmt.Sprintf("p%d", i)] = "n"
	}
	add(t, s, Selector{Topics: []string{"session"}, Scope: ScopeAccount, Shared: shared}, nil)
	for i := range 3 * MaxPendingControl {
		s.Revoke(fmt.Sprintf("p%d", i))
	}
	got := 0
	deadline := time.After(guard)
	for done := false; !done; {
		select {
		case e, ok := <-s.C:
			if !ok {
				done = true
				break
			}
			if e.Type != TypeStreamRevoked {
				t.Fatalf("got %s", e.Type)
			}
			got++
		case <-deadline:
			t.Fatal("the stream did not end")
		}
	}
	// At most the cap queued plus the one the pump held when it filled.
	if got > MaxPendingControl+1 {
		t.Errorf("%d revoked events delivered", got)
	}
	if h.Stats().Streams != 0 {
		t.Error("the overrun stream is still registered")
	}
	if _, err := s.Add(Selector{Topics: []string{"session"}}, nil); !errors.Is(err, ErrStreamClosed) {
		t.Errorf("Add after overrun: %v", err)
	}
}

// The overflow gap is sent once the queue drains, with nothing published
// after the drops.
func TestOverflowGapAfterDrain(t *testing.T) {
	h := newTestHub(t, HubOptions{QueueLen: 2})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, nil)
	publishN(t, h, typSession, routeA, 5)
	expectSeqs(t, s, 1, 2)
	expectControl(t, s, TypeStreamGap, map[string]any{"reason": "overflow", "first_seq": 3, "last_seq": 5, "epoch": "ep"})
	publishN(t, h, typSession, routeA, 1)
	expectSeqs(t, s, 6) // one gap only
}

// sent is pruned below min(ring.evicted+1, the pending jobs' next seq), and
// no lower.
func TestSentPruneBound(t *testing.T) {
	h := newTestHub(t, HubOptions{RingEvents: 8, QueueLen: 1000})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, nil)
	publishN(t, h, typSession, routeA, 20) // ring 13..20
	for seq := int64(1); seq <= 20; seq++ {
		expectSeqs(t, s, seq)
	}
	if sp := sentSpans(s); len(sp) != 1 || sp[0] != (span{13, 20}) {
		t.Fatalf("sent after 20 = %v, want [{13 20}]", sp)
	}

	// A replay stalled on 21 bounds the pruning at its next seq, 22.
	publishN(t, h, typPlan, routeA, 4) // 21..24, ring 17..24
	add(t, s, Selector{Topics: []string{"plan"}}, since("ep", 20))
	waitFlight(t, s, 21)
	publishN(t, h, typSession, routeA, 20) // 25..44, ring 37..44
	sp := sentSpans(s)
	if len(sp) == 0 || sp[0].lo < 22 {
		t.Errorf("sent below the job's next seq: %v", sp)
	}
	s.h.mu.Lock()
	held := s.sent.contains(25) // below the ring, above the job's bound
	s.h.mu.Unlock()
	if !held {
		t.Errorf("sent pruned past the pending job's next seq: %v", sp)
	}

	// The job ends too_old; then the ring alone bounds sent.
	expectSeqs(t, s, 21)
	expectControl(t, s, TypeStreamGap, map[string]any{"reason": "too_old", "oldest_seq": 37})
	for seq := int64(25); seq <= 44; seq++ {
		expectSeqs(t, s, seq)
	}
	if sp := sentSpans(s); len(sp) == 0 || sp[0].lo < 37 {
		t.Errorf("sent after the job = %v, want nothing below 37", sp)
	}
}

func TestSeqSet(t *testing.T) {
	var s seqSet
	for _, x := range []int64{5, 7, 6, 1, 3, 2, 10, 9, 20, 6} {
		s.add(x)
	}
	if want := []span{{1, 3}, {5, 7}, {9, 10}, {20, 20}}; fmt.Sprint(s.spans) != fmt.Sprint(want) {
		t.Fatalf("spans = %v, want %v", s.spans, want)
	}
	for x, want := range map[int64]bool{0: false, 1: true, 4: false, 6: true, 8: false, 10: true, 20: true, 21: false} {
		if s.contains(x) != want {
			t.Errorf("contains(%d) = %v", x, !want)
		}
	}
	s.pruneBelow(6)
	if want := []span{{6, 7}, {9, 10}, {20, 20}}; fmt.Sprint(s.spans) != fmt.Sprint(want) {
		t.Errorf("after prune = %v", s.spans)
	}
	s.add(8)
	if want := []span{{6, 10}, {20, 20}}; fmt.Sprint(s.spans) != fmt.Sprint(want) {
		t.Errorf("after merge = %v", s.spans)
	}
}

// Every control event the hub emits validates against its schema.
func TestControlEventsValidate(t *testing.T) {
	var ctl []CloudEvent
	collect := func(s *Stream, n int) {
		for range n {
			e := recv(t, s)
			if e.Topic == TopicStream {
				ctl = append(ctl, e)
			}
		}
	}

	h := newTestHub(t, HubOptions{QueueLen: 1, RingEvents: 5})
	publishN(t, h, typSession, routeA, 10)
	for _, p := range []*Position{since("ep", 2), since("old", 2), since("ep", 99), since("ep", 7)} {
		s := subscribe(t, h, viewerA)
		add(t, s, Selector{Topics: []string{"session"}}, p)
		n := 1
		if p.Seq == 7 {
			n = 4 // 8, 9, 10, resumed
		}
		collect(s, n)
	}
	over := subscribe(t, h, viewerA)
	add(t, over, Selector{Topics: []string{"session"}}, nil)
	publishN(t, h, typSession, routeA, 3)
	collect(over, 2) // the first event, then the overflow gap

	// A replay turned over under its reader.
	turned := subscribe(t, h, viewerA)
	add(t, turned, Selector{Topics: []string{"session"}}, since("ep", 9))
	waitFlight(t, turned, 10)
	publishN(t, h, typSession, routeA, 10)
	collect(turned, 2)

	shared := subscribe(t, h, Viewer{Account: "a"})
	add(t, shared, Selector{Topics: []string{"session"}, Scope: ScopeAccount, Shared: map[string]string{"p1": "n1"}}, nil)
	shared.Revoke("p1")
	collect(shared, 1)

	kinds := map[string]bool{}
	for _, e := range ctl {
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if err := ValidateEvent(raw); err != nil {
			t.Errorf("%s: %v\n%s", e.Type, err, raw)
		}
		d := dataOf(t, e)
		kinds[Short(e.Type)+":"+fmt.Sprint(d["reason"])] = true
	}
	for _, k := range []string{
		"stream.gap:too_old", "stream.gap:restart", "stream.gap:invalid", "stream.gap:overflow",
		"stream.resumed:<nil>", "stream.revoked:<nil>",
	} {
		if !kinds[k] {
			t.Errorf("no %s among %v", k, kinds)
		}
	}
}

func TestStreamSharedIsLiveCopy(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	if got := s.Shared(); len(got) != 0 {
		t.Fatalf("no selector: %v", got)
	}
	id1 := add(t, s, Selector{Topics: []string{"story"}, Scope: ScopeAccount, Shared: map[string]string{"x": "n1", "y": "n2"}}, nil)
	add(t, s, Selector{Topics: []string{"story"}}, nil) // no Shared: left out
	got := s.Shared()
	if len(got) != 1 || got[id1]["x"] != "n1" || got[id1]["y"] != "n2" {
		t.Fatalf("Shared = %v", got)
	}
	got[id1]["x"] = "tampered"
	if s.Shared()[id1]["x"] != "n1" {
		t.Error("Shared returned the hub's own map")
	}
	s.Revoke("x")
	if live := s.Shared(); len(live[id1]) != 1 || live[id1]["y"] != "n2" {
		t.Errorf("after Revoke: %v", live)
	}
}
