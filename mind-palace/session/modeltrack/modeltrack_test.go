package modeltrack

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

var t0 = time.Date(2026, 10, 14, 10, 0, 0, 0, time.UTC)

func assistant(sid string, seq int, model, ts string) session.TranscriptLine {
	return session.TranscriptLine{SessionID: sid, Seq: seq, AccountID: "acc", Line: map[string]any{
		"type": "assistant", "timestamp": ts, "message": map[string]any{"role": "assistant", "model": model},
	}}
}

func changes(t *testing.T, st session.Store, sid string) []session.Doc {
	t.Helper()
	full, err := st.FullSession(context.Background(), "acc", sid)
	if err != nil {
		t.Fatal(err)
	}
	var out []session.Doc
	for _, ev := range toDocs(full["hook_events"]) {
		if ev["hook_event_name"] == session.ModelChangedEventName {
			out = append(out, ev)
		}
	}
	return out
}

func toDocs(v any) []session.Doc {
	var out []session.Doc
	switch list := v.(type) {
	case []session.Doc:
		return list
	case []any:
		for _, item := range list {
			if m, ok := item.(map[string]any); ok {
				out = append(out, session.Doc(m))
			} else if d, ok := item.(session.Doc); ok {
				out = append(out, d)
			}
		}
	}
	return out
}

func TestLinesRecordsEachChangeOnce(t *testing.T) {
	ctx := context.Background()
	st := memsession.New()
	if err := st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}); err != nil {
		t.Fatal(err)
	}
	lines := []session.TranscriptLine{
		{SessionID: "s1", Seq: 0, AccountID: "acc", Line: map[string]any{"type": "user"}},
		assistant("s1", 1, "claude-a", "2026-10-14T10:00:01Z"),
		assistant("s1", 2, "claude-a", "2026-10-14T10:00:02Z"),
		assistant("s1", 3, session.SyntheticModel, "2026-10-14T10:00:03Z"),
		assistant("s1", 4, "claude-b", "bad time"),
	}
	last, err := Lines(ctx, st, "acc", lines, "")
	if err != nil || last != "claude-b" {
		t.Fatalf("last = %q, err %v", last, err)
	}
	doc, _ := st.GetSession(ctx, "acc", "s1")
	if doc["model"] != "claude-b" {
		t.Errorf("session model = %v", doc["model"])
	}
	got := changes(t, st, "s1")
	if len(got) != 2 {
		t.Fatalf("changes = %v", got)
	}
	first, second := got[0], got[1]
	if first["from"] != "" || first["to"] != "claude-a" || first["seq"] != 1 || first["source"] != SourceTranscript || !first["at"].(time.Time).Equal(t0.Add(time.Second)) {
		t.Errorf("first change = %v", first)
	}
	if second["from"] != "claude-a" || second["to"] != "claude-b" || second["seq"] != 4 || second["at"].(time.Time).IsZero() {
		t.Errorf("second change = %v", second)
	}

	// Lines already seen change nothing more.
	if last, err = Lines(ctx, st, "acc", lines[4:], last); err != nil || last != "claude-b" || len(changes(t, st, "s1")) != 2 {
		t.Errorf("repeat: last %q err %v changes %d", last, err, len(changes(t, st, "s1")))
	}
}

func codex(seq int, typ, ts string, payload map[string]any) session.TranscriptLine {
	return session.TranscriptLine{SessionID: "s1", Seq: seq, AccountID: "acc", Agent: session.AgentCodex, Cwd: "/work/shop",
		Line: map[string]any{"type": typ, "timestamp": ts, "payload": payload}}
}

func TestModelOfCodexLines(t *testing.T) {
	ctx := context.Background()
	st := memsession.New()
	if err := st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", Agent: session.AgentCodex, LastSeen: t0}); err != nil {
		t.Fatal(err)
	}
	turn := func(seq int, model, ts string) session.TranscriptLine {
		return codex(seq, "turn_context", ts, map[string]any{"cwd": "/work/shop", "model": model})
	}
	last, err := Lines(ctx, st, "acc", []session.TranscriptLine{
		codex(0, "session_meta", "2026-10-14T10:00:00Z", map[string]any{"id": "s1", "session_id": "s1", "cwd": "/work/shop"}),
		turn(1, "gpt-a", "2026-10-14T10:00:01Z"),
		codex(2, "token_usage_record", "2026-10-14T10:00:02Z", map[string]any{"model": "gpt-a", "thread_id": "s1", "usage": map[string]any{"input_tokens": 1.0}}),
		turn(3, "gpt-a", "2026-10-14T10:00:03Z"),
		// A fork made by copying holds its parent's usage records.
		codex(4, "token_usage_record", "2026-10-14T10:00:03Z", map[string]any{"model": "gpt-parent", "thread_id": "s0", "usage": map[string]any{"input_tokens": 1.0}}),
		codex(5, "token_usage_record", "2026-10-14T10:00:04Z", map[string]any{"model": "gpt-b", "thread_id": "s1", "usage": map[string]any{"input_tokens": 1.0}}),
		turn(6, "gpt-b", "2026-10-14T10:00:05Z"),
		codex(7, "token_usage_record", "2026-10-14T10:00:06Z", map[string]any{"model": "gpt-parent", "thread_id": "s0", "usage": map[string]any{"input_tokens": 1.0}}),
	}, "")
	if err != nil || last != "gpt-b" {
		t.Fatalf("last = %q, err %v; want gpt-b", last, err)
	}
	if doc, _ := st.GetSession(ctx, "acc", "s1"); doc["model"] != "gpt-b" {
		t.Errorf("session model = %v, want gpt-b", doc["model"])
	}
	got := changes(t, st, "s1")
	if len(got) != 2 {
		t.Fatalf("changes = %v, want 2", got)
	}
	if got[0]["to"] != "gpt-a" || got[0]["seq"] != 1 || !got[0]["at"].(time.Time).Equal(t0.Add(time.Second)) {
		t.Errorf("first change = %v", got[0])
	}
	if got[1]["from"] != "gpt-a" || got[1]["to"] != "gpt-b" || got[1]["seq"] != 5 {
		t.Errorf("second change = %v", got[1])
	}
}

func TestLinesWaitsForTheSession(t *testing.T) {
	ctx := context.Background()
	st := memsession.New()
	line := assistant("s2", 0, "claude-a", "")
	last, err := Lines(ctx, st, "acc", []session.TranscriptLine{line}, "")
	if err != nil || last != "" {
		t.Fatalf("missing session: last %q err %v", last, err)
	}
	if err := st.UpsertSession(ctx, session.Session{SessionID: "s2", AccountID: "acc", LastSeen: t0}); err != nil {
		t.Fatal(err)
	}
	if last, err = Lines(ctx, st, "acc", []session.TranscriptLine{line}, last); err != nil || last != "claude-a" {
		t.Fatalf("after upsert: last %q err %v", last, err)
	}
	if len(changes(t, st, "s2")) != 1 {
		t.Error("the change should be recorded once the session exists")
	}
}

func TestObserveFromASampleAndEventModel(t *testing.T) {
	ctx := context.Background()
	st := memsession.New()
	if err := st.UpsertSession(ctx, session.Session{SessionID: "s3", AccountID: "acc", LastSeen: t0}); err != nil {
		t.Fatal(err)
	}
	sample := session.Doc{"hook_event_name": session.LimitsEventName, "model": map[string]any{"id": "claude-fable-5-1", "display_name": "Fable 5.1"}}
	if got := SampleModel(sample); got != "claude-fable-5-1" {
		t.Errorf("SampleModel(sample) = %q", got)
	}
	decode := func(d session.Doc) *agenthook.Event {
		ev, err := agentstore.Decode(d)
		if err != nil {
			t.Fatal(err)
		}
		return ev
	}
	if got := EventModel(decode(session.Doc{"hook_event_name": "SessionStart", "model": "claude-x"})); got != "claude-x" {
		t.Errorf("EventModel(string) = %q", got)
	}
	if got := EventModel(decode(session.Doc{"hook_event_name": "SessionStart", "model": map[string]any{"id": "claude-y"}})); got != "claude-y" {
		t.Errorf("EventModel(object) = %q", got)
	}
	if got := EventModel(decode(session.Doc{"hook_event_name": "PreToolUse"})); got != "" {
		t.Errorf("EventModel(none) = %q", got)
	}
	if got := EventModel(decode(session.Doc{"hook_event_name": "Stop", "clued_agent": "codex", "model": "gpt-6-luna"})); got != "gpt-6-luna" {
		t.Errorf("EventModel(codex) = %q", got)
	}
	if got := EventModel(nil); got != "" {
		t.Errorf("EventModel(nil) = %q", got)
	}
	changed, err := Observe(ctx, st, "acc", "s3", SampleModel(sample), -1, t0, SourceLimits)
	if err != nil || !changed {
		t.Fatalf("observe: changed %v err %v", changed, err)
	}
	got := changes(t, st, "s3")
	if len(got) != 1 || got[0]["source"] != SourceLimits || got[0]["to"] != "claude-fable-5-1" {
		t.Fatalf("changes = %v", got)
	}
	if _, has := got[0]["seq"]; has {
		t.Error("a sample names no line")
	}
	if changed, err = Observe(ctx, st, "acc", "s3", "claude-fable-5-1", -1, t0, SourceLimits); err != nil || changed {
		t.Errorf("same model again: changed %v err %v", changed, err)
	}
	if changed, err = Observe(ctx, st, "acc", "s3", "", -1, t0, SourceLimits); err != nil || changed {
		t.Errorf("empty model: changed %v err %v", changed, err)
	}
	if _, err = Observe(ctx, st, "acc", "nope", "claude-a", -1, t0, SourceLimits); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("missing session: err %v", err)
	}
}
