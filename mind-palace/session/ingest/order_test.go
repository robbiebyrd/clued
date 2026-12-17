package ingest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/ingest"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionevents"
)

const account = "acc-order"

// logBuffer is a log sink safe for the detached writes.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func orderService(t *testing.T, store session.Store, logs *logBuffer) *ingest.Service {
	return &ingest.Service{
		Store:     store,
		AccountID: account,
		Logger:    slog.New(slog.NewTextHandler(logs, nil)),
		WALPath:   filepath.Join(t.TempDir(), "events.wal"),
	}
}

func storedEvents(t *testing.T, s session.Store) []session.Doc {
	t.Helper()
	docs, err := s.Unenriched(context.Background(), "hook_events", "none", 1000)
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

func liveState(t *testing.T, s session.Store) string {
	t.Helper()
	d, err := s.GetSession(context.Background(), account, "s1")
	if err != nil {
		t.Fatal(err)
	}
	state, _ := d.String("live_state")
	return state
}

// published records the session.state_changed events, as "from>to".
type published struct {
	mu  sync.Mutex
	got []string
}

func (p *published) Publish(e events.CloudEvent) {
	if e.Type != "cloud.clued.session.state_changed" {
		return
	}
	var d struct{ From, To string }
	_ = json.Unmarshal(e.Data, &d)
	p.mu.Lock()
	p.got = append(p.got, d.From+">"+d.To)
	p.mu.Unlock()
}

func (p *published) all() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.got...)
}

// changesAsPublished is the stored SessionStateChanged events as "from>to",
// oldest first.
func changesAsPublished(t *testing.T, s session.Store) []string {
	t.Helper()
	var out []string
	for _, ev := range storedEvents(t, s) {
		if ev["hook_event_name"] == session.StateChangedEventName {
			from, _ := ev.String("from")
			to, _ := ev.String("to")
			out = append(out, from+">"+to)
		}
	}
	return out
}

// Two state events of one session whose writes the daemon runs on
// goroutines started in reverse order (the later event's first) still
// reach the store in event order: both changes are recorded and published,
// in order, and the session ends in the later event's state.
func TestStateWritesOfASessionApplyInEventOrder(t *testing.T) {
	logs := &logBuffer{}
	base := memsession.New()
	pub := &published{}
	store := sessionevents.Wrap(base, pub, sessionevents.Options{})
	svc := orderService(t, store, logs)
	if _, err := svc.Handle(t.Context(), session.Doc{"session_id": "s1", "hook_event_name": "SessionStart", "cwd": "/tmp"}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var held []func(context.Context)
	svc.Detach = func(run func(ctx context.Context)) {
		mu.Lock()
		held = append(held, run)
		mu.Unlock()
	}
	for _, ev := range []session.Doc{
		{"session_id": "s1", "hook_event_name": "UserPromptSubmit"},
		{"session_id": "s1", "hook_event_name": "PermissionRequest"},
	} {
		if _, err := svc.Handle(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
	var bg sync.WaitGroup
	for i := len(held) - 1; i >= 0; i-- {
		bg.Go(func() { held[i](t.Context()) })
		time.Sleep(10 * time.Millisecond)
	}
	bg.Wait()
	if err := store.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := liveState(t, base); got != "waiting" {
		t.Errorf("live_state = %q, want waiting", got)
	}
	want := []string{">working", "working>waiting"}
	if got := changesAsPublished(t, base); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("stored changes = %v, want %v", got, want)
	}
	if got := pub.all(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("published state_changed = %v, want %v", got, want)
	}
	if out := logs.String(); out != "" {
		t.Errorf("unexpected log output:\n%s", out)
	}
}

// Many state events of one session handled at once, each write detached:
// the session ends in the state of the event stored last, and the
// published state_changed events are exactly the stored changes, in order,
// each starting where the one before ended.
func TestConcurrentStateEventsEndInTheLatestEventsState(t *testing.T) {
	logs := &logBuffer{}
	base := memsession.New()
	pub := &published{}
	store := sessionevents.Wrap(base, pub, sessionevents.Options{})
	svc := orderService(t, store, logs)
	var bg sync.WaitGroup
	svc.Detach = func(run func(ctx context.Context)) { bg.Go(func() { run(t.Context()) }) }

	names := []string{"UserPromptSubmit", "Stop", "PreToolUse", "PermissionRequest", "PostToolUse", "Stop"}
	var handlers sync.WaitGroup
	start := make(chan struct{})
	for i := range 24 {
		handlers.Go(func() {
			<-start
			ev := session.Doc{"session_id": "s1", "hook_event_name": names[i%len(names)], "cwd": "/tmp"}
			if _, err := svc.Handle(t.Context(), ev); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	handlers.Wait()
	bg.Wait()
	if err := store.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	var latest time.Time
	var wantState string
	for _, ev := range storedEvents(t, base) {
		name, _ := ev.String("hook_event_name")
		at, _ := ev["created_at"].(time.Time)
		state := map[string]string{"UserPromptSubmit": "working", "PreToolUse": "working", "PostToolUse": "working", "Stop": "waiting", "PermissionRequest": "waiting"}[name]
		if state != "" && !at.Before(latest) {
			latest, wantState = at, state
		}
	}
	if got := liveState(t, base); got != wantState {
		t.Errorf("live_state = %q, want %q (the state of the event stored last)", got, wantState)
	}
	stored := changesAsPublished(t, base)
	if got := pub.all(); fmt.Sprint(got) != fmt.Sprint(stored) {
		t.Errorf("published %v, stored %v", got, stored)
	}
	prev := ""
	for i, c := range stored {
		from, to, _ := strings.Cut(c, ">")
		if from != prev {
			t.Errorf("change %d = %q does not start at %q", i, c, prev)
		}
		prev = to
	}
	if prev != wantState {
		t.Errorf("last change ends in %q, want %q", prev, wantState)
	}
	if out := logs.String(); out != "" {
		t.Errorf("unexpected log output:\n%s", out)
	}
}
