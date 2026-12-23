package codex_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// TestNotes has a line for each thing the adapter reports, and ordinary
// lines without events, which it must not. No note quotes the line.
func TestNotes(t *testing.T) {
	item := func(kind, fields string) string {
		return `{"type":"response_item","payload":{"type":"` + kind + `"` + fields + `}}`
	}
	event := func(kind, fields string) string {
		return `{"type":"event_msg","payload":{"type":"` + kind + `"` + fields + `}}`
	}
	turnItem := func(kind, fields string) string {
		return event("item_completed", `,"item":{"type":"`+kind+`","id":"exec-1"`+fields+`}`)
	}
	const noPayload = "the line has no payload"
	const unknownPart = "the type of a part of the content is unknown"
	const noName = "a call has no name"
	const noServer = "an MCP call has no server or no tool"
	for text, want := range map[string][]string{
		`"text"`:               {"the line is not an object"},
		`not JSON {`:           {"the line is not JSON"},
		`{"payload":{}}`:       {"the line has no type"},
		`{"type":5}`:           {"the line has no type"},
		`{"type":"secret"}`:    {noPayload},
		`{"type":"event_msg"}`: {noPayload},
		`{"type":"session_meta","payload":"secret"}`:                                   {noPayload},
		`{"type":"secret","payload":{}}`:                                               {"the type of the line is unknown"},
		item("secret", ""):                                                             {"the type of the response item is unknown"},
		event("secret", ""):                                                            {"the type of the event is unknown"},
		turnItem("secret", ""):                                                         {"the type of the item is unknown"},
		event("item_completed", ""):                                                    {"the event has no item"},
		event("thread_rolled_back", ""):                                                {"the rollback does not say how many turns"},
		item("message", `,"role":"secret","content":"hi"`):                             {"the role of the message is unknown"},
		item("message", `,"role":"user","content":["secret"]`):                         {"a part of the content is not an object"},
		item("message", `,"role":"user","content":[{"type":"secret"}]`):                {unknownPart},
		item("function_call_output", `,"call_id":"a","output":[{"type":"secret"},{}]`): {unknownPart, unknownPart},
		item("function_call", `,"arguments":"secret"`):                                 {noName},
		turnItem("DynamicToolCall", ""):                                                {noName},
		turnItem("McpToolCall", `,"server":"secret"`):                                  {noServer},
		turnItem("CommandExecution", `,"command":["secret",5]`):                        {"an argument of a command is not a text"},
		turnItem("CommandExecution", `,"command":["ls"],"cwd":"file:///secret%00"`):    {"a folder cannot be read"},
		turnItem("Extension", `,"kind":"secret"`):                                      {"the kind of the extension item is unknown"},
		event("mcp_tool_call_end", ""):                                                 {noServer},
		`{"type":"token_usage_record","payload":{"usage":"secret"}}`:                   {"the usage record has no usage"},

		`{"type":"world_state","payload":{}}`:                      nil,
		item("reasoning", ""):                                      nil,
		item("additional_tools", ""):                               nil,
		item("message", `,"role":"user","content":[]`):             nil,
		item("message", `,"role":"assistant","content":""`):        nil,
		item("function_call_output", `,"call_id":"a","output":""`): nil,
		event("task_started", ""):                                  nil,
		event("sub_agent_activity", `,"kind":"completed"`):         nil,
		turnItem("ContextCompaction", ""):                          nil,
		turnItem("CollabAgentToolCall", `,"tool":"send_input"`):    nil,
	} {
		got := codex.Decode(0, tail.DecodeLine(text)).Notes
		if !slices.Equal(got, want) {
			t.Errorf("%s has the notes %q, want %q", text, got, want)
		}
		if strings.Contains(strings.Join(got, " "), "secret") {
			t.Errorf("%s: a note quotes the line: %q", text, got)
		}
	}
}
