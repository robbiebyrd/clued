package digest

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/enrich"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// queryStore keeps the queries of activities it gets.
type queryStore struct {
	session.Store
	asked []session.ActivityQuery
}

func (s *queryStore) Activities(ctx context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	s.asked = append(s.asked, q)
	return s.Store.Activities(ctx, q)
}

func (s *queryStore) kinds() string {
	var out []string
	for _, q := range s.asked {
		out = append(out, strings.Join(q.Kinds, ","))
	}
	return strings.Join(out, "; ")
}

// seedLines stores the agent's lines as a session of the day and enriches them.
func seedLines(t *testing.T, day, agent string, lines []string) *queryStore {
	t.Helper()
	const id = "s1"
	seen, err := time.Parse(time.DateOnly, day)
	if err != nil {
		t.Fatal(err)
	}
	st := linestore.Wrap(memsession.New())
	var batch []session.TranscriptLine
	for i, l := range lines {
		batch = append(batch, session.TranscriptLine{SessionID: id, AccountID: account, Seq: i, Agent: agent, Line: tail.DecodeLine(l)})
	}
	var active []session.Enricher
	for _, e := range []session.Enricher{enrichers.ActivityKind, enrichers.ErrorFlag, enrichers.ToolResultDetailEnricher} {
		e.BatchLimit = 10 * len(lines) // one pass reads every line
		active = append(active, e)
	}
	for _, err := range []error{
		st.UpsertSession(t.Context(), session.Session{SessionID: id, AccountID: account, ProjectPath: "/r", Agent: agent, LastSeen: seen.Add(12 * time.Hour)}),
		st.UpsertTranscriptLines(t.Context(), batch),
		enrich.Pass(t.Context(), st, active, slog.New(slog.DiscardHandler)),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return &queryStore{Store: st}
}

func reportOf(t *testing.T, st session.Store, day string, opts Options) SessionReport {
	t.Helper()
	p, err := Day(day)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Build(t.Context(), &query.Service{Store: st, AccountID: account}, p, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Sessions) != 1 {
		t.Fatalf("the report has %d sessions, want one", len(rep.Sessions))
	}
	return rep.Sessions[0]
}

func tasksOf(s SessionReport) (tasks []Row) {
	for _, r := range s.Rows {
		if r.Kind == "task" {
			tasks = append(tasks, r)
		}
	}
	return tasks
}

// TestDigestShowsWhatASubagentReturned: the call that started a Codex
// subagent returns only its name; its answer is a message with that author.
func TestDigestShowsWhatASubagentReturned(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "agents", "codex", "testdata", "rollouts", "d-subagent", "*-01a29e9a-2fda-*.jsonl"))
	if err != nil || len(files) != 1 {
		t.Fatalf("files %v (%v), want one", files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	st := seedLines(t, "2026-12-22", session.AgentCodex, strings.Split(strings.TrimSpace(string(raw)), "\n"))
	s := reportOf(t, st, "2026-12-22", Options{})
	tasks := tasksOf(s)
	if len(tasks) != 1 || tasks[0].Detail != "count_lines" || !strings.HasSuffix(tasks[0].Returned, "3 lines.") {
		t.Errorf("tasks = %+v, want count_lines with its answer", tasks)
	}
	for _, r := range s.Rows {
		if r.Kind == "other" {
			t.Errorf("the report shows the row %+v", r)
		}
	}
	if got, want := st.kinds(), strings.Join(DefaultKinds, ",")+",result; other"; got != want {
		t.Errorf("the store was asked for %q, want %q", got, want)
	}
	for _, q := range st.asked {
		if q.Limit != sessionScan {
			t.Errorf("the query of %v has the limit %d, want its own %d", q.Kinds, q.Limit, sessionScan)
		}
	}
}

// codexSpawn are the lines of a call that starts a subagent, its result and
// the messages of its author.
func codexSpawn(id, output string, answers ...string) []string {
	const line = `{"type":"response_item","timestamp":"2026-01-15T10:00:00Z","payload":%s}`
	lines := []string{
		fmt.Sprintf(line, fmt.Sprintf(`{"type":"function_call","name":"spawn_agent","namespace":"collaboration","call_id":%q,"arguments":"{\"task_name\":\"review\"}"}`, id)),
		fmt.Sprintf(line, fmt.Sprintf(`{"type":"function_call_output","call_id":%q,"output":%q}`, id, output)),
	}
	for _, a := range answers {
		lines = append(lines, fmt.Sprintf(line, fmt.Sprintf(`{"type":"agent_message","author":"/root/review","content":[{"type":"input_text","text":%q}]}`, a)))
	}
	return lines
}

func TestDigestJoinsASubagentByItsAuthor(t *testing.T) {
	for name, c := range map[string]struct {
		lines []string
		want  string
	}{
		"the last message counts": {codexSpawn("c-1", `{"task_name":"/root/review"}`, "Working on it.", "One nit."), "One nit."},
		"no answer yet":           {codexSpawn("c-1", `{"task_name":"/root/review"}`), ""},
		"another author":          {codexSpawn("c-1", `{"task_name":"/root/tests"}`, "One nit."), ""},
		"it did not start":        {codexSpawn("c-1", "agent limit reached", "One nit."), "agent limit reached"},
		"a line without a text says it failed": {append(codexSpawn("c-1", "agent limit reached"),
			`{"type":"event_msg","timestamp":"2026-01-15T10:00:00Z","payload":{"type":"item_completed","item":{"type":"CollabAgentToolCall","id":"c-1","tool":"spawn_agent","status":"failed"}}}`), "agent limit reached"},
		"such a line comes first": {append([]string{
			`{"type":"event_msg","timestamp":"2026-01-15T10:00:00Z","payload":{"type":"item_completed","item":{"type":"CollabAgentToolCall","id":"c-1","tool":"spawn_agent","status":"failed"}}}`},
			codexSpawn("c-1", "agent limit reached")...), "agent limit reached"},
	} {
		st := seedLines(t, "2026-01-15", session.AgentCodex, c.lines)
		if tasks := tasksOf(reportOf(t, st, "2026-01-15", Options{})); len(tasks) != 1 || tasks[0].Returned != c.want {
			t.Errorf("%s: tasks = %+v, want what was returned to be %q", name, tasks, c.want)
		}
	}

	// A task of Claude Code is joined by the id of its call, whatever it returns.
	st := seedLines(t, "2026-01-15", "", []string{
		`{"type":"assistant","timestamp":"2026-01-15T10:00:00Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t-1","name":"Task","input":{"description":"Review"}}]}}`,
		`{"type":"user","timestamp":"2026-01-15T10:01:00Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t-1","content":"{\"task_name\":\"/root/review\"}"}]}}`,
	})
	if tasks := tasksOf(reportOf(t, st, "2026-01-15", Options{})); len(tasks) != 1 || tasks[0].Returned != `{"task_name":"/root/review"}` {
		t.Errorf("tasks of Claude Code = %+v", tasks)
	}
}

// TestDigestOfALongSession: the rows of kind other, which only the digest of
// another agent's session reads, do not push rows out of a Claude Code one.
func TestDigestOfALongSession(t *testing.T) {
	var lines []string
	at := func(i int) string {
		return time.Date(2026, 1, 15, 10, 0, i, 0, time.UTC).Format(time.RFC3339)
	}
	for i := range 700 {
		if i%7 == 0 {
			lines = append(lines, fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":"prompt %d"}}`, at(i), i/7))
		} else {
			lines = append(lines, fmt.Sprintf(`{"type":"progress","timestamp":%q}`, at(i)))
		}
	}
	for _, agent := range []string{"", session.AgentClaudeCode} {
		st := seedLines(t, "2026-01-15", agent, lines)
		s := reportOf(t, st, "2026-01-15", Options{})
		if len(s.Rows) != 100 || s.Rows[0].Detail != "prompt 0" || s.Rows[99].Detail != "prompt 99" {
			t.Errorf("the report has %d rows, want the 100 prompts", len(s.Rows))
		}
		if got, want := st.kinds(), strings.Join(DefaultKinds, ",")+",result"; got != want || st.asked[0].Limit != sessionScan {
			t.Errorf("the store was asked for %q, want one query of %q", got, want)
		}
	}
}

// TestDigestTakesTheAnswerOfItsDay: what the subagent said on a later day is
// no answer in the report of the day before.
func TestDigestTakesTheAnswerOfItsDay(t *testing.T) {
	message := func(day, text string) string {
		return fmt.Sprintf(`{"type":"response_item","timestamp":"%sT10:00:00Z","payload":{"type":"agent_message","author":"/root/review","content":[{"type":"input_text","text":%q}]}}`, day, text)
	}
	lines := append(codexSpawn("c-1", `{"task_name":"/root/review"}`, "Two nits found."), message("2026-01-16", "Release notes drafted."))
	st := seedLines(t, "2026-01-15", session.AgentCodex, lines)
	if tasks := tasksOf(reportOf(t, st, "2026-01-15", Options{})); len(tasks) != 1 || tasks[0].Returned != "Two nits found." {
		t.Errorf("tasks = %+v, want the answer of the day", tasks)
	}
	st = seedLines(t, "2026-01-15", session.AgentCodex, append(codexSpawn("c-1", `{"task_name":"/root/review"}`), message("2026-01-16", "Two nits found.")))
	if tasks := tasksOf(reportOf(t, st, "2026-01-15", Options{})); len(tasks) != 1 || tasks[0].Returned != "" {
		t.Errorf("tasks = %+v, want no answer yet", tasks)
	}
}

func TestDigestSaysHowManyFilesAPatchChanged(t *testing.T) {
	const day = "2026-12-23"
	st := seedLines(t, day, session.AgentCodex, []string{
		`{"timestamp":"2026-12-23T10:00:00Z","type":"response_item","payload":{"type":"custom_tool_call","call_id":"c","name":"apply_patch","input":"*** Begin Patch\n*** Add File: a.go\n+a\n*** Add File: b.go\n+a\n*** Add File: c.go\n+a\n*** End Patch\n"}}`,
	})
	rows := reportOf(t, st, day, Options{}).Rows
	if len(rows) != 1 || rows[0].Detail != "a.go and 2 more" {
		t.Errorf("rows = %+v, want one of a.go and 2 more", rows)
	}
}
