package redact_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// A string of a record can hold a text with escapes of its own, which clued
// decodes: the arguments of a Codex call and a script. A tag that is escaped
// there is one, and nothing that is stored of the line, or made of it, has the
// private text. The lines are synthetic: no recording has an escaped tag.
func TestNoPrivateSpanWithEscapedTagsIsStored(t *testing.T) {
	ctx := context.Background()
	on := true
	codex := func(payload map[string]any) map[string]any {
		return map[string]any{"type": "response_item", "payload": payload}
	}
	function := func(arguments string) map[string]any {
		return codex(map[string]any{"type": "function_call", "call_id": "c1", "name": "exec_command", "arguments": arguments})
	}
	script := func(input string) map[string]any {
		return codex(map[string]any{"type": "custom_tool_call", "call_id": "c1", "name": "exec", "input": input})
	}
	for name, c := range map[string]struct {
		agent string
		line  map[string]any
		want  string // is in the line, as JSON has it in a string
	}{
		"around a commit message": {session.AgentCodex, function(`{"cmd":"git commit -m \"shown1 \u003cprivate\u003ehidden1\u003c/private\u003e shown2\"","n":1}`),
			`{"cmd":"git commit -m \"shown1 [PRIVATE] shown2\"","n":1}`},
		"as another encoder writes them": {session.AgentCodex, function(`{"cmd":"echo shown1 \u003Cprivate\u003Ehidden1\u003C\/private\u003E shown2"}`),
			`{"cmd":"echo shown1 [PRIVATE] shown2"}`},
		"a literal closing tag": {session.AgentCodex, function(`{"cmd":"echo shown1 \u003cprivate>hidden1</private> shown2"}`),
			`{"cmd":"echo shown1 [PRIVATE] shown2"}`},
		"over several strings": {session.AgentCodex, function(`{"command":["echo","shown1 \u003cprivate\u003ehidden1","hidden2\u003c/private\u003e shown2"]}`),
			`{"command":["echo","shown1 [PRIVATE] shown2"]}`},
		"never closed": {session.AgentCodex, function(`{"cmd":"echo shown1 \u003cprivate\u003ehidden1 shown"}`),
			`{"cmd":"echo shown1 [PRIVATE]`},
		"in a script": {session.AgentCodex, script(`text("shown1"); await tools.apply_patch("*** Begin Patch\n*** Update File: a\n@@\n \u003cprivate\u003e\n-hidden1\u003c/private\u003e\n+hidden2\n*** End Patch"); text("hidden3")`),
			`text("shown1"); await tools.apply_patch("*** Begin Patch\n*** Update File: a\n@@\n [PRIVATE]`},
		"in a script, another escape": {session.AgentCodex, script(`text("shown1 \x3cprivate\x3ehidden1\x3c/private\x3e hidden2")`),
			`text("shown1 [PRIVATE]`},
		"in a prompt": {session.AgentClaudeCode, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": `shown1 \u003cprivate\u003ehidden1\u003c/private\u003e shown2`}},
			`shown1 [PRIVATE] shown2`},
		"in a call of Claude Code": {session.AgentClaudeCode, map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{"command": `curl -d '{"a":"shown1 \u003cprivate\u003ehidden1\u003c/private\u003e shown2"}'`}}}}},
			`curl -d '{"a":"shown1 [PRIVATE] shown2"}'`},
	} {
		t.Run(name, func(t *testing.T) {
			inner := memsession.New()
			store, err := redact.FromConfig(linestore.Wrap(inner), session.Config{RedactAtCapture: &on})
			must(t, err)
			raw, err := json.Marshal(c.line)
			must(t, err)
			must(t, store.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", AccountID: account, Agent: c.agent, Cwd: "/repo", Seq: 1, Line: c.line, Original: string(raw)}}))
			originals, err := store.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: "s1"})
			must(t, err)
			docs, err := inner.Unenriched(ctx, "transcript_lines", "none", 0)
			must(t, err)
			if len(originals) != 1 || originals[0].Original == "" || len(docs) != 1 {
				t.Fatalf("%d originals, %d lines", len(originals), len(docs))
			}
			record := agentline.OfDoc(docs[0])
			activity, err := enrichers.ActivityKind.Enrich(ctx, docs[0], nil)
			must(t, err)
			for form, v := range map[string]any{"line": docs[0]["line"], "original": originals[0].Original, "stored record": docs[0]["agent_line"],
				"record": record, "text": agentline.LineText(record), "activity": activity} {
				stored := asJSON(t, session.JSONTimes(v))
				if strings.Contains(stored, "hidden") {
					t.Errorf("%s: private text is stored: %s", form, stored)
				}
				// The stored record has no text, and arguments that are cut off are no
				// JSON, so no command is known of them.
				if form != "stored record" && (form != "activity" || name != "never closed") && !strings.Contains(stored, "shown1") {
					t.Errorf("%s: no shown1 in %s", form, stored)
				}
			}
			var original any
			must(t, json.Unmarshal([]byte(originals[0].Original), &original))
			for form, v := range map[string]any{"line": docs[0]["line"], "original": original} {
				if stored, want := asJSON(t, v), strings.Trim(asJSON(t, c.want), `"`); !strings.Contains(stored, want) {
					t.Errorf("%s: no %s in %s", form, want, stored)
				}
			}
		})
	}
}

// asJSON is v as JSON with < and > as they are.
func asJSON(t *testing.T, v any) string {
	t.Helper()
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	must(t, enc.Encode(v))
	return strings.TrimSuffix(b.String(), "\n")
}
