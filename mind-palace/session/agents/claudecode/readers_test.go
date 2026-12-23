package claudecode_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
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

// The readers still read Claude Code's line. These tests show that they can
// read the record instead: a line built from nothing but the record gives
// each of them the same result as the line itself.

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
	"line text":          func(_ testing.TB, d session.Doc) any { return session.LineText(d) },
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

// TestFactsOfALine compares the facts the later stories read straight from
// the record with what the readers find in the line.
func TestFactsOfALine(t *testing.T) {
	for _, l := range fixture(t) {
		line, ok := l.line.(map[string]any)
		if !ok {
			continue
		}
		r := agentline.Decode("", l.seq, line)

		if a := activity(t, line); a.Kind == enrichers.ActivityOther && len(stored(0, line).Content()) == 0 && a.Label != r.Native {
			t.Errorf("%s: native is %q, activity-kind prints %q", l.name, r.Native, a.Label)
		}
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
				reason, refused := enrichers.Rejection(a.OutputText())
				if refused != (a.Approval != nil) || refused && (a.Approval.Decision != record.DecisionRejected || a.Approval.Reason != reason) {
					t.Errorf("%s: approval %+v, want the reason %q", l.name, a.Approval, reason)
				}
				if structured != nil {
					compareDetail(t, l.name, a, enriched(enrichers.ToolResultDetailEnricher)(t, stored(0, line)).(enrichers.ToolResultDetail))
					structured = nil
				}
			}
			if x := e.Extension; x != nil && x.Text != "" {
				texts = append(texts, x.Text)
			}
		}
		if noCalls(r) {
			if got, want := strings.Join(texts, "\n"), session.LineText(stored(0, line)); got != want {
				t.Errorf("%s: text %q, want %q", l.name, got, want)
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

func compareDetail(t *testing.T, name string, a *record.Action, want enrichers.ToolResultDetail) {
	t.Helper()
	facts, c := a.Extensions.Facts(), a.Canonical
	if facts.ResultKind != want.Tool || a.NativeID() != want.ToolUseID {
		t.Errorf("%s: a %s result of %q, want %s of %q", name, facts.ResultKind, a.NativeID(), want.Tool, want.ToolUseID)
	}
	if c == nil {
		return
	}
	if w := c.FileWrite; w != nil {
		got := []any{w.Path, w.LinesAdded, w.LinesDeleted}
		if fmt.Sprint(got) != fmt.Sprint([]any{want.FilePath, want.LinesAdded, want.LinesRemoved}) {
			t.Errorf("%s: path and line counts %v, want %+v", name, got, want)
		}
		if parsed, _ := structpatch.Parse(patchOf(t, w.Diff)); jsonText(t, parsed.Hunks) != jsonText(t, append([]structpatch.Hunk(nil), want.Hunks...)) {
			t.Errorf("%s: hunks %v, want %v", name, parsed.Hunks, want.Hunks)
		}
	}
	// The code in the text of a failed command is no part of the detail.
	if s := c.ShellCommand; s != nil && facts.ResultKind == record.ResultBash && jsonText(t, s.ExitCode) != jsonText(t, want.ExitCode) {
		t.Errorf("%s: exit code %v, want %v", name, jsonText(t, s.ExitCode), jsonText(t, want.ExitCode))
	}
	if r := c.FileRead; r != nil && (r.Path != want.FilePath || r.LineStart != want.StartLine) {
		t.Errorf("%s: read %+v, want %+v", name, r, want)
	}
}

// TestToolNames has a call for each name of the design's table and for the
// names it lists as having no kind.
func TestToolNames(t *testing.T) {
	for _, tc := range []struct{ name, input, canonical string }{
		{"Bash", `{"command":"go test ./...","cwd":"/elsewhere"}`, `{"type":"shell_command","shell_command":{"command":"go test ./..."}}`},
		{"Write", `{"file_path":"/a/b.go","content":"package b"}`, `{"type":"file_write","file_write":{"path":"/a/b.go"}}`},
		{"Edit", `{"file_path":"/a/b.go","old_string":"x","new_string":"y"}`, `{"type":"file_write","file_write":{"path":"/a/b.go","operation":"edit"}}`},
		{"MultiEdit", `{"file_path":"/a/b.go","edits":[]}`, `{"type":"file_write","file_write":{"path":"/a/b.go","operation":"edit"}}`},
		{"NotebookEdit", `{"notebook_path":"/a/b.ipynb"}`, `{"type":"file_write","file_write":{"path":"/a/b.ipynb","operation":"edit"}}`},
		{"Read", `{"file_path":"/a/b.go","offset":5}`, `{"type":"file_read","file_read":{"path":"/a/b.go"}}`},
		{"Grep", `{"pattern":"total","path":"/a"}`, `{"type":"file_search","file_search":{"query":"total","directory":"/a"}}`},
		{"Glob", `{"pattern":"**/*.go","path":"/a"}`, `{"type":"file_list","file_list":{"directory":"/a","glob_pattern":"**/*.go"}}`},
		{"Task", `{"description":"Review","prompt":"Read it"}`, `{"type":"subagent","reason":"Review","subagent":{}}`},
		{"Agent", `{"description":"Review","prompt":"Read it"}`, `{"type":"subagent","reason":"Review","subagent":{}}`},
		{"LS", `{"path":"/a"}`, `null`},
		{"WebFetch", `{"url":"https://example.com"}`, `null`},
		{"mcp__tracker__get_issue", `{"id":7}`, `null`},
		{"", `{}`, `null`},
	} {
		line := lineOf(t, `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"`+tc.name+`","input":`+tc.input+`}]}}`)
		a := claudecode.Decode(0, line).Events[0].Step.Actions[0]
		if got := jsonText(t, a.Canonical); got != tc.canonical {
			t.Errorf("%s: canonical %s, want %s", tc.name, got, tc.canonical)
		}
		if a.Name != tc.name || jsonText(t, a.Arguments) != jsonText(t, lineOf(t, tc.input)) {
			t.Errorf("%s: name %q and arguments %s, want them as written", tc.name, a.Name, jsonText(t, a.Arguments))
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

// TestActivityOfACanonicalCall shows that the kind and the detail of a call
// need no tool name: the canonical action says them.
func TestActivityOfACanonicalCall(t *testing.T) {
	seen := map[string]bool{}
	for _, l := range fixture(t) {
		for _, e := range agentline.Decode("", l.seq, l.line).Events {
			if e.Step == nil {
				continue
			}
			for _, a := range e.Step.Actions {
				c := a.Canonical
				if c == nil {
					continue
				}
				seen[c.Type] = true
				var name string
				input := map[string]any{}
				switch c.Type {
				case record.KindShellCommand:
					name, input["command"] = "Bash", c.ShellCommand.Command
				case record.KindFileWrite:
					name, input["file_path"] = "Edit", c.FileWrite.Path
				case record.KindFileRead:
					name, input["file_path"] = "Read", c.FileRead.Path
				case record.KindFileSearch:
					name, input["pattern"], input["path"] = "Grep", c.FileSearch.Query, c.FileSearch.Directory
				case record.KindFileList:
					name, input["pattern"], input["path"] = "Glob", c.FileList.GlobPattern, c.FileList.Directory
				case record.KindSubagent:
					name, input["description"], input["prompt"] = "Task", c.Reason, a.Arguments["prompt"]
				}
				call := func(name string, input map[string]any) enrichers.ActivityKindResult {
					return activity(t, map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant",
						"content": []any{map[string]any{"type": "tool_use", "name": name, "input": input}}}})
				}
				want, got := call(a.Name, a.Arguments), call(name, input)
				if got.Kind != want.Kind || got.Detail != want.Detail {
					t.Errorf("%s: %s %q from the canonical action, want %s %q", l.name, got.Kind, got.Detail, want.Kind, want.Detail)
				}
			}
		}
	}
	if len(seen) != 6 {
		t.Errorf("the fixture has calls of the kinds %v only", seen)
	}
}

// TestErrorFlagOfARecord reads the error flag from the record by the rule of
// the design: a refused or failed result, else a text part that looks like an
// error in a message that was no plain string.
func TestErrorFlagOfARecord(t *testing.T) {
	flag := enriched(enrichers.ErrorFlag)
	looksLikeAnError := func(text string) bool {
		line := map[string]any{"message": map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}}
		return flag(t, stored(0, line)).(enrichers.ErrorFlagResult).IsError
	}
	ofRecord := func(r record.Record) string {
		switch r.Native {
		case "attachment:hook_error":
			return "hook_error"
		case "system:api_error":
			return "api_error"
		}
		for _, e := range r.Events {
			if a := e.Action; a != nil && a.Output != nil && (a.Approval != nil || a.Errored) {
				return "tool_failure"
			}
		}
		for _, e := range r.Events {
			if e.Step == nil || e.Step.Extensions.Facts().StringContent {
				continue
			}
			for _, p := range e.Step.Content {
				if p.Text != nil && looksLikeAnError(*p.Text) {
					return "error_text"
				}
			}
		}
		return ""
	}
	seen := map[string]bool{}
	for _, l := range fixture(t) {
		if _, ok := l.line.(map[string]any); !ok {
			continue
		}
		var want string
		if f := flag(t, stored(l.seq, l.line)).(enrichers.ErrorFlagResult); f.ErrorType != nil {
			want = *f.ErrorType
		}
		seen[want] = true
		if got := ofRecord(agentline.Decode("", l.seq, l.line)); got != want {
			t.Errorf("%s: %q from the record, want %q", l.name, got, want)
		}
	}
	if len(seen) != 5 {
		t.Errorf("the fixture has the errors %v only", seen)
	}
}

// TestRefusals keeps the adapter's list of refusals like the error-flag
// enricher's.
func TestRefusals(t *testing.T) {
	texts := []string{
		"", "fine", "Blocked: no", "  Blocked: no", "it was Blocked: no",
		"InputValidationError: x", "Permission for this action was denied", "Refusing to write through symlink /a",
		"The user doesn't want to proceed", "Tool use was rejected", "This operation was blocked by a hook",
		"the user doesn't want to proceed", "Tool use was rejected, InputValidationError: x", "Blocked: Tool use was rejected",
	}
	for _, text := range texts {
		line := map[string]any{"type": "user", "message": map[string]any{"role": "user",
			"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_1", "content": text}}}}
		want, refused := enrichers.Rejection(text)
		got := claudecode.Decode(0, line).Events[0].Action.Approval
		if (got != nil) != refused || refused && got.Reason != want {
			t.Errorf("%q: approval %+v, want the reason %q", text, got, want)
		}
		if refused && (got.Authority == record.AuthorityUser) != (want == enrichers.RejectionUserDeclined) {
			t.Errorf("%q: refused by %s", text, got.Authority)
		}
	}
}
