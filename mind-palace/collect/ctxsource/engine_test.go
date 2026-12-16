package ctxsource

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxcache"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// fakeSource counts its collections and fingerprints.
type fakeSource struct {
	name    string
	calls   atomic.Int32
	fp      atomic.Value // string
	fpOK    atomic.Bool
	collect func(ctx context.Context, n int) (ctxdata.Value, error)
	rule    Rule
}

func newFake(name string) *fakeSource {
	f := &fakeSource{name: name}
	f.fp.Store("a")
	f.fpOK.Store(true)
	return f
}

func (f *fakeSource) source() Source {
	rule := f.rule
	if rule.Fingerprint == nil && !rule.Always {
		rule.Fingerprint = func(context.Context) (string, bool) { return f.fp.Load().(string), f.fpOK.Load() }
	}
	return Source{
		Name: f.name, Field: "F" + f.name, Rule: rule,
		New: func() ctxdata.Value { return &ctxdata.Build{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			n := int(f.calls.Add(1))
			if f.collect != nil {
				return f.collect(ctx, n)
			}
			b := &ctxdata.Build{Text: f.name}
			b.State = ctxdata.Fresh
			return b, nil
		},
		Sentinel: func(err error) string { return "[S:" + f.name + "]" },
	}
}

func engine(t *testing.T, c *clock, fs ...*fakeSource) *Engine {
	var reg Registry
	for _, f := range fs {
		reg = append(reg, f.source())
	}
	return &Engine{Sources: reg, CachePath: filepath.Join(t.TempDir(), "ctx", "c.json"), Budget: 2 * time.Second, Now: c.Now}
}

func newClock() *clock { return &clock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)} }

func TestFreshEntryIsNotCollected(t *testing.T) {
	f := newFake("x")
	c := newClock()
	e := engine(t, c, f)
	e.Resolve(context.Background(), []string{"x"})
	got := e.Resolve(context.Background(), []string{"x"})
	if f.calls.Load() != 1 {
		t.Fatalf("collected %d times, want 1", f.calls.Load())
	}
	b := got["Fx"].(*ctxdata.Build)
	if b.Text != "x" || b.State != ctxdata.Fresh {
		t.Errorf("cached value = %+v", b)
	}
}

func TestChangedFingerprintCollects(t *testing.T) {
	f := newFake("x")
	e := engine(t, newClock(), f)
	e.Resolve(context.Background(), []string{"x"})
	f.fp.Store("b")
	e.Resolve(context.Background(), []string{"x"})
	if f.calls.Load() != 2 {
		t.Fatalf("collected %d times, want 2", f.calls.Load())
	}
}

func TestFingerprintNotOKAlwaysCollects(t *testing.T) {
	f := newFake("x")
	f.fpOK.Store(false)
	e := engine(t, newClock(), f)
	e.Resolve(context.Background(), []string{"x"})
	e.Resolve(context.Background(), []string{"x"})
	if f.calls.Load() != 2 {
		t.Fatalf("collected %d times, want 2", f.calls.Load())
	}
}

func TestExpiredMaxAgeCollects(t *testing.T) {
	f := newFake("x")
	f.rule.MaxAge = time.Minute
	c := newClock()
	e := engine(t, c, f)
	e.Resolve(context.Background(), []string{"x"})
	c.Add(time.Minute - time.Nanosecond)
	e.Resolve(context.Background(), []string{"x"})
	if f.calls.Load() != 1 {
		t.Fatalf("collected %d times just before max age, want 1", f.calls.Load())
	}
	c.Add(time.Nanosecond)
	e.Resolve(context.Background(), []string{"x"})
	if f.calls.Load() != 2 {
		t.Fatalf("collected %d times at max age, want 2", f.calls.Load())
	}
}

func TestClockMovedBackCollects(t *testing.T) {
	f := newFake("x")
	f.rule.MaxAge = time.Minute
	c := newClock()
	e := engine(t, c, f)
	e.Resolve(context.Background(), []string{"x"})
	c.Add(-time.Hour)
	e.Resolve(context.Background(), []string{"x"})
	if f.calls.Load() != 2 {
		t.Fatalf("collected %d times, want 2", f.calls.Load())
	}
}

func TestAlwaysIsNeverCached(t *testing.T) {
	f := newFake("x")
	f.rule.Always = true
	e := engine(t, newClock(), f)
	e.Resolve(context.Background(), []string{"x"})
	e.Resolve(context.Background(), []string{"x"})
	if f.calls.Load() != 2 {
		t.Fatalf("collected %d times, want 2", f.calls.Load())
	}
	if _, ok := ctxcache.Load(e.CachePath).Entries["x"]; ok {
		t.Error("an Always source was written to the cache")
	}
}

func TestOnlyNamedSourcesRun(t *testing.T) {
	a, b := newFake("a"), newFake("b")
	e := engine(t, newClock(), a, b)
	got := e.Resolve(context.Background(), []string{"a", "nope"})
	if a.calls.Load() != 1 || b.calls.Load() != 0 {
		t.Errorf("calls a=%d b=%d", a.calls.Load(), b.calls.Load())
	}
	if len(got) != 1 || got["Fa"] == nil {
		t.Errorf("result keys = %v", got)
	}
}

func TestFailureExposesNoOldValue(t *testing.T) {
	f := newFake("x")
	e := engine(t, newClock(), f)
	e.Resolve(context.Background(), []string{"x"})
	f.fp.Store("b")
	f.collect = func(ctx context.Context, _ int) (ctxdata.Value, error) { return nil, context.DeadlineExceeded }
	b := e.Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build)
	if b.State != ctxdata.Unavailable || b.Text != "" || b.Error != "timeout" || b.Sentinel != "[S:x]" {
		t.Errorf("value = %+v", b)
	}
	// And the next render, with the failure persisting, still shows no old value.
	b = e.Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build)
	if b.State != ctxdata.Unavailable || b.Text != "" {
		t.Errorf("second value = %+v", b)
	}
}

func TestPartialValueOfFailedCollectIsDropped(t *testing.T) {
	f := newFake("x")
	f.collect = func(context.Context, int) (ctxdata.Value, error) {
		return &ctxdata.Build{Text: "partial"}, errors.New("boom\nsecond line")
	}
	b := engine(t, newClock(), f).Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build)
	if b.State != ctxdata.Unavailable || b.Text != "" || b.Error != "boom" {
		t.Errorf("value = %+v", b)
	}
}

func TestZeroStateIsNotFresh(t *testing.T) {
	f := newFake("x")
	f.collect = func(context.Context, int) (ctxdata.Value, error) { return &ctxdata.Build{Text: "t"}, nil }
	e := engine(t, newClock(), f)
	b := e.Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build)
	if b.State != ctxdata.Unavailable || b.Text != "" {
		t.Errorf("value = %+v", b)
	}
	if _, ok := ctxcache.Load(e.CachePath).Entries["x"]; ok {
		t.Error("a value without a state was cached")
	}
}

func TestDisabledIsKeptAndNotCached(t *testing.T) {
	f := newFake("x")
	f.collect = func(context.Context, int) (ctxdata.Value, error) {
		b := &ctxdata.Build{}
		b.State = ctxdata.Disabled
		return b, nil
	}
	e := engine(t, newClock(), f)
	c := newClock()
	e.Now = c.Now
	b := e.Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build)
	if b.State != ctxdata.Disabled || !b.CollectedAt.Equal(c.Now()) {
		t.Errorf("value = %+v", b)
	}
	e.Resolve(context.Background(), []string{"x"})
	if f.calls.Load() != 2 {
		t.Errorf("a disabled value was cached (%d calls)", f.calls.Load())
	}
}

func TestPanicIsUnavailable(t *testing.T) {
	f := newFake("x")
	f.collect = func(context.Context, int) (ctxdata.Value, error) { panic("kaboom") }
	b := engine(t, newClock(), f).Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build)
	if b.State != ctxdata.Unavailable || b.Sentinel != "[S:x]" || b.Error == "" {
		t.Errorf("value = %+v", b)
	}
}

func TestSourcesRunSideBySide(t *testing.T) {
	slow := func(context.Context, int) (ctxdata.Value, error) {
		time.Sleep(100 * time.Millisecond)
		b := &ctxdata.Build{Text: "ok"}
		b.State = ctxdata.Fresh
		return b, nil
	}
	var fs []*fakeSource
	for _, n := range []string{"a", "b", "c"} {
		f := newFake(n)
		f.collect = slow
		fs = append(fs, f)
	}
	e := engine(t, newClock(), fs...)
	start := time.Now()
	got := e.Resolve(context.Background(), []string{"a", "b", "c"})
	if d := time.Since(start); d > 250*time.Millisecond {
		t.Errorf("took %v", d)
	}
	if len(got) != 3 {
		t.Errorf("got %d values", len(got))
	}
}

func TestFingerprintIsTakenBeforeCollecting(t *testing.T) {
	f := newFake("x")
	f.collect = func(context.Context, int) (ctxdata.Value, error) {
		f.fp.Store("b") // the world moves while collecting
		b := &ctxdata.Build{Text: "x"}
		b.State = ctxdata.Fresh
		return b, nil
	}
	e := engine(t, newClock(), f)
	e.Resolve(context.Background(), []string{"x"})
	e.Resolve(context.Background(), []string{"x"})
	if f.calls.Load() != 2 {
		t.Fatalf("collected %d times, want 2", f.calls.Load())
	}
}

func TestLockedCacheStillAnswers(t *testing.T) {
	f := newFake("x")
	e := engine(t, newClock(), f)
	if err := os.MkdirAll(filepath.Dir(e.CachePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.CachePath+".lock", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	b := e.Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build)
	if b.State != ctxdata.Fresh || b.Text != "x" {
		t.Errorf("value = %+v", b)
	}
}

func TestBudgetAbandonsSlowSource(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	slow := newFake("slow")
	slow.collect = func(context.Context, int) (ctxdata.Value, error) { <-release; return &ctxdata.Build{}, nil }
	quick := newFake("quick")
	e := engine(t, newClock(), slow, quick)
	e.Budget = 100 * time.Millisecond
	start := time.Now()
	got := e.Resolve(context.Background(), []string{"slow", "quick"})
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v", d)
	}
	s := got["Fslow"].(*ctxdata.Build)
	if s.State != ctxdata.Unavailable || s.Error != "timeout" || s.Sentinel != "[S:slow]" {
		t.Errorf("slow = %+v", s)
	}
	if got["Fquick"].(*ctxdata.Build).State != ctxdata.Fresh {
		t.Errorf("quick = %+v", got["Fquick"])
	}
	if _, ok := ctxcache.Load(e.CachePath).Entries["slow"]; ok {
		t.Error("an abandoned source was cached")
	}
}

func TestSourceTimeoutBeatsBudget(t *testing.T) {
	var gotErr atomic.Value
	f := newFake("x")
	f.collect = func(ctx context.Context, _ int) (ctxdata.Value, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	s := f.source()
	s.Timeout = 50 * time.Millisecond
	s.Sentinel = func(err error) string { gotErr.Store(err); return "s" }
	e := &Engine{Sources: Registry{s}, Budget: 5 * time.Second, Now: time.Now}
	b := e.Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build)
	if b.Error != "timeout" {
		t.Errorf("error = %q", b.Error)
	}
	if err, _ := gotErr.Load().(error); errors.Is(err, ErrBudget) {
		t.Error("a source's own timeout was reported as the budget")
	}
}

func TestBudgetEndGivesSentinelErrBudget(t *testing.T) {
	var gotErr atomic.Value
	f := newFake("x")
	f.collect = func(ctx context.Context, _ int) (ctxdata.Value, error) { <-ctx.Done(); return nil, ctx.Err() }
	s := f.source()
	s.Sentinel = func(err error) string { gotErr.Store(err); return "s" }
	e := &Engine{Sources: Registry{s}, Budget: 50 * time.Millisecond, Now: time.Now}
	e.Resolve(context.Background(), []string{"x"})
	if err, _ := gotErr.Load().(error); !errors.Is(err, ErrBudget) {
		t.Errorf("sentinel error = %v, want ErrBudget", err)
	}
}

func TestNoCachePathNeverCaches(t *testing.T) {
	f := newFake("x")
	e := &Engine{Sources: Registry{f.source()}, Budget: time.Second, Now: time.Now}
	e.Resolve(context.Background(), []string{"x"})
	e.Resolve(context.Background(), []string{"x"})
	if f.calls.Load() != 2 {
		t.Errorf("collected %d times, want 2", f.calls.Load())
	}
}

func TestCacheRoundTripsRealTypes(t *testing.T) {
	when := time.Date(2025, 3, 4, 5, 6, 7, 123456789, time.UTC)
	want := &ctxdata.Git{Branch: "b", BaseLog: []ctxdata.Commit{{SHA: "abc", Subject: "s", Time: when}}, DiffStat: "d"}
	want.State = ctxdata.Fresh
	src := Source{
		Name: "git", Field: "Git",
		New:      func() ctxdata.Value { return &ctxdata.Git{} },
		Collect:  func(context.Context) (ctxdata.Value, error) { return want, nil },
		Sentinel: func(error) string { return "" },
	}
	c := newClock()
	e := &Engine{Sources: Registry{src}, CachePath: filepath.Join(t.TempDir(), "c.json"), Budget: time.Second, Now: c.Now}
	e.Resolve(context.Background(), []string{"git"})
	src.Collect = func(context.Context) (ctxdata.Value, error) { t.Fatal("collected"); return nil, nil }
	e.Sources = Registry{src}
	g := e.Resolve(context.Background(), []string{"git"})["Git"].(*ctxdata.Git)
	if g.Branch != "b" || len(g.BaseLog) != 1 || !g.BaseLog[0].Time.Equal(when) || g.DiffStat != "d" ||
		g.State != ctxdata.Fresh || !g.CollectedAt.Equal(c.Now()) {
		t.Errorf("round trip = %+v", g)
	}
}

func TestCorruptEntryCollects(t *testing.T) {
	f := newFake("x")
	e := engine(t, newClock(), f)
	e.Resolve(context.Background(), []string{"x"})
	_ = ctxcache.Update(e.CachePath, func(cf *ctxcache.File) {
		en := cf.Entries["x"]
		en.Data = []byte(`{"Text": 5}`)
		cf.Entries["x"] = en
	})
	b := e.Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build)
	if f.calls.Load() != 2 || b.Text != "x" {
		t.Errorf("calls=%d value=%+v", f.calls.Load(), b)
	}
}

func TestBudgetEndIsErrBudgetForEverySource(t *testing.T) {
	for i := 0; i < 50; i++ {
		var gotErr atomic.Value
		release := make(chan struct{})
		a := newFake("a")
		a.collect = func(context.Context, int) (ctxdata.Value, error) { <-release; return &ctxdata.Build{}, nil }
		b := newFake("b")
		b.collect = func(ctx context.Context, _ int) (ctxdata.Value, error) { <-ctx.Done(); return nil, ctx.Err() }
		sb := b.source()
		sb.Sentinel = func(err error) string { gotErr.Store(err); return "s" }
		e := &Engine{Sources: Registry{a.source(), sb}, Budget: 20 * time.Millisecond, Now: time.Now}
		e.Resolve(context.Background(), []string{"a", "b"})
		close(release)
		if err, _ := gotErr.Load().(error); !errors.Is(err, ErrBudget) {
			t.Fatalf("iteration %d: sentinel error = %v, want ErrBudget", i, err)
		}
	}
}

func TestSwallowedOwnTimeoutIsNotAccepted(t *testing.T) {
	f := newFake("x")
	f.collect = func(ctx context.Context, _ int) (ctxdata.Value, error) {
		<-ctx.Done() // swallow the deadline and answer anyway
		b := &ctxdata.Build{Text: "late"}
		b.State = ctxdata.Fresh
		return b, nil
	}
	s := f.source()
	s.Timeout = 30 * time.Millisecond
	e := &Engine{Sources: Registry{s}, CachePath: filepath.Join(t.TempDir(), "c.json"), Budget: 5 * time.Second, Now: time.Now}
	b := e.Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build)
	if b.State != ctxdata.Unavailable || b.Text != "" || b.Error != "timeout" {
		t.Errorf("value = %+v", b)
	}
	if _, ok := ctxcache.Load(e.CachePath).Entries["x"]; ok {
		t.Error("a value collected past the source's timeout was cached")
	}
}

func TestValueIsNotCachedWhenTheFingerprintChangesWhileCollecting(t *testing.T) {
	f := newFake("x")
	f.collect = func(_ context.Context, n int) (ctxdata.Value, error) {
		if n == 1 {
			f.fp.Store("b") // a branch switched under the collection
		}
		b := &ctxdata.Build{Text: f.fp.Load().(string)}
		b.State = ctxdata.Fresh
		return b, nil
	}
	e := engine(t, newClock(), f)

	got := e.Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build)
	if got.State != ctxdata.Fresh || got.Text != "b" {
		t.Errorf("value = %+v, want what was collected", got)
	}
	if _, ok := ctxcache.Load(e.CachePath).Entries["x"]; ok {
		t.Fatal("a value collected across a fingerprint change was cached")
	}

	f.fp.Store("a") // switched back
	got = e.Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build)
	if f.calls.Load() != 2 || got.Text != "a" {
		t.Errorf("collected %d times, value %q, want a new collection", f.calls.Load(), got.Text)
	}
	if _, ok := ctxcache.Load(e.CachePath).Entries["x"]; !ok {
		t.Error("a value with a stable fingerprint was not cached")
	}
}

func TestValueIsNotCachedWhenTheSecondFingerprintFails(t *testing.T) {
	f := newFake("x")
	f.collect = func(context.Context, int) (ctxdata.Value, error) {
		f.fpOK.Store(false)
		b := &ctxdata.Build{}
		b.State = ctxdata.Fresh
		return b, nil
	}
	e := engine(t, newClock(), f)

	e.Resolve(context.Background(), []string{"x"})
	if _, ok := ctxcache.Load(e.CachePath).Entries["x"]; ok {
		t.Error("cached although the state could not be read after collecting")
	}
}

func TestRefreshCollectsOverAUsableEntryAndCachesTheResult(t *testing.T) {
	f := newFake("x")
	e := engine(t, newClock(), f)
	e.Resolve(context.Background(), []string{"x"})
	_ = ctxcache.Update(e.CachePath, func(cf *ctxcache.File) {
		en := cf.Entries["x"]
		en.Data = []byte(`{"State": "fresh", "Text": "wrong"}`)
		cf.Entries["x"] = en
	})
	e.Refresh = true
	b := e.Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build)
	if f.calls.Load() != 2 || b.Text != "x" {
		t.Fatalf("calls=%d value=%+v", f.calls.Load(), b)
	}
	e.Refresh = false
	if b := e.Resolve(context.Background(), []string{"x"})["Fx"].(*ctxdata.Build); f.calls.Load() != 2 || b.Text != "x" {
		t.Errorf("after refresh: calls=%d value=%+v", f.calls.Load(), b)
	}
}

// TestADropDuringACollectionStaysDropped is a forget that lands while a
// render is still waiting for another source: the forget touches the stamp
// and drops the cached entry, and the render, which collected the old value
// and checked its fingerprint before the forget, must not write it back.
func TestADropDuringACollectionStaysDropped(t *testing.T) {
	dir := t.TempDir()
	path := ctxcache.PathFor(dir, t.TempDir())
	checked, release := make(chan struct{}), make(chan struct{})
	var fps atomic.Int32
	mem := newFake("memory")
	mem.collect = func(context.Context, int) (ctxdata.Value, error) {
		b := &ctxdata.Build{Text: "old"}
		b.State = ctxdata.Fresh
		return b, nil
	}
	mem.rule.Fingerprint = func(context.Context) (string, bool) {
		sum := ctxcache.StampSum(dir, "memory")
		if fps.Add(1) == 2 { // the check after collecting
			close(checked)
		}
		return sum, true
	}
	slow := newFake("slow")
	slow.collect = func(context.Context, int) (ctxdata.Value, error) {
		<-release
		b := &ctxdata.Build{Text: "s"}
		b.State = ctxdata.Fresh
		return b, nil
	}
	e := &Engine{Sources: Registry{mem.source(), slow.source()}, CachePath: path, Budget: 5 * time.Second, Now: time.Now}
	done := make(chan struct{})
	go func() { e.Resolve(context.Background(), []string{"memory", "slow"}); close(done) }()

	<-checked
	if err := ctxcache.Touch(dir, "memory"); err != nil {
		t.Fatal(err)
	}
	if err := ctxcache.Drop(dir, "memory"); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-done
	f := ctxcache.Load(path)
	if _, ok := f.Entries["memory"]; ok {
		t.Errorf("the old value was written back: %s", f.Entries["memory"].Data)
	}
	if _, ok := f.Entries["slow"]; !ok {
		t.Errorf("the other source was not cached: %v", f.Entries)
	}
}
