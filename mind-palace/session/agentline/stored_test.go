package agentline

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

func TestOfDocReadsAgentSeqAndLine(t *testing.T) {
	message := map[string]any{"type": "message", "role": "assistant", "content": "hello"}
	rollout := map[string]any{"type": "response_item", "payload": message}
	if r := OfDoc(session.Doc{"agent": session.AgentCodex, "seq": 1, "line": rollout}); r.Agent != session.AgentCodex || len(r.Events) != 1 {
		t.Errorf("a line that names Codex gives %s", jsonOf(t, r))
	}
	if r := OfDoc(session.Doc{"seq": 1, "line": rollout}); r.Agent != session.AgentClaudeCode || len(r.Events) != 0 {
		t.Errorf("a line that names no agent gives %s", jsonOf(t, r))
	}
	if r := OfDoc(session.Doc{"agent": "some-agent", "line": rollout}); r.Agent != "some-agent" || r.Events != nil {
		t.Errorf("a line of an unknown agent gives %s", jsonOf(t, r))
	}
	// The id of a call without one shows which seq was read, whatever its
	// type in the store.
	call := map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant",
		"content": []any{map[string]any{"type": "tool_use", "name": "Bash"}}}}
	for _, seq := range []any{7, int32(7), int64(7), 7.0} {
		r := OfDoc(session.Doc{"seq": seq, "line": call})
		if got := r.Events[0].Step.Actions[0].ActionID; got != record.MadeUpID(7, 0) {
			t.Errorf("seq %T: the call has the id %s", seq, got)
		}
	}
	if r := OfDoc(session.Doc{}); r.Agent != session.AgentClaudeCode || len(r.Notes) != 1 {
		t.Errorf("a document without a line gives %s with the notes %q", jsonOf(t, r), r.Notes)
	}
}

func textOf(t *testing.T, agent, line string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(line), &v); err != nil {
		t.Fatal(err)
	}
	return LineText(Decode(agent, 1, v))
}

func TestLineTextOfClaudeCode(t *testing.T) {
	long := strings.Repeat("é", 300)
	for name, tc := range map[string]struct{ line, want string }{
		"a string":            {`{"type":"user","message":{"role":"user","content":"  Fix it. \n"}}`, "Fix it."},
		"blocks in order":     {`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"One."},{"type":"thinking","thinking":"hidden"},{"type":"tool_use","id":"a","name":"Bash","input":{"command":"ls"}},{"type":"text","text":" "},{"type":"text","text":"Two."},{"type":"tool_use","id":"a","name":"LS"}]}}`, "One.\nBash {\"command\":\"ls\"}\nTwo.\nLS null"},
		"a call without name": {`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"a","input":{}}]}}`, "{}"},
		"no object as input":  {`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"Bash","input":"{\"command\": \"ls"},{"type":"tool_use","id":"b","name":"LS","input":[1]}]}}`, `Bash "{\"command\": \"ls"` + "\nLS [1]"},
		"a long input":        {`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"T","input":{"p":"` + long + `"}}]}}`, `T {"p":"` + long[:494] + "…"},
		"results":             {`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"one\n"},{"type":"tool_result","content":[{"type":"text","text":"two"},{"type":"text","text":"three"}]}]}}`, "one\ntwo\nthree"},
		"a meta line":         {`{"type":"user","isMeta":true,"message":{"role":"user","content":"` + long + long + long + long + `"}}`, long + long + long + long},
		"a compaction":        {`{"type":"user","isCompactSummary":true,"message":{"role":"user","content":"What was done."}}`, "What was done."},
		"a system record":     {`{"type":"system","subtype":"away_summary","content":"Away.","summary":"Tests passed."}`, "Away.\nTests passed."},
		"no message":          {`{"type":"summary","summary":"Coupons"}`, "Coupons"},
		"nothing":             {`{"type":"last-prompt"}`, ""},
	} {
		if got := textOf(t, "", tc.line); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestLineTextOfCodex(t *testing.T) {
	for name, tc := range map[string]struct{ line, want string }{
		"a call with its result": {`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"exec-1","command":["/bin/bash","-lc","ls"],"cwd":"/work","status":"completed","exit_code":0,"aggregated_output":"a.go\n"}}}`,
			"exec_command {\"cmd\":\"ls\",\"workdir\":\"/work\"}\na.go"},
		"a call":       {`{"type":"response_item","payload":{"type":"function_call","call_id":"call_1","name":"exec_command","arguments":"{\"cmd\":\"ls\"}"}}`, `exec_command {"cmd":"ls"}`},
		"its result":   {`{"type":"response_item","payload":{"type":"function_call_output","call_id":"call_1","output":"a.go"}}`, "a.go"},
		"an exit code": {`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"call_1","command":["ls"],"cwd":"/work","status":"completed","exit_code":0,"aggregated_output":"a.go\n"}}}`, ""},
		"a patch without arguments": {`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"FileChange","id":"exec-1","status":"declined","changes":{"/r/b.go":{"type":"delete"},"/r/a.go":{"type":"add","content":"x"}},"stderr":"patch rejected by user"}}}`,
			"apply_patch /r/a.go, /r/b.go\npatch rejected by user"},
		"a call without arguments": {`{"type":"response_item","payload":{"type":"function_call","call_id":"call_1","name":"list_agents","arguments":""}}`, "list_agents"},
		"a compaction":             {`{"type":"compacted","payload":{"message":"What was done."}}`, "What was done."},
		"a harness row":            {`{"type":"world_state","payload":{"text":"hidden"}}`, ""},
	} {
		if got := textOf(t, session.AgentCodex, tc.line); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// TestLineTextCutShowsTheArgumentsGiven: a caller can change the encoded
// arguments of a call, before they are cut.
func TestLineTextCutShowsTheArgumentsGiven(t *testing.T) {
	call := record.Action{ActionID: "a", Name: "T", Arguments: map[string]any{"b": 1, "a": "<"}}
	alone := call
	alone.Output = []record.Part{record.TextPart("done")}
	r := Record{Agent: session.AgentClaudeCode, Events: []record.Event{
		{Step: &record.Step{Content: []record.Part{{Type: record.PartAction, ActionID: "a"}}, Actions: []record.Action{call}}},
		{Action: &alone},
	}}
	var given []string
	got := LineTextCut(r, func(_ string, at int) int { return at + 1 }, func(encoded string) string {
		given = append(given, encoded)
		return strings.Repeat("x", 600)
	})
	shown := "T " + strings.Repeat("x", 501) + "…"
	if want := shown + "\n" + shown + "\ndone"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if want := `{"a":"\u003c","b":1}`; len(given) != 2 || given[0] != want || given[1] != want {
		t.Errorf("the arguments given are %q", given)
	}
}

// TestLineTextOfInjectedParts: of what the harness added only the start of
// each part is searched, counted in characters.
func TestLineTextOfInjectedParts(t *testing.T) {
	start := strings.Repeat("é", InjectedSearchChars)
	r := Record{Events: []record.Event{
		{Step: &record.Step{Source: record.SourceUser, Content: []record.Part{record.TextPart(start + "whole")}}},
		{Step: &record.Step{Source: record.SourceSystem, Content: []record.Part{record.TextPart("\n" + start + "cut"), record.TextPart(start), record.TextPart("short")},
			Extensions: record.Extend(record.StepFacts{Injected: &record.Injected{Role: "user", Kinds: []string{"agents_md.instructions"}}})}},
	}}
	if got, want := LineText(r), strings.Join([]string{start + "whole", start, start, "short"}, "\n"); got != want {
		t.Errorf("%d bytes, want %d", len(got), len(want))
	}
	if InjectedSearchChars != 1024 {
		t.Errorf("%d characters of an injected part are searched", InjectedSearchChars)
	}
}
