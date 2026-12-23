package enrichers

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

func TestActivityKindNameAndCollection(t *testing.T) {
	requireTranscriptEnricher(t, ActivityKind, "activity-kind")
	requireBSONTagsMirrorJSON(t, ActivityKindResult{})
	if !ActivityKind.Matches(session.Doc{}) || !ActivityKind.Matches(session.Doc{"line": map[string]any{"type": "system"}}) {
		t.Error("the enricher labels every line")
	}
}

// transcriptLine is a line of the given type whose message has the role and
// content.
func transcriptLine(lineType, role string, content any) session.Doc {
	return session.Doc{"seq": 3, "line": map[string]any{"type": lineType, "message": map[string]any{"role": role, "content": content}}}
}

func toolUse(name, id string, input map[string]any) map[string]any {
	return map[string]any{"type": "tool_use", "name": name, "id": id, "input": input}
}

func activityOf(t *testing.T, doc session.Doc) ActivityKindResult {
	t.Helper()
	got, err := ActivityKind.Enrich(t.Context(), doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	return got.(ActivityKindResult)
}

func TestActivityKindPromptsRepliesAndThoughts(t *testing.T) {
	cases := []struct {
		name string
		doc  session.Doc
		want ActivityKindResult
	}{
		{"typed prompt", transcriptLine("user", "user", "fix the build\nplease"), ActivityKindResult{Kind: "user", Label: "user", Detail: "fix the build please"}},
		{"prompt as blocks", transcriptLine("user", "user", []any{map[string]any{"type": "text", "text": "hello"}}), ActivityKindResult{Kind: "user", Label: "user", Detail: "hello"}},
		{"reply", transcriptLine("assistant", "assistant", []any{map[string]any{"type": "text", "text": "Done."}}), ActivityKindResult{Kind: "response", Label: "response", Detail: "Done."}},
		{"thought", transcriptLine("assistant", "assistant", []any{map[string]any{"type": "thinking", "thinking": "Let me check."}}), ActivityKindResult{Kind: "thinking", Label: "thinking", Detail: "Let me check."}},
		{"redacted thought", transcriptLine("assistant", "assistant", []any{map[string]any{"type": "redacted_thinking", "data": "x"}}), ActivityKindResult{Kind: "thinking", Label: "thinking"}},
		{"several blocks take the first kind", transcriptLine("assistant", "assistant", []any{
			map[string]any{"type": "thinking", "thinking": "hm"},
			map[string]any{"type": "text", "text": "ok"},
			toolUse("Bash", "tu1", map[string]any{"command": "ls"}),
		}), ActivityKindResult{Kind: "thinking", Label: "thinking", Detail: "hm", Blocks: []string{"response", "bash"}}},
	}
	for _, c := range cases {
		if got := activityOf(t, c.doc); !equalActivity(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
	long := strings.Repeat("word ", 100)
	if got := activityOf(t, transcriptLine("user", "user", long)); utf8.RuneCountInString(got.Detail) > activityDetailChars+1 || !strings.HasPrefix(got.Detail, "word word") {
		t.Errorf("detail not bounded: %d characters", len(got.Detail))
	}
}

func TestActivityKindToolCalls(t *testing.T) {
	call := func(name string, input map[string]any) session.Doc {
		return transcriptLine("assistant", "assistant", []any{toolUse(name, "tu-"+name, input)})
	}
	cases := []struct {
		name string
		doc  session.Doc
		want ActivityKindResult
	}{
		{"bash", call("Bash", map[string]any{"command": "\x1b[32mgo\x1b[0m test ./...", "description": "Run tests"}), ActivityKindResult{Kind: "bash", Label: "Bash", Detail: "go test ./...", ToolName: "Bash", ToolUseID: "tu-Bash"}},
		{"commit", call("Bash", map[string]any{"command": `git add -A && git commit -m "Fix the build" && git push`}), ActivityKindResult{Kind: "commit", Label: "Bash", Detail: "Fix the build", ToolName: "Bash", ToolUseID: "tu-Bash"}},
		{"commit heredoc", call("Bash", map[string]any{"command": "git commit -m \"$(cat <<'EOF'\nAdd the thing\n\nBody here.\nEOF\n)\""}), ActivityKindResult{Kind: "commit", Label: "Bash", Detail: "Add the thing", ToolName: "Bash", ToolUseID: "tu-Bash"}},
		{"commit with git options", call("Bash", map[string]any{"command": "cd x; git -C /repo commit --amend --message='Reword it'"}), ActivityKindResult{Kind: "commit", Label: "Bash", Detail: "Reword it", ToolName: "Bash", ToolUseID: "tu-Bash"}},
		{"commit without inline message", call("Bash", map[string]any{"command": "git commit -F msg.txt"}), ActivityKindResult{Kind: "commit", Label: "Bash", Detail: "git commit -F msg.txt", ToolName: "Bash", ToolUseID: "tu-Bash"}},
		{"not a commit", call("Bash", map[string]any{"command": "git log --oneline | grep commit"}), ActivityKindResult{Kind: "bash", Label: "Bash", Detail: "git log --oneline | grep commit", ToolName: "Bash", ToolUseID: "tu-Bash"}},
		{"edit", call("Edit", map[string]any{"file_path": "/repo/pkg/a.go", "old_string": "x", "new_string": "y"}), ActivityKindResult{Kind: "edit", Label: "Edit", Detail: "a.go", ToolName: "Edit", ToolUseID: "tu-Edit"}},
		{"write", call("Write", map[string]any{"file_path": `C:\repo\b.go`}), ActivityKindResult{Kind: "edit", Label: "Write", Detail: "b.go", ToolName: "Write", ToolUseID: "tu-Write"}},
		{"notebook", call("NotebookEdit", map[string]any{"notebook_path": "/n/c.ipynb"}), ActivityKindResult{Kind: "edit", Label: "NotebookEdit", Detail: "c.ipynb", ToolName: "NotebookEdit", ToolUseID: "tu-NotebookEdit"}},
		{"read", call("Read", map[string]any{"file_path": "/repo/README.md"}), ActivityKindResult{Kind: "read", Label: "Read", Detail: "README.md", ToolName: "Read", ToolUseID: "tu-Read"}},
		{"grep", call("Grep", map[string]any{"pattern": "func main", "path": "/repo"}), ActivityKindResult{Kind: "read", Label: "Grep", Detail: "func main", ToolName: "Grep", ToolUseID: "tu-Grep"}},
		{"glob", call("Glob", map[string]any{"pattern": "**/*.go"}), ActivityKindResult{Kind: "read", Label: "Glob", Detail: "**/*.go", ToolName: "Glob", ToolUseID: "tu-Glob"}},
		{"task", call("Task", map[string]any{"description": "Review the diff", "prompt": "Please review…"}), ActivityKindResult{Kind: "task", Label: "Task", Detail: "Review the diff", ToolName: "Task", ToolUseID: "tu-Task"}},
		{"agent without description", call("Agent", map[string]any{"prompt": "Find the callers"}), ActivityKindResult{Kind: "task", Label: "Agent", Detail: "Find the callers", ToolName: "Agent", ToolUseID: "tu-Agent"}},
		{"other tool", call("WebFetch", map[string]any{"url": "https://example.com", "prompt": "summarize"}), ActivityKindResult{Kind: "tool", Label: "WebFetch", Detail: "https://example.com", ToolName: "WebFetch", ToolUseID: "tu-WebFetch"}},
		{"tool without input", call("TodoWrite", nil), ActivityKindResult{Kind: "tool", Label: "TodoWrite", ToolName: "TodoWrite", ToolUseID: "tu-TodoWrite"}},
	}
	for _, c := range cases {
		if got := activityOf(t, c.doc); !equalActivity(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestActivityKindResultsAndOtherLines(t *testing.T) {
	result := transcriptLine("user", "user", []any{map[string]any{"type": "tool_result", "tool_use_id": "tu1", "is_error": true, "content": []any{map[string]any{"type": "text", "text": "exit status 1"}}}})
	if got := activityOf(t, result); !equalActivity(got, ActivityKindResult{Kind: "result", Label: "result", Detail: "exit status 1", ToolUseID: "tu1", IsError: true}) {
		t.Errorf("tool result: %+v", got)
	}
	plain := transcriptLine("user", "user", []any{map[string]any{"type": "tool_result", "tool_use_id": "tu2", "content": "ok"}})
	if got := activityOf(t, plain); got.Kind != "result" || got.Detail != "ok" || got.IsError || got.ToolUseID != "tu2" {
		t.Errorf("string result: %+v", got)
	}
	cases := []struct {
		name  string
		doc   session.Doc
		label string
	}{
		{"empty", session.Doc{}, "other"},
		{"system", session.Doc{"line": map[string]any{"type": "system", "subtype": "stop_hook_summary"}}, "system:stop_hook_summary"},
		{"hook attachment", session.Doc{"line": map[string]any{"type": "attachment", "attachment": map[string]any{"type": "hook_success"}}}, "attachment:hook_success"},
		{"last prompt", session.Doc{"line": map[string]any{"type": "last-prompt", "display": "x", "sessionId": "s"}}, "last-prompt"},
		{"summary", session.Doc{"line": map[string]any{"type": "summary", "summary": "…"}}, "summary"},
		{"assistant without content", transcriptLine("assistant", "assistant", nil), "assistant"},
	}
	for _, c := range cases {
		if got := activityOf(t, c.doc); got.Kind != "other" || got.Label != c.label || got.Detail != "" {
			t.Errorf("%s: got %+v, want other/%s", c.name, got, c.label)
		}
	}
	if got := marshalEnrichment(t, ActivityKind, session.Doc{}); got != `{"kind":"other","label":"other","detail":"","tool_name":"","tool_use_id":""}` {
		t.Errorf("stored shape = %s", got)
	}
}

func equalActivity(a, b ActivityKindResult) bool {
	if len(a.Blocks) != len(b.Blocks) {
		return false
	}
	for i := range a.Blocks {
		if a.Blocks[i] != b.Blocks[i] {
			return false
		}
	}
	return a.Kind == b.Kind && a.Label == b.Label && a.Detail == b.Detail && a.ToolName == b.ToolName && a.ToolUseID == b.ToolUseID && a.IsError == b.IsError
}

func TestActivityKindSystemRecords(t *testing.T) {
	cases := []struct {
		name string
		doc  session.Doc
		want ActivityKindResult
	}{
		{"compaction", session.Doc{"line": map[string]any{"type": "system", "subtype": "compact_boundary", "compactMetadata": map[string]any{"trigger": "auto", "preTokens": 791988.0}}}, ActivityKindResult{Kind: "compaction", Label: "compaction", Detail: "auto 791988 tokens"}},
		{"api error", session.Doc{"line": map[string]any{"type": "system", "subtype": "api_error", "error": map[string]any{"status": 529.0, "message": "Overloaded"}}}, ActivityKindResult{Kind: "api_error", Label: "api_error", Detail: "529 Overloaded"}},
		{"turn", session.Doc{"line": map[string]any{"type": "system", "subtype": "turn_duration", "durationMs": 12345.0}}, ActivityKindResult{Kind: "turn", Label: "turn", Detail: "12.345s"}},
	}
	for _, c := range cases {
		if got := activityOf(t, c.doc); !equalActivity(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestCommitMessageFromAFileHereDocument(t *testing.T) {
	cases := []struct {
		name    string
		command string
		want    string
	}{
		{"quoted delimiter", "git commit -q -F - <<'EOF'\nmind-palace: Go 1.26.12\n\nbody line\nEOF", "mind-palace: Go 1.26.12"},
		{"sign-off flag", "git commit -s -F - <<'EOF'\nsubject here\n\nbody\nEOF", "subject here"},
		{"long flag", "git commit --file - <<EOF\nsubject here\nEOF", "subject here"},
		{"long flag with equals", "git commit --file=- <<\"EOF\"\nsubject here\nEOF", "subject here"},
		{"tab-stripping", "git commit -q -s -F - <<-EOF\n\tsubject here\n\tEOF", "subject here"},
		{"flags after", "git commit -F - -s <<'EOF'\nsubject here\nEOF", "subject here"},
		{"operator against the dash", "git commit -F -<<EOF\nsubject here\nEOF", "subject here"},
		{"other delimiter after cd", "cd x && git commit -F - <<'MSG'\nfix: thing\nMSG", "fix: thing"},
		{"blank first line", "git commit -F - <<'EOF'\n\n  subject here\nEOF\n", "subject here"},
		{"body mentions -m", "git commit -F - <<'EOF'\nsubject here\n\nuse -m \"other\" next time\nEOF", "subject here"},
		{"message file", "git commit -F msg.txt", "git commit -F msg.txt"},
		{"blank body", "git commit -F - <<'EOF'\n\n  \nEOF", "git commit -F - <<'EOF'"},
		{"here-document of a later stage", "git commit -F - && cat <<'EOF'\nnot it\nEOF", "git commit -F - && cat <<'EOF'"},
		{"here-string", "git commit -F - <<<\"subject\"", "git commit -F - <<<\"subject\""},
	}
	for _, c := range cases {
		got, ok := commitMessage(c.command)
		if !ok || got != c.want {
			t.Errorf("%s: got %q, %v, want %q, true", c.name, got, ok, c.want)
		}
	}
}

// commandItem is a command a script ran: call and result on one line.
func commandItem(t *testing.T, id, script, rest string) session.Doc {
	t.Helper()
	command, err := json.Marshal([]string{"/bin/bash", "-lc", script})
	if err != nil {
		t.Fatal(err)
	}
	return codexLine(t, "event_msg", `{"type":"item_completed","item":{"type":"CommandExecution","id":"`+id+`","command":`+string(command)+`,"cwd":"file:///work/shop",`+rest+`}}`)
}

func TestActivityOfACompleteAction(t *testing.T) {
	failed := commandItem(t, "exec-1", "go test ./...", `"status":"failed","exit_code":1,"aggregated_output":"FAIL shop\n"`)
	want := ActivityKindResult{Kind: ActivityBash, Label: "exec_command", Detail: "go test ./...", ToolName: "exec_command", ToolUseID: "exec-1", IsError: true}
	if got := activityOf(t, failed); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := detailOf(t, failed); got.Tool != ResultBash || got.ToolUseID != "exec-1" || got.Stdout != "FAIL shop\n" || got.ExitCode == nil || *got.ExitCode != 1 {
		t.Errorf("the result on the same line: %+v", got)
	}
	commit := commandItem(t, "exec-2", "git commit -m 'Page the store'", `"status":"completed","exit_code":0,"aggregated_output":""`)
	if got := activityOf(t, commit); got.Kind != ActivityCommit || got.Detail != "Page the store" || got.IsError {
		t.Errorf("a commit: %+v", got)
	}
}

func TestActivityOfAnActionUpdate(t *testing.T) {
	for _, tc := range []struct {
		name string
		doc  session.Doc
		want ActivityKindResult
	}{
		{"output", codexLine(t, "response_item", `{"type":"function_call_output","call_id":"call_1","output":"Plan updated"}`),
			ActivityKindResult{Kind: ActivityResult, Label: ActivityResult, Detail: "Plan updated", ToolUseID: "call_1"}},
		{"no text in the output", codexLine(t, "response_item", `{"type":"function_call_output","call_id":"call_1","output":""}`),
			ActivityKindResult{Kind: ActivityResult, Label: ActivityResult, ToolUseID: "call_1"}},
		{"exit code", commandItem(t, "call_1", "go test ./...", `"status":"failed","exit_code":1,"aggregated_output":"FAIL shop"`),
			ActivityKindResult{Kind: ActivityResult, Label: ActivityResult, ToolUseID: "call_1", IsError: true}},
		{"a failure", codexLine(t, "event_msg", `{"type":"item_completed","item":{"type":"McpToolCall","id":"call_1","server":"abacus","tool":"weigh","status":"failed","result":{"content":[{"type":"text","text":"never\nweighed"}],"isError":true}}}`),
			ActivityKindResult{Kind: ActivityResult, Label: ActivityResult, Detail: "never weighed", ToolUseID: "call_1", IsError: true}},
		{"a failure without a text", codexLine(t, "event_msg", `{"type":"item_completed","item":{"type":"McpToolCall","id":"call_1","server":"abacus","tool":"weigh","status":"failed"}}`),
			ActivityKindResult{Kind: ActivityResult, Label: ActivityResult, ToolUseID: "call_1", IsError: true}},
		{"no failure", codexLine(t, "event_msg", `{"type":"item_completed","item":{"type":"McpToolCall","id":"call_1","server":"abacus","tool":"add","status":"completed"}}`),
			ActivityKindResult{Kind: ActivityOther, Label: "event_msg:item_completed:McpToolCall"}},
		{"subagent started", codexLine(t, "event_msg", `{"type":"item_completed","item":{"type":"SubAgentActivity","id":"call_1","kind":"started","agent_thread_id":"t-2"}}`),
			ActivityKindResult{Kind: ActivityOther, Label: "event_msg:item_completed:SubAgentActivity"}},
	} {
		if got := activityOf(t, tc.doc); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestActivityOfAFailedTurn(t *testing.T) {
	failed := codexLine(t, "event_msg", `{"type":"task_complete","duration_ms":969,"error":{"message":"No such model","codex_error_info":"model_not_found"}}`)
	if got, want := activityOf(t, failed), (ActivityKindResult{Kind: ActivityAPIError, Label: ActivityAPIError, Detail: "No such model"}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	status := codexLine(t, "event_msg", `{"type":"task_complete","error":{"message":"Disconnected","codex_error_info":{"response_stream_disconnected":{"http_status_code":502}}}}`)
	if got := activityOf(t, status); got.Kind != ActivityAPIError || got.Detail != "502 Disconnected" {
		t.Errorf("with a status: %+v", got)
	}
	ended := codexLine(t, "event_msg", `{"type":"turn_aborted","duration_ms":1500}`)
	if got := activityOf(t, ended); got.Kind != ActivityTurn || got.Detail != "1.5s" {
		t.Errorf("an aborted turn: %+v", got)
	}
}

func TestActivityOfAnInjectedStep(t *testing.T) {
	for _, tc := range []struct {
		name string
		doc  session.Doc
		want ActivityKindResult
	}{
		{"instructions", codexLine(t, "response_item", `{"type":"message","role":"developer","content":[{"type":"input_text","text":"Use tabs."},{"type":"input_text","text":"Be brief."}]}`),
			ActivityKindResult{Kind: ActivityOther, Label: ActivityInjected}},
		// The digest shows the text, and nothing else of the row has it.
		{"a message between agents", codexLine(t, "response_item", `{"type":"agent_message","author":"/root/review","content":[{"type":"input_text","text":"Two\nfindings."}]}`),
			ActivityKindResult{Kind: ActivityOther, Label: ActivityInjected, Detail: "Two findings.", Author: "/root/review"}},
		// The person's prompt is what the line is about, wherever it stands.
		{"a prompt behind what Codex added", injectedMessage(t, "Use tabs.", "Page the store."),
			ActivityKindResult{Kind: ActivityUser, Label: ActivityUser, Detail: "Page the store.", Blocks: []string{ActivityOther}}},
	} {
		if got := activityOf(t, tc.doc); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
	if got := marshalEnrichment(t, ActivityKind, transcriptLine("user", "user", "hi")); strings.Contains(got, "author") {
		t.Errorf("a line of Claude Code has an author: %s", got)
	}
}

// TestActivityOfAPromptWithAPicture: the words are what the line is about,
// also where the picture stands before them, as Codex writes it.
func TestActivityOfAPromptWithAPicture(t *testing.T) {
	const open, picture, end, words = `{"type":"input_text","text":"<image name=[Image #1]>"}`, `{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgo="}`,
		`{"type":"input_text","text":"</image>"}`, `{"type":"input_text","text":"What is wrong here?"}`
	prompt := func(parts ...string) session.Doc {
		return codexLine(t, "response_item", `{"type":"message","role":"user","content":[`+strings.Join(parts, ",")+`]}`)
	}
	asked := ActivityKindResult{Kind: ActivityUser, Label: ActivityUser, Detail: "What is wrong here?", Blocks: []string{ActivityOther}}
	for _, tc := range []struct {
		name string
		doc  session.Doc
		want ActivityKindResult
	}{
		{"before the words", prompt(open, picture, end, words), asked},
		{"behind the words", prompt(words, open, picture, end), asked},
		{"alone", prompt(open, picture, end), ActivityKindResult{Kind: ActivityOther, Label: record.PartImage}},
		// Of Claude Code the first block decides.
		{"of Claude Code", transcriptLine("user", "user", []any{
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": "iVBORw0KGgo="}},
			map[string]any{"type": "text", "text": "What is wrong here?"}}),
			ActivityKindResult{Kind: ActivityOther, Label: record.PartImage, Blocks: []string{ActivityUser}}},
	} {
		if got := activityOf(t, tc.doc); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// TestActivityOfAPromptWithAnUnreadablePicture: Codex puts a note in the
// picture's place. The words decide the row, but a prompt without words still
// shows the note.
func TestActivityOfAPromptWithAnUnreadablePicture(t *testing.T) {
	const note, open, end = "image content omitted because it could not be processed", `<image name=[Image #1] path="/work/a.png">`, "</image>"
	prompt := func(textsAndKinds ...string) session.Doc {
		var content, kinds []any
		for i := 0; i < len(textsAndKinds); i += 2 {
			content = append(content, map[string]any{"type": "input_text", "text": textsAndKinds[i]})
			kinds = append(kinds, textsAndKinds[i+1])
		}
		payload, err := json.Marshal(map[string]any{"type": "message", "role": "user", "content": content,
			"internal_chat_message_metadata_passthrough": map[string]any{"content_item_kinds": kinds}})
		if err != nil {
			t.Fatal(err)
		}
		return codexLine(t, "response_item", string(payload))
	}
	const text, failed = "user.text", "images.preparation_error"
	row := func(detail string, blocks ...string) ActivityKindResult {
		return ActivityKindResult{Kind: ActivityUser, Label: ActivityUser, Detail: detail, Blocks: blocks}
	}
	for _, tc := range []struct {
		name string
		doc  session.Doc
		want ActivityKindResult
	}{
		{"before the words", prompt(open, text, note, failed, end, text, "What is wrong here?", text), row("What is wrong here?", ActivityUser)},
		{"behind the words", prompt("What is wrong here?", text, open, text, note, failed, end, text), row("What is wrong here?", ActivityUser)},
		{"two pictures and a blank", prompt(open, text, note, failed, end, text, open, text, note, failed, end, text, " \n", text, "Why?", text),
			row("Why?", ActivityUser, ActivityUser, ActivityUser)},
		{"behind what Codex added", prompt("Use tabs.", "agents_md.instructions", open, text, note, failed, end, text, "Why?", text), row("Why?", ActivityOther, ActivityUser)},
		{"alone", prompt(open, text, note, failed, end, text), row(note)},
		{"with a blank", prompt(" ", text, open, text, note, failed, end, text), row(note, ActivityUser)},
		{"only a blank", prompt(" ", text), row("")},
		// The person may write the very words of the note.
		{"typed", prompt(note, text, "Why?", text), row(note, ActivityUser)},
	} {
		if got := activityOf(t, tc.doc); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
	// Of Claude Code the first block decides, also a blank one.
	claude := transcriptLine("user", "user", []any{map[string]any{"type": "text", "text": " "}, map[string]any{"type": "text", "text": "Why?"}})
	if got, want := activityOf(t, claude), row("", ActivityUser); !reflect.DeepEqual(got, want) {
		t.Errorf("of Claude Code: got %+v, want %+v", got, want)
	}
}

// TestActivityOfAResultWithoutABlock: the structured result of a Claude Code
// line without a tool_result belongs to no call, so it is no result.
func TestActivityOfAResultWithoutABlock(t *testing.T) {
	for _, tc := range []struct {
		content any
		want    ActivityKindResult
	}{
		{[]any{}, ActivityKindResult{Kind: ActivityOther, Label: "user"}},
		{"hi", ActivityKindResult{Kind: ActivityUser, Label: ActivityUser, Detail: "hi"}},
	} {
		doc := transcriptLine("user", "user", tc.content)
		doc.Line()["toolUseResult"] = map[string]any{"stdout": "x", "exitCode": 1.0}
		if got := activityOf(t, doc); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("content %v: got %+v, want %+v", tc.content, got, tc.want)
		}
	}
}

// TestActivityOfAHugeLine: one goroutine enriches the lines of every account,
// so the time must grow with the line, not with its square. Quadratic code
// takes far longer than the limit, linear code a small part of it.
func TestActivityOfAHugeLine(t *testing.T) {
	const n, limit = 100_000, 5 * time.Second
	step := &record.Step{Source: record.SourceAgent}
	c := &record.Canonical{Multi: &record.Multi{}}
	for i := range n {
		id := fmt.Sprintf("call_%06d", i)
		step.Content = append(step.Content, record.Part{Type: record.PartAction})
		step.Actions = append(step.Actions, record.Action{ActionID: id, Name: "ls"})
		c.Multi.Actions = append(c.Multi.Actions, record.Canonical{FileDelete: &record.FileDelete{Path: id}})
	}
	start := time.Now()
	rows := stepActivities(step)
	if took := time.Since(start); len(rows) != n || rows[n-1].ToolUseID != step.Actions[n-1].ActionID || took > limit {
		t.Errorf("%d calls give %d rows in %s, the last of %q", n, len(rows), took, rows[len(rows)-1].ToolUseID)
	}
	start = time.Now()
	files := c.ChangedFiles()
	if took := time.Since(start); len(files) != n || took > limit {
		t.Errorf("%d changes give %d files in %s", n, len(files), took)
	}
}

func TestActivityKindOfEachCanonicalType(t *testing.T) {
	item := func(payload string) session.Doc { return codexLine(t, "response_item", payload) }
	call := func(name, arguments string) session.Doc {
		text, err := json.Marshal(arguments)
		if err != nil {
			t.Fatal(err)
		}
		return item(`{"type":"function_call","call_id":"call_1","name":"` + name + `","arguments":` + string(text) + `}`)
	}
	patch := func(body string) session.Doc {
		return item(`{"type":"custom_tool_call","call_id":"call_1","name":"apply_patch","input":"*** Begin Patch\n` + body + `*** End Patch\n"}`)
	}
	for _, tc := range []struct {
		name         string
		doc          session.Doc
		kind, detail string
	}{
		{"a command", call("exec_command", `{"cmd":"go vet ./..."}`), ActivityBash, "go vet ./..."},
		{"a changed file", patch(`*** Update File: shop/a.go\n@@\n-a\n+b\n`), ActivityEdit, "a.go"},
		{"a deleted file", patch(`*** Delete File: shop/old.go\n`), ActivityEdit, "old.go"},
		{"a moved file", patch(`*** Update File: shop/a.go\n*** Move to: shop/b.go\n`), ActivityEdit, "b.go"},
		{"several files", patch(`*** Add File: shop/first.go\n+a\n*** Delete File: shop/second.go\n`), ActivityEdit, "first.go"},
		{"a patch that cannot be read", patch(``), ActivityEdit, ""},
		{"a picture", call("view_image", `{"path":"/work/shot.png"}`), ActivityRead, "shot.png"},
		{"a subagent", call("spawn_agent", `{"task_name":"review","message":"Read it"}`), ActivityTask, "review"},
		{"a script", item(`{"type":"custom_tool_call","call_id":"call_1","name":"exec","input":"text(\"hi\");\n"}`), ActivityTool, `text("hi");`},
		{"an MCP tool", item(`{"type":"function_call","call_id":"call_1","namespace":"mcp__tracker","name":"find_issue","arguments":"{\"query\":\"coupon\"}"}`), ActivityTool, "coupon"},
		{"waiting", call("wait_agent", `{"timeout_ms":1000}`), ActivityTool, ""},
		{"stopping a subagent", call("close_agent", `{"target":"t-2"}`), ActivityTool, "t-2"},
		{"input for a command", call("write_stdin", `{"session_id":7,"chars":"yes\n"}`), ActivityTool, "yes"},
		{"a question", call("request_user_input", `{"questions":[{"question":"Which rate?"}]}`), ActivityTool, "Which rate?"},
		{"a search for tools", item(`{"type":"tool_search_call","call_id":"call_1","arguments":{"query":"issues"}}`), ActivityTool, "issues"},
		{"a web search", item(`{"type":"web_search_call","id":"call_1","action":{"type":"search","query":"go 1.26"}}`), ActivityTool, "go 1.26"},
		{"a web page", item(`{"type":"web_search_call","id":"call_1","action":{"type":"open_page","url":"https://example.com"}}`), ActivityTool, "https://example.com"},
		{"a picture made", item(`{"type":"image_generation_call","id":"call_1","revised_prompt":"a red door"}`), ActivityTool, "a red door"},
		{"a tool without a kind", call("update_plan", `{"plan":[]}`), ActivityTool, ""},
	} {
		got := activityOf(t, tc.doc)
		if got.Kind != tc.kind || got.Detail != tc.detail || got.ToolUseID != "call_1" || got.ToolName == "" || got.Label != got.ToolName {
			t.Errorf("%s: got %+v, want %s %q", tc.name, got, tc.kind, tc.detail)
		}
	}
}

// TestActivityNamesEveryFileOfAPatch: Detail has room for one file only.
func TestActivityNamesEveryFileOfAPatch(t *testing.T) {
	patch := func(body string) session.Doc {
		return codexLine(t, "response_item", `{"type":"custom_tool_call","call_id":"c","name":"apply_patch","input":"*** Begin Patch\n`+body+`*** End Patch\n"}`)
	}
	got := activityOf(t, patch(`*** Update File: shop/a.go\n*** Move to: shop/b.go\n@@\n-a\n+b\n*** Add File: c.go\n+a\n*** Delete File: old/c.go\n`))
	if want := []string{"b.go", "c.go", "c.go"}; got.Detail != "b.go" || !slices.Equal(got.Files, want) {
		t.Errorf("got %q and the files %q, want the first of %q", got.Detail, got.Files, want)
	}
	if got := activityOf(t, patch(`*** Update File: shop/a.go\n@@\n-a\n+b\n`)); got.Files != nil {
		t.Errorf("one file: got the files %q, want none beside %q", got.Files, got.Detail)
	}
}

func TestActivityOfOtherCodexLines(t *testing.T) {
	for _, tc := range []struct {
		name string
		doc  session.Doc
		want ActivityKindResult
	}{
		{"rolled back turns", codexLine(t, "event_msg", `{"type":"thread_rolled_back","num_turns":2}`), ActivityKindResult{Kind: ActivityOther, Label: "event_msg:thread_rolled_back", Detail: "2"}},
		{"compaction", codexLine(t, "compacted", `{"message":"The store is paged."}`), ActivityKindResult{Kind: ActivityCompaction, Label: ActivityCompaction}},
		{"usage", codexLine(t, "token_usage_record", `{"thread_id":"t-1",`+codexTokens+`}`), ActivityKindResult{Kind: ActivityOther, Label: "token_usage_record"}},
		{"reply", codexLine(t, "response_item", `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Paged."}]}`), ActivityKindResult{Kind: ActivityResponse, Label: ActivityResponse, Detail: "Paged."}},
		{"thought", codexLine(t, "response_item", `{"type":"reasoning","summary":[{"type":"summary_text","text":"Which rate?"}]}`), ActivityKindResult{Kind: ActivityThinking, Label: ActivityThinking, Detail: "Which rate?"}},
	} {
		if got := activityOf(t, tc.doc); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
