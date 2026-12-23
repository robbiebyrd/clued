package enrichers

import (
	"fmt"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	noError       = `{"is_error":false,"error_type":null}`
	hookError     = `{"is_error":true,"error_type":"hook_error"}`
	toolFailure   = `{"is_error":true,"error_type":"tool_failure"}`
	errorTextFlag = `{"is_error":true,"error_type":"error_text"}`
)

func assistantErrorTextDoc(text string) session.Doc {
	return session.Doc{"line": map[string]any{"message": map[string]any{
		"role":    "assistant",
		"content": []any{map[string]any{"type": "text", "text": text}},
	}}}
}

func TestErrorFlagNameAndCollection(t *testing.T) {
	requireTranscriptEnricher(t, ErrorFlag, "error-flag")
}

func TestErrorFlagMatchesAllDocs(t *testing.T) {
	if !ErrorFlag.Matches(session.Doc{}) {
		t.Error("Matches(empty doc) = false, want true")
	}
}

func TestErrorFlagNoErrorForEmptyLine(t *testing.T) {
	if got := marshalEnrichment(t, ErrorFlag, session.Doc{"line": map[string]any{}}); got != noError {
		t.Errorf("got %s, want %s", got, noError)
	}
}

func TestErrorFlagNoErrorWhenLineIsMissing(t *testing.T) {
	if got := marshalEnrichment(t, ErrorFlag, session.Doc{}); got != noError {
		t.Errorf("got %s, want %s", got, noError)
	}
}

func TestErrorFlagDetectsHookError(t *testing.T) {
	got := marshalEnrichment(t, ErrorFlag, session.Doc{"line": map[string]any{
		"type":       "attachment",
		"attachment": map[string]any{"type": "hook_error"},
	}})
	if got != hookError {
		t.Errorf("got %s, want %s", got, hookError)
	}
}

func TestErrorFlagDetectsToolFailureViaIsErrorOnToolResultBlock(t *testing.T) {
	got := marshalEnrichment(t, ErrorFlag, session.Doc{"line": map[string]any{"message": map[string]any{
		"role": "user",
		"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "x", "is_error": true, "content": "failed"},
		},
	}}})
	if got != toolFailure {
		t.Errorf("got %s, want %s", got, toolFailure)
	}
}

func TestErrorFlagNoToolFailureWhenIsErrorIsFalseOnToolResult(t *testing.T) {
	got := marshalEnrichment(t, ErrorFlag, session.Doc{"line": map[string]any{"message": map[string]any{
		"role": "user",
		"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "x", "is_error": false, "content": "ok"},
		},
	}}})
	if got != noError {
		t.Errorf("got %s, want %s", got, noError)
	}
}

func TestErrorFlagDetectsErrorTextENOENT(t *testing.T) {
	got := marshalEnrichment(t, ErrorFlag, assistantErrorTextDoc("ENOENT: no such file or directory"))
	if got != errorTextFlag {
		t.Errorf("got %s, want %s", got, errorTextFlag)
	}
}

func TestErrorFlagDetectsErrorTextErrorColon(t *testing.T) {
	got := marshalEnrichment(t, ErrorFlag, assistantErrorTextDoc("Error: connection refused"))
	if got != errorTextFlag {
		t.Errorf("got %s, want %s", got, errorTextFlag)
	}
}

func TestErrorFlagNoFalsePositiveOnNormalAssistantText(t *testing.T) {
	got := marshalEnrichment(t, ErrorFlag, assistantErrorTextDoc("The function works correctly."))
	if got != noError {
		t.Errorf("got %s, want %s", got, noError)
	}
}

func TestErrorFlagHookErrorTakesPrecedenceOverTextPattern(t *testing.T) {
	got := marshalEnrichment(t, ErrorFlag, session.Doc{"line": map[string]any{
		"type":       "attachment",
		"attachment": map[string]any{"type": "hook_error"},
		"message": map[string]any{
			"role":    "assistant",
			"content": []any{map[string]any{"type": "text", "text": "Error: something"}},
		},
	}})
	if got != hookError {
		t.Errorf("got %s, want %s", got, hookError)
	}
}

func TestErrorFlagToolFailureTakesPrecedenceOverTextPattern(t *testing.T) {
	got := marshalEnrichment(t, ErrorFlag, session.Doc{"line": map[string]any{"message": map[string]any{
		"role": "user",
		"content": []any{
			map[string]any{"type": "text", "text": "Error: something"},
			map[string]any{"type": "tool_result", "is_error": true},
		},
	}}})
	if got != toolFailure {
		t.Errorf("got %s, want %s", got, toolFailure)
	}
}

// ERROR_TEXT_RE is /\b(Error:|ENOENT|EACCES|exception|stack trace|exit code [^0])/.
func TestErrorFlagTextPatternAlternatives(t *testing.T) {
	cases := map[string]bool{
		"EACCES: permission denied": true,
		"an exception occurred":     true,
		"see the stack trace below": true,
		"exit code 2":               true,
		"exit code 0":               false,
		"exit code ":                false,
		"MyError: boom":             false,
		"error: lowercase":          false,
		"EXCEPTION":                 false,
		"all good":                  false,
	}
	for text, want := range cases {
		t.Run(text, func(t *testing.T) {
			wantJSON := noError
			if want {
				wantJSON = errorTextFlag
			}
			if got := marshalEnrichment(t, ErrorFlag, assistantErrorTextDoc(text)); got != wantJSON {
				t.Errorf("got %s, want %s", got, wantJSON)
			}
		})
	}
}

func TestErrorFlagResultTagsMatch(t *testing.T) {
	requireBSONTagsMirrorJSON(t, ErrorFlagResult{})
}

func TestErrorFlagMarksRejectedToolCalls(t *testing.T) {
	result := func(text string, isError bool) session.Doc {
		return session.Doc{"line": map[string]any{"message": map[string]any{
			"role":    "user",
			"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "tu-1", "is_error": isError, "content": text}},
		}}}
	}
	cases := []struct {
		text   string
		reason string
	}{
		{"Permission for this action was denied. The user chose not to allow this.", "permission_denied"},
		{"InputValidationError: file_path is required", "input_validation"},
		{"This operation was blocked by a hook: no writes under docs/plans", "blocked_by_hook"},
		{"The user doesn't want to proceed with this tool use.", "user_declined"},
		{"Tool use was rejected by the user", "user_declined"},
		{"Refusing to write through symlink /etc/passwd", "symlink"},
		{"Blocked: path outside the project", "other"},
	}
	for _, c := range cases {
		got, err := ErrorFlag.Enrich(t.Context(), result(c.text, true), nil)
		if err != nil {
			t.Fatal(err)
		}
		r := got.(ErrorFlagResult)
		if !r.IsError || *r.ErrorType != "tool_failure" || !r.Rejected || r.Rejection != c.reason || r.ToolUseID != "tu-1" {
			t.Errorf("%q: %+v", c.text, r)
		}
	}
	// A refusal is a rejection even when the block is not marked as an error.
	if got := marshalEnrichment(t, ErrorFlag, result("Permission for this action was denied", false)); got != `{"is_error":true,"error_type":"tool_failure","rejected":true,"rejection":"permission_denied","tool_use_id":"tu-1"}` {
		t.Errorf("unmarked refusal = %s", got)
	}
	// Ordinary output holding the word is not one; a failed tool is not rejected.
	if got := marshalEnrichment(t, ErrorFlag, result("grep found: Blocked: 3 matches", true)); got != toolFailure {
		t.Errorf("ordinary failure = %s", got)
	}
	if got := marshalEnrichment(t, ErrorFlag, result("exit status 1", true)); got != toolFailure {
		t.Errorf("failure = %s", got)
	}
	// A refusal in a list of text blocks is found too.
	blocks := session.Doc{"line": map[string]any{"message": map[string]any{
		"role":    "user",
		"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "tu-2", "content": []any{map[string]any{"type": "text", "text": "This operation was blocked by a hook"}}}},
	}}}
	if got, _ := ErrorFlag.Enrich(t.Context(), blocks, nil); !got.(ErrorFlagResult).Rejected || got.(ErrorFlagResult).Rejection != "blocked_by_hook" {
		t.Errorf("blocks = %+v", got)
	}
}

func flagOf(t *testing.T, doc session.Doc) ErrorFlagResult {
	t.Helper()
	return enrichOf(t, ErrorFlag, doc).(ErrorFlagResult)
}

func TestErrorOfADeclinedCall(t *testing.T) {
	const want = `{"is_error":true,"error_type":"tool_failure","rejected":true,"rejection":"other","tool_use_id":"%s"}`
	for id, doc := range map[string]session.Doc{
		"exec-1": commandItem(t, "exec-1", "git push", `"status":"declined","exit_code":-1,"aggregated_output":""`),
		"call_1": codexLine(t, "response_item", `{"type":"function_call_output","call_id":"call_1","output":"exec command rejected by user"}`),
	} {
		if got, want := marshalEnrichment(t, ErrorFlag, doc), fmt.Sprintf(want, id); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

// TestInstructionsAreNoError: Codex's instructions speak of errors in every
// session.
func TestInstructionsAreNoError(t *testing.T) {
	const text = "When a command prints Error: or an exception, read it."
	for name, doc := range map[string]session.Doc{
		"instructions":             codexLine(t, "response_item", `{"type":"message","role":"developer","content":[{"type":"input_text","text":"`+text+`"}]}`),
		"added to a prompt":        injectedMessage(t, text, "Page the store."),
		"a message between agents": codexLine(t, "response_item", `{"type":"agent_message","author":"/root/a","content":[{"type":"input_text","text":"`+text+`"}]}`),
	} {
		if got := flagOf(t, doc); got.IsError {
			t.Errorf("%s: %s", name, *got.ErrorType)
		}
	}
	reply := codexLine(t, "response_item", `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"It says Error: no space left."}]}`)
	if got := flagOf(t, reply); !got.IsError || *got.ErrorType != "error_text" {
		t.Errorf("a reply that quotes an error: %+v", got)
	}
}

// TestFailedToolHasItsID: a failed command of Codex shows on up to three
// lines, which are counted once by the id.
func TestFailedToolHasItsID(t *testing.T) {
	const want = `{"is_error":true,"error_type":"tool_failure","tool_use_id":"call_1"}`
	for name, doc := range map[string]session.Doc{
		"output":               codexLine(t, "response_item", `{"type":"function_call_output","call_id":"call_1","output":"unsupported call: fly"}`),
		"exit code":            commandItem(t, "call_1", "false", `"status":"failed","exit_code":1,"aggregated_output":""`),
		"without an exit code": codexLine(t, "event_msg", `{"type":"item_completed","item":{"type":"McpToolCall","id":"call_1","server":"tracker","tool":"find_issue","status":"failed"}}`),
	} {
		if got := marshalEnrichment(t, ErrorFlag, doc); got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
	}
	line := transcriptLine("user", "user", []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_1", "is_error": true, "content": "exit status 1"}})
	for _, agent := range []string{"", session.AgentClaudeCode} {
		line["agent"] = agent
		if got := marshalEnrichment(t, ErrorFlag, line); got != toolFailure {
			t.Errorf("Claude Code, agent %q: got %s, want %s", agent, got, toolFailure)
		}
	}
}

func TestErrorOfAFailedTurn(t *testing.T) {
	failed := codexLine(t, "event_msg", `{"type":"task_complete","duration_ms":969,"error":{"message":"No such model","codex_error_info":"model_not_found"}}`)
	if got := flagOf(t, failed); !got.IsError || *got.ErrorType != "api_error" {
		t.Errorf("got %+v, want api_error", got)
	}
}
