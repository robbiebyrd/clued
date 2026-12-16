package ctxsource

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxcache"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

// warmEngine is engine with the given sources marked for warming.
func warmEngine(t *testing.T, c *clock, warm, cold []*fakeSource) *Engine {
	e := engine(t, c, append(append([]*fakeSource{}, warm...), cold...)...)
	for i := range warm {
		e.Sources[i].Warm = true
	}
	return e
}

func mustWarm(t *testing.T, e *Engine) {
	t.Helper()
	if err := e.Warm(context.Background()); err != nil {
		t.Fatalf("Warm: %v", err)
	}
}

func TestWarmCollectsOnlyStaleWarmSources(t *testing.T) {
	w, cold := newFake("w"), newFake("cold")
	c := newClock()
	e := warmEngine(t, c, []*fakeSource{w}, []*fakeSource{cold})

	mustWarm(t, e)
	if w.calls.Load() != 1 || cold.calls.Load() != 0 {
		t.Fatalf("collected warm %d, cold %d times, want 1 and 0", w.calls.Load(), cold.calls.Load())
	}
	if _, ok := ctxcache.Load(e.CachePath).Entries["w"]; !ok {
		t.Fatal("the warmed value is not cached")
	}
	c.Add(3 * time.Second)
	mustWarm(t, e)
	if w.calls.Load() != 1 {
		t.Errorf("a source that is not stale was collected again")
	}
	w.fp.Store("b")
	c.Add(3 * time.Second)
	mustWarm(t, e)
	if w.calls.Load() != 2 {
		t.Errorf("a stale source was collected %d times, want 2", w.calls.Load())
	}
}

func TestWarmDoesNothingWithinTwoSecondsOfTheLast(t *testing.T) {
	w := newFake("w")
	c := newClock()
	e := warmEngine(t, c, []*fakeSource{w}, nil)

	mustWarm(t, e)
	w.fp.Store("b")
	c.Add(2*time.Second - time.Nanosecond)
	mustWarm(t, e)
	if w.calls.Load() != 1 {
		t.Fatalf("collected %d times within 2 s, want 1", w.calls.Load())
	}
	c.Add(time.Nanosecond)
	mustWarm(t, e)
	if w.calls.Load() != 2 {
		t.Fatalf("collected %d times after 2 s, want 2", w.calls.Load())
	}
}

func TestConcurrentWarmsCollectOnce(t *testing.T) {
	w := newFake("w")
	w.collect = func(context.Context, int) (ctxdata.Value, error) {
		time.Sleep(50 * time.Millisecond)
		b := &ctxdata.Build{}
		b.State = ctxdata.Fresh
		return b, nil
	}
	e := warmEngine(t, newClock(), []*fakeSource{w}, nil)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := e.Warm(context.Background()); err != nil {
				t.Errorf("Warm: %v", err)
			}
		}()
	}
	wg.Wait()
	if w.calls.Load() != 1 {
		t.Fatalf("collected %d times, want 1", w.calls.Load())
	}
}

func TestWarmReportsAFailureWithoutItsText(t *testing.T) {
	w := newFake("w")
	w.collect = func(context.Context, int) (ctxdata.Value, error) {
		return nil, errors.New("token sk-secret rejected for PLAN BODY")
	}
	e := warmEngine(t, newClock(), []*fakeSource{w}, nil)

	err := e.Warm(context.Background())
	if err == nil || !strings.Contains(err.Error(), "w unavailable (failed)") {
		t.Fatalf("Warm = %v, want the source named", err)
	}
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "PLAN BODY") {
		t.Errorf("the error carries the source's text: %v", err)
	}
	if _, ok := ctxcache.Load(e.CachePath).Entries["w"]; ok {
		t.Error("an unavailable value was cached")
	}
}

func TestWarmReportsACacheThatCannotBeWritten(t *testing.T) {
	w := newFake("w")
	e := warmEngine(t, newClock(), []*fakeSource{w}, nil)
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e.CachePath = filepath.Join(blocker, "c.json")

	if err := e.Warm(context.Background()); err == nil {
		t.Fatal("Warm = nil, want the write failure")
	}
	if w.calls.Load() != 0 {
		t.Errorf("collected %d times for a cache that cannot be written", w.calls.Load())
	}
}

func TestWarmWithoutACacheDoesNothing(t *testing.T) {
	w := newFake("w")
	e := warmEngine(t, newClock(), []*fakeSource{w}, nil)
	e.CachePath = ""

	mustWarm(t, e)
	if w.calls.Load() != 0 {
		t.Errorf("collected %d times with no cache to warm", w.calls.Load())
	}
}
