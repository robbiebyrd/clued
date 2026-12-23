package enrichers

import (
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

func systemLine(subtype string, extra map[string]any) session.Doc {
	line := map[string]any{"type": "system", "subtype": subtype}
	for k, v := range extra {
		line[k] = v
	}
	return session.Doc{"line": line}
}

func TestSystemRecordEnricher(t *testing.T) {
	requireTranscriptEnricher(t, SystemRecordEnricher, "system-record")
	requireBSONTagsMirrorJSON(t, SystemRecord{})
	if !SystemRecordEnricher.Matches(systemLine("turn_duration", nil)) || SystemRecordEnricher.Matches(session.Doc{"line": map[string]any{"type": "user"}}) || SystemRecordEnricher.Matches(session.Doc{}) {
		t.Error("only system lines match")
	}
	record := func(doc session.Doc) SystemRecord {
		t.Helper()
		got, err := SystemRecordEnricher.Enrich(t.Context(), doc, nil)
		if err != nil {
			t.Fatal(err)
		}
		return got.(SystemRecord)
	}
	if r := record(systemLine("turn_duration", map[string]any{"durationMs": 12345.0})); r.DurationMs != 12345 || r.Subtype != "turn_duration" {
		t.Errorf("turn_duration = %+v", r)
	}
	if r := record(systemLine("api_error", map[string]any{"error": map[string]any{"status": 529.0, "message": "Overloaded"}, "retryAttempt": 2.0, "content": "API error"})); r.Status != 529 || r.Message != "Overloaded" || r.Retry != 2 || r.Text != "API error" {
		t.Errorf("api_error = %+v", r)
	}
	if r := record(systemLine("api_error", map[string]any{"status": 500.0, "message": "boom"})); r.Status != 500 || r.Message != "boom" {
		t.Errorf("flat api_error = %+v", r)
	}
	if r := record(systemLine("compact_boundary", map[string]any{"content": "Conversation compacted", "compactMetadata": map[string]any{"trigger": "auto", "preTokens": 791988.0, "postTokens": 15929.0}})); r.Trigger != "auto" || r.PreTokens != 791988 || r.PostTokens != 15929 || r.Text != "Conversation compacted" {
		t.Errorf("compact_boundary = %+v", r)
	}
	if r := record(systemLine("stop_hook_summary", map[string]any{"hookCount": 1.0, "hookErrors": []any{"x"}})); r.HookCount != 1 || !r.HookError {
		t.Errorf("stop_hook_summary = %+v", r)
	}
	if r := record(systemLine("away_summary", map[string]any{"content": "You were away: tests passed"})); r.Text != "You were away: tests passed" {
		t.Errorf("away_summary = %+v", r)
	}
	if got := marshalEnrichment(t, SystemRecordEnricher, systemLine("other", nil)); got != `{"subtype":"other"}` {
		t.Errorf("stored shape = %s", got)
	}
}

func systemRecordOf(t *testing.T, doc session.Doc) SystemRecord {
	t.Helper()
	return enrichOf(t, SystemRecordEnricher, doc).(SystemRecord)
}

func TestSystemRecordOfACodexTurn(t *testing.T) {
	ended := codexLine(t, "event_msg", `{"type":"task_complete","duration_ms":6084,"last_agent_message":"Done."}`)
	if got, want := systemRecordOf(t, ended), (SystemRecord{Subtype: "turn_duration", DurationMs: 6084}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	for _, doc := range []session.Doc{
		codexLine(t, "event_msg", `{"type":"turn_aborted"}`), // it does not say how long it took
		codexLine(t, "event_msg", `{"type":"thread_rolled_back","num_turns":2}`),
		codexLine(t, "response_item", `{"type":"message","role":"developer","content":[{"type":"input_text","text":"Use tabs."}]}`),
	} {
		if SystemRecordEnricher.Matches(doc) {
			t.Errorf("%v is matched", doc["line"])
		}
	}
}

func TestSystemRecordOfAFailedTurn(t *testing.T) {
	failed := codexLine(t, "event_msg", `{"type":"task_complete","duration_ms":969,"error":{"message":"No such model","codex_error_info":"model_not_found"}}`)
	if got, want := systemRecordOf(t, failed), (SystemRecord{Subtype: "api_error", Message: "No such model", DurationMs: 969}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	status := codexLine(t, "event_msg", `{"type":"task_complete","error":{"message":"Disconnected","codex_error_info":{"response_stream_disconnected":{"http_status_code":502}}}}`)
	if got, want := systemRecordOf(t, status), (SystemRecord{Subtype: "api_error", Status: 502, Message: "Disconnected"}); got != want {
		t.Errorf("with a status: got %+v, want %+v", got, want)
	}
	bare := codexLine(t, "event_msg", `{"type":"task_complete","error":{"codex_error_info":"usage_limit_exceeded"}}`)
	if got, want := systemRecordOf(t, bare), (SystemRecord{Subtype: "api_error", Message: "usage_limit_exceeded"}); got != want {
		t.Errorf("without a message: got %+v, want %+v", got, want)
	}
}

func TestSystemRecordOfACompaction(t *testing.T) {
	compacted := codexLine(t, "compacted", `{"message":"The store is paged."}`)
	if got, want := systemRecordOf(t, compacted), (SystemRecord{Subtype: "compact_boundary", Text: "The store is paged."}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// Claude Code's summary is a message of its own beside the boundary.
	if SystemRecordEnricher.Matches(session.Doc{"line": map[string]any{"type": "user", "isCompactSummary": true, "message": map[string]any{"role": "user", "content": "The store is paged."}}}) {
		t.Error("the summary Claude Code writes as a message is matched")
	}
}
