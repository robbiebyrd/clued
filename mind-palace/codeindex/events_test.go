package codeindex

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/code"
	"github.com/robbiebyrd/clued/mind-palace/codegraph"
	"github.com/robbiebyrd/clued/mind-palace/events"
)

// capture is an events.Publisher that stamps like the hub and keeps what
// it was given.
type capture struct {
	mu  sync.Mutex
	evs []events.CloudEvent
}

func (c *capture) Publish(e events.CloudEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e.Seq = int64(len(c.evs) + 1)
	e.Epoch = "7f3c9a1e"
	e.ID = fmt.Sprintf("%s-%d", e.Epoch, e.Seq)
	c.evs = append(c.evs, e)
}

func (c *capture) all() []events.CloudEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]events.CloudEvent(nil), c.evs...)
}

// types lists the short types in order.
func (c *capture) types() []string {
	var out []string
	for _, e := range c.all() {
		out = append(out, events.Short(e.Type))
	}
	return out
}

func (c *capture) ofType(short string) []events.CloudEvent {
	var out []events.CloudEvent
	for _, e := range c.all() {
		if events.Short(e.Type) == short {
			out = append(out, e)
		}
	}
	return out
}

// valid marshals every captured event and validates it against its schema.
func (c *capture) valid(t *testing.T) {
	t.Helper()
	for _, e := range c.all() {
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if err := events.ValidateEvent(raw); err != nil {
			t.Errorf("%s does not validate: %v\n%s", e.Type, err, raw)
		}
	}
}

func evRoute(p string) events.Route {
	return events.Route{Namespace: p, Project: "github.com__o__r"}
}

func eventFixture(t *testing.T, mod func(*Options)) (*fixture, *capture) {
	t.Helper()
	c := &capture{}
	f := newFixture(t, func(o *Options) {
		o.Events = c
		o.Route = evRoute
		if mod != nil {
			mod(o)
		}
	})
	return f, c
}

func commitMain(f *fixture, wt, head, content string) {
	f.commit(code.Change{Owner: "u1", Worktree: wt, Ref: "main", Head: commitID(head), Upstream: commitID(head), Full: true,
		Upserts: []code.Entry{clean("a.go", content)}}, content)
}

func TestIndexRunPublishesLifecycle(t *testing.T) {
	f, c := eventFixture(t, nil)
	wt := wtID(1)
	f.worktree(wt, "u1", "", "main")
	commitMain(f, wt, "h1", "package p\n")
	f.sync()

	got := c.types()
	if len(got) < 3 || got[0] != "graph.index_started" || got[len(got)-1] != "graph.index_completed" {
		t.Fatalf("events = %v, want started ... completed", got)
	}
	if len(c.ofType("graph.index_progress")) < 1 {
		t.Errorf("no progress in %v", got)
	}
	st := c.ofType("graph.index_started")[0]
	if st.Route.Namespace != project || st.Route.Account != "" || st.Route.Project != "github.com__o__r" {
		t.Errorf("route = %+v", st.Route)
	}
	var started struct {
		Layer   string
		Pending int
	}
	if err := json.Unmarshal(st.Data, &started); err != nil || started.Pending != 1 {
		t.Errorf("started = %s, %v", st.Data, err)
	}
	var done struct {
		Cursor int64 `json:"cursor"`
		Files  int   `json:"files"`
	}
	if err := json.Unmarshal(c.ofType("graph.index_completed")[0].Data, &done); err != nil || done.Cursor != 1 || done.Files < 1 {
		t.Errorf("completed = %s, %v", c.ofType("graph.index_completed")[0].Data, err)
	}
	c.valid(t)
}

func TestNoEventsWithoutAPublisher(t *testing.T) {
	f := newFixture(t, nil)
	wt := wtID(1)
	f.worktree(wt, "u1", "", "main")
	commitMain(f, wt, "h1", "package p\n")
	f.sync() // must not panic with Events nil
}

func TestCaughtUpRunPublishesNothing(t *testing.T) {
	f, c := eventFixture(t, nil)
	f.sync()
	if got := c.types(); len(got) != 0 {
		t.Errorf("a run without work published %v", got)
	}
}

func TestProgressThrottled(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	f, c := eventFixture(t, func(o *Options) { o.BatchSize = 1; o.Now = clock })
	wt := wtID(1)
	f.worktree(wt, "u1", "", "main")
	for i := 0; i < 100; i++ {
		commitMain(f, wt, fmt.Sprintf("h%d", i), fmt.Sprintf("package p\n// %d\n", i))
	}
	f.sync()
	if n := f.rec.count(); n < 50 {
		t.Fatalf("only %d batches ran; the test proves nothing", n)
	}
	perLayer := func() map[string]int {
		m := map[string]int{}
		for _, e := range c.ofType("graph.index_progress") {
			var d struct{ Layer string }
			_ = json.Unmarshal(e.Data, &d)
			m[d.Layer]++
		}
		return m
	}
	first := perLayer()
	if len(first) == 0 {
		t.Fatal("no progress at all")
	}
	for l, n := range first {
		if n != 1 {
			t.Fatalf("layer %s: %d progress events within one second, want 1", l, n)
		}
	}

	mu.Lock()
	now = now.Add(1100 * time.Millisecond)
	mu.Unlock()
	commitMain(f, wt, "later", "package p\n// later\n")
	f.sync()
	for l, n := range perLayer() {
		if n != 2 {
			t.Errorf("layer %s: %d progress events after a second, want 2", l, n)
		}
	}
	c.valid(t)
}

func TestIndexFailurePublishesFailed(t *testing.T) {
	f, c := eventFixture(t, nil)
	wt := wtID(1)
	f.worktree(wt, "u1", "", "main")
	commitMain(f, wt, "h1", "package p\n")
	f.rec.fail = errors.New("boom")
	if _, err := f.svc.Sync(f.ctx, project); err == nil {
		t.Fatal("sync did not fail")
	}
	fl := c.ofType("graph.index_failed")
	if len(fl) != 1 {
		t.Fatalf("events = %v", c.types())
	}
	if !strings.Contains(string(fl[0].Data), `"error":"internal"`) {
		t.Errorf("failed = %s", fl[0].Data)
	}
	if len(c.ofType("graph.index_completed")) != 0 {
		t.Error("a failed run completed")
	}

	// In the run loop the failure carries the back-off before the retry.
	f.svc.work(f.ctx, project)
	fl = c.ofType("graph.index_failed")
	var d struct {
		RetryIn int64 `json:"retry_in_ms"`
	}
	if err := json.Unmarshal(fl[len(fl)-1].Data, &d); err != nil || d.RetryIn != DefaultInterval.Milliseconds() {
		t.Errorf("retry_in_ms = %d (%v), want %d", d.RetryIn, err, DefaultInterval.Milliseconds())
	}
	c.valid(t)
}

func TestLeaseHeldPublishesNothing(t *testing.T) {
	f, c := eventFixture(t, nil)
	if _, _, err := f.curs.Acquire(f.ctx, project, "someone-else", time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Sync(f.ctx, project); !errors.Is(err, ErrLeased) {
		t.Fatalf("err = %v", err)
	}
	if got := c.types(); len(got) != 0 {
		t.Errorf("published %v", got)
	}
}

func TestRebuildPublishes(t *testing.T) {
	f, c := eventFixture(t, nil)
	wt := wtID(1)
	f.worktree(wt, "u1", "", "main")
	commitMain(f, wt, "h1", "package p\n")
	f.sync()
	res, err := f.svc.Rebuild(f.ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	rb := c.ofType("graph.rebuilt")
	if len(rb) != 1 {
		t.Fatalf("events = %v", c.types())
	}
	var got RebuildResult
	if err := json.Unmarshal(rb[0].Data, &got); err != nil || got != res {
		t.Errorf("rebuilt = %s (%v), want %+v", rb[0].Data, err, res)
	}
	c.valid(t)
}

func TestCleanCheckPublishesNothing(t *testing.T) {
	f, c := eventFixture(t, nil)
	wt := wtID(1)
	f.worktree(wt, "u1", "", "main")
	commitMain(f, wt, "h1", "package p\n")
	f.sync()
	n := len(c.all())
	rep, err := f.svc.Check(f.ctx, project, true)
	if err != nil || !rep.Consistent {
		t.Fatalf("check = %+v, %v", rep, err)
	}
	if len(c.all()) != n || len(c.ofType("graph.checked")) != 0 {
		t.Errorf("a clean check published %v", c.types()[n:])
	}
}

func TestMismatchCheckPublishes(t *testing.T) {
	f, c := eventFixture(t, nil)
	wt := wtID(1)
	f.worktree(wt, "u1", "", "main")
	commitMain(f, wt, "h1", "package p\n")
	f.sync()
	g, err := f.graph.Open(f.ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.RemoveFile(f.ctx, "base", "a.go"); err != nil {
		t.Fatal(err)
	}
	if rep, err := f.svc.Check(f.ctx, project, false); err != nil || rep.Consistent {
		t.Fatalf("check = %+v, %v", rep, err)
	}
	if _, err := f.svc.Check(f.ctx, project, true); err != nil {
		t.Fatal(err)
	}
	ck := c.ofType("graph.checked")
	if len(ck) != 2 {
		t.Fatalf("events = %v", c.types())
	}
	var first, second struct {
		OK         bool     `json:"ok"`
		Mismatched []string `json:"mismatched_layers"`
		Repaired   bool     `json:"repaired"`
	}
	_ = json.Unmarshal(ck[0].Data, &first)
	_ = json.Unmarshal(ck[1].Data, &second)
	if first.OK || first.Repaired || len(first.Mismatched) != 1 || first.Mismatched[0] != "base" {
		t.Errorf("first = %s", ck[0].Data)
	}
	if second.OK || !second.Repaired {
		t.Errorf("second = %s", ck[1].Data)
	}
	c.valid(t)
}

// A project behind its log is not compared and publishes nothing.
func TestBehindCheckPublishesNothing(t *testing.T) {
	f, c := eventFixture(t, nil)
	wt := wtID(1)
	f.worktree(wt, "u1", "", "main")
	commitMain(f, wt, "h1", "package p\n")
	if rep, err := f.svc.Check(f.ctx, project, true); err != nil || !rep.Behind {
		t.Fatalf("check = %+v, %v", rep, err)
	}
	if got := c.types(); len(got) != 0 {
		t.Errorf("published %v", got)
	}
}

func TestFailedEventLeaksNoErrorText(t *testing.T) {
	f, c := eventFixture(t, nil)
	wt := wtID(1)
	f.worktree(wt, "u1", "", "main")
	commitMain(f, wt, "h1", "package p\n")
	f.rec.fail = errors.New("dial redis://10.1.2.3:6379: refused reading /home/dev/secret/repo/main.go on ref feat/x")
	if _, err := f.svc.Sync(f.ctx, project); err == nil {
		t.Fatal("sync did not fail")
	}
	fl := c.ofType("graph.index_failed")
	if len(fl) != 1 {
		t.Fatalf("events = %v", c.types())
	}
	raw := string(fl[0].Data)
	for _, bad := range []string{"redis://", "10.1.2.3", "/home/dev", "main.go", "feat/x", project} {
		if strings.Contains(raw, bad) {
			t.Errorf("failed event leaks %q: %s", bad, raw)
		}
	}
	if !strings.Contains(raw, `"error":"internal"`) {
		t.Errorf("failed = %s, want code internal", raw)
	}
	c.valid(t)
}

func TestErrorCodes(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("x: %w", codegraph.ErrUnavailable), ErrCodeGraphUnavailable},
		{fmt.Errorf("x: %w", code.ErrNotFound), ErrCodeStoreUnavailable},
		{fmt.Errorf("x: %w", ErrNoParser), ErrCodeParseFailed},
		{fmt.Errorf("x: %w", ErrLeaseLost), ErrCodeLeaseLost},
		{errors.New("other"), ErrCodeInternal},
	} {
		if got := errorCode(tc.err); got != tc.want {
			t.Errorf("errorCode(%v) = %s, want %s", tc.err, got, tc.want)
		}
	}
}

func TestPurgeForgetsProgressThrottle(t *testing.T) {
	f, _ := eventFixture(t, nil)
	wt := wtID(1)
	f.worktree(wt, "u1", "", "main")
	commitMain(f, wt, "h1", "package p\n")
	f.sync()
	if len(f.svc.progress) == 0 {
		t.Fatal("no throttle entry to forget")
	}
	if err := f.svc.Purge(f.ctx, project); err != nil {
		t.Fatal(err)
	}
	if n := len(f.svc.progress); n != 0 {
		t.Errorf("%d throttle entries after Purge", n)
	}
}

// Branch layers are named per commit, so a long-running indexer meets new
// layer ids all the time: the throttle forgets the entries whose interval
// has passed and never grows without bound.
func TestProgressThrottleBounded(t *testing.T) {
	now := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	f, _ := eventFixture(t, func(o *Options) { o.Now = func() time.Time { return now } })
	for i := range 20000 {
		now = now.Add(10 * time.Millisecond)
		if !f.svc.progressDue(project, fmt.Sprintf("branch:main@%040d", i)) {
			t.Fatalf("a new layer's first progress was throttled (%d)", i)
		}
	}
	// 100 layers a second: at most a second's worth plus the sweep's slack.
	if n := len(f.svc.progress); n > 2*progressSweepAt+int(ProgressInterval/(10*time.Millisecond)) {
		t.Errorf("%d throttle entries after 20000 layers", n)
	}
	// A burst within one interval is capped too.
	for i := range 2 * maxProgressEntries {
		f.svc.progressDue(project, fmt.Sprintf("burst@%d", i))
	}
	if n := len(f.svc.progress); n > maxProgressEntries {
		t.Errorf("%d throttle entries after a burst, cap %d", n, maxProgressEntries)
	}
	// The throttle still throttles a live layer.
	f.svc.progressDue(project, "live")
	if f.svc.progressDue(project, "live") {
		t.Error("a second progress within the interval went out")
	}
}
