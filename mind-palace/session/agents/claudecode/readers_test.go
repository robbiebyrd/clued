package claudecode_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/session/enrich"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/render"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionevents"
	"github.com/robbiebyrd/clued/mind-palace/session/sidecar"
	"github.com/robbiebyrd/clued/mind-palace/session/structpatch"
)

// Some readers read Claude Code's line, some its record. These tests show that
// the record holds all any of them needs: a line built from nothing but the
// record gives each of them the same result as the line itself.

const (
	testSession = "readers-session"
	testAccount = "readers-account"
	testProject = "/home/dev/shop"
)

// rebuilt is a Claude Code line with every fact of the record and no other.
func rebuilt(t testing.TB, r record.Record) map[string]any {
	t.Helper()
	line := map[string]any{}
	set := func(m map[string]any, key, value string) {
		if value != "" {
			m[key] = value
		}
	}
	typ, sub, _ := strings.Cut(r.Native, ":")
	if typ != "other" { // a line without a type
		line["type"] = typ
	}
	if typ == "attachment" {
		line["attachment"] = map[string]any{"type": sub}
	} else {
		set(line, "subtype", sub)
	}
	set(line, "timestamp", r.Timestamp)
	set(line, "sessionId", r.SessionID)
	set(line, "cwd", r.Cwd)
	set(line, "version", r.AgentVersion)
	set(line, "entrypoint", r.Entrypoint)
	if r.SideThread {
		line["isSidechain"] = true
	}

	message := map[string]any{}
	set(message, "model", r.Model)
	var blocks []any
	for _, e := range r.Events {
		switch {
		case e.Extension != nil:
			if typ == "system" { // its content is a step
				set(line, "summary", e.Extension.Text)
			} else {
				set(line, "content", e.Extension.Text)
			}
			if ms := e.Extension.TurnDurationMs; ms != nil {
				line["durationMs"] = *ms
			}
			line["hookCount"] = e.Extension.HookCount
			if e.Extension.HookError {
				line["hookErrors"] = []any{"a hook failed"}
			}
		case e.Session != nil:
			sessionLine(line, e.Session)
		case e.Step != nil && typ == "system":
			systemLine(line, e.Step)
		case e.Step != nil:
			blocks = append(blocks, messageOf(t, line, message, e.Step)...)
		case e.Action != nil:
			if e.Action.Extensions.Facts().ResultKind != "" {
				if line["toolUseResult"] != nil {
					t.Fatal("two results have the structure of one")
				}
				line["toolUseResult"] = toolUseResult(t, e.Action)
			}
			if e.Action.Output == nil {
				continue // the line has no result
			}
			message["role"] = "user"
			block := map[string]any{"type": "tool_result", "content": resultContent(e.Action.Output), "is_error": e.Action.Errored}
			set(block, "tool_use_id", e.Action.NativeID())
			blocks = append(blocks, block)
			if e.Action.Extensions.Facts().Injected != nil {
				line["isMeta"] = true
			}
		}
	}
	if _, isString := message["content"]; !isString && blocks != nil {
		message["content"] = blocks
	}
	if len(message) > 0 {
		line["message"] = message
	}
	return line
}

func sessionLine(line map[string]any, s *record.Session) {
	facts := s.Extensions.Facts()
	for key, value := range map[string]string{
		"title": s.Title, "slug": facts.Slug, "permissionMode": facts.PermissionMode, "url": facts.PRLink,
	} {
		if value != "" {
			line[key] = value
		}
	}
	for key, value := range facts.Worktree {
		line[key] = value
	}
}

func systemLine(line map[string]any, s *record.Step) {
	if text := s.Text(); len(s.Content) > 0 {
		line["content"] = text
	}
	if c := s.Compaction; c != nil {
		trigger := c.Trigger
		if trigger == record.TriggerLimit {
			trigger = "auto"
		}
		line["compactMetadata"] = map[string]any{"trigger": trigger, "preTokens": c.TokensBefore, "postTokens": c.TokensAfter}
	}
	if e := s.Error; e != nil {
		line["message"] = e.Message
		line["status"], _ = strconv.Atoi(e.Code)
		line["retryAttempt"] = e.Extensions.Facts().Retry
	}
}

// messageOf adds a step to the message of the line and returns its blocks.
func messageOf(t testing.TB, line, message map[string]any, s *record.Step) []any {
	t.Helper()
	facts := s.Extensions.Facts()
	if role := s.ShownRole(); role != record.SourceSystem {
		message["role"] = role
	}
	if facts.Injected != nil {
		if s.Compaction != nil {
			line["isCompactSummary"] = true
		} else {
			line["isMeta"] = true
		}
	}
	if m := s.Metrics; m != nil {
		message["usage"] = map[string]any{
			"input_tokens":                m.InputTokens - m.CacheReadTokens - m.CacheWriteTokens,
			"output_tokens":               m.OutputTokens,
			"cache_read_input_tokens":     m.CacheReadTokens,
			"cache_creation_input_tokens": m.CacheWriteTokens,
			"cache_creation":              map[string]any{"ephemeral_1h_input_tokens": m.Extensions.Facts().CacheWrite1hTokens},
		}
		if m.ResponseID != "" {
			message["id"] = m.ResponseID
		}
	}
	if facts.StringContent {
		if s.Compaction != nil {
			message["content"] = s.Compaction.Summary
		} else {
			message["content"] = *s.Content[0].Text
		}
		return nil
	}
	var blocks []any
	for i, p := range s.Content {
		switch p.Type {
		case record.PartText:
			blocks = append(blocks, map[string]any{"type": "text", "text": *p.Text})
		case record.PartReasoning:
			blocks = append(blocks, map[string]any{"type": "thinking", "thinking": p.Reasoning.Text})
		case record.PartData:
			blocks = append(blocks, p.Data)
		case record.PartAction:
			a := s.ActionAt(i)
			if a == nil {
				t.Fatalf("the step does not hold its action %s", p.ActionID)
			}
			block := map[string]any{"type": "tool_use"}
			if a.Arguments != nil {
				block["input"] = a.Arguments
			}
			if a.Name != "" {
				block["name"] = a.Name
			}
			if id := a.NativeID(); id != "" {
				block["id"] = id
			}
			blocks = append(blocks, block)
		default:
			blocks = append(blocks, map[string]any{"type": p.Type})
		}
	}
	return blocks
}

func resultContent(output []record.Part) any {
	content := []any{}
	for _, p := range output {
		switch p.Type {
		case record.PartText:
			content = append(content, map[string]any{"type": "text", "text": *p.Text})
		case record.PartData:
			content = append(content, p.Data)
		default:
			content = append(content, map[string]any{"type": p.Type})
		}
	}
	return content
}

// toolUseResult is the structured result the facts of the action give.
func toolUseResult(t testing.TB, a *record.Action) any {
	t.Helper()
	facts := a.Extensions.Facts()
	orOutput := func(s *string) string {
		if s == nil {
			return a.OutputText()
		}
		return *s
	}
	switch facts.ResultKind {
	case record.ResultText:
		return orOutput(facts.Text)
	case record.ResultEdit, record.ResultWrite:
		w := a.Canonical.FileWrite
		out := map[string]any{"filePath": w.Path, "structuredPatch": patchOf(t, w.Diff)}
		if w.Operation == record.WriteCreate {
			out["type"] = "create"
		}
		return out
	case record.ResultBash:
		out := map[string]any{"stdout": orOutput(facts.Stdout), "stderr": facts.Stderr, "interrupted": facts.Interrupted}
		if code := a.Canonical.ShellCommand.ExitCode; code != nil {
			out["exitCode"] = *code
		}
		return out
	case record.ResultRead:
		read, lines := a.Canonical.FileRead, facts.NumLines
		if lines == 0 && read.LineEnd > 0 {
			lines = read.LineEnd - read.LineStart + 1
		}
		return map[string]any{"file": map[string]any{
			"filePath": read.Path, "startLine": read.LineStart, "numLines": lines, "totalLines": facts.TotalLines,
		}}
	case record.ResultTask:
		return map[string]any{
			"agentId": a.Canonical.Subagent.TrajectoryID, "description": facts.Description, "status": facts.Status, "result": orOutput(facts.Text),
		}
	}
	out := map[string]any{}
	for _, key := range facts.Keys {
		out[key] = true
	}
	return out
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+),(\d+) \+(\d+),(\d+) @@$`)

// patchOf is the structuredPatch of a unified diff.
func patchOf(t testing.TB, diff string) []any {
	t.Helper()
	hunks := []any{}
	if diff == "" {
		return hunks
	}
	var hunk map[string]any
	for _, l := range strings.Split(strings.TrimSuffix(diff, "\n"), "\n") {
		if m := hunkHeader.FindStringSubmatch(l); m != nil {
			hunk = map[string]any{"lines": []any{}}
			for i, key := range []string{"oldStart", "oldLines", "newStart", "newLines"} {
				hunk[key], _ = strconv.Atoi(m[i+1])
			}
			hunks = append(hunks, hunk)
			continue
		}
		if hunk == nil {
			t.Fatalf("the diff has the line %q before its first header", l)
		}
		hunk["lines"] = append(hunk["lines"].([]any), l)
	}
	return hunks
}

func stored(seq int, line any) session.Doc {
	return session.Doc{"session_id": testSession, "account_id": testAccount, "seq": seq, "line": line}
}

// lineReaders are the readers of one line, by name.
var lineReaders = map[string]func(testing.TB, session.Doc) any{
	"activity-kind":      enriched(enrichers.ActivityKind),
	"error-flag":         enriched(enrichers.ErrorFlag),
	"search-text":        enriched(enrichers.SearchText),
	"system-record":      enriched(enrichers.SystemRecordEnricher),
	"tool-result-detail": enriched(enrichers.ToolResultDetailEnricher),
	"usage":              enriched(enrichers.Usage),
	"model":              enriched(enrichers.Model),
	"line text":          func(_ testing.TB, d session.Doc) any { return agentline.LineText(agentline.OfDoc(d)) },
	"line model":         func(_ testing.TB, d session.Doc) any { return session.LineModel(d) },
	"embedded text": func(_ testing.TB, d session.Doc) any {
		text, ok := enrichers.EmbedText(d)
		return []any{text, ok}
	},
	"sidecar": func(_ testing.TB, d session.Doc) any { return sidecar.Meta(d) },
	"rendered turns": func(_ testing.TB, d session.Doc) any {
		return render.Build(render.Input{Session: session.Doc{}, Lines: []session.Doc{d}}).Turns
	},
	"time span": func(_ testing.TB, d session.Doc) any {
		first, last := session.TranscriptSpan([]session.TranscriptLine{{Line: d["line"]}})
		return []time.Time{first, last}
	},
	"event excerpt": eventExcerpt,
}

func enriched(e session.Enricher) func(testing.TB, session.Doc) any {
	return func(t testing.TB, d session.Doc) any {
		t.Helper()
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

type published struct{ events []events.CloudEvent }

func (p *published) Publish(e events.CloudEvent) { p.events = append(p.events, e) }

// eventExcerpt is what the event of the line says of it.
func eventExcerpt(t testing.TB, d session.Doc) any {
	t.Helper()
	pub := &published{}
	st := sessionevents.Wrap(memsession.New(), pub, sessionevents.Options{
		AfterFunc: func(time.Duration, func()) func() bool { return func() bool { return true } },
		Logger:    slog.New(slog.DiscardHandler),
	})
	seq, _ := d["seq"].(int)
	for _, err := range []error{
		st.UpsertSession(t.Context(), session.Session{SessionID: testSession, AccountID: testAccount, GitOrigin: "https://example.com/dev/shop"}),
		st.UpsertTranscriptLines(t.Context(), []session.TranscriptLine{{SessionID: testSession, AccountID: testAccount, Seq: seq, Line: d["line"]}}),
		st.Close(t.Context()), // sends what waits
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range pub.events {
		var data struct{ Lines []session.Doc }
		if strings.HasSuffix(e.Type, "transcript.lines_appended") {
			if err := json.Unmarshal(e.Data, &data); err != nil {
				t.Fatal(err)
			}
			return data.Lines
		}
	}
	return nil
}

// TestReadersOfARebuiltLine gives each reader every fixture line and the
// line its record rebuilds.
func TestReadersOfARebuiltLine(t *testing.T) {
	for _, l := range fixture(t) {
		if _, ok := l.line.(map[string]any); !ok {
			continue // no reader reads a line that is no object
		}
		again := rebuilt(t, agentline.Decode("", l.seq, l.line))
		for name, read := range lineReaders {
			if _, ok := l.line.(map[string]any)["message"].(map[string]any); !ok && name == "event excerpt" {
				continue // the design keeps today's reading of the raw line here
			}
			want, got := jsonText(t, read(t, stored(l.seq, l.line))), jsonText(t, read(t, stored(l.seq, again)))
			if got != want {
				t.Errorf("%s of %s\n from the record %s\n from the line   %s", name, l.name, got, want)
			}
		}
	}
}

// TestSessionQueriesOfRebuiltLines compares what the queries over a whole
// session say of the fixture and of the lines its records rebuild. The
// bubble gives both sessions the same time of storing.
func TestSessionQueriesOfRebuiltLines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var lines, again []session.TranscriptLine
		for seq, l := range fixture(t) {
			line := session.TranscriptLine{SessionID: testSession, AccountID: testAccount, Seq: seq, Line: l.line}
			lines = append(lines, line)
			line.Line = rebuilt(t, agentline.Decode("", seq, l.line))
			again = append(again, line)
		}
		want, got := queries(t, lines), queries(t, again)
		for name := range want {
			if got[name] != want[name] {
				t.Errorf("%s\n from the records %s\n from the lines   %s", name, got[name], want[name])
			}
		}
	})
}

func queries(t *testing.T, lines []session.TranscriptLine) map[string]string {
	t.Helper()
	ctx, st := t.Context(), memsession.New()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(st.UpsertSession(ctx, session.Session{SessionID: testSession, AccountID: testAccount, Cwd: testProject}))
	check(st.UpsertTranscriptLines(ctx, lines))
	var active []session.Enricher
	for _, e := range []session.Enricher{
		enrichers.ActivityKind, enrichers.ErrorFlag, enrichers.ToolResultDetailEnricher, enrichers.Usage, enrichers.Model, enrichers.SearchText,
	} {
		e.BatchLimit = 10 * len(lines) // one pass reads every line
		active = append(active, e)
	}
	check(enrich.Pass(ctx, st, active, slog.New(slog.DiscardHandler)))

	svc := &query.Service{Store: st, AccountID: testAccount}
	checks, err := svc.Verification(ctx, query.VerificationArgs{Dirs: []string{testProject}})
	check(err)
	budget, err := svc.Budget(ctx, query.BudgetArgs{SessionID: testSession, DayStart: time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)})
	check(err)
	if len(checks.Runs) == 0 || len(checks.Edits) == 0 || budget.ContextTokens == 0 {
		t.Fatalf("the fixture has no check, edit or usage: %+v %+v", checks, budget)
	}
	return map[string]string{"verification": jsonText(t, checks), "budget": jsonText(t, budget)}
}

func activity(t testing.TB, line any) enrichers.ActivityKindResult {
	t.Helper()
	return enriched(enrichers.ActivityKind)(t, stored(0, line)).(enrichers.ActivityKindResult)
}

// refusedLines are the refusals of the fixture and why each call was refused.
var refusedLines = map[string]string{
	"refused-permission": "permission_denied",
	"refused-hook-list":  "blocked_by_hook",
	"refused-validation": "input_validation",
	"refused-declined":   "user_declined",
	"refused-rejected":   "user_declined",
	"refused-symlink":    "symlink",
	"refused-blocked":    "other",
}

// TestFactsOfALine compares the facts the readers take straight from the
// record with the line.
func TestFactsOfALine(t *testing.T) {
	structuredLines := map[string]bool{}
	for _, l := range fixture(t) {
		line, ok := l.line.(map[string]any)
		if !ok {
			continue
		}
		r := agentline.Decode("", l.seq, line)

		if model := session.LineModel(stored(0, line)); r.Model != model {
			t.Errorf("%s: model %q, want %q", l.name, r.Model, model)
		}

		msg := session.Doc(line).Map("message")
		wantRole, _ := msg.String("role")
		structured := line["toolUseResult"]
		var texts []string
		for _, e := range r.Events {
			if s := e.Step; s != nil {
				if s.Text() != "" {
					texts = append(texts, s.Text())
				}
				if msg != nil && wantRole != "" && s.ShownRole() != wantRole {
					t.Errorf("%s: shown role %q, want %q", l.name, s.ShownRole(), wantRole)
				}
			}
			if a := e.Action; a != nil {
				if text := strings.TrimSpace(a.OutputText()); text != "" {
					texts = append(texts, text)
				}
				reason, refused := refusedLines[l.name]
				if refused != (a.Approval != nil) || refused && (a.Approval.Decision != record.DecisionRejected || a.Approval.Reason != reason) {
					t.Errorf("%s: approval %+v, want the reason %q", l.name, a.Approval, reason)
				}
				if structured != nil {
					structuredLines[l.name] = true
					compareResult(t, l.name, a, structured)
					structured = nil
				}
			}
			if x := e.Extension; x != nil && x.Text != "" {
				texts = append(texts, x.Text)
			}
		}
		if noCalls(r) {
			if got, want := strings.Join(texts, "\n"), agentline.LineText(r); got != want {
				t.Errorf("%s: text %q, want %q", l.name, got, want)
			}
		}
	}
	for facts, names := range structuredResults {
		for name := range strings.FieldsSeq(names) {
			if !structuredLines[name] {
				t.Errorf("no line %s has a structured result, want %s", name, facts)
			}
		}
	}
}

func noCalls(r record.Record) bool {
	for _, e := range r.Events {
		if e.Step != nil && len(e.Step.Actions) > 0 {
			return false
		}
	}
	return true
}

// structuredResults are the facts of the fixture's structured results, each
// with the names of its lines: the kind, then of a file its path, the first
// line read or the lines added and removed, and of a command its exit code.
var structuredResults = map[string]string{
	"read /home/dev/shop/checkout/total.go 10":      "result-read",
	"read /home/dev/shop/checkout/total.go 1":       "sub-result-read",
	"read /home/dev/shop/checkout/tax.go 1":         "result-two-blocks-second-failed",
	"read /home/dev/shop/a.txt 5":                   "result-read-only-start",
	"read /home/dev/shop/b.txt 0":                   "result-read-only-count",
	"read /home/dev/shop/a.txt 0":                   "result-read-first-line-as-0",
	"edit /home/dev/shop/checkout/total.go +2 -1":   "result-edit",
	"edit /home/dev/shop/checkout/total.go +1 -1":   "result-edit-after-check",
	"edit /home/dev/shop/README.md +0 -0":           "result-write-update",
	"edit /home/dev/shop/checkout/tax.go +1 -2":     "result-multiedit",
	"edit /home/dev/shop/long.txt +9 -0":            "result-over-16-kb",
	"edit /home/dev/shop/a.txt +0 -0":               "result-patch-not-a-list",
	"write /home/dev/shop/checkout/coupon.go +1 -0": "result-write",
	"bash exit 2": "result-bash-exit-code-field structure-beside-a-prompt",
	"bash exit 3": "result-only-stdout",
	"bash exit 4": "result-only-stderr",
	// The code in the text of a failed command is no part of the detail.
	"bash": `result-bash-masked result-bash-interrupted result-bash-long-output result-bash-secrets result-commit
		result-only-interrupted result-check-without-cwd result-bash-in-subfolder result-bash-in-other-folder
		result-bash-passes result-bash-failed-with-structure meta-text-and-result structure-of-a-system-record`,
	"task": "result-task result-agent-async result-task-result-string result-skill-forked structure-without-blocks",
	"text": `result-bash-exit-1 refused-permission result-check-exit-code-in-text result-check-without-exit-code
		text-result-text structure-beside-text`,
	"other": `result-read-image result-grep result-glob result-notebook-edit result-webfetch result-skill result-mcp
		result-todo-no-input result-without-content structure-without-message`,
}

// compareResult compares the result of the action with structuredResults and
// its diff with the hunks of the line.
func compareResult(t *testing.T, name string, a *record.Action, structured any) {
	t.Helper()
	got, c := a.Extensions.Facts().ResultKind, a.Canonical
	switch {
	case c == nil:
	case c.FileWrite != nil:
		w := c.FileWrite
		got += fmt.Sprintf(" %s +%d -%d", w.Path, w.LinesAdded, w.LinesDeleted)
		line, _ := structured.(map[string]any)
		want, _ := structpatch.Parse(line["structuredPatch"])
		if parsed, _ := structpatch.Parse(patchOf(t, w.Diff)); fmt.Sprint(parsed.Hunks) != fmt.Sprint(want.Hunks) {
			t.Errorf("%s: hunks %v, want %v", name, parsed.Hunks, want.Hunks)
		}
	case c.FileRead != nil:
		got += fmt.Sprintf(" %s %d", c.FileRead.Path, c.FileRead.LineStart)
	case c.ShellCommand != nil && got == record.ResultBash && c.ShellCommand.ExitCode != nil:
		got += fmt.Sprintf(" exit %d", *c.ShellCommand.ExitCode)
	}
	if names := strings.Fields(structuredResults[got]); !slices.Contains(names, name) {
		t.Errorf("%s: %q is not what the result says", name, got)
	}
}

// TestToolNames has a call for each name of the design's table and for the
// names it lists as having no kind; the timeline takes its kind and its detail
// from that action.
func TestToolNames(t *testing.T) {
	for _, tc := range []struct{ name, input, canonical, kind, detail string }{
		{"Bash", `{"command":"go test ./...","cwd":"/elsewhere"}`, `{"type":"shell_command","shell_command":{"command":"go test ./..."}}`, enrichers.ActivityBash, "go test ./..."},
		{"Write", `{"file_path":"/a/b.go","content":"package b"}`, `{"type":"file_write","file_write":{"path":"/a/b.go"}}`, enrichers.ActivityEdit, "b.go"},
		{"Edit", `{"file_path":"/a/b.go","old_string":"x","new_string":"y"}`, `{"type":"file_write","file_write":{"path":"/a/b.go","operation":"edit"}}`, enrichers.ActivityEdit, "b.go"},
		{"MultiEdit", `{"file_path":"/a/b.go","edits":[]}`, `{"type":"file_write","file_write":{"path":"/a/b.go","operation":"edit"}}`, enrichers.ActivityEdit, "b.go"},
		{"NotebookEdit", `{"notebook_path":"/a/b.ipynb"}`, `{"type":"file_write","file_write":{"path":"/a/b.ipynb","operation":"edit"}}`, enrichers.ActivityEdit, "b.ipynb"},
		{"Read", `{"file_path":"/a/b.go","offset":5}`, `{"type":"file_read","file_read":{"path":"/a/b.go"}}`, enrichers.ActivityRead, "b.go"},
		{"Grep", `{"pattern":"total","path":"/a"}`, `{"type":"file_search","file_search":{"query":"total","directory":"/a"}}`, enrichers.ActivityRead, "total"},
		{"Glob", `{"pattern":"**/*.go","path":"/a"}`, `{"type":"file_list","file_list":{"directory":"/a","glob_pattern":"**/*.go"}}`, enrichers.ActivityRead, "**/*.go"},
		{"Task", `{"description":"Review","prompt":"Read it"}`, `{"type":"subagent","reason":"Review","subagent":{}}`, enrichers.ActivityTask, "Review"},
		{"Agent", `{"description":"Review","prompt":"Read it"}`, `{"type":"subagent","reason":"Review","subagent":{}}`, enrichers.ActivityTask, "Review"},
		{"LS", `{"path":"/a"}`, `null`, enrichers.ActivityTool, ""},
		{"WebFetch", `{"url":"https://example.com"}`, `null`, enrichers.ActivityTool, "https://example.com"},
		{"mcp__tracker__get_issue", `{"id":7}`, `null`, enrichers.ActivityTool, ""},
		{"", `{}`, `null`, enrichers.ActivityTool, ""},
	} {
		line := lineOf(t, `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"`+tc.name+`","input":`+tc.input+`}]}}`)
		a := claudecode.Decode(0, line).Events[0].Step.Actions[0]
		if got := jsonText(t, a.Canonical); got != tc.canonical {
			t.Errorf("%s: canonical %s, want %s", tc.name, got, tc.canonical)
		}
		if a.Name != tc.name || jsonText(t, a.Arguments) != jsonText(t, lineOf(t, tc.input)) {
			t.Errorf("%s: name %q and arguments %s, want them as written", tc.name, a.Name, jsonText(t, a.Arguments))
		}
		if got := activity(t, line); got.Kind != tc.kind || got.Detail != tc.detail {
			t.Errorf("%s: the timeline has %s %q, want %s %q", tc.name, got.Kind, got.Detail, tc.kind, tc.detail)
		}
	}
}

func lineOf(t testing.TB, text string) map[string]any {
	t.Helper()
	var line map[string]any
	if err := json.Unmarshal([]byte(text), &line); err != nil {
		t.Fatal(err)
	}
	return line
}

// TestErrorFlagOfEachLine: a failed hook, else an error of the model's
// provider, else a failed or refused call, else a text part that looks like an
// error in a message that was no plain string.
func TestErrorFlagOfEachLine(t *testing.T) {
	want := map[string]string{}
	for errorType, names := range map[string]string{
		"hook_error": "attachment-hook-error",
		"api_error": `api-error-nested api-error-flat api-error-string api-error-content-only api-error-empty-message
			api-error-status api-error-status_code api-error-nested-statusCode api-error-nested-status_code`,
		"tool_failure": `result-bash-exit-1 result-without-call not-refused-blocked-inside copy-user-blocks
			result-check-exit-code-in-text result-check-without-exit-code result-two-blocks-second-failed
			result-bash-failed-with-structure result-exit-code-without-structure unknown-type-with-message`,
		"error_text": `synthetic-api-error assistant-error-text reply-two-texts-second-an-error reply-error-word-enoent
			reply-error-word-eacces reply-error-word-exception summary-as-blocks`,
	} {
		for name := range strings.FieldsSeq(names) {
			want[name] = errorType
		}
	}
	for name := range refusedLines {
		want[name] = "tool_failure"
	}
	for _, l := range fixture(t) {
		if _, ok := l.line.(map[string]any); !ok {
			continue
		}
		got := enriched(enrichers.ErrorFlag)(t, stored(l.seq, l.line)).(enrichers.ErrorFlagResult)
		var errorType string
		if got.ErrorType != nil {
			errorType = *got.ErrorType
		}
		if errorType != want[l.name] || got.Rejection != refusedLines[l.name] {
			t.Errorf("%s: %q %q, want %q %q", l.name, errorType, got.Rejection, want[l.name], refusedLines[l.name])
		}
		delete(want, l.name)
	}
	if len(want) > 0 {
		t.Errorf("the fixture has no such lines: %v", want)
	}
}

func TestRefusals(t *testing.T) {
	for text, want := range map[string]string{
		"": "", "fine": "", "it was Blocked: no": "", "the user doesn't want to proceed": "",
		"Blocked: no":                                    enrichers.RejectionOther,
		"  Blocked: no":                                  enrichers.RejectionOther,
		"InputValidationError: x":                        enrichers.RejectionInputValidation,
		"Permission for this action was denied":          enrichers.RejectionPermissionDenied,
		"Refusing to write through symlink /a":           enrichers.RejectionSymlink,
		"The user doesn't want to proceed":               enrichers.RejectionUserDeclined,
		"Tool use was rejected":                          enrichers.RejectionUserDeclined,
		"This operation was blocked by a hook":           enrichers.RejectionBlockedByHook,
		"Tool use was rejected, InputValidationError: x": enrichers.RejectionInputValidation,
		"Blocked: Tool use was rejected":                 enrichers.RejectionUserDeclined,
	} {
		line := map[string]any{"type": "user", "message": map[string]any{"role": "user",
			"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_1", "content": text}}}}
		got := claudecode.Decode(0, line).Events[0].Action.Approval
		if (got != nil) != (want != "") || got != nil && got.Reason != want {
			t.Errorf("%q: approval %+v, want the reason %q", text, got, want)
		}
		if got != nil && (got.Authority == record.AuthorityUser) != (want == enrichers.RejectionUserDeclined) {
			t.Errorf("%q: refused by %s", text, got.Authority)
		}
	}
}
