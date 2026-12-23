package summary

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/enrich"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// command is a call that holds its result, as Codex writes a command that a
// script ran.
func command(id, text string, isError bool, result session.Doc) query.Activity {
	return query.Activity{Kind: "bash", Label: "exec_command", Detail: text, ToolName: "exec_command", ToolUseID: id, IsError: isError, Result: result, OtherAgent: true}
}

func resultOf(id string, isError bool, result session.Doc) query.Activity {
	summary, _ := result["summary"].(string)
	return query.Activity{Kind: "result", Label: "result", Detail: summary, ToolUseID: id, IsError: isError, Result: result, OtherAgent: true}
}

// tool is a call of a tool whose arguments do not say what it was about, as
// of most MCP tools.
func tool(id, name string, isError bool, result session.Doc) query.Activity {
	return query.Activity{Kind: "tool", Label: name, ToolName: name, ToolUseID: id, IsError: isError, Result: result, OtherAgent: true}
}

// errorsIn are the unresolved errors of the activities, oldest first.
func errorsIn(t *testing.T, acts ...query.Activity) string {
	t.Helper()
	slices.Reverse(acts) // Material takes the newest first
	_, rest, ok := strings.Cut(Material("s1", acts), sectionErrors+"\n")
	if !ok {
		return ""
	}
	list, _, _ := strings.Cut(rest, "\n## ")
	return list
}

var (
	exit0   = session.Doc{"tool": "bash", "summary": "exit 0, 1 lines", "exit_code": 0}
	exit1   = session.Doc{"tool": "bash", "summary": "exit 1, 3 lines", "exit_code": 1}
	stopped = session.Doc{"tool": "bash", "summary": "exit -1, 0 lines", "exit_code": -1}
	aborted = session.Doc{"tool": "text", "summary": "aborted by user after 7.6s", "interrupted": true}
	said    = session.Doc{"tool": "text", "summary": "never weighed"}
	running = session.Doc{"tool": "bash", "summary": "1 lines, [running]", "status": record.StatusRunning}
)

func TestFailureOnOneLineIsListed(t *testing.T) {
	const want = "- bash exec_command go test ./...: exit 1, 3 lines"
	if got := errorsIn(t, command("exec-1", "go test ./...", true, exit1)); got != want {
		t.Errorf("errors = %q, want %q", got, want)
	}
	// One failure on two lines, one with the exit code alone, is one error.
	if got := errorsIn(t, command("c-1", "go test ./...", false, nil),
		resultOf("c-1", true, session.Doc{"summary": "exit 1", "exit_code": 1}), resultOf("c-1", true, exit1)); got != want {
		t.Errorf("errors = %q, want %q", got, want)
	}
	// Nor does a line without a text take the text away.
	if got := errorsIn(t, command("c-1", "go test ./...", false, nil), resultOf("c-1", true, exit1), resultOf("c-1", true, nil)); got != want {
		t.Errorf("errors = %q, want %q", got, want)
	}
	if got, want := errorsIn(t, tool("c-1", "wait", false, nil), resultOf("c-1", true, nil)), "- tool wait : failed"; got != want {
		t.Errorf("errors = %q, want %q", got, want)
	}
	// Without a summary the failure is still told.
	if got, want := errorsIn(t, command("exec-2", "make", true, nil)), "- bash exec_command make: failed"; got != want {
		t.Errorf("errors = %q, want %q", got, want)
	}
}

func TestLaterSuccessClearsIt(t *testing.T) {
	const want = "- bash exec_command go test ./...: exit 1, 3 lines"
	failed := command("exec-1", "go test ./...", true, exit1)
	for name, c := range map[string]struct {
		later []query.Activity
		want  string
	}{
		"the same command on one line":  {[]query.Activity{command("exec-2", "go test ./...", false, exit0)}, ""},
		"the same command on two lines": {[]query.Activity{command("c-2", "go test ./...", false, nil), resultOf("c-2", false, exit0)}, ""},
		"another command":               {[]query.Activity{command("exec-2", "go vet ./...", false, exit0)}, want},
		"one that has no result yet":    {[]query.Activity{command("c-2", "go test ./...", false, nil)}, want},
		"one that still runs":           {[]query.Activity{command("c-2", "go test ./...", false, nil), resultOf("c-2", false, running)}, want},
		"a script's that still runs":    {[]query.Activity{command("exec-2", "go test ./...", false, running)}, want},
		"the output of the failed call": {[]query.Activity{resultOf("exec-1", false, session.Doc{"summary": "3 lines"})}, want},
		"one that was stopped":          {[]query.Activity{command("exec-2", "go test ./...", true, stopped)}, want},
		"one that ran and then ended": {[]query.Activity{command("c-2", "go test ./...", false, nil), resultOf("c-2", false, running),
			resultOf("c-2", false, session.Doc{"summary": "exit 0", "exit_code": 0})}, ""},
	} {
		if got := errorsIn(t, append([]query.Activity{failed}, c.later...)...); got != c.want {
			t.Errorf("%s: errors = %q, want %q", name, got, c.want)
		}
	}
}

// TestStoppedCommandIsNoOpenError: a command the user or the end of the
// session stopped has neither failed nor succeeded.
func TestStoppedCommandIsNoOpenError(t *testing.T) {
	if got := errorsIn(t, command("exec-1", "./slow.sh", true, stopped),
		tool("c-1", "exec", false, nil), resultOf("c-1", true, aborted)); got != "" {
		t.Errorf("errors = %q, want none", got)
	}
}

// TestAnotherToolClearsNoFailure: calls that do not say what they were about
// are told apart by their tool.
func TestAnotherToolClearsNoFailure(t *testing.T) {
	const want = "- tool mcp__abacus__weigh : never weighed"
	weigh := tool("exec-1", "mcp__abacus__weigh", true, said)
	if got := errorsIn(t, weigh, tool("exec-2", "mcp__abacus__add", false, session.Doc{"summary": "5"}), tool("c-3", "wait", false, nil), resultOf("c-3", false, nil)); got != want {
		t.Errorf("errors = %q, want %q", got, want)
	}
	if got := errorsIn(t, weigh, tool("exec-2", "mcp__abacus__weigh", false, session.Doc{"summary": "7 grams"})); got != "" {
		t.Errorf("errors = %q, want none after a success of the tool", got)
	}
	// A command is the same whichever tool ran it.
	shell := command("exec-2", "make", false, exit0)
	shell.Label = "shell"
	if got := errorsIn(t, command("exec-1", "make", true, exit1), shell); got != "" {
		t.Errorf("errors = %q, want none after a success of the command", got)
	}
}

// TestResultsAfterTheWholeResponse: Codex writes the outputs of a response's
// calls after all of them ended, and that of an MCP call does not say that it
// failed. Such a late output clears no failure of its own or a newer call.
func TestResultsAfterTheWholeResponse(t *testing.T) {
	const name = "mcp__abacus__weigh"
	call := func(id string) query.Activity { return tool(id, name, false, nil) }
	fails := func(id, why string) query.Activity {
		return resultOf(id, true, session.Doc{"tool": "text", "summary": why})
	}
	ok := func(id string) query.Activity {
		return resultOf(id, false, session.Doc{"tool": "text", "summary": "7 grams"})
	}
	const first, second = "- tool " + name + " : first", "- tool " + name + " : second"
	for name, c := range map[string]struct {
		acts []query.Activity
		want string
	}{
		"both failed":                   {[]query.Activity{call("c1"), fails("c1", "first"), call("c2"), fails("c2", "second"), ok("c1"), ok("c2")}, second},
		"both failed, side by side":     {[]query.Activity{call("c1"), call("c2"), fails("c1", "first"), fails("c2", "second"), ok("c1"), ok("c2")}, second},
		"the newer one failed first":    {[]query.Activity{call("c1"), call("c2"), fails("c2", "second"), fails("c1", "first"), ok("c1"), ok("c2")}, second},
		"a success, then a failure":     {[]query.Activity{call("c1"), ok("c1"), call("c2"), fails("c2", "second"), ok("c1"), ok("c2")}, second},
		"a failure, then a success":     {[]query.Activity{call("c1"), fails("c1", "first"), call("c2"), ok("c2"), ok("c1"), ok("c2")}, ""},
		"the newer one succeeded first": {[]query.Activity{call("c1"), call("c2"), ok("c2"), fails("c1", "first"), ok("c1"), ok("c2")}, ""},
		"only the older call failed":    {[]query.Activity{call("c1"), fails("c1", "first"), ok("c1")}, first},
		"a success of the next request": {[]query.Activity{call("c1"), fails("c1", "first"), call("c2"), fails("c2", "second"), ok("c1"), ok("c2"), call("c3"), ok("c3")}, ""},
	} {
		for i := range c.acts {
			c.acts[i].Seq = i
		}
		if got := errorsIn(t, c.acts...); got != c.want {
			t.Errorf("%s: errors = %q, want %q", name, got, c.want)
		}
	}
}

// TestLateOutputsOfACodexSession is the same through capture and the
// enrichers, with the lines Codex writes. Calls on adjacent lines are one
// entry of the timeline, but each has its own outcome.
func TestLateOutputsOfACodexSession(t *testing.T) {
	call := func(id string) string {
		return `{"type":"response_item","payload":{"type":"function_call","name":"weigh","namespace":"mcp__abacus","arguments":"{\"pebble\":\"` + id + `\"}","call_id":"` + id + `"}}`
	}
	item := func(id, status, text string) string {
		return `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall","id":"` + id + `","server":"abacus","tool":"weigh","arguments":{"pebble":"` + id + `"},"status":"` + status +
			`","result":{"content":[{"type":"text","text":"` + text + `"}]}}}}`
	}
	output := func(id, text string) string {
		return `{"type":"response_item","payload":{"type":"function_call_output","call_id":"` + id + `","output":[{"type":"input_text","text":"Wall time: 0.1 seconds\nOutput:"},{"type":"input_text","text":"` + text + `"}]}}`
	}
	run := func(id string) string {
		return `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"make\"}","call_id":"` + id + `"}}`
	}
	exits := func(id, code string) string {
		return `{"type":"response_item","payload":{"type":"function_call_output","call_id":"` + id + `","output":"Wall time: 0.1 seconds\nProcess exited with code ` + code + `\nOutput:\nmade"}}`
	}
	const message = `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Weighed."}]}}`
	const second = "- tool mcp__abacus__weigh : second"
	allFailed := []string{call("c1"), call("c2"), call("c3"), item("c1", "failed", "first"), item("c2", "failed", "second"), item("c3", "failed", "third"),
		output("c1", "first"), output("c2", "second"), output("c3", "third"), message}
	for name, c := range map[string]struct {
		lines []string
		want  string
	}{
		"both failed":               {[]string{call("c1"), item("c1", "failed", "first"), call("c2"), item("c2", "failed", "second"), output("c1", "first"), output("c2", "second")}, second},
		"a success, then a failure": {[]string{call("c1"), item("c1", "completed", "7 grams"), call("c2"), item("c2", "failed", "second"), output("c1", "7 grams"), output("c2", "second")}, second},
		"side by side, the older failed": {[]string{call("c1"), call("c2"), item("c1", "failed", "first"), item("c2", "completed", "7 grams"),
			output("c1", "first"), output("c2", "7 grams"), message}, ""},
		"side by side, the older failed last": {[]string{call("c1"), call("c2"), item("c2", "completed", "7 grams"), item("c1", "failed", "first"),
			output("c1", "first"), output("c2", "7 grams"), message}, ""},
		"side by side, the newer failed": {[]string{call("c1"), call("c2"), item("c1", "completed", "7 grams"), item("c2", "failed", "second"),
			output("c1", "7 grams"), output("c2", "second"), message}, second},
		"side by side, all failed":                  {allFailed, "- tool mcp__abacus__weigh : third"},
		"side by side, all failed, a later success": {append(slices.Clone(allFailed), call("c4"), item("c4", "completed", "7 grams"), output("c4", "7 grams")), ""},
		"commands side by side, the older failed":   {[]string{run("c1"), run("c2"), exits("c1", "2"), exits("c2", "0"), message}, ""},
		"commands side by side, the newer failed":   {[]string{run("c1"), run("c2"), exits("c1", "0"), exits("c2", "2"), message}, "- bash exec_command make: exit 2, 1 lines"},
	} {
		svc := &query.Service{Store: seedLines(t, c.lines), AccountID: account}
		acts, err := svc.Activities(ctx, query.ActivitiesArgs{SessionID: "cx"})
		if err != nil {
			t.Fatal(err)
		}
		slices.Reverse(acts)
		if got := errorsIn(t, acts...); got != c.want {
			t.Errorf("%s: errors = %q, want %q", name, got, c.want)
		}
	}
}

// TestErrorsOfClaudeCode: what a note says of Claude Code's lines does not
// change with the rules for agents that tell of one call on several lines.
func TestErrorsOfClaudeCode(t *testing.T) {
	call := func(id, kind, name, detail string) query.Activity {
		return query.Activity{Kind: kind, Label: name, Detail: detail, ToolName: name, ToolUseID: id}
	}
	result := func(id, detail string, isError bool, result session.Doc) query.Activity {
		return query.Activity{Kind: "result", Label: "result", Detail: detail, ToolUseID: id, IsError: isError, Result: result}
	}
	mixed := call("t2", "bash", "Bash", "make")
	mixed.IsError, mixed.Result = true, exit1
	for name, c := range map[string]struct {
		acts []query.Activity
		want string
	}{
		"two results of one id":       {[]query.Activity{call("t1", "bash", "Bash", "make"), result("t1", "Exit code 1", true, nil), result("t1", "ok", false, nil)}, ""},
		"a task that is running":      {[]query.Activity{call("t1", "task", "Task", "Review"), result("t1", "Exit code 1", true, nil), call("t2", "task", "Task", "Review"), result("t2", "Review (running)", false, session.Doc{"status": "running"})}, ""},
		"another tool without detail": {[]query.Activity{call("t1", "tool", "mcp__a__x", ""), result("t1", "no", true, nil), call("t2", "tool", "mcp__a__y", ""), result("t2", "yes", false, nil)}, ""},
		"a call that holds a result":  {[]query.Activity{mixed}, ""},
		"the exit code -1":            {[]query.Activity{call("t1", "bash", "Bash", "make"), result("t1", "exit -1", true, stopped)}, "- bash Bash make: exit -1"},
		"no text":                     {[]query.Activity{call("t1", "bash", "Bash", "make"), result("t1", "", true, nil)}, "- bash Bash make: "},
	} {
		if got := errorsIn(t, c.acts...); got != c.want {
			t.Errorf("%s: errors = %q, want %q", name, got, c.want)
		}
	}
}

// TestErrorsOfCodexSessions reads recordings the way capture and the
// enrichers store them.
func TestErrorsOfCodexSessions(t *testing.T) {
	const weigh = "- tool mcp__abacus__weigh : pebbles are never weighed"
	mcp := rollout(t, "n-mcp/*.jsonl")
	// The script whose call fails, in front of those whose calls succeed.
	at := slices.IndexFunc(mcp, func(l string) bool { return strings.Contains(l, `"custom_tool_call"`) })
	failing := slices.IndexFunc(mcp, func(l string) bool {
		return strings.Contains(l, `"custom_tool_call"`) && strings.Contains(l, "weigh")
	})
	if at < 0 || failing <= at {
		t.Fatalf("the scripts are on the lines %d and %d", at, failing)
	}
	const script = 4 // the call, what it did, its tokens and its output
	first := slices.Concat(mcp[:at], mcp[failing:failing+script], mcp[at:failing], mcp[failing+script:])
	for name, lines := range map[string][]string{
		"called by a script": mcp, "before other calls": first,
		"called by the model": rollout(t, "p-policy/*-01a2a348-*.jsonl"), "in the legacy mode": rollout(t, "t-legacy/*-01a2a34c-*.jsonl"),
	} {
		svc := &query.Service{Store: seedLines(t, lines), AccountID: account}
		acts, err := svc.Activities(ctx, query.ActivitiesArgs{SessionID: "cx", Limit: 500})
		if err != nil {
			t.Fatal(err)
		}
		slices.Reverse(acts)
		if got := errorsIn(t, acts...); !slices.Contains(strings.Split(got, "\n"), weigh) {
			t.Errorf("%s: errors\n%s\nwant one\n%s", name, got, weigh)
		}
	}
}

// rollout are the lines of a recorded Codex session.
func rollout(t *testing.T, glob string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "agents", "codex", "testdata", "rollouts", glob))
	if err != nil || len(files) != 1 {
		t.Fatalf("%s names the files %v (%v), want one", glob, files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// seedLines stores the lines as a Codex session and enriches them.
func seedLines(t *testing.T, lines []string) session.Store {
	t.Helper()
	st := linestore.Wrap(memsession.New())
	var batch []session.TranscriptLine
	for i, l := range lines {
		batch = append(batch, session.TranscriptLine{SessionID: "cx", AccountID: account, Seq: i, Agent: session.AgentCodex, Line: tail.DecodeLine(l)})
	}
	var active []session.Enricher
	for _, e := range []session.Enricher{enrichers.ActivityKind, enrichers.ErrorFlag, enrichers.ToolResultDetailEnricher} {
		e.BatchLimit = 10 * len(lines) // one pass reads every line
		active = append(active, e)
	}
	for _, err := range []error{
		st.UpsertSession(ctx, session.Session{SessionID: "cx", AccountID: account, ProjectPath: "/r", Agent: session.AgentCodex, LastSeen: t0}),
		st.UpsertTranscriptLines(ctx, batch),
		enrich.Pass(ctx, st, active, slog.New(slog.DiscardHandler)),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// TestMaterialMasksBeforeItCuts: half a credential is not recognised as one,
// so a text that is cut inside it must be masked first.
func TestMaterialMasksBeforeItCuts(t *testing.T) {
	secret := "sk-ant-api03-" + strings.Repeat("TESTFAKE", 5)
	const private = "<private>the cat is called Example</private>"
	for _, hidden := range []string{secret, private} {
		for _, c := range []struct {
			name  string
			chars int
			acts  func(text string) []session.Doc
		}{
			{"first request", requestChars, func(text string) []session.Doc { return []session.Doc{user(text), user("go on")} }},
			{"last reply", replyChars, func(text string) []session.Doc { return []session.Doc{user("a"), user("b"), reply(text)} }},
			{"commit", rowChars, func(text string) []session.Doc {
				return []session.Doc{user("a"), user("b"), call("commit", "Bash", text, "c1")}
			}},
			{"failed command", 80, func(text string) []session.Doc {
				return []session.Doc{user("a"), user("b"), call("bash", "Bash", text, "b1"), res("b1", "FAIL", true)}
			}},
			{"error", rowChars, func(text string) []session.Doc {
				return []session.Doc{user("a"), user("b"), call("bash", "Bash", "make", "b1"), res("b1", text, true)}
			}},
		} {
			for _, inside := range []int{4, 12, len(hidden) / 2, len(hidden) - 1} {
				st := memsession.New()
				addSession(t, st, account, "s1", "/w/a", "", t0, c.acts(strings.Repeat("é", c.chars-inside-1)+" "+hidden+" and more")...)
				eng := &fakeEngine{answer: "note"}
				if _, err := newService(st, t0).Summarize(ctx, "s1", eng, ""); err != nil {
					t.Fatal(err)
				}
				for _, part := range []string{hidden[:min(inside, 12)], "TESTFAKE", "the cat"} {
					if strings.Contains(eng.prompts[0], part) {
						t.Errorf("%s cut %d characters into %.9s…: the prompt has %q", c.name, inside, hidden, part)
					}
				}
			}
		}
	}
}

// TestFilesOfPatches: a patch counts for each of its files, and one that
// failed or was refused for none.
func TestFilesOfPatches(t *testing.T) {
	patch := func(id, first string, isError bool, files ...string) query.Activity {
		return query.Activity{Kind: "edit", Label: "apply_patch", Detail: first, Files: files, ToolName: "apply_patch", ToolUseID: id, IsError: isError, OtherAgent: true, Count: 1}
	}
	twice := patch("c-2", "a.go", false, "a.go", "b.go")
	twice.Count, twice.Repeats = 2, []query.Activity{patch("c-1", "a.go", false, "a.go", "b.go")}
	acts := []query.Activity{ // newest first
		patch("exec-1", "e.go", true),
		resultOf("c-4", true, said), patch("c-4", "d.go", false),
		patch("c-3", "c.go", false),
		resultOf("c-1", true, said),
		twice,
	}
	_, rest, _ := strings.Cut(Material("s1", acts), sectionFiles+"\n")
	got, _, _ := strings.Cut(rest, "\n## ")
	if want := "- a.go (1)\n- b.go (1)\n- c.go (1)"; got != want {
		t.Errorf("files:\n%s\nwant:\n%s", got, want)
	}
}

// TestFailureInAnotherFolderStands: a command that passes in one folder says
// nothing of the same command in another.
func TestFailureInAnotherFolderStands(t *testing.T) {
	in := func(folder string, a query.Activity) query.Activity { a.Cwd = folder; return a }
	const want = "- bash exec_command go test ./...: exit 1, 3 lines"
	if got := errorsIn(t, command("c-1", "go test ./...", false, nil), in("/r/tools", resultOf("c-1", true, exit1)),
		in("/r", command("exec-2", "go test ./...", false, exit0))); got != want {
		t.Errorf("errors = %q, want %q", got, want)
	}
	// A line of either call names the folder.
	if got := errorsIn(t, command("c-1", "go test ./...", false, nil), in("/r/tools", resultOf("c-1", true, exit1)),
		in("/r/tools", command("exec-2", "go test ./...", false, exit0))); got != "" {
		t.Errorf("errors = %q, want none", got)
	}
}

// TestFailureInTheFolderOfTheSession: a call that names no folder ran in the
// session's, here /r. Only some of the lines Codex writes name one.
func TestFailureInTheFolderOfTheSession(t *testing.T) {
	call := func(id, workdir string) string {
		args := `{\"cmd\":\"make lint\"}`
		if workdir != "" {
			args = `{\"cmd\":\"make lint\",\"workdir\":\"` + workdir + `\"}`
		}
		return `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"` + args + `","call_id":"` + id + `"}}`
	}
	item := func(id, folder string) string {
		return `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"` + id + `","command":["/bin/bash","-lc","make lint"],"cwd":"` + folder + `","status":"completed","exit_code":0,"aggregated_output":"ok\n"}}}`
	}
	output := func(id, text string) string {
		return `{"type":"response_item","payload":{"type":"function_call_output","call_id":"` + id + `","output":"` + text + `"}}`
	}
	exits := func(id, code string) string {
		return output(id, `Wall time: 0.1 seconds\nProcess exited with code `+code+`\nOutput:\nmade`)
	}
	// Codex writes no item for a command that it could not start.
	notStarted := func(id string) string {
		return output(id, `exec_command failed: CreateProcess { message: \"No such file or directory (os error 2)\" }`)
	}
	const open, noStart = "- bash exec_command make lint: exit 1, 1 lines",
		`- bash exec_command make lint: exec_command failed: CreateProcess { message: "No such file or directory (os error 2)" }`
	for name, c := range map[string]struct {
		lines []string
		want  string
	}{
		"not started, then an item names the folder": {[]string{call("c1", ""), notStarted("c1"), call("c2", ""), item("c2", "/r"), exits("c2", "0")}, ""},
		"only the second call names it":              {[]string{call("c1", ""), exits("c1", "1"), call("c2", "/r"), exits("c2", "0")}, ""},
		"only the first call names it":               {[]string{call("c1", "/r"), exits("c1", "1"), call("c2", ""), exits("c2", "0")}, ""},
		"no call names it":                           {[]string{call("c1", ""), exits("c1", "1"), call("c2", ""), exits("c2", "0")}, ""},
		"it is written with a slash at its end":      {[]string{call("c1", "/r/"), exits("c1", "1"), call("c2", ""), exits("c2", "0")}, ""},
		// Another folder is still another one.
		"not started here, then passed in tools": {[]string{call("c1", ""), notStarted("c1"), call("c2", ""), item("c2", "/r/tools"), exits("c2", "0")}, noStart},
		"failed here, then passed in tools":      {[]string{call("c1", ""), exits("c1", "1"), call("c2", "/r/tools"), exits("c2", "0")}, open},
		"failed in tools, then passed here":      {[]string{call("c1", "/r/tools"), exits("c1", "1"), call("c2", ""), exits("c2", "0")}, open},
	} {
		svc := &query.Service{Store: seedLines(t, c.lines), AccountID: account}
		acts, err := svc.Activities(ctx, query.ActivitiesArgs{SessionID: "cx"})
		if err != nil {
			t.Fatal(err)
		}
		slices.Reverse(acts)
		if got := errorsIn(t, acts...); got != c.want {
			t.Errorf("%s: errors = %q, want %q", name, got, c.want)
		}
	}
}

// TestErrorOfAScriptThatPrinted: the reason of an open error is the error, not
// what the script printed before it.
func TestErrorOfAScriptThatPrinted(t *testing.T) {
	lines := []string{
		`{"type":"response_item","payload":{"type":"custom_tool_call","name":"exec","input":"text(\"tests ok\"); throw new Error(\"disk full\")","call_id":"c1"}}`,
		`{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"c1","output":[{"type":"input_text","text":"Script failed\nWall time 1.0 seconds\nOutput:\n"},{"type":"input_text","text":"ok  all 12 tests passed"},{"type":"input_text","text":"Script error:\nError: disk full\n    at exec_main.mjs:1:7"}]}}`,
	}
	svc := &query.Service{Store: seedLines(t, lines), AccountID: account}
	acts, err := svc.Activities(ctx, query.ActivitiesArgs{SessionID: "cx"})
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(acts)
	if got, want := errorsIn(t, acts...), `- tool exec text("tests ok"); throw new Error("disk full"): Error: disk full`; got != want {
		t.Errorf("errors = %q, want %q", got, want)
	}
}
