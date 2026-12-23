package enrichers

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/structpatch"
)

func resultLine(toolUseID string, result any) session.Doc {
	return session.Doc{"seq": 5, "line": map[string]any{
		"type":          "user",
		"message":       map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": toolUseID, "content": "ok"}}},
		"toolUseResult": result,
	}}
}

func detailOf(t *testing.T, doc session.Doc) ToolResultDetail {
	t.Helper()
	got, err := ToolResultDetailEnricher.Enrich(t.Context(), doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	return got.(ToolResultDetail)
}

func TestToolResultDetailNameAndMatching(t *testing.T) {
	requireTranscriptEnricher(t, ToolResultDetailEnricher, "tool-result-detail")
	requireBSONTagsMirrorJSON(t, ToolResultDetail{})
	if !ToolResultDetailEnricher.Matches(resultLine("t1", "x")) {
		t.Error("a line with a toolUseResult matches")
	}
	if ToolResultDetailEnricher.Matches(session.Doc{"line": map[string]any{"type": "user"}}) || ToolResultDetailEnricher.Matches(session.Doc{}) {
		t.Error("a line without a toolUseResult does not match")
	}
}

func TestToolResultDetailEditsAndWrites(t *testing.T) {
	patch := []any{map[string]any{"oldStart": 10.0, "oldLines": 3.0, "newStart": 10.0, "newLines": 5.0, "lines": []any{" a", "-b", "+c", "+d", "+e", " f"}}}
	edit := detailOf(t, resultLine("t-edit", map[string]any{"filePath": "/repo/pkg/a.go", "oldString": "b", "newString": "c\nd\ne", "structuredPatch": patch, "userModified": false}))
	if edit.Tool != "edit" || edit.ToolUseID != "t-edit" || edit.FilePath != "/repo/pkg/a.go" || edit.Span != "L10-14" || edit.LinesAdded != 3 || edit.LinesRemoved != 1 || len(edit.Hunks) != 1 {
		t.Errorf("edit = %+v", edit)
	}
	if edit.Summary != "a.go L10-14 +3 -1" || !strings.HasPrefix(edit.Diff, "@@ -10,3 +10,5 @@\n a\n-b\n+c\n") {
		t.Errorf("edit summary %q diff %q", edit.Summary, edit.Diff)
	}
	write := detailOf(t, resultLine("t-write", map[string]any{"type": "create", "filePath": "/repo/new.go", "content": "x\ny\n", "structuredPatch": []any{map[string]any{"oldStart": 0, "oldLines": 0, "newStart": 1, "newLines": 2, "lines": []any{"+x", "+y"}}}}))
	if write.Tool != "write" || write.Summary != "new.go L1-2 +2 -0" || write.LinesAdded != 2 {
		t.Errorf("write = %+v", write)
	}
	// Numbers below zero, which only a damaged line has, are kept.
	damaged := detailOf(t, resultLine("t-damaged", map[string]any{"filePath": "/repo/c.txt", "structuredPatch": []any{
		map[string]any{"oldStart": -5, "oldLines": -1, "newStart": -5, "newLines": 2, "lines": []any{"-x"}},
		map[string]any{"oldStart": 1, "oldLines": 1, "newStart": 3, "newLines": -2, "lines": []any{" y"}}}}))
	if want := []structpatch.Hunk{{OldStart: -5, OldLines: -1, NewStart: -5, NewLines: 2}, {OldStart: 1, OldLines: 1, NewStart: 3, NewLines: -2}}; !reflect.DeepEqual(damaged.Hunks, want) || damaged.Summary != "c.txt L-5-3 +0 -1" {
		t.Errorf("damaged = %+v", damaged)
	}
	// A huge diff is capped.
	var lines []any
	for i := 0; i < 2000; i++ {
		lines = append(lines, "+"+strings.Repeat("x", 20))
	}
	big := detailOf(t, resultLine("t-big", map[string]any{"filePath": "/repo/big.go", "structuredPatch": []any{map[string]any{"oldStart": 1, "oldLines": 0, "newStart": 1, "newLines": 2000, "lines": lines}}}))
	if len(big.Diff) > diffCap+len(truncatedMark) || !strings.HasSuffix(big.Diff, truncatedMark) || big.LinesAdded != 2000 {
		t.Errorf("big diff: %d bytes, added %d", len(big.Diff), big.LinesAdded)
	}
}

func TestToolResultDetailCommandsReadsTasksAndOthers(t *testing.T) {
	bash := detailOf(t, resultLine("t-bash", map[string]any{"stdout": "\x1b[32mok\x1b[0m\nline 2", "stderr": "", "interrupted": false, "isImage": false}))
	if bash.Tool != "bash" || bash.Stdout != "ok\nline 2" || bash.Stderr != "" || bash.Interrupted || bash.ExitCode != nil || bash.Summary != "2 lines" {
		t.Errorf("bash = %+v", bash)
	}
	// Claude Code writes no newline at the end; the count of one stays as it was.
	ended := detailOf(t, resultLine("t-ended", map[string]any{"stdout": "ok\n"}))
	if ended.Summary != "2 lines" {
		t.Errorf("an output with a newline at its end: %q", ended.Summary)
	}
	killed := detailOf(t, resultLine("t-kill", map[string]any{"stdout": "", "stderr": "boom", "interrupted": true, "exitCode": 130.0}))
	if !killed.Interrupted || killed.Stderr != "boom" || killed.ExitCode == nil || *killed.ExitCode != 130 || killed.Summary != "exit 130, 0 lines, stderr, [interrupted]" {
		t.Errorf("interrupted = %+v", killed)
	}
	long := detailOf(t, resultLine("t-long", map[string]any{"stdout": strings.Repeat("é", 5000), "stderr": ""}))
	if len(long.Stdout) > outputCap+len(truncatedMark) || !strings.HasSuffix(long.Stdout, truncatedMark) || !strings.HasPrefix(long.Stdout, "éé") {
		t.Errorf("stdout cap: %d bytes", len(long.Stdout))
	}

	read := detailOf(t, resultLine("t-read", map[string]any{"type": "text", "file": map[string]any{"filePath": "/repo/README.md", "content": "…", "startLine": 1.0, "numLines": 50.0, "totalLines": 125.0}}))
	if read.Tool != "read" || read.FilePath != "/repo/README.md" || read.StartLine != 1 || read.NumLines != 50 || read.TotalLines != 125 || read.Span != "L1-50" || read.Summary != "README.md L1-50" {
		t.Errorf("read = %+v", read)
	}

	task := detailOf(t, resultLine("t-task", map[string]any{"agentId": "a1", "description": "Review the diff", "prompt": "…", "status": "completed", "content": []any{map[string]any{"type": "text", "text": "Looks fine."}}, "totalTokens": 12.0}))
	if task.Tool != "task" || task.Description != "Review the diff" || task.AgentID != "a1" || task.Status != "completed" || task.Result != "Looks fine." || task.Summary != "Review the diff (completed)" {
		t.Errorf("task = %+v", task)
	}
	async := detailOf(t, resultLine("t-async", map[string]any{"isAsync": true, "status": "async_launched", "agentId": "a2", "description": "Map Docker use", "prompt": "…"}))
	if async.Tool != "task" || async.Result != "" || async.Summary != "Map Docker use (async_launched)" {
		t.Errorf("async task = %+v", async)
	}

	text := detailOf(t, resultLine("t-text", "Error: Exit code 1\ncat: x: No such file"))
	if text.Tool != "text" || text.Text != "Error: Exit code 1\ncat: x: No such file" || text.Summary != "Error: Exit code 1" {
		t.Errorf("text = %+v", text)
	}
	other := detailOf(t, resultLine("t-web", map[string]any{"url": "https://example.com", "code": 200.0, "bytes": 10.0, "result": "…"}))
	if other.Tool != "other" || strings.Join(other.Keys, ",") != "bytes,code,result,url" || other.Summary != "bytes, code, result, url" {
		t.Errorf("other = %+v", other)
	}
	if got := marshalEnrichment(t, ToolResultDetailEnricher, resultLine("t-x", 42)); got != `{"tool":"other","summary":"","tool_use_id":"t-x"}` {
		t.Errorf("stored shape = %s", got)
	}
}

func TestResultDetailOfACodexCommand(t *testing.T) {
	output := codexLine(t, "response_item", `{"type":"function_call_output","call_id":"call_1","output":"Chunk ID: 1a2b3c\nWall time: 0.1 seconds\nProcess exited with code 2\nOriginal token count: 5\nOutput:\nboom\nbang\n"}`)
	got := detailOf(t, output)
	if got.Tool != ResultBash || got.ToolUseID != "call_1" || got.ExitCode == nil || *got.ExitCode != 2 || got.Stdout != "boom\nbang\n" || got.Status != "" || got.Summary != "exit 2, 2 lines" {
		t.Errorf("a finished command: %+v", got)
	}
	// The readers take no outcome from a command that had not ended.
	running := codexLine(t, "response_item", `{"type":"function_call_output","call_id":"call_1","output":"Chunk ID: 1a2b3c\nWall time: 10.0 seconds\nProcess running with session ID 7\nOutput:\nstarting"}`)
	if got := detailOf(t, running); got.Tool != ResultBash || got.Status != record.StatusRunning || got.ExitCode != nil || got.Summary != "1 lines, [running]" {
		t.Errorf("a running command: %+v", got)
	}
	script := codexLine(t, "response_item", `{"type":"custom_tool_call_output","call_id":"call_1","output":"Script running with cell ID 3\nWall time 10.0 seconds\nOutput:\n"}`)
	if got := detailOf(t, script); got.Tool != ResultText || got.Status != record.StatusRunning {
		t.Errorf("a running script: %+v", got)
	}
	for output, want := range map[string]string{``: "exit 0, 0 lines", `\n`: "exit 0, 1 lines", `a`: "exit 0, 1 lines", `a\n`: "exit 0, 1 lines", `a\n\n`: "exit 0, 2 lines"} {
		if got := detailOf(t, commandItem(t, "exec-1", "ls", `"status":"completed","exit_code":0,"aggregated_output":"`+output+`"`)); got.Summary != want {
			t.Errorf("the output %q: %q, want %q", output, got.Summary, want)
		}
	}
	refused := detailOf(t, commandItem(t, "exec-1", "rm a.go", `"status":"declined","exit_code":-1,"aggregated_output":""`))
	if want := (ToolResultDetail{Tool: ResultBash, ToolUseID: "exec-1", Summary: "[declined]"}); !reflect.DeepEqual(refused, want) {
		t.Errorf("a refused command: got %+v, want %+v", refused, want)
	}
}

func TestResultDetailOfSeveralFiles(t *testing.T) {
	item := func(changes string) session.Doc {
		return codexLine(t, "event_msg", `{"type":"item_completed","item":{"type":"FileChange","id":"exec-1","status":"completed","stdout":"Success.","changes":{`+changes+`}}}`)
	}
	const update = `"/work/shop/a.go":{"type":"update","unified_diff":"@@ -10 +10,3 @@ func total()\n-a\n+b\n+c\n+d\n"}`
	one := detailOf(t, item(update))
	if one.Tool != ResultEdit || one.FilePath != "/work/shop/a.go" || one.Span != "L10-12" || one.LinesAdded != 3 || one.LinesRemoved != 1 || one.Summary != "a.go L10-12 +3 -1" ||
		len(one.Hunks) != 1 || one.Hunks[0] != (structpatch.Hunk{OldStart: 10, OldLines: 1, NewStart: 10, NewLines: 3}) {
		t.Errorf("one file: %+v", one)
	}
	several := detailOf(t, item(update+`,"/work/shop/b.go":{"type":"add","content":"x\ny\n"},"/work/shop/c.go":{"type":"delete","content":"z\n"}`))
	want := ToolResultDetail{Tool: ResultEdit, ToolUseID: "exec-1", FilePath: "/work/shop/a.go", LinesAdded: 5, LinesRemoved: 1, Summary: "a.go and 2 more +5 -1",
		Diff: "@@ -10 +10,3 @@ func total()\n-a\n+b\n+c\n+d\n@@ -0,0 +1,2 @@\n+x\n+y\n"}
	if !reflect.DeepEqual(several, want) {
		t.Errorf("several files:\n got  %+v\n want %+v", several, want)
	}
	two := detailOf(t, item(update+`,"/work/shop/c.go":{"type":"delete","content":"z\n"}`))
	if two.FilePath != "/work/shop/a.go" || two.Summary != "a.go and 1 more +3 -1" || two.Hunks != nil || two.Span != "" {
		t.Errorf("two files: %+v", two)
	}
	// A deleted or only moved file has no diff, and its lines are not counted.
	for change, want := range map[string]string{
		`"/work/shop/c.go":{"type":"delete","content":"z\n"}`:                                 "c.go +0 -0",
		`"/work/shop/a.go":{"type":"update","move_path":"/work/shop/z.go","unified_diff":""}`: "z.go +0 -0",
	} {
		if got := detailOf(t, item(change)); got.Summary != want {
			t.Errorf("%s: %q, want %q", change, got.Summary, want)
		}
	}
	moved := detailOf(t, item(`"/work/shop/a.go":{"type":"update","move_path":"/work/shop/z.go","unified_diff":"@@ -1 +1 @@\n-a\n+b\n"}`))
	if moved.FilePath != "/work/shop/z.go" || moved.Summary != "z.go L1 +1 -1" {
		t.Errorf("a moved file is one file: %+v", moved)
	}
	created := detailOf(t, item(`"/work/shop/b.go":{"type":"add","content":"x\ny\n"}`))
	if created.Tool != ResultWrite || created.Summary != "b.go L1-2 +2 -0" {
		t.Errorf("a new file: %+v", created)
	}
}

func TestNoDetailWithoutAResultKind(t *testing.T) {
	plain := transcriptLine("user", "user", []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_1", "is_error": true, "content": "Exit code 1"}})
	if ToolResultDetailEnricher.Matches(plain) {
		t.Error("a Claude Code result without a structured part is matched")
	}
	if ToolResultDetailEnricher.Matches(codexLine(t, "response_item", `{"type":"function_call","call_id":"call_1","name":"exec_command","arguments":"{\"cmd\":\"ls\"}"}`)) {
		t.Error("a call is matched")
	}
	ended := commandItem(t, "call_1", "go test ./...", `"status":"failed","exit_code":1,"aggregated_output":"FAIL shop"`)
	if !ToolResultDetailEnricher.Matches(ended) {
		t.Fatal("an update with an exit code is not matched")
	}
	if got := detailOf(t, ended); got.Tool != ResultBash || got.ToolUseID != "call_1" || got.ExitCode == nil || *got.ExitCode != 1 || got.Summary != "exit 1" {
		t.Errorf("an update with an exit code: %+v", got)
	}
}

// TestResultDetailOfAScript: the head that Codex writes before an output, how
// the script ended and how long it took, is no summary of what came out.
func TestResultDetailOfAScript(t *testing.T) {
	for name, tc := range map[string]struct{ output, text, summary, status string }{
		"a success":       {"Script completed\nWall time 0.7 seconds\nOutput:\n\n4 red pebbles\nand more\n", "4 red pebbles\nand more\n", "4 red pebbles", ""},
		"a failure":       {"Script failed\nWall time 0.0 seconds\nOutput:\n\nScript error:\nError: no pebbles\n    at x.mjs:1:7", "Error: no pebbles\n    at x.mjs:1:7", "Error: no pebbles", ""},
		"after an output": {"Script failed\nWall time 0.0 seconds\nOutput:\n\nred\n\nScript error:\nno pebbles", "red\n\nScript error:\nno pebbles", "no pebbles", ""},
		"no output":       {"Script completed\nWall time 0.7 seconds\nOutput:\n", "Script completed\nWall time 0.7 seconds\nOutput:\n", "Script completed", ""},
		"still running":   {"Script running with cell ID 4\nWall time 1.0 seconds\nOutput:\n", "Script running with cell ID 4\nWall time 1.0 seconds\nOutput:\n", "Script running with cell ID 4", "running"},
		"an MCP tool":     {"Wall time: 0.0027 seconds\nOutput:\n{\"sum\":5}", `{"sum":5}`, `{"sum":5}`, ""},
		"no head":         {"4 red pebbles", "4 red pebbles", "4 red pebbles", ""},
	} {
		payload, err := json.Marshal(map[string]any{"type": "custom_tool_call_output", "call_id": "c", "output": tc.output})
		if err != nil {
			t.Fatal(err)
		}
		want := ToolResultDetail{Tool: ResultText, ToolUseID: "c", Text: tc.text, Summary: tc.summary, Status: tc.status}
		if got := detailOf(t, codexLine(t, "response_item", string(payload))); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
}

// TestSummaryOfAScriptThatPrintedAndFailed: what a script printed before it
// failed is not why it failed.
func TestSummaryOfAScriptThatPrintedAndFailed(t *testing.T) {
	const failed, printed, thrown = "Script failed\nWall time 1.0 seconds\nOutput:\n", "ok  all 12 tests passed", "Script error:\nError: disk full\n    at exec_main.mjs:1:7"
	for name, tc := range map[string]struct {
		parts         []string
		text, summary string
	}{
		"printed, then threw":       {[]string{failed, printed, thrown}, printed + "\n" + thrown, "Error: disk full"},
		"threw":                     {[]string{failed, thrown}, "Error: disk full\n    at exec_main.mjs:1:7", "Error: disk full"},
		"printed such a title":      {[]string{failed, "Script error:\nnone", thrown}, "Script error:\nnone\n" + thrown, "Error: disk full"},
		"an error with such a line": {[]string{failed, printed, "Script error:\nError: twice\nScript error:\nonce"}, printed + "\nScript error:\nError: twice\nScript error:\nonce", "Error: twice"},
		"printed, no error":         {[]string{failed, printed}, printed, "Script failed"},
		"printed, a blank error":    {[]string{failed, printed, "Script error:\n"}, printed + "\nScript error:\n", "Script failed"},
		"a script that succeeded":   {[]string{"Script completed\nWall time 1.0 seconds\nOutput:\n", printed, thrown}, printed + "\n" + thrown, printed[:2] + " " + printed[4:]},
	} {
		var output []any
		for _, p := range tc.parts {
			output = append(output, map[string]any{"type": "input_text", "text": p})
		}
		payload, err := json.Marshal(map[string]any{"type": "custom_tool_call_output", "call_id": "c", "output": output})
		if err != nil {
			t.Fatal(err)
		}
		want := ToolResultDetail{Tool: ResultText, ToolUseID: "c", Text: tc.text, Summary: tc.summary}
		if got := detailOf(t, codexLine(t, "response_item", string(payload))); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
}

func TestResultDetailOfOtherCodexResults(t *testing.T) {
	picture := codexLine(t, "event_msg", `{"type":"item_completed","item":{"type":"ImageView","id":"exec-1","path":"/work/shot.png"}}`)
	if got, want := detailOf(t, picture), (ToolResultDetail{Tool: ResultRead, ToolUseID: "exec-1", FilePath: "/work/shot.png", Summary: "shot.png"}); !reflect.DeepEqual(got, want) {
		t.Errorf("a picture: got %+v, want %+v", got, want)
	}
	spawned := codexLine(t, "event_msg", `{"type":"item_completed","item":{"type":"SubAgentActivity","id":"exec-1","kind":"started","agent_thread_id":"t-2"}}`)
	if got, want := detailOf(t, spawned), (ToolResultDetail{Tool: ResultTask, ToolUseID: "exec-1", AgentID: "t-2"}); !reflect.DeepEqual(got, want) {
		t.Errorf("a subagent: got %+v, want %+v", got, want)
	}
	// Waiting for an agent and stopping one are results of the same kind.
	for tool, agent := range map[string]string{"wait": "", "close_agent": "t-2"} {
		doc := codexLine(t, "event_msg", `{"type":"item_completed","item":{"type":"CollabAgentToolCall","id":"exec-1","tool":"`+tool+`","receiver_thread_ids":["t-2"]}}`)
		if got := detailOf(t, doc); got.Tool != ResultTask || got.AgentID != agent {
			t.Errorf("%s: %+v", tool, got)
		}
	}
}
