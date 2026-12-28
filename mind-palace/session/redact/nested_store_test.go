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

// clued decodes the arguments of a Codex call, and the output of an older
// version, which are JSON in a string. A pattern that matches the decoded text
// is masked in all that is stored of the line and made of it.
func TestNoTextThatAPatternMatchesInNestedJSONIsStored(t *testing.T) {
	ctx := context.Background()
	on := true
	object := func(v any) string { return asJSON(t, v) }
	call := func(typ, field, name, text string) map[string]any {
		return map[string]any{"type": "response_item", "payload": map[string]any{"type": typ, "call_id": "c1", "name": name, field: text}}
	}
	for name, c := range map[string]struct {
		line map[string]any
		want string // is in the line, as JSON has it in a string
	}{
		"a quote": {call("function_call", "arguments", "exec_command", object(map[string]any{"cmd": `shown1; password = "hidden1"; shown2`})),
			`{"cmd":"shown1; [REDACTED:pattern-1]; shown2"}`},
		"a line break": {call("function_call", "arguments", "exec_command", object(map[string]any{"cmd": "shown1 first\nhidden1 shown2"})),
			`{"cmd":"shown1 [REDACTED:pattern-2] shown2"}`},
		"white space over a line break": {call("function_call", "arguments", "exec_command", object(map[string]any{"cmd": "shown1 token:\n  hidden1 shown2"})),
			`{"cmd":"shown1 [REDACTED:pattern-3] shown2"}`},
		"in a list": {call("function_call", "arguments", "shell", object(map[string]any{"command": []any{"bash", "-lc", "shown1 token:\n  hidden1 shown2"}})),
			`{"command":["bash","-lc","shown1 [REDACTED:pattern-3] shown2"]}`},
		"the input of a custom tool": {call("custom_tool_call", "input", "shell", object(map[string]any{"command": "shown1 token:\n  hidden1 shown2"})),
			`{"command":"shown1 [REDACTED:pattern-3] shown2"}`},
		"an output": {call("function_call_output", "output", "", `{"output":"shown1 token:\n  hidden1 shown2","metadata":{"exit_code":1,"duration_seconds":0.0}}`),
			`{"output":"shown1 [REDACTED:pattern-3] shown2","metadata":{"exit_code":1,"duration_seconds":0.0}}`},
	} {
		t.Run(name, func(t *testing.T) {
			inner := memsession.New()
			store, err := redact.FromConfig(linestore.Wrap(inner), session.Config{RedactAtCapture: &on,
				RedactPatterns: []string{`password\s*=\s*"[^"]+"`, `first\nhidden1`, `token:\s+\w+`}})
			must(t, err)
			raw, err := json.Marshal(c.line)
			must(t, err)
			must(t, store.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", AccountID: account, Agent: session.AgentCodex, Cwd: "/repo", Seq: 1, Line: c.line, Original: string(raw)}}))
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
				if strings.Contains(stored, "hidden1") {
					t.Errorf("%s: a secret is stored: %s", form, stored)
				}
				if form != "stored record" && (form != "activity" || name != "an output") && !strings.Contains(stored, "shown1") {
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
