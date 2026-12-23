package query_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/enrich"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// seedLinesOf stores the lines as the agent wrote them and enriches them.
func seedLinesOf(t *testing.T, id, agent string, lines ...string) session.Store {
	t.Helper()
	st := linestore.Wrap(memsession.New())
	must(t, st.UpsertSession(ctx, session.Session{SessionID: id, AccountID: account, ProjectPath: "/r", Cwd: "/r", Agent: agent, LastSeen: time.Now()}))
	var batch []session.TranscriptLine
	for i, l := range lines {
		batch = append(batch, session.TranscriptLine{SessionID: id, AccountID: account, Seq: i, Agent: agent, Line: tail.DecodeLine(l)})
	}
	must(t, st.UpsertTranscriptLines(ctx, batch))
	var active []session.Enricher
	for _, e := range []session.Enricher{enrichers.ActivityKind, enrichers.ErrorFlag, enrichers.ToolResultDetailEnricher, enrichers.SystemRecordEnricher, enrichers.Usage} {
		e.BatchLimit = 10 * len(lines) // one pass reads every line
		active = append(active, e)
	}
	must(t, enrich.Pass(ctx, st, active, slog.New(slog.DiscardHandler)))
	return st
}

// rollout are the lines of a recorded Codex session.
func rollout(t *testing.T, glob string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "agents", "codex", "testdata", "rollouts", glob))
	if err != nil || len(files) != 1 {
		t.Fatalf("%s names the files %v (%v), want one", glob, files, err)
	}
	raw, err := os.ReadFile(files[0])
	must(t, err)
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func TestErrorsOnceByAction(t *testing.T) {
	flag := func(st session.Store, id string, seq int, toolUseID string) {
		pending, err := st.Unenriched(ctx, "transcript_lines", "error-flag", 0)
		must(t, err)
		for _, d := range pending {
			if d["session_id"] == id && seqOf(d["seq"]) == seq {
				must(t, st.SetEnrichment(ctx, "transcript_lines", d["_id"], "error-flag", session.Doc{"is_error": true, "error_type": "tool_failure", "tool_use_id": toolUseID}))
			}
		}
	}
	st := memsession.New()
	var seq int
	add := func(id, agent, toolUseID, text string) {
		line := map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": toolUseID, "is_error": true, "content": text}}}}
		if agent == session.AgentCodex {
			line = map[string]any{"type": "response_item", "payload": map[string]any{"type": "function_call_output", "call_id": toolUseID, "output": text}}
		}
		must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: id, AccountID: account, Seq: seq, Agent: agent, Line: line}}))
		flag(st, id, seq, toolUseID)
		seq++
		time.Sleep(2 * time.Millisecond) // created_at orders the lines
	}
	for _, id := range []string{"cx", "cx-2", "cc"} {
		seedSession(t, st, account, id, "/r", "", time.Now())
	}
	hitsOf := func(args query.FindErrorsArgs) (texts []string) {
		t.Helper()
		svc := &query.Service{Store: st, AccountID: account}
		hits, err := svc.FindErrors(ctx, args)
		must(t, err)
		for _, h := range hits {
			texts = append(texts, h.SessionID+": "+h.Text)
		}
		return texts
	}

	add("cx", session.AgentCodex, "c-1", "no such file")
	add("cx", session.AgentCodex, "c-1", "cat: no such file")
	add("cx", session.AgentCodex, "c-1", "") // the exit code alone
	add("cx-2", session.AgentCodex, "c-1", "another session")
	add("cx", session.AgentCodex, "", "no id")
	add("cx", session.AgentCodex, "", "no id either")
	if got, want := fmt.Sprint(hitsOf(query.FindErrorsArgs{})), "[cx: no id either cx: no id cx-2: another session cx: cat: no such file]"; got != want {
		t.Errorf("hits\n %s, want\n %s", got, want)
	}
	// The limit counts the actions, not the lines about them.
	if got, want := fmt.Sprint(hitsOf(query.FindErrorsArgs{SessionID: "cx", Limit: 3})), "[cx: no id either cx: no id cx: cat: no such file]"; got != want {
		t.Errorf("three hits\n %s, want\n %s", got, want)
	}
	for i := range 4 {
		for range 3 {
			add("cx-2", session.AgentCodex, fmt.Sprintf("d-%d", i), fmt.Sprintf("failure %d", i))
		}
	}
	if got, want := fmt.Sprint(hitsOf(query.FindErrorsArgs{SessionID: "cx-2", Limit: 3})), "[cx-2: failure 3 cx-2: failure 2 cx-2: failure 1]"; got != want {
		t.Errorf("three of the hits\n %s, want\n %s", got, want)
	}

	// Claude Code copies a line when a session is resumed: each is a hit.
	add("cc", "", "t-1", "exit 1")
	add("cc", "", "t-1", "exit 1")
	if got := hitsOf(query.FindErrorsArgs{SessionID: "cc"}); len(got) != 2 {
		t.Errorf("Claude Code's lines give %v, want two hits", got)
	}
}

// TestErrorsOfACodexSession: the failed command of the recording is on two
// lines, one of which has only the exit code.
func TestErrorsOfACodexSession(t *testing.T) {
	st := seedLinesOf(t, "cx", session.AgentCodex, rollout(t, "q-direct/*.jsonl")...)
	svc := &query.Service{Store: st, AccountID: account}
	hits, err := svc.FindErrors(ctx, query.FindErrorsArgs{SessionID: "cx"})
	must(t, err)
	if len(hits) != 1 || !strings.Contains(hits[0].Text, "cat: missing.txt: No such file or directory") {
		t.Errorf("hits = %+v, want the failed cat once, with its output", hits)
	}
}

// TestErrorsSayWhatFailed: some failures are only on a line that has no text
// of its own, a turn's and that of an MCP tool the model called itself.
func TestErrorsSayWhatFailed(t *testing.T) {
	const weigh = "tool_failure mcp__abacus__weigh: pebbles are never weighed"
	const declined = `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall","id":"c-1","server":"abacus","tool":"weigh","status":"failed"}}}`
	const noText = `{"type":"event_msg","payload":{"type":"task_complete","error":{"codex_error_info":"server_overloaded"}}}`
	for name, c := range map[string]struct {
		lines []string
		want  string
	}{
		"a direct call":     {rollout(t, "p-policy/*-01a2a348-*.jsonl"), weigh},
		"the legacy mode":   {rollout(t, "t-legacy/*-01a2a34c-*.jsonl"), weigh},
		"no such model":     {rollout(t, "l-api-error/*-01a2a344-*.jsonl"), "api_error model_not_found: The 'no-such-model' model is not supported when using Codex with a ChatGPT account."},
		"no connection":     {rollout(t, "l-api-error/*-01a2a347-*.jsonl"), "api_error http_connection_failed: Connection failed: error sending request"},
		"a call, no reason": {[]string{declined}, "tool_failure mcp__abacus__weigh"},
		"a turn, no reason": {[]string{noText}, "api_error server_overloaded"},
	} {
		svc := &query.Service{Store: seedLinesOf(t, "cx", session.AgentCodex, c.lines...), AccountID: account}
		hits, err := svc.FindErrors(ctx, query.FindErrorsArgs{SessionID: "cx"})
		must(t, err)
		var got []string
		for _, h := range hits {
			got = append(got, h.Type+" "+h.Text)
			if h.Text == "" {
				t.Errorf("%s: the hit of line %d has no text", name, h.Seq)
			}
		}
		if !slices.Contains(got, c.want) {
			t.Errorf("%s: hits\n %s\nwant one\n %s", name, strings.Join(got, "\n "), c.want)
		}
	}
}

// TestErrorNamesTheCommand: the output of a command that was still running
// when its call returned is on the line that says so. The line that tells how
// it ended has only the exit code.
func TestErrorNamesTheCommand(t *testing.T) {
	ran := func(id, command, status string, exit int) []string {
		return []string{
			fmt.Sprintf(`{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{}","call_id":%q}}`, id),
			fmt.Sprintf(`{"type":"response_item","payload":{"type":"function_call_output","call_id":%q,"output":"Chunk ID: a1\nWall time: 1.0 seconds\nProcess running with session ID 7\nOutput:\n"}}`, id),
			fmt.Sprintf(`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":%q,"command":["/bin/bash","-lc",%q],"status":%q,"exit_code":%d}}}`, id, command, status, exit),
		}
	}
	long := "./slow.sh " + strings.Repeat("é", 400)
	for command, check := range map[string]func(string) bool{
		"./slow.sh": func(got string) bool { return got == "./slow.sh: exit 1" },
		// The exit code outlives the cut, which splits no character.
		long: func(got string) bool {
			return strings.HasPrefix(got, "./slow.sh é") && strings.HasSuffix(got, "é…: exit 1") && len(got) <= 300+len("…") && utf8.ValidString(got)
		},
	} {
		svc := &query.Service{Store: seedLinesOf(t, "cx", session.AgentCodex, ran("c-1", command, "failed", 1)...), AccountID: account}
		hits, err := svc.FindErrors(ctx, query.FindErrorsArgs{SessionID: "cx"})
		must(t, err)
		if len(hits) != 1 || !check(hits[0].Text) {
			t.Errorf("hits = %+v, want the command and exit 1", hits)
		}
	}
}

// TestTimelineShowsAFailedMCPCall: the output of such a call does not say that
// it failed, but another line of the same call does.
func TestTimelineShowsAFailedMCPCall(t *testing.T) {
	svc := &query.Service{Store: seedLinesOf(t, "cx", session.AgentCodex, rollout(t, "p-policy/*-01a2a348-*.jsonl")...), AccountID: account}
	acts, err := svc.Activities(ctx, query.ActivitiesArgs{SessionID: "cx"})
	must(t, err)
	var id string
	var failures []string
	for _, a := range slices.Backward(acts) {
		if a.Label == "mcp__abacus__weigh" {
			id = a.ToolUseID
		} else if id != "" && a.ToolUseID == id && a.Kind == "result" && a.IsError {
			failures = append(failures, a.Detail)
		}
	}
	if !slices.Equal(failures, []string{"pebbles are never weighed"}) {
		t.Errorf("the failures of the call are %q", failures)
	}
}

func TestCallKeepsItsDetail(t *testing.T) {
	st := memsession.New()
	seedSessionIn(t, st, account, "cx", "/r", "/r")
	exit := session.Doc{"tool": "bash", "summary": "exit 0, 0 lines", "exit_code": 0, "stdout": "x"}
	var lines []verifyLine
	for _, l := range []verifyLine{
		withResult(bashCall("cx", "10:00", "exec-1", "go vet ./..."), false, exit),
		withResult(bashCall("cx", "10:01", "exec-2", "gofmt -l ."), false, exit),
		// The same command again is one entry, but not with one that failed.
		withResult(bashCall("cx", "10:02", "exec-3", "gofmt -l ."), false, exit),
		withResult(bashCall("cx", "10:03", "exec-4", "gofmt -l ."), true, session.Doc{"tool": "bash", "summary": "exit 2", "exit_code": 2}),
		toolResult("cx", "10:04", "call-5", false, session.Doc{"tool": "bash", "summary": "exit 0, 9 lines"}),
	} {
		lines = append(lines, codexIn(l, "/r"))
	}
	seedVerify(t, st, account, lines)
	svc := &query.Service{Store: st, AccountID: account}
	acts, err := svc.Activities(ctx, query.ActivitiesArgs{SessionID: "cx"})
	must(t, err)
	var got []string
	for _, a := range acts {
		got = append(got, fmt.Sprintf("%s x%d (%v)", a.Detail, a.Count, a.Result["summary"]))
		if a.Result["stdout"] != nil {
			t.Errorf("the entry %q holds the output", a.Detail)
		}
	}
	want := []string{"exit 0, 9 lines x1 (exit 0, 9 lines)", "gofmt -l . x1 (exit 2)", "gofmt -l . x2 (exit 0, 0 lines)", "go vet ./... x1 (exit 0, 0 lines)"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("timeline:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestActivityNamesTheAuthor: only its author says which subagent a message
// is from.
func TestActivityNamesTheAuthor(t *testing.T) {
	st := seedLinesOf(t, "cx", session.AgentCodex, rollout(t, "d-subagent/*-01a29e9a-2fda-*.jsonl")...)
	svc := &query.Service{Store: st, AccountID: account}
	acts, err := svc.Activities(ctx, query.ActivitiesArgs{SessionID: "cx"})
	must(t, err)
	var authors []string
	for _, a := range acts {
		if a.Author != "" {
			authors = append(authors, a.Author+": "+a.Detail)
		}
	}
	if len(authors) != 1 || !strings.HasPrefix(authors[0], "/root/count_lines: ") || !strings.HasSuffix(authors[0], "3 lines.") {
		t.Errorf("authors = %q, want the answer of /root/count_lines", authors)
	}
}

func TestTurnStatsCountAFailedTurn(t *testing.T) {
	ends := func(ms int) string {
		return fmt.Sprintf(`{"type":"event_msg","timestamp":"2026-01-15T10:00:00Z","payload":{"type":"task_complete","turn_id":"t","duration_ms":%d}}`, ms)
	}
	const failed = `{"type":"event_msg","timestamp":"2026-01-15T10:01:00Z","payload":{"type":"task_complete","turn_id":"t","duration_ms":4000,"error":{"message":"the model is overloaded","codex_error_info":"server_overloaded"}}}`
	const noTime = `{"type":"event_msg","timestamp":"2026-01-15T10:02:00Z","payload":{"type":"task_complete","turn_id":"t","error":{"message":"the stream was cut"}}}`
	st := seedLinesOf(t, "cx", session.AgentCodex, ends(1000), failed, noTime)
	svc := &query.Service{Store: st, AccountID: account}
	kinds := map[string]int{}
	acts, err := svc.Activities(ctx, query.ActivitiesArgs{SessionID: "cx"})
	must(t, err)
	for _, a := range acts {
		kinds[a.Kind]++
	}
	if kinds["turn"] != 1 || kinds["api_error"] != 2 {
		t.Fatalf("the lines are of the kinds %v, want a turn and two errors", kinds)
	}
	c, err := svc.SessionContext(ctx, "cx")
	must(t, err)
	if want := (query.TurnStats{Turns: 2, TotalMs: 5000, MeanMs: 2500, LongestMs: 4000}); c.Turns == nil || *c.Turns != want {
		t.Errorf("turns = %+v, want %+v", c.Turns, want)
	}
}

// kindStore keeps the kinds each query of activities asked for.
type kindStore struct {
	session.Store
	asked []string
}

func (k *kindStore) Activities(ctx context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	k.asked = append(k.asked, strings.Join(q.Kinds, ","))
	return k.Store.Activities(ctx, q)
}

// TestTurnStatsOfALongSession: the errors of a Claude Code session, which
// have no duration, do not use up the turns that are read.
func TestTurnStatsOfALongSession(t *testing.T) {
	var lines []string
	for i := range 620 {
		if i%2 == 0 {
			lines = append(lines, fmt.Sprintf(`{"type":"system","subtype":"turn_duration","durationMs":%d}`, 1000+i))
		} else {
			lines = append(lines, `{"type":"system","subtype":"api_error","status":529}`)
		}
	}
	for _, agent := range []string{"", session.AgentClaudeCode} {
		st := &kindStore{Store: seedLinesOf(t, "cc", agent, lines...)}
		svc := &query.Service{Store: st, AccountID: account}
		c, err := svc.SessionContext(ctx, "cc")
		must(t, err)
		total := int64(0)
		for i := 0; i < 620; i += 2 {
			total += int64(1000 + i)
		}
		if want := (query.TurnStats{Turns: 310, TotalMs: total, MeanMs: total / 310, LongestMs: 1618}); c.Turns == nil || *c.Turns != want {
			t.Errorf("turns = %+v, want %+v", c.Turns, want)
		}
		if got := strings.Join(st.asked, "; "); got != "turn" {
			t.Errorf("the store was asked for %q, want turn only", got)
		}
	}
}

func TestNewestRequestOfACodexThread(t *testing.T) {
	usage := func(thread, model string, minute, input int) string {
		return fmt.Sprintf(`{"type":"token_usage_record","timestamp":"2026-12-19T14:%02d:00Z","payload":{"thread_id":%q,"response_id":"r%d","model":%q,`+
			`"usage":{"input_tokens":%d,"cached_input_tokens":600,"cache_write_input_tokens":100,"output_tokens":50,"reasoning_output_tokens":20}}}`, minute, thread, minute, model, input)
	}
	st := seedLinesOf(t, "cx", session.AgentCodex,
		usage("cx", "gpt-6", 1, 1000),
		usage("cx", "gpt-6", 2, 2000),
		`{"type":"event_msg","timestamp":"2026-12-19T14:03:00Z","payload":{"type":"token_count"}}`,
		usage("parent", "gpt-6", 4, 9000)) // a copy of another thread's
	svc := &query.Service{Store: st, AccountID: account, Now: func() time.Time { return budgetNow }}
	b, err := svc.Budget(ctx, query.BudgetArgs{SessionID: "cx"})
	must(t, err)
	if !b.HasContext || b.ContextTokens != 2050 || b.Model != "gpt-6" || !b.ContextAt.Equal(time.Date(2026, 12, 19, 14, 2, 0, 0, time.UTC)) {
		t.Errorf("context = %+v, want the 2050 tokens of 14:02", b)
	}
}

// patchCall is a patch the model applied itself, and its output.
func patchCall(id, at, body, output string) []string {
	return []string{
		fmt.Sprintf(`{"timestamp":"%s","type":"response_item","payload":{"type":"custom_tool_call","call_id":%q,"name":"apply_patch","input":"*** Begin Patch\n%s*** End Patch\n"}}`, at, id, body),
		fmt.Sprintf(`{"timestamp":"%s","type":"response_item","payload":{"type":"custom_tool_call_output","call_id":%q,"output":%q}}`, at, id, output),
	}
}

// TestVerificationKnowsEveryFileOfAPatch: a check is out of date for each
// file changed since, but not for a patch that changed nothing.
func TestVerificationKnowsEveryFileOfAPatch(t *testing.T) {
	const ok = "Exit code: 0\nOutput:\nSuccess."
	lines := []string{
		`{"timestamp":"2026-12-23T10:00:00Z","type":"response_item","payload":{"type":"function_call","call_id":"c-1","name":"exec_command","arguments":"{\"cmd\":\"go test ./...\"}"}}`,
		`{"timestamp":"2026-12-23T10:00:05Z","type":"response_item","payload":{"type":"function_call_output","call_id":"c-1","output":"Chunk ID: 1\nWall time: 1 seconds\nProcess exited with code 0\nOutput:\nok\n"}}`,
	}
	lines = append(lines, patchCall("c-2", "2026-12-23T10:01:00Z", `*** Update File: a.go\n@@\n-a\n+b\n*** Add File: b.go\n+b\n`, ok)...)
	lines = append(lines, patchCall("c-3", "2026-12-23T10:02:00Z", `*** Update File: c.go\n@@\n-a\n+b\n`, "apply_patch verification failed: no such lines")...)
	svc := &query.Service{Store: seedLinesOf(t, "s1", session.AgentCodex, lines...), AccountID: account}
	v, err := svc.Verification(ctx, query.VerificationArgs{Dirs: []string{"/r"}})
	must(t, err)
	var files []string
	for _, e := range v.Edits {
		files = append(files, e.File)
	}
	if len(v.Runs) != 1 || v.Runs[0].Status != query.CheckPassed || !slices.Equal(files, []string{"a.go", "b.go"}) {
		t.Errorf("runs %+v, edited %q, want one that passed, then a.go and b.go", v.Runs, files)
	}
}

// TestPatchesOfOtherFilesAreNoRepeat: two patches that begin with the same
// file are the same activity only when all of their files are.
func TestPatchesOfOtherFilesAreNoRepeat(t *testing.T) {
	const a, b, c = `*** Add File: a.go\n+b\n`, `*** Add File: b.go\n+b\n`, `*** Add File: c.go\n+b\n`
	var lines []string
	for i, body := range []string{a + b, a + b, a + c, a} {
		lines = append(lines, patchCall(fmt.Sprintf("c-%d", i), "2026-12-23T10:01:00Z", body, "")[0])
	}
	svc := &query.Service{Store: seedLinesOf(t, "s1", session.AgentCodex, lines...), AccountID: account}
	acts, err := svc.Activities(ctx, query.ActivitiesArgs{SessionID: "s1", Kinds: []string{"edit"}})
	must(t, err)
	var got []string
	for _, a := range acts {
		got = append(got, fmt.Sprintf("%s %q ×%d", a.Detail, a.Files, a.Count))
	}
	if want := []string{`a.go [] ×1`, `a.go ["a.go" "c.go"] ×1`, `a.go ["a.go" "b.go"] ×2`}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestOneCommandInTwoFoldersIsNoRepeat(t *testing.T) {
	const item = `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"exec-%d","command":["bash","-lc","make"],"cwd":"file://%s","status":"completed","exit_code":0,"aggregated_output":""}}}`
	var lines []string
	for i, folder := range []string{"/r", "/r", "/r/tools"} {
		lines = append(lines, fmt.Sprintf(item, i, folder))
	}
	svc := &query.Service{Store: seedLinesOf(t, "s1", session.AgentCodex, lines...), AccountID: account}
	acts, err := svc.Activities(ctx, query.ActivitiesArgs{SessionID: "s1", Kinds: []string{"bash"}})
	must(t, err)
	if len(acts) != 2 || acts[0].Count != 1 || acts[0].Cwd != "/r/tools" || acts[1].Count != 2 || acts[1].Cwd != "/r" {
		t.Errorf("got %+v, want one in /r/tools and two in /r", acts)
	}
}

// TestFolderOfTheSession: an entry of a Codex line knows the folder a call ran
// in that names none. Those of Claude Code have no folder.
func TestFolderOfTheSession(t *testing.T) {
	const codexCall = `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"make\"}","call_id":"c1"}}`
	const claudeCall = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"make"}}]}}`
	for name, c := range map[string]struct {
		agent, line, cwd, want string
	}{
		"the session's":          {session.AgentCodex, codexCall, "/r/web", "/r/web"},
		"the project's, if none": {session.AgentCodex, codexCall, "", "/r"},
		"of Claude Code":         {session.AgentClaudeCode, claudeCall, "/r/web", ""},
	} {
		st := linestore.Wrap(memsession.New())
		must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: account, ProjectPath: "/r", Cwd: c.cwd, Agent: c.agent, LastSeen: time.Now()}))
		must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", AccountID: account, Agent: c.agent, Line: tail.DecodeLine(c.line)}}))
		must(t, enrich.Pass(ctx, st, []session.Enricher{enrichers.ActivityKind}, slog.New(slog.DiscardHandler)))
		acts, err := (&query.Service{Store: st, AccountID: account}).Activities(ctx, query.ActivitiesArgs{SessionID: "s1"})
		must(t, err)
		if len(acts) != 1 || acts[0].Kind != "bash" || acts[0].Cwd != "" || acts[0].SessionCwd != c.want {
			t.Errorf("%s: got %+v, want one command with the session's folder %q", name, acts, c.want)
		}
	}
}
