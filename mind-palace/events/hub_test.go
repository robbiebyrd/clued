package events

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// guard bounds every wait in these tests; it is a deadlock guard, never an
// assertion about how long something takes.
const guard = 10 * time.Second

const (
	typSession = "cloud.clued.session.started"
	typPlan    = "cloud.clued.plan.created"
	typStory   = "cloud.clued.story.created"
)

var (
	viewerA = Viewer{Account: "a", Project: "p1", Namespace: "n1"}
	routeA  = Route{Account: "a", Project: "p1"}
)

func newTestHub(t *testing.T, o HubOptions) Hub {
	t.Helper()
	if o.Epoch == "" {
		o.Epoch = "ep"
	}
	return NewHub(o)
}

func subscribe(t *testing.T, h Hub, v Viewer) *Stream {
	t.Helper()
	s := h.Subscribe(v)
	t.Cleanup(s.Close)
	return s
}

func add(t *testing.T, s *Stream, sel Selector, since *Position) string {
	t.Helper()
	id, err := s.Add(sel, since)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	return id
}

func event(t *testing.T, typ string, r Route, subject string) CloudEvent {
	t.Helper()
	e, err := Build(Spec{Type: typ, Route: r, Subject: subject, At: time.Unix(0, 0), Data: map[string]any{"x": 1}})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return e
}

func publishN(t *testing.T, h Hub, typ string, r Route, n int) {
	t.Helper()
	for range n {
		h.Publish(event(t, typ, r, ""))
	}
}

func recv(t *testing.T, s *Stream) CloudEvent {
	t.Helper()
	select {
	case e, ok := <-s.C:
		if !ok {
			t.Fatal("stream closed")
		}
		return e
	case <-time.After(guard):
		t.Fatal("no event within the guard")
	}
	return CloudEvent{}
}

func dataOf(t *testing.T, e CloudEvent) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(e.Data, &m); err != nil {
		t.Fatalf("data of %s: %v", e.Type, err)
	}
	return m
}

// expectSeqs reads len(want) events and checks they are those seqs.
func expectSeqs(t *testing.T, s *Stream, want ...int64) {
	t.Helper()
	for _, w := range want {
		e := recv(t, s)
		if e.Seq != w {
			t.Fatalf("got %s seq %d, want seq %d", e.Type, e.Seq, w)
		}
	}
}

func expectControl(t *testing.T, s *Stream, typ string, want map[string]any) CloudEvent {
	t.Helper()
	e := recv(t, s)
	if e.Type != typ {
		t.Fatalf("got %s (seq %d), want %s", e.Type, e.Seq, typ)
	}
	if e.Seq != 0 {
		t.Errorf("control event has cluedseq %d", e.Seq)
	}
	got := dataOf(t, e)
	for k, v := range want {
		if fmt.Sprint(got[k]) != fmt.Sprint(v) {
			t.Errorf("%s data[%s] = %v, want %v (data %v)", typ, k, got[k], v, got)
		}
	}
	return e
}

// sentinel publishes an event the stream must receive next; any event that
// should not have been delivered would arrive before it.
func sentinel(t *testing.T, h Hub, s *Stream, r Route) {
	t.Helper()
	e := event(t, typSession, r, "sentinel")
	h.Publish(e)
	got := recv(t, s)
	if got.Subject != "sentinel" {
		t.Fatalf("got %s seq %d subject %q before the sentinel", got.Type, got.Seq, got.Subject)
	}
}

func since(epoch string, seq int64) *Position { return &Position{Epoch: epoch, Seq: seq} }

func TestPublishStampsSeqEpochID(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, nil)
	publishN(t, h, typSession, routeA, 3)
	for i := int64(1); i <= 3; i++ {
		e := recv(t, s)
		if e.Seq != i || e.Epoch != "ep" || e.ID != fmt.Sprintf("ep-%d", i) {
			t.Errorf("event %d: seq %d epoch %q id %q", i, e.Seq, e.Epoch, e.ID)
		}
	}
	if h.Epoch() != "ep" {
		t.Errorf("Epoch = %q", h.Epoch())
	}
	if got := NewHub(HubOptions{}).Epoch(); !regexp.MustCompile(`^[0-9a-f]{8}$`).MatchString(got) {
		t.Errorf("default epoch = %q", got)
	}
	if NewHub(HubOptions{}).Epoch() == NewHub(HubOptions{}).Epoch() {
		t.Error("two hubs chose the same epoch")
	}
}

func TestPublishNeverBlocks(t *testing.T) {
	h := newTestHub(t, HubOptions{QueueLen: 1})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, nil)
	e := event(t, typSession, routeA, "")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 10000 {
			h.Publish(e)
		}
	}()
	select {
	case <-done:
	case <-time.After(guard):
		t.Fatal("Publish blocked on an unread stream")
	}
	st := h.Stats()
	if st.Dropped < 9999 {
		t.Errorf("Dropped = %d, want >= 9999", st.Dropped)
	}
	if st.Published != 10000 {
		t.Errorf("Published = %d", st.Published)
	}
}

func TestUnroutableRefused(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"*"}}, nil)
	h.Publish(event(t, typSession, Route{}, ""))
	sentinel(t, h, s, routeA)
	if st := h.Stats(); st.Refused != 1 || st.Published != 1 {
		t.Errorf("Refused = %d, Published = %d", st.Refused, st.Published)
	}
	if h.SingleTenant() {
		t.Error("SingleTenant on a default hub")
	}

	single := newTestHub(t, HubOptions{SingleTenant: true})
	if !single.SingleTenant() {
		t.Error("SingleTenant false")
	}
	s2 := subscribe(t, single, Viewer{})
	add(t, s2, Selector{Topics: []string{"session"}}, nil)
	single.Publish(event(t, typSession, Route{}, ""))
	if e := recv(t, s2); e.Seq != 1 {
		t.Errorf("seq %d", e.Seq)
	}
	if single.Stats().Refused != 0 {
		t.Error("single-tenant hub refused a shared event")
	}
}

func TestUnencodableRefused(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, nil)
	e := event(t, typSession, routeA, "")
	e.Data = json.RawMessage(`{not json`)
	h.Publish(e)
	h.Publish(event(t, typSession, routeA, ""))
	expectSeqs(t, s, 1)
	if st := h.Stats(); st.Refused != 1 {
		t.Errorf("Refused = %d", st.Refused)
	}
}

func TestResumeLargerThanQueue(t *testing.T) {
	h := newTestHub(t, HubOptions{QueueLen: 8})
	publishN(t, h, typSession, routeA, 1000)
	s := subscribe(t, h, viewerA)
	id := add(t, s, Selector{Topics: []string{"session"}}, since("ep", 0))
	for i := int64(1); i <= 1000; i++ {
		e := recv(t, s)
		if e.Seq != i {
			t.Fatalf("got %s seq %d, want %d", e.Type, e.Seq, i)
		}
	}
	r := expectControl(t, s, TypeStreamResumed, map[string]any{"from": 0, "to": 1000})
	if r.Subject != id {
		t.Errorf("resumed subject %q, want %q", r.Subject, id)
	}
	if st := h.Stats(); st.Replayed != 1000 || st.Delivered != 1000 || st.Dropped != 0 {
		t.Errorf("stats %+v", st)
	}
}

func TestAddDoesNotHoldPublish(t *testing.T) {
	// Room for the live events too, so the replay is not turned over.
	h := newTestHub(t, HubOptions{RingEvents: 10250})
	publishN(t, h, typSession, routeA, 10000)
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, since("ep", 0))
	e := event(t, typSession, routeA, "")

	// The replay is stalled (nobody reads s.C); a publisher still finishes.
	stalled := make(chan struct{})
	go func() {
		defer close(stalled)
		for range 200 {
			h.Publish(e)
		}
	}()
	select {
	case <-stalled:
	case <-time.After(guard):
		t.Fatal("Publish was held behind a stalled replay")
	}

	// Then the replay drains while another publisher runs.
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 50 {
			h.Publish(e)
		}
	})
	for i := int64(1); i <= 10000; i++ {
		if got := recv(t, s); got.Seq != i {
			t.Fatalf("replay: got %s seq %d, want %d", got.Type, got.Seq, i)
		}
	}
	expectControl(t, s, TypeStreamResumed, map[string]any{"from": 0, "to": 10000})
	wg.Wait()
	for i := int64(10001); i <= 10250; i++ {
		if got := recv(t, s); got.Seq != i {
			t.Fatalf("live: got %s seq %d, want %d", got.Type, got.Seq, i)
		}
	}
}

func TestOverflowSendsGap(t *testing.T) {
	h := newTestHub(t, HubOptions{QueueLen: 2})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, nil)
	publishN(t, h, typSession, routeA, 5)
	expectSeqs(t, s, 1, 2)
	publishN(t, h, typSession, routeA, 1)
	g := expectControl(t, s, TypeStreamGap, map[string]any{"reason": "overflow", "first_seq": 3, "last_seq": 5, "epoch": "ep"})
	if g.ID != "ep-c1" || g.Epoch != "ep" {
		t.Errorf("gap id %q epoch %q", g.ID, g.Epoch)
	}
	expectSeqs(t, s, 6)
	if st := h.Stats(); st.Dropped != 3 {
		t.Errorf("Dropped = %d", st.Dropped)
	}
}

func TestResumeReplaysExactly(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	publishN(t, h, typSession, routeA, 10)
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, since("ep", 4))
	expectSeqs(t, s, 5, 6, 7, 8, 9, 10)
	expectControl(t, s, TypeStreamResumed, map[string]any{"from": 4, "to": 10})
	publishN(t, h, typSession, routeA, 1)
	expectSeqs(t, s, 11)
	sentinel(t, h, s, routeA) // nothing duplicated in between
}

func TestResumeAtHeadSendsResumed(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	publishN(t, h, typSession, routeA, 3)
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, since("ep", 3))
	expectControl(t, s, TypeStreamResumed, map[string]any{"from": 3, "to": 3})
	publishN(t, h, typSession, routeA, 1)
	expectSeqs(t, s, 4)
}

func TestResumeTooOld(t *testing.T) {
	h := newTestHub(t, HubOptions{RingEvents: 5})
	publishN(t, h, typSession, routeA, 10)
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, since("ep", 2))
	expectControl(t, s, TypeStreamGap, map[string]any{"reason": "too_old", "oldest_seq": 6, "epoch": "ep"})
	publishN(t, h, typSession, routeA, 1)
	expectSeqs(t, s, 11)

	// The oldest position still fully in the ring resumes.
	s2 := subscribe(t, h, viewerA)
	add(t, s2, Selector{Topics: []string{"session"}}, since("ep", 6))
	expectSeqs(t, s2, 7, 8, 9, 10, 11)
	expectControl(t, s2, TypeStreamResumed, map[string]any{"from": 6, "to": 11})
}

func TestResumeOtherEpoch(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	publishN(t, h, typSession, routeA, 3)
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, since("old", 2))
	expectControl(t, s, TypeStreamGap, map[string]any{"reason": "restart", "epoch": "ep", "oldest_seq": 1})
	publishN(t, h, typSession, routeA, 1)
	expectSeqs(t, s, 4)
}

func TestResumeFutureSeq(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	publishN(t, h, typSession, routeA, 10)
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, since("ep", 99))
	expectControl(t, s, TypeStreamGap, map[string]any{"reason": "invalid", "epoch": "ep"})
	s2 := subscribe(t, h, viewerA)
	add(t, s2, Selector{Topics: []string{"session"}}, since("ep", -1))
	expectControl(t, s2, TypeStreamGap, map[string]any{"reason": "invalid"})
	publishN(t, h, typSession, routeA, 1)
	expectSeqs(t, s, 11)
	expectSeqs(t, s2, 11)
}

func TestRingByteCap(t *testing.T) {
	const capBytes = 4 << 10
	h := newTestHub(t, HubOptions{RingBytes: capBytes})
	for i := range 100 {
		h.Publish(event(t, typSession, routeA, fmt.Sprintf("subject-%03d", i)))
		if st := h.Stats(); st.RingBytes > capBytes {
			t.Fatalf("after %d: RingBytes %d > %d", i+1, st.RingBytes, capBytes)
		}
	}
	st := h.Stats()
	if st.RingEvents == 0 || st.RingEvents >= 100 {
		t.Fatalf("RingEvents = %d", st.RingEvents)
	}
	oldest := int64(100 - st.RingEvents + 1)
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, since("ep", 0))
	expectControl(t, s, TypeStreamGap, map[string]any{"reason": "too_old", "oldest_seq": oldest})

	// One event larger than the whole ring is delivered live but not kept.
	s2 := subscribe(t, h, viewerA)
	add(t, s2, Selector{Topics: []string{"session"}}, nil)
	big := event(t, typSession, routeA, "")
	big.Data = json.RawMessage(`{"b":"` + strings.Repeat("a", capBytes) + `"}`)
	h.Publish(big)
	expectSeqs(t, s2, 101)
	if st := h.Stats(); st.RingEvents != 0 || st.RingBytes != 0 {
		t.Errorf("after an oversized event: %+v", st)
	}
	s3 := subscribe(t, h, viewerA)
	add(t, s3, Selector{Topics: []string{"session"}}, since("ep", 100))
	expectControl(t, s3, TypeStreamGap, map[string]any{"reason": "too_old", "oldest_seq": 102})
}

func TestRingCountCap(t *testing.T) {
	h := newTestHub(t, HubOptions{RingEvents: 3})
	publishN(t, h, typSession, routeA, 7)
	if st := h.Stats(); st.RingEvents != 3 {
		t.Errorf("RingEvents = %d", st.RingEvents)
	}
}

func TestAccountIsolation(t *testing.T) {
	for _, scope := range []string{ScopeProject, ScopeAccount} {
		t.Run(scope, func(t *testing.T) {
			h := newTestHub(t, HubOptions{})
			vb := Viewer{Account: "b", Project: "p1", Namespace: "n1"}
			ra := Route{Account: "a", Namespace: "n1", Project: "p1"}
			h.Publish(event(t, typSession, ra, ""))
			h.Publish(event(t, typSession, Route{Account: "a", Project: "p1"}, ""))
			s := subscribe(t, h, vb)
			sel := Selector{Topics: []string{"*"}, Scope: scope, Projects: []string{"p1"}, Shared: map[string]string{"p1": "n1"}}
			add(t, s, sel, since("ep", 0))
			expectControl(t, s, TypeStreamResumed, map[string]any{"from": 0, "to": 2})
			h.Publish(event(t, typSession, ra, ""))
			h.Publish(event(t, typSession, Route{Account: "a", Project: "p1"}, ""))
			sentinel(t, h, s, Route{Account: "b", Project: "p1"})
		})
	}
}

func TestProjectScope(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	r2 := Route{Account: "a", Project: "p2"}

	proj := subscribe(t, h, viewerA)
	add(t, proj, Selector{Topics: []string{"session"}}, nil)
	acct := subscribe(t, h, viewerA)
	add(t, acct, Selector{Topics: []string{"session"}, Scope: ScopeAccount}, nil)
	narrowed := subscribe(t, h, viewerA)
	add(t, narrowed, Selector{Topics: []string{"session", "story"}, Scope: ScopeAccount, Projects: []string{"p1"}}, nil)

	h.Publish(event(t, typSession, r2, ""))
	h.Publish(event(t, typSession, routeA, ""))
	expectSeqs(t, proj, 2)
	expectSeqs(t, acct, 1, 2)
	expectSeqs(t, narrowed, 2)
}

func TestOwnNamespacedEventInAccountScope(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}, Scope: ScopeAccount}, nil)
	h.Publish(event(t, typSession, Route{Account: "a", Namespace: "n2", Project: "p2"}, ""))
	expectSeqs(t, s, 1)
	// In project scope the namespace must be the viewer's.
	p := subscribe(t, h, viewerA)
	add(t, p, Selector{Topics: []string{"session", "story"}}, nil)
	h.Publish(event(t, typSession, Route{Account: "a", Namespace: "n2", Project: "p2"}, ""))
	sentinel(t, h, p, Route{Account: "a", Namespace: "n1", Project: "p2"})
}

func TestSharedNamespaceEvents(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	shared := Route{Namespace: "n1", Project: "p1"}

	// Project scope: the viewer's namespace decides.
	in := subscribe(t, h, viewerA)
	add(t, in, Selector{Topics: []string{"session", "story"}}, nil)
	out := subscribe(t, h, Viewer{Account: "a", Project: "p1", Namespace: "n9"})
	add(t, out, Selector{Topics: []string{"session", "story"}}, nil)

	// Account scope: the selector's Shared decides, per selector.
	acct := subscribe(t, h, Viewer{Account: "a"})
	add(t, acct, Selector{Topics: []string{"session"}, Scope: ScopeAccount, Projects: []string{"p1"}, Shared: map[string]string{"p1": "n1"}}, nil)
	add(t, acct, Selector{Topics: []string{"story"}, Scope: ScopeAccount, Projects: []string{"p1"}}, nil)

	h.Publish(event(t, typSession, shared, ""))
	h.Publish(event(t, typStory, shared, "shared-story"))
	expectSeqs(t, in, 1, 2)
	sentinel(t, h, out, Route{Account: "a", Project: "p1"})
	expectSeqs(t, acct, 1) // the story selector has no Shared and does not widen
	sentinel(t, h, acct, Route{Account: "a", Project: "p1"})

	// A wrong namespace in Shared does not match.
	wrong := subscribe(t, h, Viewer{Account: "a"})
	add(t, wrong, Selector{Topics: []string{"session", "story"}, Scope: ScopeAccount, Shared: map[string]string{"p1": "n2"}}, nil)
	h.Publish(event(t, typSession, shared, ""))
	sentinel(t, h, wrong, Route{Account: "a", Project: "p1"})
}

// withType adds a catalogue row for the duration of a test (no test in this
// package runs in parallel; every stream is closed before the cleanup).
func withType(t *testing.T, ti TypeInfo) {
	t.Helper()
	if _, dup := catalog[ti.Type]; dup {
		t.Fatalf("%s already registered", ti.Type)
	}
	catalog[ti.Type] = ti
	t.Cleanup(func() { delete(catalog, ti.Type) })
}

func TestStarExcludesHighVolume(t *testing.T) {
	const hv = "cloud.clued.hook.hub_test_only"
	withType(t, TypeInfo{Type: hv, Topic: TopicHook, HighVolume: true})
	h := newTestHub(t, HubOptions{})
	star := subscribe(t, h, viewerA)
	add(t, star, Selector{Topics: []string{"*"}}, nil)
	named := subscribe(t, h, viewerA)
	add(t, named, Selector{Topics: []string{"hook"}}, nil)
	both := subscribe(t, h, viewerA)
	add(t, both, Selector{Topics: []string{"*", "hook"}}, nil)

	h.Publish(event(t, hv, routeA, ""))
	h.Publish(event(t, typSession, routeA, ""))
	expectSeqs(t, star, 2)
	expectSeqs(t, named, 1)
	expectSeqs(t, both, 1, 2)
}

func TestTypeWildcard(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"*"}, Types: []string{"cloud.clued.session.*"}}, nil)
	exact := subscribe(t, h, viewerA)
	add(t, exact, Selector{Topics: []string{"*"}, Types: []string{typPlan}}, nil)
	h.Publish(event(t, typPlan, routeA, ""))
	h.Publish(event(t, typSession, routeA, ""))
	h.Publish(event(t, "cloud.clued.session.deleted", routeA, ""))
	expectSeqs(t, s, 2, 3)
	expectSeqs(t, exact, 1)
}

func TestSubjects(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}, Subjects: []string{"s1", "s3"}}, nil)
	for _, sub := range []string{"s1", "s2", "s3"} {
		h.Publish(event(t, typSession, routeA, sub))
	}
	expectSeqs(t, s, 1, 3)
}

func TestUnionDelivedOnce(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, nil)
	add(t, s, Selector{Topics: []string{"*"}}, nil)
	h.Publish(event(t, typSession, routeA, ""))
	expectSeqs(t, s, 1)
	sentinel(t, h, s, routeA)
}

func TestRemoveSelector(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, nil)
	id := add(t, s, Selector{Topics: []string{"story"}}, nil)
	h.Publish(event(t, typStory, routeA, ""))
	expectSeqs(t, s, 1)
	if !s.Remove(id) {
		t.Fatal("Remove returned false")
	}
	if s.Remove(id) || s.Remove("nope") {
		t.Error("Remove of an unknown id returned true")
	}
	h.Publish(event(t, typStory, routeA, ""))
	sentinel(t, h, s, routeA)
}

func TestAddValidatesAndIDs(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	if _, err := s.Add(Selector{Topics: []string{"nope"}}, nil); err == nil {
		t.Error("Add accepted an invalid selector")
	}
	a := add(t, s, Selector{Topics: []string{"session"}}, nil)
	b := add(t, s, Selector{Topics: []string{"session"}}, nil)
	if a == b || a == "" {
		t.Errorf("ids %q %q", a, b)
	}
	s.Close()
	if _, err := s.Add(Selector{Topics: []string{"session"}}, nil); err == nil {
		t.Error("Add on a closed stream succeeded")
	}
}

func TestAddCopiesSelector(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, Viewer{Account: "a"})
	shared := map[string]string{"p1": "n1"}
	topics := []string{"session"}
	add(t, s, Selector{Topics: topics, Scope: ScopeAccount, Shared: shared}, nil)
	topics[0] = "plan"
	delete(shared, "p1")
	h.Publish(event(t, typSession, Route{Namespace: "n1", Project: "p1"}, ""))
	expectSeqs(t, s, 1)
}

func TestRevoke(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, Viewer{Account: "a"})
	add(t, s, Selector{Topics: []string{"session", "story"}, Scope: ScopeAccount, Projects: []string{"p1", "p2"},
		Shared: map[string]string{"p1": "n1", "p2": "n2"}}, nil)
	h.Publish(event(t, typSession, Route{Namespace: "n1", Project: "p1"}, ""))
	expectSeqs(t, s, 1)
	s.Revoke("p1")
	expectControl(t, s, TypeStreamRevoked, map[string]any{"project": "p1"})
	h.Publish(event(t, typSession, Route{Namespace: "n1", Project: "p1"}, ""))
	h.Publish(event(t, typSession, Route{Namespace: "n2", Project: "p2"}, ""))
	expectSeqs(t, s, 3)
	// Revoking a project no selector shares is a no-op.
	s.Revoke("p1")
	sentinel(t, h, s, Route{Account: "a", Project: "p1"})
}

func TestRevokeStopsReplay(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	for range 3 {
		h.Publish(event(t, typSession, Route{Namespace: "n1", Project: "p1"}, ""))
	}
	s := subscribe(t, h, Viewer{Account: "a"})
	add(t, s, Selector{Topics: []string{"session", "story"}, Scope: ScopeAccount, Projects: []string{"p1"},
		Shared: map[string]string{"p1": "n1"}}, since("ep", 0))
	// The pump may already hold seq 1; nothing of p1 follows the revocation.
	s.Revoke("p1")
	for {
		e := recv(t, s)
		if e.Type == TypeStreamRevoked {
			break
		}
		if e.Seq != 1 {
			t.Fatalf("got seq %d before the revocation", e.Seq)
		}
	}
	expectControl(t, s, TypeStreamResumed, map[string]any{"from": 0, "to": 3})
	sentinel(t, h, s, Route{Account: "a", Project: "p1"})
}

// A resumed selector next to a live one: events the live selector already
// delivered are not replayed, and the queue is merged in seq order.
func TestResumeAlongsideLiveSelector(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, nil)
	for i := range 10 {
		typ := typSession
		if i%2 == 1 {
			typ = typPlan
		}
		h.Publish(event(t, typ, routeA, ""))
	}
	expectSeqs(t, s, 1, 3, 5, 7, 9)
	add(t, s, Selector{Topics: []string{"plan", "session"}}, since("ep", 2))
	expectSeqs(t, s, 4, 6, 8, 10)
	expectControl(t, s, TypeStreamResumed, map[string]any{"from": 2, "to": 10})
	h.Publish(event(t, typSession, routeA, ""))
	expectSeqs(t, s, 11)
	sentinel(t, h, s, routeA)
}

func TestResumeMergesQueuedLiveEvents(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, nil)
	h.Publish(event(t, typSession, routeA, ""))
	h.Publish(event(t, typPlan, routeA, ""))
	h.Publish(event(t, typSession, routeA, ""))
	h.Publish(event(t, typPlan, routeA, ""))
	// 1 and 3 are queued (unread) when the plan selector resumes from 0.
	add(t, s, Selector{Topics: []string{"plan"}}, since("ep", 0))
	expectSeqs(t, s, 1, 2, 3, 4)
	expectControl(t, s, TypeStreamResumed, map[string]any{"from": 0, "to": 4})
}

// A selector removed before a later resume: events of it still queued are
// delivered once, not again by the replay.
func TestQueuedEventNotReplayedTwice(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	first := add(t, s, Selector{Topics: []string{"session"}}, nil)
	publishN(t, h, typSession, routeA, 3)
	s.Remove(first)
	add(t, s, Selector{Topics: []string{"session"}}, since("ep", 0))
	expectSeqs(t, s, 1, 2, 3)
	expectControl(t, s, TypeStreamResumed, map[string]any{"from": 0, "to": 3})
	sentinel(t, h, s, routeA)
}

// Two resumes on one stream: the second does not repeat what the first replayed.
func TestTwoResumesNoDuplicates(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	publishN(t, h, typSession, routeA, 5)
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, since("ep", 2))
	add(t, s, Selector{Topics: []string{"*"}}, since("ep", 0))
	expectSeqs(t, s, 3, 4, 5)
	expectControl(t, s, TypeStreamResumed, map[string]any{"from": 2, "to": 5})
	expectSeqs(t, s, 1, 2)
	expectControl(t, s, TypeStreamResumed, map[string]any{"from": 0, "to": 5})
	sentinel(t, h, s, routeA)
}

// The first of two resumes is removed while its replay is stalled: the
// second replays what the first did not deliver, and nothing twice.
func TestRemovedResumeDoesNotHideEvents(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	publishN(t, h, typSession, routeA, 3)
	s := subscribe(t, h, viewerA)
	a := add(t, s, Selector{Topics: []string{"session"}}, since("ep", 0))
	add(t, s, Selector{Topics: []string{"*"}}, since("ep", 0))
	s.Remove(a)
	seen := map[int64]int{}
	for {
		e := recv(t, s)
		if e.Type == TypeStreamResumed {
			if d := dataOf(t, e); fmt.Sprint(d["to"]) != "3" {
				t.Fatalf("resumed %v", d)
			}
			break
		}
		seen[e.Seq]++
	}
	for seq := int64(1); seq <= 3; seq++ {
		if seen[seq] != 1 {
			t.Errorf("seq %d delivered %d times", seq, seen[seq])
		}
	}
	sentinel(t, h, s, routeA)
}

func TestHandoverUnderConcurrentPublish(t *testing.T) {
	const n = 3000
	h := newTestHub(t, HubOptions{QueueLen: n})
	e := event(t, typSession, routeA, "")
	publishN(t, h, typSession, routeA, 100)
	s := subscribe(t, h, viewerA)
	var wg sync.WaitGroup
	wg.Go(func() {
		for range n - 100 {
			h.Publish(e)
		}
	})
	add(t, s, Selector{Topics: []string{"session"}}, since("ep", 0))
	next := int64(1)
	resumed := false
	for next <= n {
		got := recv(t, s)
		if got.Type == TypeStreamResumed {
			if resumed {
				t.Fatal("two resumed events")
			}
			resumed = true
			if to := int64(dataOf(t, got)["to"].(float64)); to != next-1 {
				t.Fatalf("resumed to %d after seq %d", to, next-1)
			}
			continue
		}
		if got.Seq != next {
			t.Fatalf("got seq %d, want %d", got.Seq, next)
		}
		next++
	}
	wg.Wait()
	if !resumed {
		// Every event was replayed; resumed comes last.
		expectControl(t, s, TypeStreamResumed, map[string]any{"to": n})
	}
}

func TestLastPosition(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	publishN(t, h, typSession, routeA, 5)
	s := subscribe(t, h, viewerA)
	if got := s.Last(); got != (Position{Epoch: "ep", Seq: 5}) {
		t.Errorf("Last at subscribe = %v", got)
	}
	add(t, s, Selector{Topics: []string{"session"}}, since("ep", 2))
	// Nothing read yet: the stream is complete only through 2 at most.
	if got := s.Last(); got.Seq > 2 {
		t.Errorf("Last during replay = %v", got)
	}
	expectSeqs(t, s, 3, 4, 5)
	expectControl(t, s, TypeStreamResumed, map[string]any{"to": 5})
	publishN(t, h, typPlan, routeA, 2) // not matched
	publishN(t, h, typSession, routeA, 1)
	expectSeqs(t, s, 8)
	if got := s.Last(); got.Seq > 8 {
		t.Errorf("Last = %v after reading seq 8", got)
	}
	// Once the pump is idle Last reaches the hub's head (the deadline is
	// only a guard).
	sentinel(t, h, s, routeA)
	deadline := time.Now().Add(guard)
	for s.Last().Seq < 9 {
		if time.Now().After(deadline) {
			t.Fatalf("Last stuck at %v", s.Last())
		}
		runtime.Gosched()
	}
	if got := s.Last(); got != (Position{Epoch: "ep", Seq: 9}) {
		t.Errorf("Last = %v", got)
	}
}

func TestCloseEndsStream(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := h.Subscribe(viewerA)
	add(t, s, Selector{Topics: []string{"session"}}, nil)
	publishN(t, h, typSession, routeA, 3) // left unread
	if h.Stats().Streams != 1 {
		t.Errorf("Streams = %d", h.Stats().Streams)
	}
	s.Close()
	s.Close()
	for range s.C { //nolint:revive // drains to the close
	}
	if h.Stats().Streams != 0 {
		t.Errorf("Streams after Close = %d", h.Stats().Streams)
	}
	publishN(t, h, typSession, routeA, 1)
}

// Allowed keeps project-store events (a namespace) of other projects out,
// in both scopes; session-derived events carry no namespace and pass.
func TestAllowedFiltersProjectStoreEvents(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, viewerA)
	add(t, s, Selector{Topics: []string{"session", "story"}, Scope: ScopeAccount, Allowed: map[string]bool{"p1": true}}, nil)
	h.Publish(event(t, typStory, Route{Account: "a", Namespace: "n2", Project: "p2"}, "out"))
	h.Publish(event(t, typStory, Route{Account: "a", Namespace: "n1", Project: "p1"}, "in"))
	h.Publish(event(t, typSession, Route{Account: "a", Project: "p2"}, "session"))
	if e := recv(t, s); e.Subject != "in" {
		t.Fatalf("got %s %q, want the p1 story", e.Type, e.Subject)
	}
	if e := recv(t, s); e.Subject != "session" {
		t.Fatalf("got %s %q, want the session event", e.Type, e.Subject)
	}
}

// Restrict narrows every selector, revokes each lost project once (sorted),
// and narrows a selector added later.
func TestRestrictRevokesLostProjects(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	s := subscribe(t, h, Viewer{Account: "a"})
	add(t, s, Selector{Topics: []string{"story"}, Scope: ScopeAccount, Allowed: map[string]bool{"p1": true, "p2": true}}, nil)
	add(t, s, Selector{Topics: []string{"session"}, Scope: ScopeAccount, Shared: map[string]string{"p1": "n9", "p3": "n3"}}, nil)
	s.Restrict(map[string]bool{"p1": true})
	expectControl(t, s, TypeStreamRevoked, map[string]any{"project": "p2"})
	expectControl(t, s, TypeStreamRevoked, map[string]any{"project": "p3"})
	add(t, s, Selector{Topics: []string{"plan"}, Scope: ScopeAccount}, nil)
	h.Publish(event(t, typStory, Route{Account: "a", Namespace: "n2", Project: "p2"}, "p2"))
	h.Publish(event(t, typSession, Route{Namespace: "n3", Project: "p3"}, "p3"))
	h.Publish(event(t, typPlan, Route{Account: "a", Namespace: "n2", Project: "p2"}, "plan-p2"))
	h.Publish(event(t, typSession, Route{Namespace: "n9", Project: "p1"}, "shared-p1"))
	if e := recv(t, s); e.Subject != "shared-p1" {
		t.Fatalf("got %s %q, want the shared p1 event", e.Type, e.Subject)
	}
	sentinel(t, h, s, Route{Account: "a", Project: "p1"})
	if live := s.Shared(); len(live) != 1 {
		t.Errorf("Shared after Restrict = %v, want only the p1 selector", live)
	}
}

// Open caps the streams of one account, so one account cannot hold every
// stream a shared hub serves; Subscribe (in-process callers) is not capped
// and a closed stream frees its place.
func TestOpenCapsStreamsPerAccount(t *testing.T) {
	h := newTestHub(t, HubOptions{StreamsPerAccount: 2})
	alice := Viewer{Account: "a", Project: "p"}
	var open []*Stream
	for i := range 2 {
		s, err := h.Open(alice)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		open = append(open, s)
	}
	if _, err := h.Open(alice); !errors.Is(err, ErrTooManyStreams) {
		t.Fatalf("third stream of one account: %v, want ErrTooManyStreams", err)
	}
	other, err := h.Open(Viewer{Account: "b", Project: "p"})
	if err != nil {
		t.Fatalf("another account: %v", err)
	}
	defer other.Close()
	uncapped := h.Subscribe(alice)
	defer uncapped.Close()
	open[0].Close()
	open[0].Close() // twice frees one place only
	s, err := h.Open(alice)
	if err != nil {
		t.Fatalf("after a close: %v", err)
	}
	defer s.Close()
	if _, err := h.Open(alice); !errors.Is(err, ErrTooManyStreams) {
		t.Fatalf("a double close freed two places: %v", err)
	}
	open[1].Close()
	if DefaultStreamsPerAccount != 64 {
		t.Errorf("DefaultStreamsPerAccount %d, want 64", DefaultStreamsPerAccount)
	}
}

// A viewer without an account (a single-tenant hub's) is not capped.
func TestOpenWithoutAccountUncapped(t *testing.T) {
	h := newTestHub(t, HubOptions{StreamsPerAccount: 1, SingleTenant: true})
	for range 3 {
		s, err := h.Open(Viewer{})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
	}
}

// One namespace may serve several project slugs (the bridge labels its
// events with the slug of whoever opened the palace first): every viewer
// receives a shared event labelled with the slug it knows the namespace
// by, live and replayed, and an account-scope selector matches it through
// any slug it resolved to that namespace.
func TestSharedNamespaceServingSeveralSlugs(t *testing.T) {
	h := newTestHub(t, HubOptions{})
	first := Route{Namespace: "n1", Project: "p1"}

	asP2 := subscribe(t, h, Viewer{Account: "a", Project: "p2", Namespace: "n1"})
	add(t, asP2, Selector{Topics: []string{"session"}}, nil)
	asP1 := subscribe(t, h, Viewer{Account: "a", Project: "p1", Namespace: "n1"})
	add(t, asP1, Selector{Topics: []string{"session"}}, nil)
	acct := subscribe(t, h, Viewer{Account: "b"})
	add(t, acct, Selector{Topics: []string{"session"}, Scope: ScopeAccount, Projects: []string{"p2"}, Shared: map[string]string{"p2": "n1"}}, nil)

	h.Publish(event(t, typSession, first, ""))
	for _, c := range []struct {
		s    *Stream
		want string
	}{{asP2, "p2"}, {asP1, "p1"}, {acct, "p2"}} {
		e := recv(t, c.s)
		if e.Project != c.want || e.Source != "/projects/"+c.want || e.Route.Project != c.want {
			t.Errorf("want %s: project %q, source %q, route %q", c.want, e.Project, e.Source, e.Route.Project)
		}
	}

	// Replayed events are labelled the same way.
	late := subscribe(t, h, Viewer{Account: "a", Project: "p2", Namespace: "n1"})
	add(t, late, Selector{Topics: []string{"session"}}, since("ep", 0))
	if e := recv(t, late); e.Seq != 1 || e.Project != "p2" {
		t.Errorf("replayed: seq %d project %q, want 1 p2", e.Seq, e.Project)
	}

	// A token allowed only p2 still sees the namespace's events, though
	// they name p1: in its own namespace and through Shared.
	allowed := map[string]bool{"p2": true}
	own := subscribe(t, h, Viewer{Account: "a", Project: "p2", Namespace: "n1"})
	add(t, own, Selector{Topics: []string{"session"}, Allowed: allowed}, nil)
	shared := subscribe(t, h, Viewer{Account: "b"})
	add(t, shared, Selector{Topics: []string{"session"}, Scope: ScopeAccount, Allowed: allowed, Shared: map[string]string{"p2": "n1"}}, nil)
	h.Publish(event(t, typSession, first, "allowed"))
	for _, s := range []*Stream{own, shared} {
		if e := recv(t, s); e.Subject != "allowed" || e.Project != "p2" {
			t.Errorf("allowed p2: subject %q project %q", e.Subject, e.Project)
		}
	}
}
