package codex_test

import (
	"math/rand/v2"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/agentlinetest"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// checkRecord checks the record of the line, whatever the line is. A panic
// of the adapter fails the test too: agentline.Decode, which contains it, is
// not used here.
func checkRecord(t *testing.T, seq int, line any) {
	t.Helper()
	agentlinetest.Check(t, line, codex.Decode(seq, line))
}

func FuzzDecode(f *testing.F) {
	for _, l := range fixture(f) {
		f.Add(l.text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		checkRecord(t, 7, tail.DecodeLine(text))
	})
}

// TestDamagedLines breaks each fixture line many times, always in the same
// ways: a value is dropped, moved, or replaced by one of another type.
func TestDamagedLines(t *testing.T) {
	rnd := rand.New(rand.NewPCG(41, 217))
	recordings := fixture(t)
	made := synthetic(t)
	var parts []any // values of the fixture, to put in the wrong places
	for _, l := range recordings {
		agentlinetest.Walk(l.line, func(v any) { parts = append(parts, v) })
	}
	total, changed := 0, 0
	try := func(lines []fixtureLine, rounds int) {
		for _, l := range lines {
			before := jsonText(t, l.line)
			for range rounds {
				line := tail.DecodeLine(l.text)
				for range 1 + rnd.IntN(4) {
					line = agentlinetest.Damage(rnd, line, parts)
				}
				total++
				if jsonText(t, line) != before {
					changed++
				}
				checkRecord(t, l.seq, line)
			}
		}
	}
	try(recordings, 20)
	try(made, 200) // small lines, of which nearly each has a rule of its own
	if changed < total*3/4 {
		t.Errorf("only %d of %d lines were changed", changed, total)
	}
}

// TestEveryPartOfALineAlone gives the adapter each value of the fixture as
// if it were a whole line, a payload, an item, or the main field of one.
func TestEveryPartOfALineAlone(t *testing.T) {
	line := func(typ string, payload any) any { return map[string]any{"type": typ, "payload": payload} }
	item := func(typ string, fields map[string]any) any {
		fields["type"], fields["id"] = typ, "exec-1"
		return line("event_msg", map[string]any{"type": "item_completed", "item": fields})
	}
	seen := map[string]bool{}
	for _, l := range fixture(t) {
		agentlinetest.Walk(l.line, func(v any) {
			text := jsonText(t, v)
			if seen[text] {
				return
			}
			seen[text] = true
			for _, broken := range []any{
				v,
				line("session_meta", v), line("turn_context", v), line("token_usage_record", v), line("compacted", v),
				line("response_item", v), line("event_msg", v),
				line("response_item", map[string]any{"type": "message", "role": "user", "content": v}),
				line("response_item", map[string]any{"type": "function_call", "name": "exec_command", "arguments": v}),
				line("response_item", map[string]any{"type": "function_call_output", "call_id": "a", "output": v}),
				item("CommandExecution", map[string]any{"command": v, "cwd": v, "aggregated_output": v}),
				item("FileChange", map[string]any{"changes": v}),
				item("McpToolCall", map[string]any{"server": "s", "tool": "t", "arguments": v, "result": v, "error": v}),
				item("ImageView", map[string]any{"path": v}),
				item("Extension", map[string]any{"kind": "web.search", "action": v, "results": v}),
				item("Extension", map[string]any{"kind": "web.search", "results": []any{v, map[string]any{"title": v, "url": v, "snippet": v}}}),
			} {
				checkRecord(t, 0, broken)
			}
		})
	}
	for _, v := range agentlinetest.OddValues {
		checkRecord(t, 0, v)
	}
}
