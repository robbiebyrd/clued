package linestore

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// spy keeps the lines that reach the inner store.
type spy struct {
	session.Store
	lines    []session.TranscriptLine
	subagent []session.SubagentLine
}

func (s *spy) UpsertTranscriptLines(_ context.Context, lines []session.TranscriptLine) error {
	s.lines = append(s.lines, lines...)
	return nil
}

func (s *spy) UpsertSubagentLine(_ context.Context, l session.SubagentLine) error {
	s.subagent = append(s.subagent, l)
	return nil
}

func (s *spy) UpsertSubagentLines(_ context.Context, lines []session.SubagentLine) error {
	s.subagent = append(s.subagent, lines...)
	return nil
}

// fresh starts the test with no type noted and returns what is logged.
func fresh(t *testing.T) *bytes.Buffer {
	t.Helper()
	old, out, flags := noted, log.Writer(), log.Flags()
	var buf bytes.Buffer
	noted = &notes{}
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		noted = old
		log.SetOutput(out)
		log.SetFlags(flags)
	})
	return &buf
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func eq(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %#v, want %#v", what, got, want)
	}
}

func claudeLine() map[string]any {
	return map[string]any{"type": "assistant", "sessionId": "s1", "cwd": "/work/shop", "timestamp": "2026-01-15T10:00:00Z",
		"message": map[string]any{"role": "assistant", "model": "claude-opus-4-1", "content": []any{
			map[string]any{"type": "text", "text": "the coupon works"},
			map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{"command": "make"}},
		}}}
}

func codexLine() map[string]any {
	return map[string]any{"type": "response_item", "timestamp": "2026-01-15T10:00:00Z", "payload": map[string]any{
		"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "the coupon works"}}}}
}

// codexUnknown is a line of a type the Codex adapter does not know.
func codexUnknown(text string) map[string]any {
	return map[string]any{"type": "event_msg", "payload": map[string]any{"type": "brand_new", "text": text}}
}

func TestEveryWriteCarriesTheRecord(t *testing.T) {
	logged := fresh(t)
	ctx := context.Background()
	inner := &spy{}
	st := Wrap(inner)
	lines := []session.TranscriptLine{
		{SessionID: "s1", Seq: 4, AccountID: "acc", Line: claudeLine(), Redacted: []string{"jwt"}},
		{SessionID: "s1", Seq: 5, AccountID: "acc", Line: codexLine(), Agent: session.AgentCodex, Cwd: "/work/shop"},
	}
	var subs []session.SubagentLine
	for _, l := range lines {
		subs = append(subs, session.SubagentLine{SessionID: l.SessionID, SubagentID: "a", Seq: l.Seq, AccountID: l.AccountID, Line: l.Line, Redacted: l.Redacted, Agent: l.Agent, Cwd: l.Cwd})
	}
	must(t, st.UpsertTranscriptLines(ctx, lines))
	must(t, st.UpsertSubagentLines(ctx, subs))
	for _, l := range subs {
		must(t, st.UpsertSubagentLine(ctx, l))
	}
	if len(inner.lines) != 2 || len(inner.subagent) != 4 {
		t.Fatalf("the inner store got %d and %d lines, want 2 and 4", len(inner.lines), len(inner.subagent))
	}
	original := []any{claudeLine(), codexLine()}
	want := func(i int) *record.Record {
		stored := agentline.Decode(lines[i].Agent, lines[i].Seq, original[i]).Stored()
		if len(stored.Events) == 0 {
			t.Fatalf("line %d has no events: the test shows nothing", i)
		}
		return &stored
	}
	for i, got := range inner.lines {
		w := lines[i]
		w.Line, w.AgentLine = original[i], want(i)
		eq(t, fmt.Sprintf("transcript line %d", i), got, w)
	}
	for i, got := range inner.subagent {
		w := subs[i%2]
		w.Line, w.AgentLine = original[i%2], want(i%2)
		eq(t, fmt.Sprintf("subagent line %d", i), got, w)
	}
	if lines[0].AgentLine != nil || subs[0].AgentLine != nil {
		t.Error("the caller's lines were changed")
	}
	if logged.Len() != 0 || len(Noted()) != 0 {
		t.Errorf("lines without notes: logged %q, noted %v", logged, Noted())
	}
}

func TestARecordOfTheCallerIsReplaced(t *testing.T) {
	fresh(t)
	ctx := context.Background()
	inner := &spy{}
	st := Wrap(inner)
	text := "a text that must not be stored"
	mine := &record.Record{V: 9, Events: []record.Event{{Step: &record.Step{Content: []record.Part{{Type: record.PartText, Text: &text}}}}}}
	want := agentline.Decode("", 0, claudeLine()).Stored()
	must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{Line: claudeLine(), AgentLine: mine}}))
	must(t, st.UpsertSubagentLine(ctx, session.SubagentLine{Line: claudeLine(), AgentLine: mine}))
	must(t, st.UpsertSubagentLines(ctx, []session.SubagentLine{{Line: claudeLine(), AgentLine: mine}}))
	eq(t, "transcript line", inner.lines[0].AgentLine, &want)
	eq(t, "one subagent line", inner.subagent[0].AgentLine, &want)
	eq(t, "a batch of subagent lines", inner.subagent[1].AgentLine, &want)
}

// Claude Code's documents never carry its name.
func TestClaudeCodeIsNotNamed(t *testing.T) {
	fresh(t)
	ctx := context.Background()
	inner := &spy{}
	st := Wrap(inner)
	lines := []session.TranscriptLine{{Line: claudeLine(), Agent: session.AgentClaudeCode}}
	subs := []session.SubagentLine{{Line: claudeLine(), Agent: session.AgentClaudeCode}}
	want := agentline.Decode("", 0, claudeLine()).Stored()
	must(t, st.UpsertTranscriptLines(ctx, lines))
	must(t, st.UpsertSubagentLine(ctx, subs[0]))
	must(t, st.UpsertSubagentLines(ctx, subs))
	eq(t, "transcript line", inner.lines[0], session.TranscriptLine{Line: claudeLine(), AgentLine: &want})
	for i, what := range []string{"one subagent line", "a batch of subagent lines"} {
		eq(t, what, inner.subagent[i], session.SubagentLine{Line: claudeLine(), AgentLine: &want})
	}
	if lines[0].Agent == "" || subs[0].Agent == "" {
		t.Error("the caller's lines were changed")
	}
}

// A line of very many parts has a record of about its own size, and the two
// together can pass the largest document of a store.
func TestALargeRecordIsStoredWithoutEvents(t *testing.T) {
	logged := fresh(t)
	line := func(blocks int) map[string]any {
		content := make([]any, blocks)
		for i := range content {
			content[i] = map[string]any{"type": "text", "text": "private words"}
		}
		return map[string]any{"type": "user", "cwd": "/work/shop", "message": map[string]any{"role": "user", "content": content}}
	}
	inner := &spy{}
	must(t, Wrap(inner).UpsertTranscriptLines(context.Background(), []session.TranscriptLine{
		{Seq: 0, Line: line(1000)}, {Seq: 1, Line: line(maxRecord / 10)}}))
	if r := inner.lines[0].AgentLine; len(r.Events) != 1 || len(r.Events[0].Step.Content) != 1000 {
		t.Errorf("a line of 1000 parts does not have them all: %d events", len(r.Events))
	}
	eq(t, "the record of a line of too many parts", inner.lines[1].AgentLine,
		&record.Record{V: 1, Agent: session.AgentClaudeCode, Native: "user", Cwd: "/work/shop"})
	eq(t, "Noted", Noted(), map[string]int{`"claude-code" "user"`: 1})
	if out := logged.String(); !strings.Contains(out, "too large") || strings.Contains(out, "private") {
		t.Errorf("logged %q, want the reason and nothing of the line", out)
	}
}

func TestUnknownAgent(t *testing.T) {
	logged := fresh(t)
	inner := &spy{}
	must(t, Wrap(inner).UpsertTranscriptLines(context.Background(), []session.TranscriptLine{
		{Line: map[string]any{"type": "said", "text": "private words"}, Agent: "someagent", Cwd: "/w"}}))
	eq(t, "agent_line", inner.lines[0].AgentLine, &record.Record{Agent: "someagent"})
	eq(t, "Noted", Noted(), map[string]int{`"someagent" "said"`: 1})
	if out := logged.String(); !strings.Contains(out, "someagent") || strings.Contains(out, "private") {
		t.Errorf("logged %q, want the agent and nothing of the line", out)
	}
}

func TestAPanicStoresTheLine(t *testing.T) {
	logged := fresh(t)
	ctx := context.Background()
	inner := &spy{}
	st := Wrap(inner).(*store)
	st.decode = func(string, int, any) record.Record { panic("private words") }
	line := map[string]any{"type": "assistant", "message": map[string]any{"content": "private words"}}
	must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{Seq: 1, Line: line}, {Seq: 2, Line: line}}))
	must(t, st.UpsertSubagentLine(ctx, session.SubagentLine{Line: codexUnknown("private words"), Agent: session.AgentCodex}))
	if len(inner.lines) != 2 || len(inner.subagent) != 1 {
		t.Fatalf("the inner store got %d and %d lines, want 2 and 1", len(inner.lines), len(inner.subagent))
	}
	eq(t, "the line", inner.lines[0].Line, any(line))
	eq(t, "its record", inner.lines[0].AgentLine, &record.Record{Agent: session.AgentClaudeCode})
	eq(t, "a Codex line's record", inner.subagent[0].AgentLine, &record.Record{Agent: session.AgentCodex})
	eq(t, "Noted", Noted(), map[string]int{`"claude-code" "assistant"`: 2, `"codex" "event_msg:brand_new"`: 1})
	out := logged.String()
	if strings.Count(out, "\n") != 2 || !strings.Contains(out, `"assistant"`) || !strings.Contains(out, `"event_msg:brand_new"`) || strings.Contains(out, "private") {
		t.Errorf("logged %q, want each type once and nothing of the lines", out)
	}
}

func TestLinesWithNotesAreCounted(t *testing.T) {
	logged := fresh(t)
	ctx := context.Background()
	inner := &spy{}
	st := Wrap(inner)
	must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{
		{Seq: 0, Line: codexUnknown("private words"), Agent: session.AgentCodex},
		{Seq: 1, Line: codexLine(), Agent: session.AgentCodex},
		{Seq: 2, Line: map[string]any{"raw": `{"type":"private words`}, Agent: session.AgentCodex},
	}))
	must(t, st.UpsertSubagentLine(ctx, session.SubagentLine{Line: codexUnknown("more private words"), Agent: session.AgentCodex}))
	if len(inner.lines) != 3 || len(inner.subagent) != 1 {
		t.Fatalf("the inner store got %d and %d lines, want 3 and 1", len(inner.lines), len(inner.subagent))
	}
	eq(t, "the record of the unknown type", inner.lines[0].AgentLine.Native, "event_msg:brand_new")
	eq(t, "Noted", Noted(), map[string]int{`"codex" "event_msg:brand_new"`: 2, `"codex" "other"`: 1})
	rows := strings.Split(strings.TrimSpace(logged.String()), "\n")
	if len(rows) != 2 {
		t.Fatalf("logged %d lines, want one for each type: %q", len(rows), logged)
	}
	for i, want := range [][]string{
		{`"codex" "event_msg:brand_new"`, "the type of the event is unknown"},
		{`"codex" "other"`, "the line is not JSON"},
	} {
		for _, w := range want {
			if !strings.Contains(rows[i], w) {
				t.Errorf("logged %q, want it to say %s", rows[i], w)
			}
		}
		if strings.Contains(rows[i], "private") {
			t.Errorf("logged a text of the line: %q", rows[i])
		}
	}
	Noted()[`"codex" "other"`] = 7
	eq(t, "Noted after its result was changed", Noted()[`"codex" "other"`], 1)
}

// A type comes from the line, so it can be of any length, hold any
// character and be another one on every line.
func TestNotedTypesAreBounded(t *testing.T) {
	logged := fresh(t)
	st := Wrap(memsession.New())
	unknown := func(typ string) session.TranscriptLine {
		return session.TranscriptLine{SessionID: "s1", Line: map[string]any{"type": typ}}
	}
	must(t, st.UpsertTranscriptLines(context.Background(), []session.TranscriptLine{unknown("two\nlines" + strings.Repeat("é", 100))}))
	eq(t, "Noted", Noted(), map[string]int{`"claude-code" "two\nlines` + strings.Repeat("é", 64-len("two\nlines")) + `"`: 1})
	if n := strings.Count(logged.String(), "\n"); n != 1 {
		t.Errorf("a type with a line break is logged on %d lines", n)
	}
	var lines []session.TranscriptLine
	for i := range maxTypes + 9 {
		lines = append(lines, unknown(fmt.Sprint("t", i)))
	}
	must(t, st.UpsertTranscriptLines(context.Background(), lines))
	got := Noted()
	eq(t, "types named", len(got), maxTypes+1)
	eq(t, "lines of the types not named", got[otherTypes], 10)
	if n := strings.Count(logged.String(), "\n"); n != maxTypes+1 {
		t.Errorf("logged %d lines, want one for each of %d types and one for the rest", n, maxTypes)
	}
}

func TestNotesAreCountedFromManyWriters(t *testing.T) {
	fresh(t)
	st := Wrap(memsession.New())
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			_ = st.UpsertTranscriptLines(context.Background(), []session.TranscriptLine{{SessionID: "s1", Seq: i, Line: codexUnknown("x"), Agent: session.AgentCodex, Cwd: "/w"}})
			_ = Noted()
		})
	}
	wg.Wait()
	eq(t, "Noted", Noted(), map[string]int{`"codex" "event_msg:brand_new"`: 8})
}

func TestTheRestPassesThrough(t *testing.T) {
	fresh(t)
	in := memsession.New()
	st := Wrap(in)
	ctx := context.Background()
	must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc"}))
	must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", AccountID: "acc", Line: claudeLine()}}))
	must(t, st.UpsertTranscriptLines(ctx, nil))
	lines, err := st.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1"})
	must(t, err)
	if _, has := lines[0]["agent_line"]; has || len(lines) != 1 {
		t.Errorf("TranscriptLines = %v, want one line without agent_line", lines)
	}
}
