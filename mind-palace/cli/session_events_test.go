package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

type eventRecorder struct {
	mu  sync.Mutex
	got []events.CloudEvent
}

func (r *eventRecorder) Publish(e events.CloudEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, e)
}

func (r *eventRecorder) all() []events.CloudEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]events.CloudEvent(nil), r.got...)
}

// The lifecycle decorator sits inside redaction: an event carries the
// masked value, never the original secret, and a session under an excluded
// path publishes nothing.
func TestEventsCarryRedactedValues(t *testing.T) {
	on := true
	cfg := session.Config{RedactAtCapture: &on, RedactPatterns: []string{"sk-[a-z0-9]+"}, ExcludePaths: []string{"/secret/*"}}
	rec := &eventRecorder{}
	st := capturing(memsession.New(), cfg, rec)
	ctx := context.Background()
	if err := st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", GitOrigin: "https://github.com/o/r.git", LastSeen: time.Now()}); err != nil {
		t.Fatal(err)
	}
	ev := session.Doc{
		"hook_event_name": session.StateChangedEventName, "session_id": "s1", "account_id": "acc",
		"from": "", "to": "working", "reason": "key sk-abc123", "at": time.Now(),
	}
	if err := st.InsertHookEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}
	got := rec.all()
	if len(got) != 2 {
		t.Fatalf("%d events, want started and state_changed", len(got))
	}
	for _, e := range got {
		raw, _ := json.Marshal(e)
		if strings.Contains(string(raw), "sk-abc123") {
			t.Errorf("%s carries the secret: %s", e.Type, raw)
		}
		if e.Route.Account != "acc" || e.Project != "github.com__o__r" {
			t.Errorf("route %+v project %q", e.Route, e.Project)
		}
	}
	if !strings.Contains(string(got[1].Data), "[REDACTED") {
		t.Errorf("reason is not masked with the marker: %s", got[1].Data)
	}
	// An excluded session is dropped before the decorator sees it.
	if err := st.InsertHookEvent(ctx, session.Doc{
		"hook_event_name": session.StateChangedEventName, "session_id": "s2", "account_id": "acc",
		"cwd": "/secret/x", "from": "", "to": "working", "at": time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if n := len(rec.all()); n != 2 {
		t.Errorf("an excluded session published: %d events", n)
	}
}

func TestCapturingWithoutPublisherDoesNotWrap(t *testing.T) {
	in := memsession.New()
	// Only the agent_event projection and, inside it, the line records (no
	// lifecycle decorator, no redaction with an empty config) sit around
	// the store.
	got := capturing(in, session.Config{}, nil)
	if got == session.Store(in) || fmt.Sprintf("%T", got) != "*agentstore.store" {
		t.Errorf("capturing(nil publisher) = %T, want the agent_event decorator alone", got)
	}
}

// capturing makes the record of a line from the masked line, so a secret in
// a field the record keeps (the folder) is in neither.
func TestCapturingStoresTheRecord(t *testing.T) {
	on := true
	in := memsession.New()
	st := capturing(in, session.Config{RedactAtCapture: &on}, &eventRecorder{})
	ctx := context.Background()
	line := map[string]any{"type": "user", "cwd": "/work/" + wiringToken, "message": map[string]any{"role": "user", "content": "use " + wiringToken}}
	if err := st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", AccountID: "acc", Line: line}}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: "a", AccountID: "acc", Line: line}); err != nil {
		t.Fatal(err)
	}
	for _, collection := range []string{"transcript_lines", "subagent_lines"} {
		docs, err := in.Unenriched(ctx, collection, "none", 0)
		if err != nil || len(docs) != 1 {
			t.Fatalf("%s: %d documents, %v; want 1", collection, len(docs), err)
		}
		if raw, _ := json.Marshal(docs[0]); strings.Contains(string(raw), wiringToken) {
			t.Errorf("%s: the secret is stored: %s", collection, raw)
		}
		rec := docs[0].Map("agent_line")
		if rec["native"] != "user" || rec["cwd"] != "/work/[REDACTED:github-token]" || len(rec.Docs("events")) != 1 {
			t.Errorf("%s: agent_line = %v, want the record of the masked line", collection, rec)
		}
	}
}

// `server run` publishes session events into the hub its transports share,
// to the stream of the account the token belongs to and to no other.
func TestServerRunSessionEventsReachTheServerHub(t *testing.T) {
	clearServerEnv(t)
	tokens, raw, account := tokenFile(t, "laptop", "alpha")
	hub := events.NewHub(events.HubOptions{})
	mine := hub.Subscribe(events.Viewer{Account: account})
	defer mine.Close()
	if _, err := mine.Add(events.Selector{Topics: []string{"session"}, Scope: events.ScopeAccount}, nil); err != nil {
		t.Fatal(err)
	}
	other := hub.Subscribe(events.Viewer{Account: "someone-else"})
	defer other.Close()
	if _, err := other.Add(events.Selector{Topics: []string{"session"}, Scope: events.ScopeAccount}, nil); err != nil {
		t.Fatal(err)
	}
	r := startServer(t, serverRunOptions{Addr: "127.0.0.1:0", Tokens: tokens, Events: hub}, nil)

	status, body := r.call(t, "PUT", "/api/v1/session/sessions", raw, session.Session{SessionID: "s1", GitOrigin: "https://github.com/o/r.git", LastSeen: time.Now()})
	if status != http.StatusOK {
		t.Fatalf("upsert = %d %v", status, body)
	}
	status, body = r.call(t, "POST", "/api/v1/session/hook-events", raw, []session.Doc{{
		"hook_event_name": session.StateChangedEventName, "session_id": "s1",
		"from": "", "to": "working", "reason": "Stop", "at": time.Now(),
	}})
	if status != http.StatusOK {
		t.Fatalf("hook event = %d %v", status, body)
	}
	for _, want := range []string{"session.started", "session.state_changed"} {
		select {
		case ev := <-mine.C:
			if events.Short(ev.Type) != want || ev.Route.Account != account || ev.Project != "github.com__o__r" {
				t.Errorf("event %s account %q project %q, want %s", ev.Type, ev.Route.Account, ev.Project, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no %s reached the hub", want)
		}
	}
	// A sentinel routed to the other account must be the first thing on its
	// stream: nothing of the token's account reached it before.
	sentinel, err := events.Build(events.Spec{Type: "cloud.clued.session.deleted", Route: events.Route{Account: "someone-else"}, Subject: "sentinel", At: time.Now(), Data: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	hub.Publish(sentinel)
	select {
	case ev := <-other.C:
		if ev.Subject != "sentinel" {
			t.Fatalf("another account received %s of %s", ev.Type, ev.Subject)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the sentinel never arrived")
	}
}
