package ingest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// relayed leaves an event as hooks/event-relay does: as it came, in a file
// of its own whose time is the event's.
func relayed(t *testing.T, svc *Service, name, body string, at time.Time) {
	t.Helper()
	p := svc.WALPath + "." + name + ".event"
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) flush(t *testing.T) {
	t.Helper()
	if err := f.svc.FlushWAL(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func timeIn(d session.Doc, key string) time.Time {
	at, _ := d[key].(time.Time)
	return at
}

// An event of hooks/event-relay is stored as if it had come at its own time:
// with the account and the host, and with its session.
func TestAReplayedRelayEventHasItsAccountAndSession(t *testing.T) {
	f := newFixture(t)
	repo := filepath.Join(f.tmp, "repo")
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	relayed(t, f.svc, "1-1", `{"session_id":"s1","hook_event_name":"UserPromptSubmit","prompt":"hi","cwd":"`+filepath.ToSlash(repo)+`","transcript_path":"/t/s1.jsonl","clued_memory":"off"}`, at)
	f.flush(t)
	evs := hookEvents(t, f.store)
	if len(evs) != 2 || evs[0]["account_id"] != testAccount || hostname(evs[0]) != "test-host" || !timeIn(evs[0], "created_at").Equal(at) {
		t.Fatalf("events %v, want the event with the account, the host and the time %v, and its state change", evs, at)
	}
	d := sessionDoc(f.store, "s1")
	if d == nil {
		t.Fatal("the session has no record")
	}
	if d["transcript_path"] != "/t/s1.jsonl" || d["git_branch"] != "main" || hostname(d) != "test-host" || d["memory"] != "off" || d["live_state"] != "working" ||
		!timeIn(d, "last_seen").Equal(at) || !timeIn(d, "live_state_at").Equal(at) {
		t.Errorf("session = %v, want it as at the time of the event", d)
	}
}

// What Handle stamped before the event was buffered stays, and a session that
// the store did not take then is stored now.
func TestAReplayedEventKeepsItsStamps(t *testing.T) {
	f := newFixture(t)
	if err := f.svc.AppendWAL(session.Doc{"session_id": "s1", "hook_event_name": "Stop", "account_id": "earlier",
		"host": map[string]any{"hostname": "earlier-host"}, "created_at": "2026-01-02T03:04:05Z"}); err != nil {
		t.Fatal(err)
	}
	f.flush(t)
	ev := hookEvents(t, f.store)[0]
	if ev["account_id"] != "earlier" || hostname(ev) != "earlier-host" || !timeIn(ev, "created_at").Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("event = %v, want its own stamps", ev)
	}
	if d := sessionDoc(f.store, "s1"); d == nil || d["live_state"] != "waiting" {
		t.Errorf("session = %v, want it waiting", d)
	}
}

// An old event changes nothing that a newer one said of the session.
func TestAnOldEventLeavesTheNewerState(t *testing.T) {
	f := newFixture(t)
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": "SessionEnd", "cwd": "/new"})
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": session.LimitsEventName, "model": map[string]any{"id": "new-model"}})
	before := sessionDoc(f.store, "s1")
	old := time.Now().Add(-time.Hour)
	relayed(t, f.svc, "1-1", `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"Bash","cwd":"/old"}`, old)
	relayed(t, f.svc, "2-2", `{"session_id":"s1","hook_event_name":"`+session.LimitsEventName+`","model":{"id":"old-model"}}`, old.Add(time.Second))
	f.flush(t)
	after := sessionDoc(f.store, "s1")
	for _, key := range []string{"live_state", "cwd", "model"} {
		if after[key] != before[key] || after[key] == nil {
			t.Errorf("%s = %v, want %v", key, after[key], before[key])
		}
	}
	if !timeIn(after, "last_seen").Equal(timeIn(before, "last_seen")) {
		t.Errorf("last_seen = %v, want %v", after["last_seen"], before["last_seen"])
	}
	if n := stored(t, f.store)["s1"]; n < 4 {
		t.Errorf("%d events are stored, want the old ones too", n)
	}
}

// Events that waited together drive the session as they did one by one.
func TestReplayedEventsDriveTheSession(t *testing.T) {
	f := newFixture(t)
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	relayed(t, f.svc, "9-1", `{"session_id":"s1","hook_event_name":"UserPromptSubmit"}`, at)
	relayed(t, f.svc, "8-2", `{"session_id":"s1","hook_event_name":"`+session.LimitsEventName+`","model":{"id":"m1"}}`, at.Add(time.Second))
	relayed(t, f.svc, "7-3", `{"session_id":"s1","hook_event_name":"Stop"}`, at.Add(2*time.Second))
	relayed(t, f.svc, "6-4", `{"session_id":"../s2","hook_event_name":"Stop"}`, at)
	relayed(t, f.svc, "5-5", `{"hook_event_name":"Stop"}`, at)
	f.flush(t)
	if got := stateChanges(t, f.store); len(got) != 2 || got[0] != ">working:UserPromptSubmit" || got[1] != "working>waiting:Stop" {
		t.Errorf("state changes %v", got)
	}
	if d := sessionDoc(f.store, "s1"); d["model"] != "m1" || !timeIn(d, "last_seen").Equal(at.Add(2*time.Second)) {
		t.Errorf("session = %v, want the model m1, last seen with the Stop", d)
	}
	for _, ev := range hookEvents(t, f.store) {
		if ev["hook_event_name"] == session.LimitsEventName && ev["live_state"] != "working" {
			t.Errorf("the sample has the state %v, want working", ev["live_state"])
		}
	}
	if n := stored(t, f.store); n["../s2"] != 1 || n[""] != 1 || sessionDoc(f.store, "../s2") != nil {
		t.Errorf("stored %v; want the events without a usable session id too, and no session for them", n)
	}
}

// lookupsFail is a store that answers no session.
type lookupsFail struct {
	session.Store
	err error
}

func (l lookupsFail) GetSession(context.Context, string, string) (session.Doc, error) {
	return nil, l.err
}

// A store that times out on the session keeps the event; another failure of
// the session costs a log line and not the event.
func TestAReplayWhoseSessionFails(t *testing.T) {
	logs := &syncBuffer{}
	mem := memsession.New()
	svc, _ := newService(t, lookupsFail{mem, context.DeadlineExceeded}, logs)
	relayed(t, svc, "1-1", `{"session_id":"s1","hook_event_name":"Stop"}`, time.Now())
	if err := svc.FlushWAL(context.Background()); err != nil || len(stored(t, mem)) != 0 {
		t.Fatalf("stored %v, %v; want the event to wait", stored(t, mem), err)
	}
	svc.Store = lookupsFail{mem, errors.New("odd")}
	if err := svc.FlushWAL(context.Background()); err != nil || stored(t, mem)["s1"] != 1 {
		t.Fatalf("stored %v, %v; want the event", stored(t, mem), err)
	}
	if out := logs.String(); out == "" {
		t.Error("nothing was logged")
	}
}

// duringInsert is a store in which something happens while an event is stored.
type duringInsert struct {
	session.Store
	do func(ev session.Doc)
}

func (d duringInsert) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	d.do(ev)
	return d.Store.InsertHookEvent(ctx, ev)
}

// A hook that runs during the replay is newer than what waited: neither its
// model nor its time goes back.
func TestAHookDuringTheReplayKeepsItsState(t *testing.T) {
	f := newFixture(t)
	old := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": "SessionStart"})
	if err := f.store.UpsertSession(context.Background(), session.Session{SessionID: "s1", AccountID: testAccount, LastSeen: old.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	relayed(t, f.svc, "1-1", `{"session_id":"s1","hook_event_name":"`+session.LimitsEventName+`","model":{"id":"old-model"}}`, old)
	hook := otherProcess(f.svc, f.store)
	f.svc.Store = duringInsert{f.store, func(ev session.Doc) {
		if modelOf(nil, ev) != "old-model" {
			return
		}
		if _, err := hook.Handle(context.Background(), session.Doc{"session_id": "s1", "hook_event_name": session.LimitsEventName, "model": map[string]any{"id": "new-model"}}); err != nil {
			t.Error(err)
		}
	}}
	f.flush(t)
	d := sessionDoc(f.store, "s1")
	if d["model"] != "new-model" || time.Since(timeIn(d, "last_seen")) > time.Minute {
		t.Errorf("model %v, last seen %v; want what the hook said", d["model"], d["last_seen"])
	}
	if n := stored(t, f.store)["s1"]; n < 3 {
		t.Errorf("%d events are stored, want the old one too", n)
	}
}
