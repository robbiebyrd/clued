package transcriptgolden

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
	"github.com/robbiebyrd/clued/mind-palace/session/digest"
	"github.com/robbiebyrd/clued/mind-palace/session/enrich"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/modeltrack"
	"github.com/robbiebyrd/clued/mind-palace/session/otel"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/render"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionevents"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
	"github.com/robbiebyrd/clued/mind-palace/session/sidecar"
	"github.com/robbiebyrd/clued/mind-palace/session/summary"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// codexSession is a recorded Codex session: the files of its main thread, in
// their order, and those of its subagents. Each is a pattern below the
// folder of the recordings, or of testdata/rollouts.
type codexSession struct {
	name      string
	files     []string
	subagents []string
	// search are the queries its golden shows the hits of.
	search []string
}

var codexSessions = []codexSession{
	{name: "a-plain", files: []string{"a-plain/*"}, search: []string{"pong"}},
	{name: "b-shell", files: []string{"b-shell/*"}, search: []string{"notes.txt", "gamma"}},
	{name: "c-apply-patch", files: []string{"c-apply-patch/*"}, search: []string{"calc.py", "hello"}},
	{name: "d-subagent", files: []string{"d-subagent/*-01a29e9a-2fda-*"}, subagents: []string{"d-subagent/*-01a29e9a-399d-*"}, search: []string{"count_lines", "FINAL_ANSWER"}},
	{name: "e-compact", files: []string{"e-compact/*"}, search: []string{"compact"}},
	{name: "f-resume", files: []string{"f-resume/*"}, search: []string{"again"}},
	{name: "g-fork", files: []string{"g-fork/*-01a29e9a-ac38-*"}, search: []string{"forked"}},
	{name: "h-interrupt", files: []string{"h-interrupt/*"}, search: []string{"sleep"}},
	{name: "i-env-mcp", files: []string{"i-env-mcp/*"}, search: []string{"approval"}},
	{name: "j-reasoning", files: []string{"j-reasoning/*"}, search: []string{"Burnside"}},
	{name: "k-image", files: []string{"k-image/*"}, search: []string{"pebble.png"}},
	{name: "l-api-error-model", files: []string{"l-api-error/*-01a2a344-*"}, search: []string{"no-such-model"}},
	{name: "l-api-error-network", files: []string{"l-api-error/*-01a2a347-*"}, search: []string{"connection"}},
	{name: "m-running", files: []string{"m-running/*"}, search: []string{"slow.sh"}},
	{name: "n-mcp", files: []string{"n-mcp/*"}, search: []string{"abacus", "iVBORw0KGgo"}},
	{name: "o-refused", files: []string{"o-refused/*"}, search: []string{"colours.txt"}},
	{name: "p-policy-direct", files: []string{"p-policy/*-01a2a348-*"}, search: []string{"rejected"}},
	{name: "p-policy-script", files: []string{"p-policy/*-01a2a347-*"}, search: []string{"rejected"}},
	{name: "q-direct", files: []string{"q-direct/*"}, search: []string{"missing.txt"}},
	{name: "r-web-search-hosted", files: []string{"r-web-search/*-01a2a348-9d7c-*"}, search: []string{"example.com"}},
	{name: "r-web-search-script", files: []string{"r-web-search/*-01a2a348-f985-*"}, search: []string{"example.com"}},
	{name: "s-revert", files: []string{"s-revert/*-a58e67e735c2.jsonl", "s-revert/*_*"}, search: []string{"two"}},
	{name: "t-legacy-direct", files: []string{"t-legacy/*-01a2a34c-*"}, search: []string{"abacus"}},
	{name: "t-legacy-script", files: []string{"t-legacy/*-01a2a34b-*"}, search: []string{"abacus"}},
	{name: "u-declined-direct", files: []string{"u-declined/*-01a2a34e-10bc-*"}, search: []string{"rejected"}},
	{name: "u-declined-script", files: []string{"u-declined/*-01a2a34e-4723-*"}, search: []string{"rejected"}},
	{name: "checks", files: []string{"checks/*"}, search: []string{"TestScale"}},
	{name: "v-script-tools", files: []string{"v-script-tools/*"}, search: []string{"slow.sh"}},
}

// codexStoredAt stands for the created_at of what is stored: after the last
// recording. codexNow is the clock of the query service.
var (
	codexStoredAt = time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC)
	codexNow      = codexStoredAt.Add(time.Minute)
)

func codexRollouts() string {
	return filepath.Join("..", "agents", "codex", "testdata", "rollouts")
}

// rolloutFile is the one file the pattern names.
func rolloutFile(t testing.TB, pattern string) string {
	t.Helper()
	for _, dir := range []string{codexRollouts(), filepath.Join("testdata", "rollouts")} {
		found, err := filepath.Glob(filepath.Join(dir, filepath.FromSlash(pattern)))
		if err != nil {
			t.Fatal(err)
		}
		if len(found) == 1 {
			return found[0]
		} else if len(found) > 1 {
			t.Fatalf("%s names %d files, want one", pattern, len(found))
		}
	}
	t.Fatalf("%s names no file", pattern)
	return ""
}

// threadIDs are what the first line of a rollout says: the thread the file
// is of, and the session it belongs to.
func threadIDs(t testing.TB, file string) (thread, root string) {
	t.Helper()
	meta := value.Object(value.Object(tail.DecodeLine(rows(t, file)[0]))["payload"])
	return value.Str(meta, "id"), value.Str(meta, "session_id")
}

// codexSeeded is a Codex session loaded into one store and enriched.
type codexSeeded struct {
	codexSession
	id    string
	store session.Store
	svc   *query.Service
	lines []session.TranscriptLine
	docs  []session.Doc // the stored lines
	calls map[string]string
}

// seedCodex stores the session as design 0041-he5 says capture does: each
// line as Codex wrote it, a file placed by its first line, a thread's second
// file after the end of its first. Then it runs every enricher.
func seedCodex(t testing.TB, inner session.Store, cs codexSession) *codexSeeded {
	t.Helper()
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s := &codexSeeded{codexSession: cs, calls: map[string]string{},
		store: agentstore.Wrap(linestore.Wrap(&fixedStore{Store: inner, at: codexStoredAt}), adapters.Default())}
	s.svc = &query.Service{Store: s.store, AccountID: accountID, Now: func() time.Time { return codexNow }}
	var folder, branch, transcript string
	for _, pattern := range cs.files {
		file := rolloutFile(t, pattern)
		thread, root := threadIDs(t, file)
		if thread != root || s.id != "" && s.id != thread {
			t.Fatalf("%s is of the thread %s in the session %s", file, thread, root)
		}
		s.id, transcript = thread, filepath.Base(file)
		for _, text := range rows(t, file) {
			s.lines = append(s.lines, session.TranscriptLine{SessionID: s.id, Seq: len(s.lines), AccountID: accountID,
				Agent: session.AgentCodex, Line: tail.DecodeLine(text)})
		}
	}
	for _, e := range agentline.Decode(session.AgentCodex, 0, s.lines[0].Line).Events {
		folder, branch = e.Trajectory.Environments[0].Cwd, e.Trajectory.Environments[0].VCS.Branch
	}
	first, last := session.TranscriptSpan(s.lines)
	must(s.store.UpsertSession(ctx, session.Session{SessionID: s.id, AccountID: accountID, Agent: session.AgentCodex, Cwd: folder, ProjectPath: folder,
		GitBranch: branch, TranscriptPath: "/home/user/.codex/sessions/" + transcript, LastSeen: first}))
	must(s.store.TouchSession(ctx, accountID, s.id, last))
	must(s.store.UpsertTranscriptLines(ctx, s.lines))
	_, err := modeltrack.Lines(ctx, s.store, accountID, s.lines, "")
	must(err)
	must((&sidecar.Tracker{}).Lines(ctx, s.store, accountID, s.id, s.lines))
	for _, pattern := range cs.subagents {
		file := rolloutFile(t, pattern)
		thread, root := threadIDs(t, file)
		if root != s.id || thread == root {
			t.Fatalf("%s is of the thread %s in the session %s", file, thread, root)
		}
		var batch []session.SubagentLine
		for i, text := range rows(t, file) {
			batch = append(batch, session.SubagentLine{SessionID: s.id, SubagentID: thread, Seq: i, AccountID: accountID,
				Agent: session.AgentCodex, Line: tail.DecodeLine(text)})
		}
		must(s.store.UpsertSubagentLines(ctx, batch))
	}

	active := transcriptEnrichers()
	for i := range active {
		active[i].BatchLimit = 10 * len(s.lines) // one pass reads every line
	}
	must(enrich.Pass(ctx, s.store, active, discard))
	s.docs, err = s.store.TranscriptLines(ctx, session.LineQuery{AccountID: accountID, SessionID: s.id, Limit: everything})
	must(err)
	if len(s.docs) != len(s.lines) {
		t.Fatalf("%d lines are stored, want %d", len(s.docs), len(s.lines))
	}
	return s
}

// call is the id of a call as a golden shows it: a number, in the order of
// the calls.
func (s *codexSeeded) call(id string) string {
	if id == "" {
		return ""
	}
	if s.calls[id] == "" {
		s.calls[id] = fmt.Sprintf("call %d", len(s.calls)+1)
	}
	return s.calls[id]
}

// codexReaders are the readers of a stored session, in the order of a
// golden's sections.
var codexReaders = []struct {
	name string
	read func(*testing.T, *codexSeeded) string
}{
	{"session", codexRecord},
	{"lines and what the enrichers stored", codexLines},
	{"timeline", codexTimeline},
	{"turns, usage and budget", codexUsage},
	{"errors", codexErrors},
	{"checks", codexChecks},
	{"search", codexSearch},
	{"store queries", codexStoreQueries},
	{"event excerpts", codexExcerpts},
	{"memory note", codexNote},
	{"digest", codexDigest},
	{"trace", codexTrace},
	{"page", codexPage},
	{"subagents", codexSubagents},
}

// TestCodexReaders runs each recorded session through every reader, on each
// store, which must give the same.
func TestCodexReaders(t *testing.T) {
	for _, cs := range codexSessions {
		t.Run(cs.name, func(t *testing.T) {
			sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
				store := filepath.Base(t.Name())
				s := seedCodex(t, st, cs)
				var b strings.Builder
				for _, r := range codexReaders {
					if text := strings.TrimRight(r.read(t, s), "\n"); text != "" {
						fmt.Fprintf(&b, "=== %s ===\n%s\n\n", r.name, text)
					}
				}
				checkGoldenIn(t, codexGoldens, store, cs.name+".txt", b.String())
				checkConversation(t, s)
			})
		})
	}
}

// checkConversation holds for every session, whatever its golden says: the
// page has what the person and the model said, each once and in order, by what
// Codex itself tells its user interface; and only a call or the end of a turn
// is an error, never a text such as the instructions.
func checkConversation(t *testing.T, s *codexSeeded) {
	t.Helper()
	var said []string
	for _, l := range s.lines {
		p := value.Object(value.Object(l.Line)["payload"])
		item := value.Object(p["item"])
		switch typ := cmp.Or(value.Str(item, "type"), value.Str(p, "type")); {
		case typ == "UserMessage" || typ == "AgentMessage":
			var texts []string
			for _, part := range value.List(item["content"]) {
				if text := value.Str(value.Object(part), "text"); text != "" {
					texts = append(texts, text)
				}
			}
			said = append(said, map[string]string{"UserMessage": "user", "AgentMessage": "assistant"}[typ]+": "+strings.Join(texts, "\n"))
		case (typ == "user_message" || typ == "agent_message") && value.Str(p, "message") != "":
			said = append(said, map[string]string{"user_message": "user", "agent_message": "assistant"}[typ]+": "+value.Str(p, "message"))
		}
	}
	var shown []string
	for _, turn := range render.Build(render.Input{Session: session.Doc{}, Lines: s.docs}).Turns {
		for _, e := range turn.Entries {
			if e.Kind == render.Text {
				shown = append(shown, turn.Role+": "+e.Body)
			}
		}
	}
	if len(said) > 0 && !slices.Equal(shown, said) {
		t.Errorf("the page has the texts\n%q, Codex showed\n%q", shown, said)
	}
	for _, d := range s.docs {
		if failed, _ := d.Map("enrichments").Map("error-flag")["is_error"].(bool); failed && agentline.OfDoc(d).Native == "response_item:message" {
			t.Errorf("line %d, a message, is flagged as an error", number(d["seq"]))
		}
	}
}

var codexGoldens = filepath.Join("testdata", "codex")

// TestCodexSessionsAreAllRead: a new recording needs a row. The parent's
// copy beside the fork is the rollout of b-shell once more.
func TestCodexSessionsAreAllRead(t *testing.T) {
	read := map[string]bool{}
	for _, cs := range codexSessions {
		for _, pattern := range slices.Concat(cs.files, cs.subagents) {
			read[rolloutFile(t, pattern)] = true
		}
	}
	files, err := filepath.Glob(filepath.Join(codexRollouts(), "*", "*.jsonl"))
	check(t, err)
	for _, file := range files {
		if !read[file] && !slices.Equal(rows(t, file), rows(t, rolloutFile(t, "b-shell/*"))) {
			t.Errorf("no session reads %s", file)
		}
	}
	goldens, err := os.ReadDir(codexGoldens)
	check(t, err)
	for _, g := range goldens {
		name := strings.TrimSuffix(g.Name(), ".txt")
		if !slices.ContainsFunc(codexSessions, func(cs codexSession) bool { return cs.name == name }) {
			t.Errorf("no test writes %s", g.Name())
		}
	}
}

func codexRecord(t *testing.T, s *codexSeeded) string {
	d, err := s.store.GetSession(t.Context(), accountID, s.id)
	check(t, err)
	out := fields(d, "_id", "account_id")
	full, err := s.store.FullSession(t.Context(), accountID, s.id)
	check(t, err)
	for _, ev := range full.Docs("hook_events") {
		if ev["hook_event_name"] == session.ModelChangedEventName {
			out += fmt.Sprintf("%s: line %v, from %v to %v at %s\n", session.ModelChangedEventName, ev["seq"], ev["from"], ev["to"], show(ev["at"]))
		}
	}
	return out
}

// codexLines are the lines by number and type, each with what the enrichers
// stored but what says nothing: that a line is of no kind, has no error or
// no text, or the same model as before.
func codexLines(t *testing.T, s *codexSeeded) string {
	var b strings.Builder
	model := show(map[string]any{"model": "", "source": "unknown"})
	for _, d := range s.docs {
		native := agentline.OfDoc(d).Native
		fmt.Fprintf(&b, "%d %s\n", number(d["seq"]), native)
		stored := d.Map("enrichments")
		for _, name := range sortedKeys(stored) {
			result := stored[name]
			if m, ok := asMap(result); ok {
				if id, _ := m["tool_use_id"].(string); id != "" {
					m["tool_use_id"] = s.call(id)
				}
			}
			text := show(result)
			switch {
			case strings.HasSuffix(name, "_skipped"), text == `""`, text == `{"intent":null}`,
				name == "error-flag" && text == `{"error_type":null,"is_error":false}`,
				name == "activity-kind" && text == show(map[string]any{"kind": "other", "label": native, "detail": "", "tool_name": "", "tool_use_id": ""}):
				continue
			case name == "model":
				if text = strings.Replace(text, `"carried"`, `"line"`, 1); text == model {
					continue
				}
				model = text
			case name == "privacy-redact":
				raw, _ := asMap(result)
				line, _ := raw["redacted_line"].(string)
				if same(jsonLines(t, line)[0], d["line"]) {
					continue
				}
				text = "(masked)"
			}
			fmt.Fprintf(&b, "    %s: %s\n", name, text)
		}
	}
	return b.String()
}

func asMap(v any) (map[string]any, bool) {
	switch m := v.(type) {
	case map[string]any:
		return m, true
	case session.Doc:
		return m, true
	}
	return nil, false
}

func codexTimeline(t *testing.T, s *codexSeeded) string {
	args := query.ActivitiesArgs{SessionID: s.id, IncludeRejected: true, Limit: everything}
	all, err := s.svc.Activities(t.Context(), args)
	check(t, err)
	args.IncludeRejected = false
	kept, err := s.svc.Activities(t.Context(), args)
	check(t, err)
	shown := map[int]bool{}
	for _, a := range kept {
		shown[a.Seq] = true
	}
	var b strings.Builder
	for _, a := range slices.Backward(all) {
		if a.Kind == "other" && a.Detail == "" {
			continue
		}
		fmt.Fprintf(&b, "%d %s", a.Seq, a.Kind)
		if a.Label != a.Kind {
			b.WriteString(" " + a.Label)
		}
		if a.Author != "" {
			b.WriteString(" of " + a.Author)
		}
		fmt.Fprintf(&b, ": %s", short(a.Detail))
		for _, mark := range []struct {
			text string
			on   bool
		}{
			{fmt.Sprintf("×%d", a.Count), a.Count > 1}, {"with " + strings.Join(a.Blocks, ", "), len(a.Blocks) > 0},
			{s.call(a.ToolUseID), a.ToolUseID != ""}, {"error", a.IsError}, {"stopped", a.Stopped()}, {"left out unless rejected calls are included", !shown[a.Seq]},
		} {
			if mark.on {
				b.WriteString(" [" + mark.text + "]")
			}
		}
		if a.Result != nil {
			delete(a.Result, "tool_use_id")
			b.WriteString(" " + show(a.Result))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func codexUsage(t *testing.T, s *codexSeeded) string {
	var b strings.Builder
	c, err := s.svc.SessionContext(t.Context(), s.id)
	check(t, err)
	fmt.Fprintf(&b, "turns: %s\n", show(asDoc(t, map[string]any{"turns": c.Turns})["turns"]))
	for _, by := range []string{session.UsageByModel, session.UsageByDay} {
		report, err := s.svc.Usage(t.Context(), query.UsageArgs{SessionID: s.id, GroupBy: by})
		check(t, err)
		fmt.Fprintf(&b, "usage by %s, without a price: %s\n", by, cmp.Or(strings.Join(report.UnpricedModels, ", "), "none"))
		for _, g := range report.Groups {
			g.Models = nil
			fmt.Fprintf(&b, "    %s\n", show(asDoc(t, g)))
		}
	}
	report, err := s.svc.Budget(t.Context(), query.BudgetArgs{SessionID: s.id, DayStart: s.day(t).From})
	check(t, err)
	for _, line := range strings.Split(strings.TrimSpace(fields(asDoc(t, report))), "\n") {
		if !strings.HasSuffix(line, `: "0001-01-01T00:00:00Z"`) {
			b.WriteString("budget " + line + "\n")
		}
	}
	return b.String()
}

// day is the day the session began.
func (s *codexSeeded) day(t *testing.T) digest.Period {
	first, _ := session.TranscriptSpan(s.lines)
	day, err := digest.Day(first.UTC().Format(time.DateOnly))
	check(t, err)
	return day
}

func codexErrors(t *testing.T, s *codexSeeded) string {
	hits, err := s.svc.FindErrors(t.Context(), query.FindErrorsArgs{SessionID: s.id, Limit: everything})
	check(t, err)
	var b strings.Builder
	for _, h := range slices.Backward(hits) {
		fmt.Fprintf(&b, "%d %s: %s\n", h.Seq, h.Type, short(h.Text))
	}
	return b.String()
}

func codexChecks(t *testing.T, s *codexSeeded) string {
	d, err := s.store.GetSession(t.Context(), accountID, s.id)
	check(t, err)
	folder, _ := d.String("cwd")
	v, err := s.svc.Verification(t.Context(), query.VerificationArgs{Dirs: []string{folder}})
	check(t, err)
	var b strings.Builder
	for _, r := range v.Runs {
		exit := "no exit code"
		if r.ExitCode != nil {
			exit = fmt.Sprintf("exit %d", *r.ExitCode)
		}
		fmt.Fprintf(&b, "%s: %s, %s, in the folder %q, %s\n", r.Command, r.Status, exit, r.Cd, s.call(r.ToolUseID))
	}
	for _, e := range v.Edits {
		fmt.Fprintf(&b, "edited since: %s\n", e.File)
	}
	return b.String()
}

func codexSearch(t *testing.T, s *codexSeeded) string {
	var b strings.Builder
	for _, q := range s.search {
		hits, err := s.svc.SearchTranscripts(t.Context(), query.SearchTranscriptsArgs{Query: q, SessionID: s.id, Limit: everything})
		check(t, err)
		slices.SortFunc(hits, func(a, b query.TranscriptHit) int { return cmp.Compare(a.Seq, b.Seq) })
		fmt.Fprintf(&b, "%s\n", q)
		for _, h := range hits {
			fmt.Fprintf(&b, "    %d: %s\n", h.Seq, short(h.Snippet))
		}
	}
	return b.String()
}

func codexStoreQueries(t *testing.T, s *codexSeeded) string {
	var b strings.Builder
	last := ""
	for seq := 0; seq <= len(s.lines); seq++ {
		model, err := s.store.LastModelBefore(t.Context(), accountID, s.id, seq, time.Time{})
		check(t, err)
		if model != last {
			fmt.Fprintf(&b, "last model before line %d: %q\n", seq, model)
			last = model
		}
	}
	q := session.CountQuery{AccountID: accountID, Since: s.day(t).From, Until: codexNow}
	activity, err := s.store.ActivityCounts(t.Context(), q)
	check(t, err)
	failed, err := s.store.ErrorCounts(t.Context(), q)
	check(t, err)
	for _, part := range []struct {
		name   string
		counts []session.HourCount
	}{{"activities", activity}, {"errors", failed}} {
		counts := map[string]int64{}
		for _, c := range part.counts {
			counts[c.Kind] += c.Count
		}
		var out []string
		for _, k := range sortedKeys(counts) {
			out = append(out, fmt.Sprintf("%s %d", k, counts[k]))
		}
		fmt.Fprintf(&b, "%s: %s\n", part.name, cmp.Or(strings.Join(out, ", "), "none"))
	}
	docs, err := s.store.Activities(t.Context(), session.ActivityQuery{AccountID: accountID, SessionIDs: []string{s.id}, Limit: everything})
	check(t, err)
	folders := map[string]int{}
	for _, d := range docs {
		cwd, _ := d.Map("agent_line").String("cwd")
		folders[cmp.Or(cwd, "(none)")]++
	}
	fmt.Fprintf(&b, "folders of the lines: %s\n", show(asDoc(t, folders)))
	return b.String()
}

// codexExcerpts are the texts of the lines as a subscriber to the live events
// gets them, but of those that have none.
func codexExcerpts(t *testing.T, s *codexSeeded) string {
	pub := &published{}
	st := sessionevents.Wrap(memsession.New(), pub, sessionevents.Options{
		Now:       func() time.Time { return codexNow },
		AfterFunc: func(time.Duration, func()) func() bool { return func() bool { return true } },
		Logger:    discard,
	})
	check(t, st.UpsertSession(t.Context(), session.Session{SessionID: s.id, AccountID: accountID, Agent: session.AgentCodex}))
	for _, l := range s.lines { // a call for each, or an event would leave out what is over its size
		check(t, st.UpsertTranscriptLines(t.Context(), []session.TranscriptLine{l}))
	}
	check(t, st.Close(t.Context())) // sends what waits
	var b strings.Builder
	n := 0
	for _, e := range pub.events {
		for _, l := range excerptsOf(t, e) {
			n++
			if text, _ := l.String("excerpt"); text != "" {
				fmt.Fprintf(&b, "%d %s: %s\n", number(l["seq"]), l["type"], show(text))
			}
		}
	}
	if n != len(s.lines) {
		t.Errorf("the events have %d lines, want %d", n, len(s.lines))
	}
	return b.String()
}

func excerptsOf(t *testing.T, e events.CloudEvent) []session.Doc {
	if !strings.HasSuffix(e.Type, "transcript.lines_appended") {
		return nil
	}
	var data session.Doc
	check(t, json.Unmarshal(e.Data, &data))
	return data.Docs("lines")
}

func codexNote(t *testing.T, s *codexSeeded) string {
	acts, err := s.svc.Activities(t.Context(), query.ActivitiesArgs{SessionID: s.id, Limit: everything})
	check(t, err)
	note, _, err := summary.ExtractEngine{}.Run(context.Background(), summary.Material(s.id, acts), "")
	check(t, err)
	return note
}

func codexDigest(t *testing.T, s *codexSeeded) string {
	r, err := digest.Build(t.Context(), s.svc, s.day(t), digest.Options{})
	check(t, err)
	return r.Markdown()
}

func codexTrace(t *testing.T, s *codexSeeded) string {
	full, err := s.store.FullSession(t.Context(), accountID, s.id)
	check(t, err)
	var b strings.Builder
	for _, span := range otel.Build(accountID, full).Spans {
		fmt.Fprintf(&b, "%s, %s\n", span.Name, span.End.Sub(span.Start))
		for _, k := range sortedKeys(span.Attrs) {
			fmt.Fprintf(&b, "    %s: %s\n", k, show(span.Attrs[k]))
		}
	}
	return b.String()
}

func codexPage(t *testing.T, s *codexSeeded) string {
	full, err := s.store.FullSession(t.Context(), accountID, s.id)
	check(t, err)
	return shortLines(string(render.Markdown(render.Build(render.Input{Session: full, Lines: full.Docs("transcript_lines")}))))
}

// codexSubagents are the lines of each subagent as the store returns them:
// their types, and their text as a page shows it.
func codexSubagents(t *testing.T, s *codexSeeded) string {
	full, err := s.store.FullSession(t.Context(), accountID, s.id)
	check(t, err)
	var b strings.Builder
	n := 0
	for _, pattern := range s.subagents {
		id, _ := threadIDs(t, rolloutFile(t, pattern))
		docs, err := s.store.SubagentLines(t.Context(), accountID, s.id, id)
		check(t, err)
		n += len(docs)
		fmt.Fprintf(&b, "%s: %d lines\n", id, len(docs))
		for _, d := range docs {
			if text := agentline.LineText(agentline.OfDoc(d)); text != "" {
				fmt.Fprintf(&b, "%d %s: %s\n", number(d["seq"]), agentline.OfDoc(d).Native, show(text))
			}
		}
		b.WriteString(shortLines(string(render.Markdown(render.Build(render.Input{Session: session.Doc{"session_id": id}, Lines: docs})))))
	}
	if got := len(full.Docs("subagent_lines")); got != n {
		t.Errorf("the whole session has %d lines of subagents, want %d", got, n)
	}
	return b.String()
}

// onEachStore runs the check of one session on each store.
func onEachStore(t *testing.T, name string, run func(*testing.T, *codexSeeded)) {
	t.Helper()
	i := slices.IndexFunc(codexSessions, func(cs codexSession) bool { return cs.name == name })
	t.Run(name, func(t *testing.T) {
		sessiontest.EachStore(t, func(t *testing.T, st session.Store) { run(t, seedCodex(t, st, codexSessions[i])) })
	})
}

// TestCodexAnswers names what the goldens must say, so that no -update can
// take it away.
func TestCodexAnswers(t *testing.T) {
	timeline := func(t *testing.T, s *codexSeeded, rejected bool) []query.Activity {
		acts, err := s.svc.Activities(t.Context(), query.ActivitiesArgs{SessionID: s.id, IncludeRejected: rejected, Limit: everything})
		check(t, err)
		return acts
	}
	onEachStore(t, "checks", func(t *testing.T, s *codexSeeded) {
		v, err := s.svc.Verification(t.Context(), query.VerificationArgs{Dirs: []string{"/tmp/scratch/checks"}})
		check(t, err)
		var got []string
		for _, r := range v.Runs {
			got = append(got, fmt.Sprintf("%s in %q: %s %d", r.Command, r.Cd, r.Status, *r.ExitCode))
		}
		if want := []string{`go vet ./... in "tools": passed 0`, `go test ./... in "tools": failed 1`, `go test ./... 2>&1 in "": passed 0`}; !slices.Equal(got, want) {
			t.Errorf("checks %q, want %q", got, want)
		}
	})
	onEachStore(t, "b-shell", func(t *testing.T, s *codexSeeded) {
		c, err := s.svc.SessionContext(t.Context(), s.id)
		check(t, err)
		if c.Turns == nil || c.Turns.Turns != 1 || c.Turns.TotalMs != 6084 {
			t.Errorf("turns %+v, want one of 6084 ms", c.Turns)
		}
	})
	onEachStore(t, "i-env-mcp", func(t *testing.T, s *codexSeeded) {
		refused := func(acts []query.Activity) (n int) {
			for _, a := range acts {
				if strings.HasPrefix(a.ToolName, "mcp__") {
					n++
				}
			}
			return n
		}
		if all, kept := refused(timeline(t, s, true)), refused(timeline(t, s, false)); all != 1 || kept != 0 {
			t.Errorf("the timeline has the refused MCP call %d times, and %d without what was refused; want 1 and 0", all, kept)
		}
	})
	onEachStore(t, "d-subagent", func(t *testing.T, s *codexSeeded) {
		if report := codexDigest(t, s); !strings.Contains(report, "\n    ↳ returned: ") || !strings.Contains(report, "3 lines.\n") {
			t.Errorf("the digest does not show the answer of the subagent:\n%s", report)
		}
		// The lines of the subagent are its own, not of the session's thread.
		if n, err := s.store.CountTranscriptLines(t.Context(), accountID, s.id); err != nil || n != len(s.lines) {
			t.Errorf("the thread has %d lines (%v), want %d", n, err, len(s.lines))
		}
	})
	onEachStore(t, "n-mcp", func(t *testing.T, s *codexSeeded) {
		for _, d := range s.docs {
			if text, _ := d.Map("enrichments")["search-text"].(string); strings.Contains(text, "iVBORw0KGgo") {
				t.Errorf("line %d: the search text has the base64 of a picture: %.300s", number(d["seq"]), text)
			}
		}
	})
	// The item has the whole path, the model's own call the one it wrote.
	onEachStore(t, "k-image", func(t *testing.T, s *codexSeeded) {
		for _, a := range timeline(t, s, false) {
			if a.Kind == "read" && a.Detail == "pebble.png" && a.Result["file_path"] == "/tmp/scratch/k-image/pebble.png" {
				return
			}
		}
		t.Error("the timeline does not show the picture that was read")
	})
	// The ordinals of the thread's second file begin again inside the first.
	onEachStore(t, "s-revert", func(t *testing.T, s *codexSeeded) {
		ordinals := map[int]bool{}
		again := false
		for i, d := range s.docs {
			n, _ := value.Number(d.Line()["ordinal"])
			again = again || ordinals[n]
			ordinals[n] = true
			if number(d["seq"]) != i {
				t.Errorf("line %d has the number %d", i, number(d["seq"]))
			}
		}
		if !again {
			t.Error("no ordinal is there twice, so this session shows nothing")
		}
		var said []string
		for _, a := range slices.Backward(timeline(t, s, false)) {
			if a.Kind == "user" || a.Kind == "response" {
				said = append(said, a.Detail)
			}
		}
		if want := []string{"Say one.", "one", "Say two.", "two", "Say three.", "three"}; !slices.Equal(said, want) {
			t.Errorf("said %q, want %q", said, want)
		}
	})
}
