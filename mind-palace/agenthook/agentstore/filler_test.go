package agentstore_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

func fillAdapters() map[string]agenthook.Adapter {
	return map[string]agenthook.Adapter{"claude-code": claudecode.New(), "codex": codex.New()}
}

func storedEvents(t *testing.T, s session.Store) []session.Doc {
	t.Helper()
	full, err := s.FullSession(context.Background(), "acc", "s1")
	if err != nil {
		t.Fatal(err)
	}
	docs, _ := full["hook_events"].([]session.Doc)
	if docs == nil {
		if raw, ok := full["hook_events"].([]any); ok {
			for _, r := range raw {
				docs = append(docs, r.(session.Doc))
			}
		}
	}
	return docs
}

func seed(t *testing.T, s session.Store, evs ...session.Doc) {
	t.Helper()
	ctx := context.Background()
	if err := s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc"}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		ev["session_id"], ev["account_id"] = "s1", "acc"
		if err := s.InsertHookEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFillerFillsExistingEvents(t *testing.T) {
	s := memsession.New()
	seed(t, s,
		session.Doc{"hook_event_name": "UserPromptSubmit", "prompt": "a"},
		session.Doc{"hook_event_name": "UserPromptSubmit", "prompt": "b"},
		session.Doc{"hook_event_name": "Stop"},
		session.Doc{"hook_event_name": "Stop", "clued_agent": "codex"},
		session.Doc{"hook_event_name": session.MemoryEventName, "memory": session.Doc{"kind": "entry"}},
	)
	f := &agentstore.Filler{Store: s, Adapters: fillAdapters(), Batch: 2}
	var seen []int
	n, err := f.Pass(context.Background(), func(done int) { seen = append(seen, done) })
	if err != nil || n != 5 {
		t.Fatalf("Pass = %d, %v; want 5", n, err)
	}
	if len(seen) != 3 || seen[2] != 5 {
		t.Errorf("progress = %v, want one call per page of two ending at 5", seen)
	}
	agents := map[string]int{}
	for _, d := range storedEvents(t, s) {
		ae := d.Map("agent_event")
		if ae["v"] == nil {
			t.Fatalf("no projection: %v", d)
		}
		agents[ae["agent"].(string)]++
		if d["hook_event_name"] == session.MemoryEventName && (ae["agent"] != agenthook.AgentClued || ae["kind"] != "other") {
			t.Errorf("memory record = %v", ae)
		}
	}
	if agents["claude-code"] != 3 || agents["codex"] != 1 || agents[agenthook.AgentClued] != 1 {
		t.Errorf("agents = %v", agents)
	}
	if n, err := f.Pass(context.Background(), nil); n != 0 || err != nil {
		t.Errorf("second Pass = %d, %v", n, err)
	}
}

func TestFillerFindsEventsInsertedAfterAPass(t *testing.T) {
	s := memsession.New()
	seed(t, s, session.Doc{"hook_event_name": "Stop"})
	f := &agentstore.Filler{Store: s, Adapters: fillAdapters()}
	if n, err := f.Pass(context.Background(), nil); n != 1 || err != nil {
		t.Fatalf("first Pass = %d, %v", n, err)
	}
	seed(t, s, session.Doc{"hook_event_name": "Stop"}) // an older writer
	if n, err := f.Pass(context.Background(), nil); n != 1 || err != nil {
		t.Errorf("second Pass = %d, %v; want the late event", n, err)
	}
}

// The brief's payload ({"tool_input": "not an object"}) is decoded by the
// Claude Code adapter without error (a tool.pre with an unclassified tool),
// so it is projected, not "other"; what falls back to kind other with the
// native name is an unknown agent or a payload the adapter refuses.
func TestFillerUndecodablePayloadGetsOther(t *testing.T) {
	s := memsession.New()
	seed(t, s,
		session.Doc{"hook_event_name": "PreToolUse", "tool_input": "not an object"},
		session.Doc{"hook_event_name": "PreToolUse", "clued_agent": "nope"},
		session.Doc{"hook_event_name": "PreToolUse", "tool_input": make(chan int)},
	)
	f := &agentstore.Filler{Store: s, Adapters: fillAdapters()}
	if n, err := f.Pass(context.Background(), nil); n != 3 || err != nil {
		t.Fatalf("Pass = %d, %v", n, err)
	}
	docs := storedEvents(t, s)
	if ae := docs[0].Map("agent_event"); ae["v"] == nil || ae["agent"] != "claude-code" {
		t.Errorf("a non-object tool_input = %v", ae)
	}
	for _, d := range docs[1:] {
		ae := d.Map("agent_event")
		if ae["kind"] != "other" || ae["native"] != "PreToolUse" {
			t.Errorf("agent_event = %v", ae)
		}
	}
	if n, err := f.Pass(context.Background(), nil); n != 0 || err != nil {
		t.Errorf("second Pass = %d, %v; want 0", n, err)
	}
}

// countingStore counts the true results of SetHookEventFieldIfAbsent.
type countingStore struct {
	session.Store
	wrote atomic.Int64
}

func (c *countingStore) SetHookEventFieldIfAbsent(ctx context.Context, id any, field string, v any) (bool, error) {
	ok, err := c.Store.SetHookEventFieldIfAbsent(ctx, id, field, v)
	if ok {
		c.wrote.Add(1)
	}
	return ok, err
}

func TestTwoFillersWriteEachEventOnce(t *testing.T) {
	cs := &countingStore{Store: memsession.New()}
	const events = 200
	var evs []session.Doc
	for range events {
		evs = append(evs, session.Doc{"hook_event_name": "Stop"})
	}
	seed(t, cs, evs...)
	var wg sync.WaitGroup
	var total atomic.Int64
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := (&agentstore.Filler{Store: cs, Adapters: fillAdapters(), Batch: 7}).Pass(context.Background(), nil)
			if err != nil {
				t.Error(err)
			}
			total.Add(int64(n))
		}()
	}
	wg.Wait()
	if got := cs.wrote.Load(); got != events {
		t.Errorf("true writes = %d, want %d", got, events)
	}
	if total.Load() != events {
		t.Errorf("fillers reported %d filled, want %d (no double count)", total.Load(), events)
	}
}

// records is a slog.Handler that keeps every record at every level.
type records struct {
	mu   sync.Mutex
	list []slog.Record
}

func (r *records) Enabled(context.Context, slog.Level) bool { return true }
func (r *records) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, rec)
	return nil
}
func (r *records) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *records) WithGroup(string) slog.Handler      { return r }

func (r *records) wait(t *testing.T, n int) []slog.Record {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		got := append([]slog.Record(nil), r.list...)
		r.mu.Unlock()
		if len(got) >= n {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("fewer than %d log records", n)
	return nil
}

// runFor runs the filler until log holds n records and returns them.
func runFor(t *testing.T, f *agentstore.Filler, log *records, n int) []slog.Record {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.Run(ctx) }()
	got := log.wait(t, n)
	cancel()
	<-done
	return got
}

func TestFillerRunLogsTheFirstPassAtInfoEvenWhenItFilledNothing(t *testing.T) {
	log := &records{}
	f := &agentstore.Filler{Store: memsession.New(), Adapters: fillAdapters(), Interval: 5 * time.Millisecond, Logger: slog.New(log)}
	got := runFor(t, f, log, 2)
	if got[0].Level != slog.LevelInfo || got[0].Message != "agent_event fill: filled 0 events (first pass)" {
		t.Errorf("first record = %v %q, want Info and the first pass's count", got[0].Level, got[0].Message)
	}
	if got[1].Level != slog.LevelDebug || got[1].Message != "agent_event fill: filled 0 events" {
		t.Errorf("second record = %v %q, want a later empty pass at Debug", got[1].Level, got[1].Message)
	}
}

type failingFill struct{ session.Store }

func (failingFill) HookEventsWithout(context.Context, string, any, int) ([]session.Doc, error) {
	return nil, errors.New("store down")
}

func TestFillerRunLogsAFailedPassAtWarn(t *testing.T) {
	log := &records{}
	f := &agentstore.Filler{Store: failingFill{memsession.New()}, Adapters: fillAdapters(), Interval: time.Hour, Logger: slog.New(log)}
	got := runFor(t, f, log, 1)
	if got[0].Level != slog.LevelWarn || got[0].Message != "agent_event fill: store down" {
		t.Errorf("record = %v %q, want Warn and the error", got[0].Level, got[0].Message)
	}
}
