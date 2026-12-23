package sessionevents

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

func tline(seq int, text string) session.TranscriptLine {
	return session.TranscriptLine{
		SessionID: sid, Seq: seq, AccountID: acct,
		Line: map[string]any{"type": "user", "message": map[string]any{"content": text}},
	}
}

func (r *rig) lines(t *testing.T, ls ...session.TranscriptLine) {
	t.Helper()
	if err := r.s.UpsertTranscriptLines(ctx, ls); err != nil {
		t.Fatal(err)
	}
}

func TestLinesAppendedIsOneBatch(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	var ls []session.TranscriptLine
	for i := range 300 {
		ls = append(ls, tline(i, fmt.Sprintf("line %d %s", i, strings.Repeat("x", 600))))
	}
	r.lines(t, ls...)
	got := r.rec.all()
	if len(got) != 6 {
		t.Fatalf("got %d events: %v", len(got), r.rec.types())
	}
	next := 0
	for _, e := range got {
		if e.Type != typeLinesAppended || e.Topic != "transcript" || e.Project != slug || e.Session != sid {
			t.Fatalf("envelope %+v", e)
		}
		if len(e.Data) > events.MaxFullBytes || e.Payload != events.TierFull {
			t.Errorf("data %d bytes, tier %s", len(e.Data), e.Payload)
		}
		d := data(t, e)
		from, to := int(d["from_seq"].(float64)), int(d["to_seq"].(float64))
		if from != next || to != next+49 || d["count"].(float64) != 50 {
			t.Errorf("range %d..%d count %v, want from %d", from, to, d["count"], next)
		}
		next = to + 1
		if n := len(d["lines"].([]any)); n > 50 || n == 0 {
			t.Errorf("lines %d", n)
		}
		if d["truncated"] != true {
			t.Error("500-char excerpts of 50 lines exceed 8 KiB, want truncated")
		}
	}
	r.rec.validateAll(t)
}

func TestPerLineCallsCoalesced(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	for i := range 30 {
		r.lines(t, tline(i, "hello"))
		r.clk.Advance(5 * time.Millisecond)
	}
	if n := len(r.rec.all()); n != 0 {
		t.Fatalf("%d events before the window", n)
	}
	r.clk.Advance(250 * time.Millisecond)
	got := r.rec.all()
	if len(got) != 1 {
		t.Fatalf("got %v", r.rec.types())
	}
	d := data(t, got[0])
	if d["count"].(float64) != 30 || d["from_seq"].(float64) != 0 || d["to_seq"].(float64) != 29 || d["truncated"] != false {
		t.Errorf("data %v", d)
	}
	l0 := d["lines"].([]any)[0].(map[string]any)
	if l0["type"] != "user" || l0["excerpt"] != "hello" {
		t.Errorf("line %v", l0)
	}
	r.lines(t, tline(30, "again"))
	r.clk.Advance(250 * time.Millisecond)
	got = r.rec.all()
	if len(got) != 2 || data(t, got[1])["count"].(float64) != 1 || data(t, got[1])["from_seq"].(float64) != 30 {
		t.Fatalf("second batch %v", r.rec.types())
	}
	r.rec.validateAll(t)
}

func TestFiftyLinesFlushAtOnce(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	for i := range 50 {
		r.lines(t, tline(i, "x"))
	}
	if n := len(r.rec.all()); n != 1 {
		t.Fatalf("got %d events, want 1 without waiting", n)
	}
}

func TestBudgetFlushesAcrossCalls(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	big := strings.Repeat("y", 512)
	for i := range 20 {
		r.lines(t, tline(i, big))
	}
	r.clk.Advance(time.Second)
	got := r.rec.all()
	if len(got) < 2 {
		t.Fatalf("got %v", r.rec.types())
	}
	total := 0
	for _, e := range got {
		d := data(t, e)
		if d["truncated"] != false {
			t.Errorf("cross-call batches must not truncate: %v", d["truncated"])
		}
		total += int(d["count"].(float64))
	}
	if total != 20 {
		t.Errorf("total %d", total)
	}
}

func TestCloseFlushes(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.lines(t, tline(0, "last words"))
	if len(r.rec.all()) != 0 {
		t.Fatal("published early")
	}
	if err := r.s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	got := r.rec.all()
	if len(got) != 1 || got[0].Project != slug {
		t.Fatalf("got %v", r.rec.types())
	}
	r.lines(t, tline(1, "after close"))
	r.clk.Advance(time.Second)
	if len(r.rec.all()) != 1 {
		t.Error("published after Close")
	}
}

func TestLinesNoAccountNoEvent(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	l := tline(0, "x")
	l.AccountID = ""
	r.lines(t, l)
	r.clk.Advance(time.Second)
	if n := len(r.rec.all()); n != 0 {
		t.Fatalf("%d events", n)
	}
}

func TestExcerptCappedAndPublishedAfterInner(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.lines(t, tline(0, strings.Repeat("é", 2000)))
	r.clk.Advance(time.Second)
	ex := data(t, r.rec.all()[0])["lines"].([]any)[0].(map[string]any)["excerpt"].(string)
	if len([]rune(ex)) != 512 {
		t.Errorf("excerpt %d runes", len([]rune(ex)))
	}
}

func TestPendingBatchesBounded(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.st.tr.max = 8
	for i := range 13 {
		l := tline(0, "x")
		l.SessionID = fmt.Sprintf("s%d", i)
		r.lines(t, l)
	}
	if n := len(r.st.tr.pending); n > 8 {
		t.Fatalf("pending %d", n)
	}
	r.clk.Advance(defaultResolveWait)
	if len(r.rec.all()) == 0 {
		t.Error("the oldest batches were not flushed")
	}
}

func TestSubagentLine(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	if err := r.s.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: sid, SubagentID: "agent-1", Seq: 3, AccountID: acct, Line: map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	got := r.rec.all()
	if len(got) != 1 || got[0].Type != typeSubagentAppends {
		t.Fatalf("got %v", r.rec.types())
	}
	d := data(t, got[0])
	if d["session_id"] != sid || d["subagent_id"] != "agent-1" || d["seq"].(float64) != 3 {
		t.Errorf("data %v", d)
	}
	r.rec.validateAll(t)
}

func TestBlobNotice(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	if err := r.s.UpsertBlob(ctx, session.Blob{SessionID: sid, BlobType: "tool-result", Name: "a.txt", Content: "secret", Encoding: "utf8", AccountID: acct}); err != nil {
		t.Fatal(err)
	}
	got := r.rec.all()
	if len(got) != 1 || got[0].Type != typeBlobStored {
		t.Fatalf("got %v", r.rec.types())
	}
	d := data(t, got[0])
	if d["path"] != "tool-result/a.txt" || len(d) != 2 {
		t.Errorf("data %v", d)
	}
	r.rec.validateAll(t)
}

// failSubagents fails every subagent batch.
type failSubagents struct{ session.Store }

func (failSubagents) UpsertSubagentLines(context.Context, []session.SubagentLine) error {
	return errors.New("store down")
}

func TestSubagentLinesPublishOnePerLine(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	batch := []session.SubagentLine{
		{SessionID: sid, SubagentID: "agent-1", Seq: 3, AccountID: acct, Line: map[string]any{}},
		{SessionID: sid, SubagentID: "agent-1", Seq: 4, AccountID: acct, Line: map[string]any{}},
		{SessionID: sid, SubagentID: "agent-2", Seq: 0, AccountID: acct, Line: map[string]any{}},
	}
	if err := r.s.UpsertSubagentLines(ctx, batch); err != nil {
		t.Fatal(err)
	}
	got := r.rec.all()
	if len(got) != 3 {
		t.Fatalf("got %v", r.rec.types())
	}
	for i, ev := range got {
		d := data(t, ev)
		if ev.Type != typeSubagentAppends || d["subagent_id"] != batch[i].SubagentID || int(d["seq"].(float64)) != batch[i].Seq {
			t.Errorf("event %d: %s %v", i, ev.Type, d)
		}
	}
	r.rec.validateAll(t)
	if ids, _ := r.spy.SubagentIDs(ctx, acct, sid); len(ids) != 2 {
		t.Errorf("stored subagents %v", ids)
	}

	r.st.Store = failSubagents{r.spy}
	if err := r.s.UpsertSubagentLines(ctx, batch[:1]); err == nil {
		t.Fatal("want the inner error")
	}
	if n := len(r.rec.all()); n != 3 {
		t.Errorf("published after a failed write: %v", r.rec.types())
	}
}

func codexTLine(seq int, line string) session.TranscriptLine {
	return session.TranscriptLine{SessionID: sid, Seq: seq, AccountID: acct, Agent: session.AgentCodex, Line: tail.DecodeLine(line)}
}

// TestExcerptOfACodexLine: the text of a message or a tool is what is said;
// any other line falls back to the raw line.
func TestExcerptOfACodexLine(t *testing.T) {
	long := strings.Repeat("é", 600)
	r := newRig(t)
	r.upsert(t, orig)
	want := [][2]string{}
	var ls []session.TranscriptLine
	for _, c := range []struct{ line, typ, excerpt string }{
		{`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Fix the total."}]}}`, "response_item", "Fix the total."},
		{`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Fixed."},{"type":"output_text","text":"Anything else?"}]}}`, "response_item", "Fixed. Anything else?"},
		{`{"type":"response_item","payload":{"type":"reasoning","summary":[{"type":"summary_text","text":"Which total?"}]}}`, "response_item", "Which total?"},
		{`{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c","arguments":"{\"cmd\":\"ls\"}"}}`, "response_item", `exec_command {"cmd":"ls"}`},
		{`{"type":"response_item","payload":{"type":"function_call_output","call_id":"c","output":"a.go"}}`, "response_item", "a.go"},
		{`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"exec-1","command":["bash","-lc","ls"],"cwd":"/r","status":"completed","exit_code":0,"aggregated_output":"a.go"}}}`, "event_msg", `exec_command {"cmd":"ls","workdir":"/r"} a.go`},
		{`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"FileChange","id":"exec-2","status":"declined","changes":{"/r/a.go":{"type":"delete"}},"stderr":"patch rejected by user"}}}`, "event_msg", "apply_patch /r/a.go patch rejected by user"},
		{`{"type":"response_item","payload":{"type":"function_call","name":"list_agents","call_id":"c","arguments":""}}`, "response_item", "list_agents"},
		{`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"` + long + `"}]}}`, "response_item", long[:2*maxLineExcerpt]},
		{`{"type":"event_msg","payload":{"type":"token_count"}}`, "event_msg", ""},
		{`{"type":"note","text":"a text of the line itself"}`, "note", "a text of the line itself"},
		{`not JSON`, "", "not JSON"},
	} {
		ls = append(ls, codexTLine(len(ls), c.line))
		want = append(want, [2]string{c.typ, c.excerpt})
	}
	r.lines(t, ls...)
	r.clk.Advance(time.Second)
	listed := data(t, r.rec.all()[0])["lines"].([]any)
	if len(listed) != len(want) {
		t.Fatalf("%d lines are listed, want %d", len(listed), len(want))
	}
	for i, l := range listed {
		got := l.(map[string]any)
		if got["type"] != want[i][0] || got["excerpt"] != want[i][1] {
			t.Errorf("line %d: type %q, excerpt %q, want %q, %q", i, got["type"], got["excerpt"], want[i][0], want[i][1])
		}
	}
}

// TestExcerptOfAnInputThatIsNoObject: Claude Code's calls read as they are
// written, whatever their input is.
func TestExcerptOfAnInputThatIsNoObject(t *testing.T) {
	for input, want := range map[string]string{
		`"input":"system"`: `Edit "system"`, `"input":[1]`: "Edit [1]", `"input":null`: "Edit null", `"id":"t1"`: "Edit null", `"input":{"a":1}`: `Edit {"a":1}`,
	} {
		line := tail.DecodeLine(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Edit",` + input + `}]}}`)
		if got := excerptText("", 0, lineMap(line)); got != want {
			t.Errorf("%s: excerpt %q, want %q", input, got, want)
		}
	}
}

// TestExcerptIsForAReader: arguments read as the model wrote them, and the
// base64 of a picture is left out.
func TestExcerptIsForAReader(t *testing.T) {
	picture := strings.Repeat("iVBORw0KGgo1", 60)
	for payload, want := range map[string]string{
		`{"type":"custom_tool_call","call_id":"c","name":"exec","input":"a => b && c"}`:                                             `exec {"input":"a => b && c"}`,
		`{"type":"custom_tool_call_output","call_id":"c","output":"{\"type\":\"image\",\"data\":\"` + picture + `\"} two pebbles"}`: `{"type":"image","data":"…"} two pebbles`,
	} {
		if got := excerptText(session.AgentCodex, 0, lineMap(tail.DecodeLine(`{"type":"response_item","payload":`+payload+`}`))); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
