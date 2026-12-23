package agentline

import (
	"encoding/json"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/agentlinetest"
)

func decodeText(t *testing.T, text string) Record {
	t.Helper()
	var line any
	if err := json.Unmarshal([]byte(text), &line); err != nil {
		t.Fatal(err)
	}
	return Decode("", 1, line)
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestExampleOfTheDesign is the example of design 0041-he5: the result line
// of an Edit, decoded, and what is stored of it.
func TestExampleOfTheDesign(t *testing.T) {
	r := decodeText(t, `{"type":"user","timestamp":"2026-12-23T10:00:04Z","sessionId":"s1","cwd":"/repo",
		"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"The file /repo/a.go has been updated."}]},
		"toolUseResult":{"filePath":"/repo/a.go","structuredPatch":[{"oldStart":10,"oldLines":1,"newStart":10,"newLines":1,"lines":["-b","+c"]}]}}`)
	if err := agentlinetest.Validate(r); err != nil {
		t.Error(err)
	}
	if got, want := jsonOf(t, r), `{"v":1,"agent":"claude-code","native":"user","cwd":"/repo","timestamp":"2026-12-23T10:00:04Z","session_id":"s1",`+
		`"events":[{"action":{"action_id":"toolu_1","output":[{"type":"text","text":"The file /repo/a.go has been updated."}],`+
		`"canonical":{"type":"file_write","file_write":{"path":"/repo/a.go","operation":"edit","diff":"@@ -10,1 +10,1 @@\n-b\n+c\n","lines_added":1,"lines_deleted":1}},`+
		`"extensions":{"com.robbiebyrd.clued":{"result_kind":"edit"}}}}]}`; got != want {
		t.Errorf("decoded\n got %s\nwant %s", got, want)
	}
	if got, want := jsonOf(t, r.Stored()), `{"v":1,"agent":"claude-code","native":"user","cwd":"/repo",`+
		`"events":[{"action":{"action_id":"toolu_1","canonical":{"type":"file_write"}}}]}`; got != want {
		t.Errorf("stored\n got %s\nwant %s", got, want)
	}
}

func TestDecodeFindsTheAdapter(t *testing.T) {
	line := map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "hello"}}
	for _, agent := range []string{"", session.AgentClaudeCode} {
		if r := Decode(agent, 1, line); r.V < 1 || r.Agent != session.AgentClaudeCode || len(r.Events) != 1 {
			t.Errorf("agent %q: %s", agent, jsonOf(t, r))
		}
	}
	rollout := map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "assistant", "content": "hello"}}
	if r := Decode(session.AgentCodex, 1, rollout); r.V < 1 || r.Agent != session.AgentCodex || len(r.Events) != 1 {
		t.Errorf("Codex: %s", jsonOf(t, r))
	}
	r := Decode("some-agent", 1, line)
	if got := jsonOf(t, r); got != `{"v":0,"agent":"some-agent"}` || len(r.Notes) != 1 {
		t.Errorf("an unknown agent gives %s with the notes %q", got, r.Notes)
	}
}

func TestDecodeOfNoLine(t *testing.T) {
	for _, line := range []any{nil, "text", 5.0, true, []any{"a"}} {
		r := Decode("", 1, line)
		if got := jsonOf(t, r); got != `{"v":1,"agent":"claude-code","native":"other"}` || len(r.Notes) != 1 {
			t.Errorf("%v gives %s with the notes %q", line, got, r.Notes)
		}
	}
}

func TestAPanicIsContained(t *testing.T) {
	broken := adapter{3, func(int, any) Record { panic("a line no one foresaw") }}
	r := broken.read("some-agent", 1, nil)
	if got := jsonOf(t, r); got != `{"v":3,"agent":"some-agent"}` || len(r.Notes) != 1 {
		t.Errorf("got %s with the notes %q", got, r.Notes)
	}
}
