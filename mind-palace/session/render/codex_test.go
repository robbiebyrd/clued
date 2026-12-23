package render_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/render"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// rollout are the lines of a recorded Codex session, as a store returns them.
func rollout(t *testing.T, glob string) []session.Doc {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "agents", "codex", "testdata", "rollouts", glob))
	if err != nil || len(files) != 1 {
		t.Fatalf("%s names the files %v (%v), want one", glob, files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	return codexLines(strings.Split(strings.TrimSpace(string(raw)), "\n")...)
}

func codexLines(lines ...string) []session.Doc {
	var out []session.Doc
	for i, l := range lines {
		out = append(out, session.Doc{"seq": i, "agent": session.AgentCodex, "line": tail.DecodeLine(l)})
	}
	return out
}

// pageOf lists the entries of the page, a turn's role before them.
func pageOf(lines []session.Doc) []string {
	var out []string
	for _, turn := range render.Build(render.Input{Session: session.Doc{}, Lines: lines}).Turns {
		out = append(out, turn.Role)
		for _, e := range turn.Entries {
			row := string(e.Kind)
			if e.Author != "" {
				row += " from " + e.Author
			}
			if e.Kind == render.Tool {
				row += " " + e.Name + ": " + e.Summary
			} else {
				row += ": " + e.Body
			}
			if e.Error {
				row += " (error)"
			}
			out = append(out, strings.ReplaceAll(row, "\n", "|"))
		}
	}
	return out
}

func requirePage(t *testing.T, lines []session.Doc, want ...string) {
	t.Helper()
	if got := pageOf(lines); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("page:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestPageOfACodexSession: the event records repeat the prompt and the reply
// and alone hold the commands the scripts ran.
func TestPageOfACodexSession(t *testing.T) {
	script := func(command string) string {
		return fmt.Sprintf(`tool exec: const r=await tools.exec_command({cmd:"%s"}); text(r.output)`, command)
	}
	requirePage(t, rollout(t, "b-shell/*.jsonl"),
		"user",
		"text: Run these three shell commands as three separate tool calls, one at a time: ls; cat notes.txt; git status --short. Then reply: done.",
		"assistant",
		script("ls"), "tool exec_command: ls", "result: README.md|calc.py|notes.txt",
		"result: Script completed|Wall time 0.7 seconds|Output:||README.md|calc.py|notes.txt",
		script("cat notes.txt"), "tool exec_command: cat notes.txt", "result: alpha|beta|gamma",
		"result: Script completed|Wall time 0.6 seconds|Output:||alpha|beta|gamma",
		script("git status --short"), "tool exec_command: git status --short", "result: ",
		"result: Script completed|Wall time 0.5 seconds|Output:",
		"text: done.")
}

// TestPageOfDirectCodexCalls: a call the model made itself has its result on
// a later line, and lines that only add to it are no entries.
func TestPageOfDirectCodexCalls(t *testing.T) {
	page := strings.Join(pageOf(rollout(t, "q-direct/*.jsonl")), "\n")
	for text, want := range map[string]int{
		"tool exec_command: ls\n": 1, "tool exec_command: cat missing.txt\n": 1, "tool exec_command: ./slow.sh\n": 1,
		"tool apply_patch: colours.txt, shapes.txt\n": 1, "tool view_image: pebble.png\n": 1, `tool mcp__abacus__add: {"a":2,"b":3}` + "\n": 1,
		"cat: missing.txt: No such file or directory (error)\n": 1, "(error)": 1,
	} {
		if got := strings.Count(page, text); got != want {
			t.Errorf("the page has %q %d times, want %d:\n%s", text, got, want, page)
		}
	}
}

func TestPageOfCodexLines(t *testing.T) {
	const item = `{"type":"event_msg","payload":{"type":"item_completed","item":%s}}`
	const response = `{"type":"response_item","payload":%s}`
	lines := codexLines(
		// A prompt behind what Codex added.
		fmt.Sprintf(response, `{"type":"message","role":"user","content":[{"type":"input_text","text":"Use tabs."},{"type":"input_text","text":"Fix the total."}],"internal_chat_message_metadata_passthrough":{"content_item_kinds":["agents_md.instructions","user.text"]}}`),
		fmt.Sprintf(response, `{"type":"reasoning","summary":[{"type":"summary_text","text":"Which total?"}]}`),
		// A patch a script applied, without arguments.
		fmt.Sprintf(item, `{"type":"FileChange","id":"exec-1","status":"completed","changes":{"/r/total.go":{"type":"update","unified_diff":"@@ -1 +1 @@\n-a\n+b\n"}},"stdout":"Success."}`),
		fmt.Sprintf(item, `{"type":"CommandExecution","id":"exec-2","command":["bash","-lc","go test ./...\necho done"],"cwd":"/r","status":"failed","exit_code":1,"aggregated_output":"FAIL\n"}`),
		// The tool failed, which only the event says.
		fmt.Sprintf(response, `{"type":"function_call","name":"weigh","namespace":"mcp__abacus","call_id":"c-1","arguments":"{}"}`),
		fmt.Sprintf(item, `{"type":"McpToolCall","id":"c-1","server":"abacus","tool":"weigh","arguments":{},"status":"failed","error":{"message":"never weighed"}}`),
		fmt.Sprintf(response, `{"type":"function_call_output","call_id":"c-1","output":"never weighed"}`),
		// Another agent's answer, and a message that has no readable text.
		fmt.Sprintf(response, `{"type":"agent_message","author":"/root/a","content":[{"type":"input_text","text":"3 lines.\n"}]}`),
		fmt.Sprintf(response, `{"type":"agent_message","author":"/root/a","content":[{"type":"encrypted_content","encrypted_content":"x"}]}`),
		`{"type":"compacted","payload":{"message":"The total was fixed."}}`,
	)
	requirePage(t, lines,
		"user", "text: Fix the total.",
		"assistant",
		"tool apply_patch: /r/total.go", "result: Success.",
		"tool exec_command: go test ./... …", "result: FAIL (error)",
		"tool mcp__abacus__weigh: ", "result: never weighed (error)",
		"result from /root/a: 3 lines.")
}

// TestPageOfASubagent: what the subagent answered is on the page of the
// session that asked, as the result of Claude Code's Task call is.
func TestPageOfASubagent(t *testing.T) {
	lines := rollout(t, "d-subagent/*-01a29e9a-2fda-*.jsonl")
	page := strings.Join(pageOf(lines), "\n")
	if !strings.Contains(page, "\nresult from /root/count_lines: Message Type: FINAL_ANSWER|") || !strings.Contains(page, "|3 lines.\n") {
		t.Errorf("the page has no answer:\n%s", page)
	}
	m := render.Build(render.Input{Session: session.Doc{}, Lines: lines})
	if md := string(render.Markdown(m)); !strings.Contains(md, "<summary>Result from /root/count_lines</summary>") {
		t.Errorf("the Markdown does not say whose answer it is:\n%s", md)
	}
	if html := string(render.HTML(m)); !strings.Contains(html, "<summary>Result from /root/count_lines</summary>") {
		t.Errorf("the HTML does not say whose answer it is:\n%s", html)
	}
	// The name is not the document's own HTML.
	m = render.Build(render.Input{Session: session.Doc{}, Lines: codexLines(`{"type":"response_item","payload":{"type":"agent_message","author":"<b>x","content":"Done."}}`)})
	for _, doc := range [][]byte{render.Markdown(m), render.HTML(m)} {
		if !strings.Contains(string(doc), "Result from &lt;b&gt;x<") {
			t.Errorf("the author is not escaped:\n%s", doc)
		}
	}
}

// TestPageOfAUsersCommand: a command the user typed is no call of the
// assistant's.
func TestPageOfAUsersCommand(t *testing.T) {
	got := pageOf(rollout(t, "o-refused/*.jsonl"))
	if want := []string{"user", "tool exec_command: ls colours.txt"}; len(got) < 4 || !slices.Equal(got[:2], want) || !strings.HasPrefix(got[2], "result: ") {
		t.Errorf("page:\n%s\nwant it to start with %q and a result", strings.Join(got, "\n"), want)
	}
	if n := slices.Index(got, "assistant"); n < 0 || !strings.HasPrefix(got[n-1], "text: ") {
		t.Errorf("the prompt is not the end of the user's turn:\n%s", strings.Join(got, "\n"))
	}
}

// TestPageOfAFailureWithoutOutput: a block that says "Error" says which.
func TestPageOfAFailureWithoutOutput(t *testing.T) {
	const item = `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"%s","command":["bash","-lc","ls"],"cwd":"/r","status":"%s","aggregated_output":"","exit_code":%s}}}`
	requirePage(t, codexLines(
		fmt.Sprintf(item, "exec-1", "declined", "null"),
		fmt.Sprintf(item, "exec-2", "failed", "3"),
		fmt.Sprintf(item, "exec-3", "failed", "-1"),
		fmt.Sprintf(item, "exec-4", "completed", "0"),
	), "assistant",
		"tool exec_command: ls", "result: declined (error)",
		"tool exec_command: ls", "result: exit 3 (error)",
		"tool exec_command: ls", "result: stopped (error)",
		"tool exec_command: ls", "result: ")
}

// TestPageShowsArgumentsAsWritten: with no word that says what a call did,
// its arguments are shown, not their escapes.
func TestPageShowsArgumentsAsWritten(t *testing.T) {
	requirePage(t, codexLines(`{"type":"response_item","payload":{"type":"function_call","name":"stock","call_id":"c","arguments":"{\"when\":\"a < b && c\"}"}}`),
		"assistant", `tool stock: {"when":"a < b && c"}`)
}
