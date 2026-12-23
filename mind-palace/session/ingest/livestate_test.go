package ingest

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

func stateChanges(t *testing.T, s session.Store) []string {
	t.Helper()
	var out []string
	for _, ev := range hookEvents(t, s) {
		if ev["hook_event_name"] == session.StateChangedEventName {
			from, _ := ev.String("from")
			to, _ := ev.String("to")
			reason, _ := ev.String("reason")
			out = append(out, from+">"+to+":"+reason)
		}
	}
	return out
}

func TestHookSequenceDrivesTheLiveState(t *testing.T) {
	f := newFixture(t)
	steps := []struct {
		ev   session.Doc
		want string
	}{
		{session.Doc{"session_id": "s1", "hook_event_name": "SessionStart", "cwd": "/tmp"}, ""},
		{session.Doc{"session_id": "s1", "hook_event_name": "UserPromptSubmit"}, "working"},
		{session.Doc{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "Bash"}, "working"},
		{session.Doc{"session_id": "s1", "hook_event_name": "PostToolUse", "tool_name": "Bash"}, "working"},
		{session.Doc{"session_id": "s1", "hook_event_name": "Stop"}, "waiting"},
		{session.Doc{"session_id": "s1", "hook_event_name": "UserPromptSubmit"}, "working"},
		{session.Doc{"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "AskUserQuestion"}, "waiting"},
		{session.Doc{"session_id": "s1", "hook_event_name": "SessionEnd"}, "ended"},
	}
	for i, s := range steps {
		f.handle(t, s.ev)
		got, _ := sessionDoc(f.store, "s1").String("live_state")
		if got != s.want {
			t.Errorf("after step %d (%s): live_state = %q, want %q", i, s.ev["hook_event_name"], got, s.want)
		}
	}
	doc := sessionDoc(f.store, "s1")
	if doc["live_state_reason"] != "SessionEnd" || doc["live_state_at"] == nil {
		t.Errorf("session = %v", doc)
	}
	want := []string{">working:UserPromptSubmit", "working>waiting:Stop", "waiting>working:UserPromptSubmit", "working>waiting:PreToolUse:AskUserQuestion", "waiting>ended:SessionEnd"}
	got := stateChanges(t, f.store)
	if len(got) != len(want) {
		t.Fatalf("changes = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("change %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestLimitsSampleCarriesTheLiveState(t *testing.T) {
	f := newFixture(t)
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": "UserPromptSubmit", "cwd": "/tmp"})
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": session.LimitsEventName, "context_window": map[string]any{"used_percentage": 5}})
	// A fresh service (the relay) reads the state from the store.
	fresh, _ := newService(t, f.store, f.logs)
	if _, err := fresh.Handle(t.Context(), session.Doc{"session_id": "s1", "hook_event_name": session.LimitsEventName, "context_window": map[string]any{"used_percentage": 6}}); err != nil {
		t.Fatal(err)
	}
	f.handle(t, session.Doc{"hook_event_name": session.LimitsEventName})
	var states []any
	for _, ev := range hookEvents(t, f.store) {
		if ev["hook_event_name"] == session.LimitsEventName {
			states = append(states, ev["live_state"])
		}
	}
	if len(states) != 3 || states[0] != "working" || states[1] != "working" || states[2] != nil {
		t.Errorf("live_state on samples = %v", states)
	}
}

// slowUpsert is a real store whose session upserts wait for release, and
// which reports the first live-state or git-info write on tried.
type slowUpsert struct {
	session.Store
	release chan struct{}
	tried   chan struct{}
	once    sync.Once
}

func (s *slowUpsert) UpsertSession(ctx context.Context, sess session.Session) error {
	<-s.release
	return s.Store.UpsertSession(ctx, sess)
}

func (s *slowUpsert) SetLiveState(ctx context.Context, accountID, sessionID, state, reason string, at time.Time) (string, bool, error) {
	s.once.Do(func() { close(s.tried) })
	return s.Store.SetLiveState(ctx, accountID, sessionID, state, reason, at)
}

func (s *slowUpsert) SetGitInfoIfMissing(ctx context.Context, accountID, sessionID, origin, branch string) error {
	s.once.Do(func() { close(s.tried) })
	return s.Store.SetGitInfoIfMissing(ctx, accountID, sessionID, origin, branch)
}

// The daemon detaches the first-sight upsert and the live-state write of
// the same event onto goroutines of their own; the state must not be lost
// when the upsert is the slower of the two.
func TestFirstEventStateWaitsForTheSessionUpsert(t *testing.T) {
	logs := &syncBuffer{}
	store := &slowUpsert{Store: memsession.New(), release: make(chan struct{}), tried: make(chan struct{})}
	svc, _ := newService(t, store, logs)
	var bg sync.WaitGroup
	svc.Detach = func(run func(ctx context.Context)) { bg.Go(func() { run(t.Context()) }) }

	if _, err := svc.Handle(t.Context(), session.Doc{"session_id": "s1", "hook_event_name": "Stop", "cwd": "/tmp"}); err != nil {
		t.Fatal(err)
	}
	// Give the state write the chance to run first: it reaches the store at
	// once when it does not wait for the upsert, and never when it does.
	select {
	case <-store.tried:
	case <-time.After(100 * time.Millisecond):
	}
	close(store.release)
	bg.Wait()

	if got, _ := sessionDoc(store.Store, "s1").String("live_state"); got != "waiting" {
		t.Errorf("live_state = %q, want waiting", got)
	}
	if got := stateChanges(t, store.Store); len(got) != 1 || got[0] != ">waiting:Stop" {
		t.Errorf("changes = %v, want [>waiting:Stop]", got)
	}
	if out := logs.String(); out != "" {
		t.Errorf("unexpected log output:\n%s", out)
	}
}

// A session first seen without a cwd gets its git info from a later event;
// that fill must not run before the first-sight upsert, or it matches no
// session and the info is lost for good.
func TestLateGitInfoWaitsForTheSessionUpsert(t *testing.T) {
	logs := &syncBuffer{}
	store := &slowUpsert{Store: memsession.New(), release: make(chan struct{}), tried: make(chan struct{})}
	svc, tmp := newService(t, store, logs)
	var bg sync.WaitGroup
	svc.Detach = func(run func(ctx context.Context)) { bg.Go(func() { run(t.Context()) }) }

	for _, ev := range []session.Doc{
		{"session_id": "s1", "hook_event_name": "SessionStart"},
		{"session_id": "s1", "hook_event_name": "Notification", "cwd": filepath.Join(tmp, "repo")},
	} {
		if _, err := svc.Handle(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
	// Give the fill the chance to run first: it reaches the store at once
	// when it does not wait for the upsert, and never when it does.
	select {
	case <-store.tried:
	case <-time.After(100 * time.Millisecond):
	}
	close(store.release)
	bg.Wait()

	sd := sessionDoc(store.Store, "s1")
	if sd == nil || sd["git_origin"] != "https://github.com/test/repo.git" || sd["git_branch"] != "main" {
		t.Errorf("session = %v, want the git info of the later event", sd)
	}
	if out := logs.String(); out != "" {
		t.Errorf("unexpected log output:\n%s", out)
	}
}

func TestCodexHookSequenceDrivesTheLiveState(t *testing.T) {
	f := newFixture(t)
	for _, step := range []struct{ native, want string }{
		{"rec_user_prompt_submit", "working"},
		{"rec_stop", "waiting"},
		{"rec_session_end", "ended"},
	} {
		raw, err := os.ReadFile("../../agenthook/codex/testdata/payloads/" + step.native + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var ev session.Doc
		if err := json.Unmarshal(raw, &ev); err != nil {
			t.Fatal(err)
		}
		ev["clued_agent"] = "codex"
		tr := f.handle(t, ev)
		if tr.Event == nil || tr.Event.Agent != "codex" {
			t.Fatalf("%s: Tracked.Event = %+v", step.native, tr.Event)
		}
		if got, _ := sessionDoc(f.store, tr.SessionID).String("live_state"); got != step.want {
			t.Errorf("after %s: live_state = %q, want %q", step.native, got, step.want)
		}
	}
}

func TestACluedRecordHasNoDecodedEvent(t *testing.T) {
	f := newFixture(t)
	tr := f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": session.LimitsEventName})
	if tr.Event != nil {
		t.Errorf("Tracked.Event = %+v, want nil", tr.Event)
	}
}
