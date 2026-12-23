package claudecode_test

import (
	"slices"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agents/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// TestNotes has a line for each thing the adapter reports, and ordinary
// lines without events, which it must not.
func TestNotes(t *testing.T) {
	const noMessage = "the line has no message object"
	const noContent = "the content of the message is neither a text nor a list"
	const noBlock = "a block of the message is not an object"
	for text, want := range map[string][]string{
		`"text"`:                                    {"the line is not an object"},
		`not JSON {`:                                {"the line is not JSON"},
		`{"display":"/help"}`:                       {"the line has no type"},
		`{"type":5}`:                                {"the line has no type"},
		`{"type":"brand-new-record"}`:               {"the type of the line is unknown"},
		`{"type":"user"}`:                           {noMessage},
		`{"type":"user","message":"hi"}`:            {noMessage},
		`{"type":"assistant","message":5}`:          {noMessage},
		`{"type":"api-request-blob"}`:               {noMessage},
		`{"type":"user","message":{"role":"user"}}`: {noContent},
		`{"type":"user","message":{"role":"user","content":7}}`:                                                                     {noContent},
		`{"type":"user","message":{"role":"user","content":[5,"x"]}}`:                                                               {noBlock},
		`{"type":"user","message":{"content":"hi"}}`:                                                                                {"the role of the message is unknown"},
		`{"type":"system","message":{"role":"user","content":"hi"}}`:                                                                {"the message of a system record is not kept"},
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"a","input":"text"}]}}`:               {"the input of a tool_use is not an object"},
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"a"},{"type":"tool_use","id":"a"}]}}`: {"two calls have the same id"},

		`{"type":"attachment","attachment":{"type":"file"}}`:                     nil,
		`{"type":"last-prompt"}`:                                                 nil,
		`{"type":"file-history-snapshot"}`:                                       nil,
		`{"type":"queue-operation"}`:                                             nil,
		`{"type":"system"}`:                                                      nil,
		`{"type":"api-request-blob","message":{"role":"system","content":"hi"}}`: nil,
		`{"type":"mode"}`:                                                        nil,
		`{"type":"user","message":{"role":"user","content":[]}}`:                 nil,
		`{"type":"user","message":{"role":"user","content":""}}`:                 nil,
	} {
		if got := claudecode.Decode(0, tail.DecodeLine(text)).Notes; !slices.Equal(got, want) {
			t.Errorf("%s has the notes %q, want %q", text, got, want)
		}
	}
}
