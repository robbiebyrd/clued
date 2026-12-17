package sessionevents

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

func memEv(kind, text string, extra session.Doc) session.Doc {
	mem := session.Doc{"id": kind + "/x", "kind": kind, "hash": "h-" + kind, "text": text, "project": "github.com/owner/repo"}
	for k, v := range extra {
		mem[k] = v
	}
	return session.Doc{
		"hook_event_name": session.MemoryEventName, "account_id": acct,
		"created_at": t0, "memory": mem,
	}
}

func TestMemorySavedKinds(t *testing.T) {
	r := newRig(t)
	cases := []struct {
		kind  string
		extra session.Doc
		field string
		want  string
	}{
		{"entry", nil, "", ""},
		{"session-summary", session.Doc{"session_id": sid}, "session_id", sid},
		{"memory-day", session.Doc{"day": "2026-12-17"}, "day", "2026-12-17"},
		{"memory-checkpoint", session.Doc{"session_id": sid}, "session_id", sid},
		{"memory-archive", session.Doc{"month": "2026-11"}, "month", "2026-11"},
	}
	for _, c := range cases {
		r.hook(t, memEv(c.kind, "note text "+c.kind, c.extra))
	}
	r.clk.Advance(3 * time.Second) // sessions with no record publish after the wait
	got := r.rec.all()
	if len(got) != len(cases) {
		t.Fatalf("got %v", r.rec.types())
	}
	byKind := map[string]events.CloudEvent{}
	for _, e := range got {
		byKind[data(t, e)["kind"].(string)] = e
	}
	for _, c := range cases {
		e, ok := byKind[c.kind]
		if !ok {
			t.Errorf("%s: not published", c.kind)
			continue
		}
		d := data(t, e)
		if events.Short(e.Type) != "memory.saved" || d["kind"] != c.kind || d["hash"] != "h-"+c.kind || d["text"] != "note text "+c.kind {
			t.Errorf("%s: %s %v", c.kind, e.Type, d)
		}
		if c.field != "" && d[c.field] != c.want {
			t.Errorf("%s: %s = %v", c.kind, c.field, d[c.field])
		}
		if e.Payload != events.TierFull || e.Topic != "memory" {
			t.Errorf("%s: payload %s topic %s", c.kind, e.Payload, e.Topic)
		}
		if e.Route.Account != acct {
			t.Errorf("%s: route %+v", c.kind, e.Route)
		}
	}
	r.rec.validateAll(t)
}

func TestMemorySavedLargeIsPreview(t *testing.T) {
	r := newRig(t)
	text := strings.Repeat("é", 12000) // 24000 bytes, two-byte runes
	r.hook(t, memEv("memory-day", text, session.Doc{"day": "2026-12-17"}))
	got := r.rec.all()
	if len(got) != 1 || got[0].Payload != events.TierPreview {
		t.Fatalf("got %v", r.rec.types())
	}
	d := data(t, got[0])
	ex, _ := d["excerpt"].(string)
	if len(ex) > 1024 || len(ex) < 1022 || !utf8.ValidString(ex) {
		t.Errorf("excerpt %d bytes, valid %v", len(ex), utf8.ValidString(ex))
	}
	if _, has := d["text"]; has {
		t.Error("preview carries the text")
	}
	fetch, _ := d["fetch"].(map[string]any)
	mcp, _ := fetch["mcp"].(map[string]any)
	if mcp["tool"] != "search_memory" || d["hash"] != "h-memory-day" || d["day"] != "2026-12-17" {
		t.Errorf("preview %v", d)
	}
	r.rec.validateAll(t)
}

func TestMemorySavedRoutesWithSessionProject(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, memEv("session-summary", "s", session.Doc{"session_id": sid}))
	got := r.rec.all()
	if len(got) != 1 || got[0].Route.Project != slug || got[0].Route.Session != sid {
		t.Fatalf("got %+v", got)
	}
}

func TestMemoryNoAccountNoEvent(t *testing.T) {
	r := newRig(t)
	ev := memEv("entry", "x", nil)
	delete(ev, "account_id")
	r.hook(t, ev)
	if n := len(r.rec.all()); n != 0 {
		t.Errorf("%d events", n)
	}
}

func TestMemoryForgottenCount(t *testing.T) {
	r := newRig(t)
	n, err := r.s.DeleteMemory(ctx, session.MemoryDelete{AccountID: acct, Hashes: []string{"nope"}})
	if err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if len(r.rec.all()) != 0 {
		t.Fatalf("0 deleted published %v", r.rec.types())
	}
	r.hook(t, memEv("entry", "a", nil))
	r.hook(t, memEv("memory-day", "b", nil))
	r.rec.mu.Lock()
	r.rec.got = nil
	r.rec.mu.Unlock()
	n, err = r.s.DeleteMemory(ctx, session.MemoryDelete{AccountID: acct, Hashes: []string{"h-entry", "h-memory-day"}})
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	got := r.rec.all()
	if len(got) != 1 || events.Short(got[0].Type) != "memory.forgotten" {
		t.Fatalf("got %v", r.rec.types())
	}
	if d := data(t, got[0]); d["count"] != float64(2) {
		t.Errorf("data %v", d)
	}
	if got[0].Route.Account != acct || got[0].Route.Session != "" || got[0].Route.Project != "" {
		t.Errorf("route %+v", got[0].Route)
	}
	r.rec.validateAll(t)
}

func TestMemoryForgottenNoAccount(t *testing.T) {
	r := newRig(t)
	if _, err := r.s.DeleteMemory(ctx, session.MemoryDelete{Hashes: []string{"x"}}); err == nil {
		t.Skip("store accepts an empty account")
	}
	if len(r.rec.all()) != 0 {
		t.Error("published")
	}
}

func TestLimitsSampled(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, session.Doc{
		"hook_event_name": session.LimitsEventName, "session_id": sid, "account_id": acct,
		"cwd": "/p", "sampled_at": t0.Format(time.RFC3339Nano), "created_at": t0,
		"context_window": map[string]any{"used_percentage": 12.5},
		"model":          map[string]any{"id": "m1"},
	})
	got := r.rec.all()
	if len(got) != 1 || events.Short(got[0].Type) != "limits.sampled" {
		t.Fatalf("got %v", r.rec.types())
	}
	d := data(t, got[0])
	if _, has := d["account_id"]; has {
		t.Error("account_id published")
	}
	cw, _ := d["context_window"].(map[string]any)
	if d["session_id"] != sid || cw["used_percentage"] != 12.5 {
		t.Errorf("data %v", d)
	}
	if got[0].Route.Project != slug || got[0].Route.Session != sid {
		t.Errorf("route %+v", got[0].Route)
	}
	r.rec.validateAll(t)
}

func otel(account, sess, name string, seq int64) session.OtelEvent {
	return session.OtelEvent{AccountID: account, SessionID: sess, Name: name, Sequence: seq, Timestamp: t0, Attributes: session.Doc{}}
}

func TestUsageRecordedPerSession(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	batch := []session.OtelEvent{
		otel(acct, sid, "api_request", 1), otel(acct, sid, "api_request", 2),
		otel(acct, "s2", "api_request", 1), otel("", sid, "api_request", 9),
	}
	n, err := r.s.InsertOtelEvents(ctx, batch)
	if err != nil || n != 4 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	// s2 has no project: its notice waits for the resolve window.
	r.clk.Advance(3 * time.Second)
	got := r.rec.all()
	if len(got) != 2 {
		t.Fatalf("got %v", r.rec.types())
	}
	by := map[string]events.CloudEvent{}
	for _, e := range got {
		by[e.Route.Session] = e
	}
	e1, e2 := by[sid], by["s2"]
	if e1.Route.Project != slug || e2.Route.Project != "" || e2.Route.Account != acct {
		t.Errorf("routes %+v %+v", e1.Route, e2.Route)
	}
	d := data(t, e1)
	if d["session_id"] != sid || d["received"] != float64(2) || d["stored_in_batch"] != float64(4) {
		t.Errorf("s1 data %v", d)
	}
	if d2 := data(t, e2); d2["received"] != float64(1) {
		t.Errorf("s2 data %v", d2)
	}
	r.rec.validateAll(t)
	// The same batch again stores nothing: no notice.
	before := len(r.rec.all())
	if n, _ := r.s.InsertOtelEvents(ctx, batch); n != 0 {
		t.Fatalf("second insert stored %d", n)
	}
	if len(r.rec.all()) != before {
		t.Error("all-duplicate batch published")
	}
}

func TestMemorySavedPlainMapAndMissing(t *testing.T) {
	r := newRig(t)
	ev := memEv("entry", "plain", nil)
	ev["memory"] = map[string]any{"kind": "entry", "hash": "hp", "text": "plain"}
	r.hook(t, ev)
	got := r.rec.all()
	if len(got) != 1 {
		t.Fatalf("got %v", r.rec.types())
	}
	if d := data(t, got[0]); d["kind"] != "entry" || d["hash"] != "hp" || d["text"] != "plain" {
		t.Errorf("data %v", d)
	}
	for name, mem := range map[string]any{"absent": nil, "no hash": map[string]any{"kind": "entry"}, "no kind": session.Doc{"hash": "h"}} {
		bad := memEv("entry", "x", nil)
		delete(bad, "memory")
		if mem != nil {
			bad["memory"] = mem
		}
		bad["session_id"] = "bad-" + name
		r.hook(t, bad)
	}
	if n := len(r.rec.all()); n != 1 {
		t.Errorf("record without kind and hash published: %v", r.rec.types())
	}
	r.rec.validateAll(t)
}

func TestLimitsSampledDeepCopy(t *testing.T) {
	r := newRig(t)
	cw := map[string]any{"used_percentage": 1.0}
	r.hook(t, session.Doc{"hook_event_name": session.LimitsEventName, "session_id": sid, "account_id": acct,
		"sampled_at": t0.Format(time.RFC3339Nano), "context_window": cw})
	cw["used_percentage"] = 99.0 // the store's record changes while the event is held
	r.clk.Advance(3 * time.Second)
	got := r.rec.all()
	if len(got) != 1 {
		t.Fatalf("got %v", r.rec.types())
	}
	if c, _ := data(t, got[0])["context_window"].(map[string]any); c["used_percentage"] != 1.0 {
		t.Errorf("event shares the record: %v", c)
	}
}
