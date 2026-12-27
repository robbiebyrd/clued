package enrich

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// recordingQueries wraps a real store and records the since of every
// enrichment query, per enricher: a sweep's page (UnenrichedAfter) is
// recorded as a zero since, and its after in afters.
type recordingQueries struct {
	session.Store
	mu     sync.Mutex
	sinces map[string][]time.Time
	afters map[string][]any
	read   map[string]int // documents the queries returned
	fail   bool
}

func (r *recordingQueries) UnenrichedAfter(ctx context.Context, collection, enricher string, after any, before time.Time, limit int) ([]session.Doc, error) {
	r.mu.Lock()
	r.sinces[enricher] = append(r.sinces[enricher], time.Time{})
	r.afters[enricher] = append(r.afters[enricher], after)
	fail := r.fail
	r.mu.Unlock()
	if fail {
		return nil, errors.New("query exploded")
	}
	docs, err := r.Store.UnenrichedAfter(ctx, collection, enricher, after, before, limit)
	r.mu.Lock()
	r.read[enricher] += len(docs)
	r.mu.Unlock()
	return docs, err
}

func (r *recordingQueries) UnenrichedSince(ctx context.Context, collection, enricher string, since time.Time, limit int) ([]session.Doc, error) {
	r.mu.Lock()
	r.sinces[enricher] = append(r.sinces[enricher], since)
	fail := r.fail
	r.mu.Unlock()
	if fail {
		return nil, errors.New("query exploded")
	}
	docs, err := r.Store.UnenrichedSince(ctx, collection, enricher, since, limit)
	r.mu.Lock()
	r.read[enricher] += len(docs)
	r.mu.Unlock()
	return docs, err
}

// clockStart is where a test's fake clock starts: ahead of the real clock,
// which memsession stamps documents with, so the documents a test seeds
// were stored before every sweep began.
func clockStart() time.Time { return time.Now().Add(time.Hour).Truncate(time.Second) }

// fakeClock is a clock the test moves by hand.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func newRecording() *recordingQueries {
	return &recordingQueries{Store: memsession.New(), sinces: map[string][]time.Time{}, afters: map[string][]any{}, read: map[string]int{}}
}

func TestPassReadsTheWholeQueue(t *testing.T) {
	store := newRecording()
	for range 2 {
		if err := Pass(context.Background(), store, []session.Enricher{echoEnricher("echo", 0, matchAll)}, discardLogger()); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(store.sinces["echo"]); n != 2 {
		t.Fatalf("%d queries, want one per pass", n)
	}
	for i, since := range store.sinces["echo"] {
		if !since.IsZero() {
			t.Errorf("pass %d read from %v, want the whole queue", i, since)
		}
	}
}

func TestWatermarkMovesOnlyWhenTheQueueDrains(t *testing.T) {
	store := newRecording()
	seedEvents(t, store, "s1", "Bash", "Read", "Edit")
	clock := &fakeClock{t: clockStart()}
	enrichers := []session.Enricher{echoEnricher("echo", 2, matchAll)}
	marks := newWatermarks(1, clock.now())
	run := func() {
		t.Helper()
		if err := pass(context.Background(), store, enrichers, nil, marks, clock.now, discardLogger()); err != nil {
			t.Fatal(err)
		}
	}

	began := clock.t
	run() // the sweep's first page, 2 of 3: a full batch, the queue is not drained
	clock.t = clock.t.Add(5 * time.Second)
	run() // the third: drained, the sweep ends
	clock.t = clock.t.Add(5 * time.Second)
	run()

	// The sweep read what was stored before it began, so the watermark
	// starts WatermarkLag before then, not before the page that drained.
	got := store.sinces["echo"]
	want := []time.Time{{}, {}, began.Add(-WatermarkLag)}
	if len(got) != len(want) {
		t.Fatalf("queries from %v, want %v", got, want)
	}
	for i := range want {
		if !got[i].Equal(want[i]) {
			t.Errorf("query %d from %v, want %v", i, got[i], want[i])
		}
	}
	if n := len(storedEvents(t, store, "s1")); n != 3 {
		t.Fatalf("stored %d events", n)
	}
}

// unwritable fails every enrichment write, so nothing leaves the queue.
type unwritable struct{ *recordingQueries }

func (unwritable) SetEnrichment(context.Context, string, any, string, any) error {
	return errors.New("write exploded")
}

func TestASweepReadsEachPendingDocumentOnce(t *testing.T) {
	store := newRecording()
	seedEvents(t, store, "s1", "Bash", "Read", "Edit", "Grep", "Glob")
	clock := &fakeClock{t: clockStart()}
	enrichers := []session.Enricher{echoEnricher("echo", 2, matchAll)}
	marks := newWatermarks(1, clock.now())
	// Every write fails, so all five stay pending: a sweep that read
	// from the start again on each pass would never get past the first two.
	failing := unwritable{store}
	for range 4 {
		_ = pass(context.Background(), failing, enrichers, nil, marks, clock.now, discardLogger())
		clock.t = clock.t.Add(5 * time.Second)
	}

	afters := store.afters["echo"]
	if len(afters) != 3 || afters[0] != nil || afters[1] == nil || afters[2] == nil || afters[1] == afters[2] {
		t.Fatalf("sweep pages after %v, want nil then two distinct _ids", afters)
	}
	if n := store.read["echo"]; n != 5 {
		// 5 over the sweep's three pages, then none from the watermark the
		// drained sweep set, WatermarkLag before it began: they were stored
		// before that, so only the next sweep reads them again.
		t.Fatalf("read %d documents, want each once", n)
	}
	if got := store.sinces["echo"]; len(got) != 4 || got[3].IsZero() {
		t.Fatalf("queries from %v, want three sweep pages then the watermark", got)
	}
}

func TestASweepEndsWhileDocumentsKeepArriving(t *testing.T) {
	store := newRecording()
	seedEvents(t, store, "s1", "Bash", "Read", "Edit")
	// The clock starts after the seeded events and before the ones the
	// test adds mid-sweep, which the sweep must leave to the watermark.
	clock := &fakeClock{t: time.Now()}
	enrichers := []session.Enricher{echoEnricher("echo", 2, matchAll)}
	marks := newWatermarks(1, clock.now())
	failing := unwritable{store} // nothing leaves the queue

	_ = pass(context.Background(), failing, enrichers, nil, marks, clock.now, discardLogger()) // a full page
	seedEvents(t, store, "s2", "Grep", "Glob", "Write")
	clock.t = clock.t.Add(5 * time.Second)
	_ = pass(context.Background(), failing, enrichers, nil, marks, clock.now, discardLogger()) // the third only: drained

	if marks[0].sweeping {
		t.Fatalf("sweep still under way after pages %v: documents stored after it began kept its pages full", store.afters["echo"])
	}
	if n := store.read["echo"]; n != 3 {
		t.Fatalf("the sweep read %d documents, want the 3 stored before it began", n)
	}
}

func TestWatermarkStaysWhenTheQueryFails(t *testing.T) {
	store := newRecording()
	start := clockStart()
	clock := &fakeClock{t: start}
	enrichers := []session.Enricher{echoEnricher("echo", 0, matchAll)}
	marks := newWatermarks(1, clock.now())

	_ = pass(context.Background(), store, enrichers, nil, marks, clock.now, discardLogger()) // the sweep drains at start
	store.fail = true
	clock.t = clock.t.Add(time.Minute)
	_ = pass(context.Background(), store, enrichers, nil, marks, clock.now, discardLogger())
	store.fail = false
	clock.t = clock.t.Add(time.Minute)
	_ = pass(context.Background(), store, enrichers, nil, marks, clock.now, discardLogger())

	got := store.sinces["echo"]
	want := start.Add(-WatermarkLag)
	if !got[1].Equal(want) || !got[2].Equal(want) {
		t.Errorf("queries from %v, want the failed one and the next from %v", got, want)
	}
}

func TestAFailedSweepFallsBackToTheWatermark(t *testing.T) {
	store := newRecording()
	start := clockStart()
	clock := &fakeClock{t: start}
	enrichers := []session.Enricher{echoEnricher("echo", 0, matchAll)}
	marks := newWatermarks(1, clock.now())
	at := func(d time.Duration, fail bool) {
		clock.t, store.fail = start.Add(d), fail
		_ = pass(context.Background(), store, enrichers, nil, marks, clock.now, discardLogger())
	}

	at(0, false)                          // first pass: whole queue, drained
	at(time.Minute, false)                // from the watermark
	at(FullSweepEvery, true)              // the sweep fails
	at(FullSweepEvery+time.Minute, false) // back to the watermark, not another sweep

	got := store.sinces["echo"]
	mark := start.Add(time.Minute - WatermarkLag)
	want := []time.Time{{}, start.Add(-WatermarkLag), {}, mark}
	if len(got) != len(want) {
		t.Fatalf("queries from %v, want %v", got, want)
	}
	for i := range want {
		if !got[i].Equal(want[i]) {
			t.Errorf("query %d from %v, want %v", i, got[i], want[i])
		}
	}
}

func TestAFailedFirstPassDoesNotRereadTheWholeQueueEveryTick(t *testing.T) {
	store := newRecording()
	start := clockStart()
	clock := &fakeClock{t: start}
	enrichers := []session.Enricher{echoEnricher("echo", 0, matchAll)}
	marks := newWatermarks(1, clock.now())

	store.fail = true
	_ = pass(context.Background(), store, enrichers, nil, marks, clock.now, discardLogger())
	store.fail = false
	clock.t = start.Add(time.Minute)
	_ = pass(context.Background(), store, enrichers, nil, marks, clock.now, discardLogger())

	got := store.sinces["echo"]
	if len(got) != 2 || !got[0].IsZero() || !got[1].Equal(start.Add(-WatermarkLag)) {
		t.Errorf("queries from %v, want the whole queue then %v", got, start.Add(-WatermarkLag))
	}
}

func TestFullSweepsAreDueEveryPeriodAndSpreadOverIt(t *testing.T) {
	store := newRecording()
	start := clockStart()
	clock := &fakeClock{t: start}
	enrichers := []session.Enricher{echoEnricher("a", 0, matchAll), echoEnricher("b", 0, matchAll), echoEnricher("c", 0, matchAll)}
	marks := newWatermarks(len(enrichers), clock.now())

	// One pass a minute for two periods.
	for clock.t.Before(start.Add(2 * FullSweepEvery)) {
		if err := pass(context.Background(), store, enrichers, nil, marks, clock.now, discardLogger()); err != nil {
			t.Fatal(err)
		}
		clock.t = clock.t.Add(time.Minute)
	}

	// The first pass of each enricher reads the whole queue, then one sweep
	// per period at its own offset: a at 0 and 15, b at 5 and 20, c at 10 and 25 minutes.
	offsets := map[string][]int{"a": {0, 15}, "b": {0, 5, 20}, "c": {0, 10, 25}}
	for name, want := range offsets {
		var sweeps []int
		for minute, since := range store.sinces[name] {
			if since.IsZero() {
				sweeps = append(sweeps, minute)
			}
		}
		if len(sweeps) != len(want) {
			t.Errorf("%s swept at minutes %v, want %v", name, sweeps, want)
			continue
		}
		for i := range want {
			if sweeps[i] != want[i] {
				t.Errorf("%s swept at minutes %v, want %v", name, sweeps, want)
				break
			}
		}
	}
}

func TestLoopFindsDocumentsStoredAfterTheWatermark(t *testing.T) {
	store := memsession.New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		Loop(ctx, store, []session.Enricher{echoEnricher("echo", 0, matchAll)}, 10*time.Millisecond, discardLogger())
		close(done)
	}()

	time.Sleep(50 * time.Millisecond) // a few drained passes: the watermark has moved
	seedEvents(t, store, "s1", "Bash")
	deadline := time.Now().Add(2 * time.Second)
	for {
		events := storedEvents(t, store, "s1")
		if len(events) == 1 && events[0]["enrichments"] != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("event stored after the watermark was never enriched: %v", events)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}

func TestAHeldDocumentIsReadAgainOnTheNextPassNotTheNextSweep(t *testing.T) {
	store := newRecording()
	seedEvents(t, store, "s1", "Bash", "Read")
	clock := &fakeClock{t: clockStart()}
	var calls atomic.Int32
	e := echoEnricher("echo", 0, matchAll)
	e.Enrich = func(_ context.Context, doc session.Doc, _ session.Lookup) (any, error) {
		if calls.Add(1) <= 2 {
			return nil, session.Transient(errors.New("provider busy"))
		}
		tool, _ := doc.String("tool_name")
		return session.Doc{"tool": tool}, nil
	}
	enrichers := []session.Enricher{e}
	marks := newWatermarks(1, clock.now())
	run := func() {
		t.Helper()
		if err := pass(context.Background(), store, enrichers, nil, marks, clock.now, discardLogger()); err != nil {
			t.Fatal(err)
		}
	}

	began := clock.t
	run() // the sweep's only page: both held
	clock.t = clock.t.Add(5 * time.Second)
	run() // the same page again, now enriched: the sweep ends
	clock.t = clock.t.Add(5 * time.Second)
	run() // from the watermark

	for _, ev := range storedEvents(t, store, "s1") {
		if ev.Map("enrichments").Map("echo")["tool"] == nil {
			t.Fatalf("held document not enriched on the next pass: %v", ev)
		}
	}
	if n := store.read["echo"]; n != 4 {
		t.Fatalf("read %d documents, want both twice", n)
	}
	got := store.sinces["echo"]
	want := []time.Time{{}, {}, began.Add(-WatermarkLag)}
	if len(got) != len(want) {
		t.Fatalf("queries from %v, want %v", got, want)
	}
	for i := range want {
		if !got[i].Equal(want[i]) {
			t.Errorf("query %d from %v, want %v", i, got[i], want[i])
		}
	}
	if afters := store.afters["echo"]; len(afters) != 2 || afters[0] != nil || afters[1] != nil {
		t.Fatalf("sweep pages after %v, want the first page twice", afters)
	}
}

func TestAPageHeldForTooManyPassesIsLeftForTheNextSweep(t *testing.T) {
	store := newRecording()
	seedEvents(t, store, "s1", "Bash", "Read")
	clock := &fakeClock{t: clockStart()}
	e := echoEnricher("echo", 0, matchAll)
	e.Enrich = func(context.Context, session.Doc, session.Lookup) (any, error) {
		return nil, session.Transient(errors.New("provider busy for good"))
	}
	enrichers := []session.Enricher{e}
	marks := newWatermarks(1, clock.now())
	began := clock.t
	for range maxHeldPasses + 2 {
		if err := pass(context.Background(), store, enrichers, nil, marks, clock.now, discardLogger()); err != nil {
			t.Fatal(err)
		}
		clock.t = clock.t.Add(5 * time.Second)
	}
	// The sweep's page is read maxHeldPasses+1 times, then the sweep ends
	// as it would have without the hold (drained: the watermark starts
	// WatermarkLag before it began) and the held documents wait for the
	// next sweep.
	afters := store.afters["echo"]
	if len(afters) != maxHeldPasses+1 {
		t.Fatalf("the page was read %d times, want %d", len(afters), maxHeldPasses+1)
	}
	for i, a := range afters {
		if a != nil {
			t.Fatalf("page %d read after %v, want the same first page", i, a)
		}
	}
	got := store.sinces["echo"]
	if len(got) != maxHeldPasses+2 || !got[maxHeldPasses+1].Equal(began.Add(-WatermarkLag)) {
		t.Fatalf("queries from %v, want the last one from the watermark", got)
	}
	if marks[0].sweeping {
		t.Fatal("sweep still under way")
	}
	for _, ev := range storedEvents(t, store, "s1") {
		if enr := ev.Map("enrichments"); len(enr) != 0 {
			t.Fatalf("a held document must carry nothing: %v", enr)
		}
	}
}
