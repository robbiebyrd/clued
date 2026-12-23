package enrichers

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/structpatch"
	capture "github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// This file goes with the last commit of story 0295-ww8.

// claudeCodeLines are the synthetic Claude Code lines of story 0290-spf,
// main file and subagent file, those of the adapter's own tests, and those
// of writtenLines, as stored documents.
func claudeCodeLines(t *testing.T) []session.Doc {
	t.Helper()
	golden := filepath.Join("..", "transcriptgolden", "testdata", "session")
	texts := writtenLines(t)
	for _, file := range []string{
		filepath.Join(golden, "main.jsonl"),
		filepath.Join(golden, "subagents", "agent-review.jsonl"),
		filepath.Join("..", "agents", "claudecode", "testdata", "extra.jsonl"),
	} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		texts = append(texts, strings.Split(strings.TrimSpace(string(raw)), "\n")...)
	}
	var out []session.Doc
	for seq, text := range texts {
		out = append(out, session.Doc{"session_id": "s1", "account_id": "acc", "seq": seq, "line": capture.DecodeLine(text)})
	}
	return out
}

// writtenLines are the calls and refusals of the adapter's readers_test.go,
// and each content of a message on a line of the user's, of the agent's and
// of a copied request, with each role.
func writtenLines(t *testing.T) []string {
	t.Helper()
	var out []string
	add := func(line map[string]any) {
		text, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(text))
	}
	text := func(s string) any { return map[string]any{"type": "text", "text": s} }
	result := func(s string, failed bool) any {
		return map[string]any{"type": "tool_result", "tool_use_id": "toolu_1", "content": s, "is_error": failed}
	}
	input := map[string]any{"command": "\x1b[1mgo\x1b[0m test ./...", "file_path": "/a/b.go", "pattern": "total", "path": "/a", "description": "Review",
		"prompt": "Read it", "url": "https://example.com", "input": "free text"}
	contents := []any{
		"A plain text with Error: in it", []any{}, []any{text("Error: in a block"), text("more")},
		[]any{map[string]any{"type": "thinking", "thinking": "Which rate?"}, text("This one."), toolUse("Bash", "toolu_1", input)},
		[]any{map[string]any{"type": "image"}, text("What is this?")},
	}
	for _, name := range []string{"Bash", "Write", "Edit", "MultiEdit", "NotebookEdit", "Read", "Grep", "Glob", "Task", "Agent", "LS", "WebFetch", "mcp__tracker__get_issue", ""} {
		contents = append(contents, []any{toolUse(name, "toolu_1", input)}, []any{toolUse(name, "", nil)})
	}
	for _, refusal := range []string{
		"", "fine", "Blocked: no", "  Blocked: no", "it was Blocked: no",
		"InputValidationError: x", "Permission for this action was denied", "Refusing to write through symlink /a",
		"The user doesn't want to proceed", "Tool use was rejected", "This operation was blocked by a hook",
		"the user doesn't want to proceed", "Tool use was rejected, InputValidationError: x", "Blocked: Tool use was rejected",
	} {
		contents = append(contents, []any{result(refusal, false)}, []any{result("ok", false), result(refusal, true)})
	}
	for _, content := range contents {
		for _, l := range []struct{ typ, role string }{
			{"user", "user"}, {"assistant", "assistant"}, {"user", "assistant"}, {"assistant", "user"},
			{"api-request-blob", "user"}, {"api-request-blob", "assistant"}, {"api-request-blob", "system"},
		} {
			if blocks, _ := content.([]any); len(blocks) > 0 && l.role != "user" && blocks[0].(map[string]any)["type"] == "tool_result" {
				continue // only the user's messages hold results
			}
			add(map[string]any{"type": l.typ, "message": map[string]any{"role": l.role, "content": content}})
		}
		for _, mark := range []string{"isMeta", "isCompactSummary"} {
			add(map[string]any{"type": "user", mark: true, "message": map[string]any{"role": "user", "content": content}})
		}
	}
	return out
}

// TestNewReadersAgree gives every Claude Code line to the readers before
// story 0295-ww8, which are below, and to those that read its record.
// It goes with them; the goldens of session/transcriptgolden stay.
func TestNewReadersAgree(t *testing.T) {
	enriched := func(e session.Enricher) func(session.Doc) any {
		return func(d session.Doc) any {
			if !e.Matches(d) {
				return "no match"
			}
			v, err := e.Enrich(t.Context(), d, nil)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
	}
	lines := claudeCodeLines(t)
	for _, reader := range []struct {
		name     string
		old, new func(session.Doc) any
	}{
		{"activity-kind", func(d session.Doc) any { return oldActivity(d) }, enriched(ActivityKind)},
		{"tool-result-detail", func(d session.Doc) any {
			if d.Line()["toolUseResult"] == nil {
				return "no match"
			}
			return oldToolResult(d)
		}, enriched(ToolResultDetailEnricher)},
		{"system-record", func(d session.Doc) any {
			if d.Line()["type"] != "system" {
				return "no match"
			}
			return oldSystemRecord(d.Line())
		}, enriched(SystemRecordEnricher)},
		{"error-flag", func(d session.Doc) any { return oldErrorFlag(d) }, enriched(ErrorFlag)},
	} {
		results := map[string]bool{}
		for _, d := range lines {
			want, got := asJSON(t, reader.old(d)), asJSON(t, reader.new(d))
			results[want] = true
			if got != want {
				t.Errorf("%s\n line %s\n new  %s\n old  %s", reader.name, asJSON(t, d["line"]), got, want)
			}
		}
		if len(results) < 10 {
			t.Errorf("%s: the lines give only %d results, so little was compared", reader.name, len(results))
		}
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	text, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// The readers of Claude Code's line before story 0295-ww8.

var oldRejectionMarkers = []struct {
	Text   string
	Reason string
}{
	{"InputValidationError:", RejectionInputValidation},
	{"Permission for this action was denied", RejectionPermissionDenied},
	{"Refusing to write through symlink", RejectionSymlink},
	{"The user doesn't want to proceed", RejectionUserDeclined},
	{"Tool use was rejected", RejectionUserDeclined},
	{"This operation was blocked by a hook", RejectionBlockedByHook},
	{"Blocked:", RejectionOther},
}

func oldActivity(doc session.Doc) ActivityKindResult {
	line := doc.Line()
	lineType, _ := line.String("type")
	role, _ := doc.Message().String("role")
	if lineType != "user" && lineType != "assistant" || role != "user" && role != "assistant" {
		return oldOtherActivity(line)
	}
	// A prompt typed by the user is a string message.
	if text, ok := doc.Message().String("content"); ok {
		if role == "user" {
			return ActivityKindResult{Kind: ActivityUser, Label: ActivityUser, Detail: activityDetail(text)}
		}
		return ActivityKindResult{Kind: ActivityResponse, Label: ActivityResponse, Detail: activityDetail(text)}
	}
	blocks := doc.Content()
	if len(blocks) == 0 {
		return oldOtherActivity(line)
	}
	first := oldBlockActivity(blocks[0], role)
	for _, b := range blocks[1:] {
		first.Blocks = append(first.Blocks, oldBlockActivity(b, role).Kind)
	}
	return first
}

func oldOtherActivity(line session.Doc) ActivityKindResult {
	if t, _ := line.String("type"); t == "system" {
		r := oldSystemRecord(line)
		switch r.Subtype {
		case "compact_boundary":
			detail := r.Trigger
			if r.PreTokens > 0 {
				detail = strings.TrimSpace(fmt.Sprintf("%s %d tokens", r.Trigger, r.PreTokens))
			}
			return ActivityKindResult{Kind: ActivityCompaction, Label: ActivityCompaction, Detail: detail}
		case "api_error":
			detail := r.Message
			if r.Status > 0 {
				detail = strings.TrimSpace(fmt.Sprintf("%d %s", r.Status, r.Message))
			}
			return ActivityKindResult{Kind: ActivityAPIError, Label: ActivityAPIError, Detail: detail}
		case "turn_duration":
			return ActivityKindResult{Kind: ActivityTurn, Label: ActivityTurn, Detail: (time.Duration(r.DurationMs) * time.Millisecond).String()}
		}
	}
	label, _ := line.String("type")
	if sub, ok := line.String("subtype"); ok && sub != "" {
		label += ":" + sub
	}
	if att, ok := line.Map("attachment").String("type"); ok && att != "" {
		label += ":" + att
	}
	if label == "" {
		label = ActivityOther
	}
	return ActivityKindResult{Kind: ActivityOther, Label: label}
}

func oldBlockActivity(block session.Doc, role string) ActivityKindResult {
	blockType, _ := block.String("type")
	switch blockType {
	case "text":
		text, _ := block.String("text")
		if role == "user" {
			return ActivityKindResult{Kind: ActivityUser, Label: ActivityUser, Detail: activityDetail(text)}
		}
		return ActivityKindResult{Kind: ActivityResponse, Label: ActivityResponse, Detail: activityDetail(text)}
	case "thinking", "redacted_thinking":
		text, _ := block.String("thinking")
		return ActivityKindResult{Kind: ActivityThinking, Label: ActivityThinking, Detail: activityDetail(text)}
	case "tool_use":
		return oldToolUseActivity(block)
	case "tool_result":
		id, _ := block.String("tool_use_id")
		isErr, _ := block["is_error"].(bool)
		return ActivityKindResult{Kind: ActivityResult, Label: ActivityResult, Detail: activityDetail(oldResultText(block["content"])), ToolUseID: id, IsError: isErr}
	}
	if blockType == "" {
		blockType = ActivityOther
	}
	return ActivityKindResult{Kind: ActivityOther, Label: blockType}
}

func oldToolUseActivity(block session.Doc) ActivityKindResult {
	name, _ := block.String("name")
	id, _ := block.String("id")
	input := block.Map("input")
	r := ActivityKindResult{Kind: ActivityTool, Label: name, ToolName: name, ToolUseID: id}
	if r.Label == "" {
		r.Label = ActivityTool
	}
	switch name {
	case "Bash":
		command, _ := input.String("command")
		command = stripANSI(command)
		if message, ok := commitMessage(command); ok {
			r.Kind, r.Detail = ActivityCommit, activityDetail(message)
		} else {
			r.Kind, r.Detail = ActivityBash, activityDetail(command)
		}
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		r.Kind, r.Detail = ActivityEdit, baseName(firstString(input, "file_path", "notebook_path"))
	case "Read":
		r.Kind, r.Detail = ActivityRead, baseName(firstString(input, "file_path"))
	case "Glob", "Grep":
		r.Kind, r.Detail = ActivityRead, activityDetail(firstString(input, "pattern", "path"))
	case "Task", "Agent":
		r.Kind, r.Detail = ActivityTask, activityDetail(firstString(input, "description", "prompt"))
	default:
		r.Detail = activityDetail(firstString(input, "url", "query", "pattern", "description", "skill", "command", "file_path", "prompt"))
	}
	return r
}

func oldResultText(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, item := range c {
			var b session.Doc
			switch m := item.(type) {
			case map[string]any:
				b = session.Doc(m)
			case session.Doc:
				b = m
			}
			if text, ok := b.String("text"); ok {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func oldSystemRecord(line session.Doc) SystemRecord {
	r := SystemRecord{}
	r.Subtype, _ = line.String("subtype")
	if content, ok := line.String("content"); ok {
		r.Text = activityDetail(content)
	}
	switch r.Subtype {
	case "turn_duration":
		r.DurationMs = count(oldFirstOf(line, "durationMs", "duration_ms", "duration"))
	case "api_error":
		errDoc := line.Map("error")
		r.Status, _ = seqOf(oldFirstOf(line, "status", "statusCode", "status_code"))
		if r.Status == 0 {
			r.Status, _ = seqOf(oldFirstOf(errDoc, "status", "statusCode", "status_code"))
		}
		if msg, ok := line.String("message"); ok {
			r.Message = activityDetail(msg)
		} else if msg, ok := errDoc.String("message"); ok {
			r.Message = activityDetail(msg)
		} else if errText, ok := line.String("error"); ok {
			r.Message = activityDetail(errText)
		} else {
			r.Message = r.Text
		}
		r.Retry, _ = seqOf(oldFirstOf(line, "retryAttempt", "retry", "attempt", "retries"))
	case "compact_boundary":
		meta := line.Map("compactMetadata")
		if meta == nil {
			meta = line
		}
		r.Trigger, _ = meta.String("trigger")
		r.PreTokens = count(oldFirstOf(meta, "preTokens", "pre_tokens"))
		r.PostTokens = count(oldFirstOf(meta, "postTokens", "post_tokens"))
	case "stop_hook_summary":
		r.HookCount, _ = seqOf(line["hookCount"])
		if errs, ok := line["hookErrors"].([]any); ok && len(errs) > 0 {
			r.HookError = true
		}
	}
	return r
}

func oldFirstOf(d session.Doc, keys ...string) any {
	for _, k := range keys {
		if v, ok := d[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

func oldToolResult(doc session.Doc) ToolResultDetail {
	var d ToolResultDetail
	for _, block := range doc.Content() {
		if block["type"] == "tool_result" {
			d.ToolUseID, _ = block.String("tool_use_id")
			break
		}
	}
	raw := doc.Line()["toolUseResult"]
	if text, ok := raw.(string); ok {
		d.Tool, d.Text = ResultText, capText(stripANSI(text), outputCap)
		d.Summary = activityDetail(firstLine(text))
		return d
	}
	r := session.Doc(nil)
	switch m := raw.(type) {
	case map[string]any:
		r = session.Doc(m)
	case session.Doc:
		r = m
	}
	if r == nil {
		d.Tool = ResultOther
		return d
	}
	switch {
	case r["structuredPatch"] != nil:
		d.FilePath, _ = r.String("filePath")
		if s, ok := structpatch.Parse(r["structuredPatch"]); ok {
			d.Hunks, d.LinesAdded, d.LinesRemoved, d.Span, d.Diff = s.Hunks, s.LinesAdded, s.LinesRemoved, s.Span, capText(s.Diff, diffCap)
		}
		d.Tool = ResultEdit
		if kind, _ := r.String("type"); kind == "create" {
			d.Tool = ResultWrite
		}
		d.Summary = strings.TrimSpace(fmt.Sprintf("%s %s +%d -%d", baseName(d.FilePath), d.Span, d.LinesAdded, d.LinesRemoved))
	case oldHas(r, "stdout") || oldHas(r, "stderr") || oldHas(r, "interrupted"):
		d.Tool = ResultBash
		stdout, _ := r.String("stdout")
		stderr, _ := r.String("stderr")
		d.Stdout, d.Stderr = capText(stripANSI(stdout), outputCap), capText(stripANSI(stderr), outputCap)
		d.Interrupted, _ = r["interrupted"].(bool)
		if code, ok := oldIntField(r, "exitCode", "exit_code", "code"); ok {
			d.ExitCode = &code
		}
		var parts []string
		if d.ExitCode != nil {
			parts = append(parts, fmt.Sprintf("exit %d", *d.ExitCode))
		}
		parts = append(parts, fmt.Sprintf("%d lines", countTextLines(stdout)))
		if stderr != "" {
			parts = append(parts, "stderr")
		}
		if d.Interrupted {
			parts = append(parts, "[interrupted]")
		}
		d.Summary = strings.Join(parts, ", ")
	case r.Map("file") != nil && (oldHas(r.Map("file"), "startLine") || oldHas(r.Map("file"), "numLines")):
		file := r.Map("file")
		d.Tool = ResultRead
		d.FilePath, _ = file.String("filePath")
		d.StartLine, _ = oldIntField(file, "startLine")
		d.NumLines, _ = oldIntField(file, "numLines")
		d.TotalLines, _ = oldIntField(file, "totalLines")
		if d.NumLines > 0 {
			d.Span = structpatch.SpanOf(d.StartLine, d.StartLine+d.NumLines-1)
		}
		d.Summary = strings.TrimSpace(baseName(d.FilePath) + " " + d.Span)
	case oldHas(r, "agentId") || oldHas(r, "description") && oldHas(r, "prompt"):
		d.Tool = ResultTask
		d.Description, _ = r.String("description")
		d.Status, _ = r.String("status")
		d.AgentID, _ = r.String("agentId")
		result, _ := r.String("result")
		if result == "" {
			result = oldResultText(r["content"])
		}
		d.Result = capText(result, outputCap)
		d.Summary = activityDetail(d.Description)
		if d.Status != "" {
			d.Summary = strings.TrimSpace(d.Summary + " (" + d.Status + ")")
		}
	default:
		d.Tool = ResultOther
		d.Keys = sortedKeys(r)
		d.Summary = strings.Join(d.Keys, ", ")
	}
	return d
}

func oldHas(d session.Doc, key string) bool {
	_, ok := d[key]
	return ok
}

func oldIntField(d session.Doc, keys ...string) (int, bool) {
	for _, k := range keys {
		if v, ok := d[k]; ok {
			if n, ok := seqOf(v); ok {
				return n, true
			}
		}
	}
	return 0, false
}

func oldRejection(text string) (reason string, rejected bool) {
	for _, m := range oldRejectionMarkers {
		if m.Text == "Blocked:" {
			if strings.HasPrefix(strings.TrimSpace(text), m.Text) {
				return m.Reason, true
			}
			continue
		}
		if strings.Contains(text, m.Text) {
			return m.Reason, true
		}
	}
	return "", false
}

func oldErrorFlag(doc session.Doc) ErrorFlagResult {
	if doc.Line() == nil {
		return ErrorFlagResult{}
	}
	if attType, _ := doc.Attachment().String("type"); attType == "hook_error" {
		return errorOfType("hook_error")
	}
	if t, _ := doc.Line().String("type"); t == "system" {
		if sub, _ := doc.Line().String("subtype"); sub == "api_error" {
			return errorOfType("api_error")
		}
	}

	content := doc.Content()
	if role, _ := doc.Message().String("role"); role == "user" {
		for _, block := range content {
			if blockType, _ := block.String("type"); blockType != "tool_result" {
				continue
			}
			if reason, rejected := oldRejection(oldResultText(block["content"])); rejected {
				r := errorOfType("tool_failure")
				r.Rejected, r.Rejection = true, reason
				r.ToolUseID, _ = block.String("tool_use_id")
				return r
			}
			if block["is_error"] == true {
				return errorOfType("tool_failure")
			}
		}
	}

	for _, block := range content {
		if blockType, _ := block.String("type"); blockType != "text" {
			continue
		}
		if text, ok := block.String("text"); ok && errorTextRe.MatchString(text) {
			return errorOfType("error_text")
		}
	}
	return ErrorFlagResult{}
}
