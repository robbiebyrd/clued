package sessiontest

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// lineRecord is a stored record with each kind of value one holds: words, a
// number, and clued's facts under their key with dots.
func lineRecord() *record.Record {
	exit := 1
	return &record.Record{V: 1, Agent: "codex", Native: "response_item:message", Model: "gpt-6", Cwd: "/work/shop", Events: []record.Event{
		{Step: &record.Step{Source: record.SourceUser, Content: []record.Part{{Type: record.PartText}},
			Metrics:    &record.Metrics{InputTokens: 12},
			Extensions: record.Extend(record.StepFacts{Injected: &record.Injected{Role: "user"}})}},
		{Action: &record.Action{ActionID: "c1", Canonical: &record.Canonical{Type: record.KindShellCommand, ShellCommand: &record.ShellCommand{ExitCode: &exit}}}},
	}}
}

// recordsStayBehind marks a store that sends lines to another one: a record
// does not travel, so it has none to keep.
type recordsStayBehind interface{ RecordsStayBehind() }

// eqRecord checks that the raw document of a line has lineRecord's record,
// or none in a store that does not get it.
func eqRecord(t *testing.T, s session.Store, d session.Doc) {
	t.Helper()
	if _, remote := s.(recordsStayBehind); remote {
		eq(t, "agent_line of a store that is not sent it", hasKey(d, "agent_line"), false)
		return
	}
	r := d.Map("agent_line")
	eq(t, "agent_line.v", num(r["v"]), 1)
	eq(t, "agent_line.native", r["native"], "response_item:message")
	eq(t, "agent_line.model", r["model"], "gpt-6")
	eq(t, "agent_line.cwd", r["cwd"], "/work/shop")
	events := r.Docs("events")
	if len(events) != 2 {
		t.Fatalf("agent_line.events = %#v, want 2", r["events"])
	}
	step := events[0].Map("step")
	eq(t, "the step's input tokens", num(step.Map("metrics")["input_tokens"]), 12)
	eq(t, "the step's injected role", step.Map("extensions").Map(record.Namespace).Map("injected")["role"], "user")
	eq(t, "the action's exit code", num(events[1].Map("action").Map("canonical").Map("shell_command")["exit_code"]), 1)
}

// lineWrites are the three ways to write a line, each to a line of its own.
func lineWrites(s session.Store) []struct {
	name, collection string
	write            func(l session.TranscriptLine) error
} {
	asSubagent := func(l session.TranscriptLine, id string) session.SubagentLine {
		return session.SubagentLine{SessionID: l.SessionID, SubagentID: id, Seq: l.Seq, Line: l.Line, AccountID: l.AccountID,
			Agent: l.Agent, Cwd: l.Cwd, AgentLine: l.AgentLine, Original: l.Original, OriginalBytes: l.OriginalBytes}
	}
	return []struct {
		name, collection string
		write            func(l session.TranscriptLine) error
	}{
		{"UpsertTranscriptLines", "transcript_lines", func(l session.TranscriptLine) error {
			return s.UpsertTranscriptLines(ctx, []session.TranscriptLine{l})
		}},
		{"UpsertSubagentLine", "subagent_lines", func(l session.TranscriptLine) error {
			return s.UpsertSubagentLine(ctx, asSubagent(l, "one"))
		}},
		{"UpsertSubagentLines", "subagent_lines", func(l session.TranscriptLine) error {
			return s.UpsertSubagentLines(ctx, []session.SubagentLine{asSubagent(l, "many")})
		}},
	}
}

// codexText is the text of codexLine as Codex could have written it.
const codexText = `{ "type":"response_item" }`

// codexLine is a line of another agent with everything that is sent or
// computed for it.
func codexLine(sid string, seq int) session.TranscriptLine {
	return session.TranscriptLine{SessionID: sid, Seq: seq, AccountID: "acc", Line: map[string]any{"type": "response_item"},
		Agent: session.AgentCodex, Cwd: "/work/sent", AgentLine: lineRecord(), Original: codexText, OriginalBytes: 40}
}

// rawLine is the one line of the session in the collection as it is stored.
func rawLine(t *testing.T, s session.Store, collection, sid string) session.Doc {
	t.Helper()
	var found []session.Doc
	for _, d := range ok(s.Unenriched(ctx, collection, "none", 0)) {
		if d["session_id"] == sid {
			found = append(found, d)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d documents of %s in %s, want 1", len(found), sid, collection)
	}
	return found[0]
}

func lineFieldsAreOneUnit(t *testing.T, s session.Store) {
	for _, w := range lineWrites(s) {
		t.Run(w.name, func(t *testing.T) {
			sid := "s-" + w.name
			must(t, w.write(codexLine(sid, 0)))
			before := rawLine(t, s, w.collection, sid)
			eq(t, "agent", before["agent"], session.AgentCodex)
			eqRecord(t, s, before)
			must(t, s.SetEnrichment(ctx, w.collection, before["_id"], "kept", session.Doc{"k": "v"}))

			must(t, w.write(tl(sid, 0, "user", "acc")))
			after := rawLine(t, s, w.collection, sid)
			eq(t, "the line", after.Line()["type"], "user")
			for _, k := range []string{"agent", "agent_line"} {
				if hasKey(after, k) {
					t.Errorf("a line written again without %s keeps %#v", k, after[k])
				}
			}
			eq(t, "created_at", timeOf(t, after, "created_at"), timeOf(t, before, "created_at"))
			eq(t, "the enrichment", after.Map("enrichments").Map("kept")["k"], "v")

			must(t, w.write(codexLine(sid, 0)))
			again := rawLine(t, s, w.collection, sid)
			eq(t, "agent written again", again["agent"], session.AgentCodex)
			eqRecord(t, s, again)
		})
	}
}

// lineReads are the reads that return whole lines, each with the two lines
// of session s1: seq 0 with an agent, seq 1 without one.
func lineReads(t *testing.T, s session.Store) map[string][]session.Doc {
	t.Helper()
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	claude := tl("s1", 1, "user", "acc")
	claude.Cwd, claude.AgentLine = "/work/sent", lineRecord()
	for _, w := range lineWrites(s)[:2] {
		must(t, w.write(codexLine("s1", 0)))
		must(t, w.write(claude))
	}
	for _, d := range ok(s.Unenriched(ctx, "transcript_lines", "error-flag", 0)) {
		eqRecord(t, s, d)
		must(t, s.SetEnrichment(ctx, "transcript_lines", d["_id"], "error-flag", session.Doc{"is_error": true, "error_type": "error_text"}))
	}
	full := ok(s.FullSession(ctx, "acc", "s1"))
	return map[string][]session.Doc{
		"TranscriptLines":              ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1"})),
		"SubagentLines":                ok(s.SubagentLines(ctx, "acc", "s1", "one")),
		"FullSession transcript_lines": docList(t, full, "transcript_lines"),
		"FullSession subagent_lines":   docList(t, full, "subagent_lines"),
		"ErrorLines":                   ok(s.ErrorLines(ctx, session.ErrorQuery{AccountID: "acc"})),
	}
}

func lineRecordIsHidden(t *testing.T, s session.Store) {
	for name, docs := range lineReads(t, s) {
		eq(t, name+": lines", len(docs), 2)
		for _, d := range docs {
			if hasKey(d, "agent_line") {
				t.Errorf("%s returns agent_line", name)
			}
			if num(d["seq"]) == 0 {
				eq(t, name+": agent", d["agent"], session.AgentCodex)
			} else if hasKey(d, "agent") {
				t.Errorf("%s returns agent %#v for a line that has none", name, d["agent"])
			}
		}
	}
}

func lineCwdIsNotStored(t *testing.T, s session.Store) {
	reads := lineReads(t, s)
	reads["the stored transcript lines"] = ok(s.Unenriched(ctx, "transcript_lines", "none", 0))
	reads["the stored subagent lines"] = ok(s.Unenriched(ctx, "subagent_lines", "none", 0))
	for name, docs := range reads {
		eq(t, name+": lines", len(docs), 2)
		for _, d := range docs {
			if hasKey(d, "cwd") {
				t.Errorf("%s: a line has the cwd %#v it was sent with", name, d["cwd"])
			}
		}
	}
}

// The record is computed from the masked line. The folder of the line is in
// both, so a record made before the masking would keep the secret.
func lineRecordHasNoSecret(t *testing.T, s session.Store) {
	on := true
	masked, err := redact.FromConfig(linestore.Wrap(s), session.Config{RedactAtCapture: &on})
	must(t, err)
	for _, w := range lineWrites(masked) {
		sid := "s-" + w.name
		must(t, w.write(session.TranscriptLine{SessionID: sid, AccountID: "acc", Line: map[string]any{
			"type": "user", "cwd": "/work/" + ghToken, "message": map[string]any{"role": "user", "content": "the token is " + ghToken}}}))
		d := rawLine(t, s, w.collection, sid)
		raw, err := json.Marshal(d)
		must(t, err)
		if strings.Contains(string(raw), ghToken) {
			t.Errorf("%s: the secret is stored: %s", w.name, raw)
		}
		if _, remote := s.(recordsStayBehind); !remote {
			eq(t, w.name+": the folder in the record", d.Map("agent_line")["cwd"], "/work/[REDACTED:github-token]")
		}
	}
}

// Lines stored before there were records have none, and their model is read
// from the line; the model of any other line is in its record.
func lastModelWithAndWithoutRecords(t *testing.T, s session.Store) {
	_, remote := s.(recordsStayBehind)
	recording := linestore.Wrap(s)
	seq := 0
	write := func(to session.Store, agent string, line map[string]any) {
		t.Helper()
		must(t, to.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", Seq: seq, AccountID: "acc", Agent: agent, Cwd: "/work/shop", Line: line}}))
		seq++
	}
	last := func(what, want string) {
		t.Helper()
		eq(t, what, ok(s.LastModelBefore(ctx, "acc", "s1", -1, time.Time{})), want)
	}
	message := func(typ, model string) map[string]any {
		return map[string]any{"type": typ, "message": map[string]any{"role": "assistant", "model": model, "content": "hi"}}
	}
	turn := func(model string) map[string]any {
		return map[string]any{"type": "turn_context", "payload": map[string]any{"cwd": "/work/shop", "model": model}}
	}

	write(s, "", message("assistant", "claude-a"))
	last("a line without a record", "claude-a")
	write(recording, "", message("assistant", "claude-b"))
	last("a line with a record", "claude-b")
	for _, to := range []session.Store{s, recording} {
		write(to, "", message("api-request-blob", "claude-copied"))
		write(to, "", message("assistant", session.SyntheticModel))
	}
	last("copied requests and made-up answers name none", "claude-b")
	write(s, "", message("assistant", "claude-c"))
	last("without a record, after one with", "claude-c")
	// A line that names its agent is never read as Claude Code's.
	write(s, session.AgentCodex, message("assistant", "claude-d"))
	last("another agent's line without a record", "claude-c")
	if remote {
		return // no record reaches the store, and only a record has a Codex model
	}
	write(recording, session.AgentCodex, turn("gpt-a"))
	last("a Codex line", "gpt-a")
	usage := func(thread, model string) map[string]any {
		return map[string]any{"type": "token_usage_record", "payload": map[string]any{"thread_id": thread, "model": model, "usage": map[string]any{"input_tokens": 1.0}}}
	}
	write(recording, session.AgentCodex, usage("s0", "gpt-parent"))
	last("a usage record of another thread", "gpt-a")
	write(recording, session.AgentCodex, usage("s1", "gpt-b"))
	last("a usage record of the session's own thread", "gpt-b")
	eq(t, "below the Codex lines", ok(s.LastModelBefore(ctx, "acc", "s1", seq-3, time.Time{})), "claude-c")
	eq(t, "not after a time", ok(s.LastModelBefore(ctx, "acc", "s1", -1, t0)), "")
}

// A store reads only the lines created at or after Since minus
// session.LineTimeSlack, whatever time a line names itself: every store has
// to leave out the same ones.
func hourlyCountsReadRecentLinesOnly(t *testing.T, s session.Store) {
	now := time.Now().UTC()
	at := now.Add(session.LineTimeSlack + 3*time.Hour)
	for seq, agent := range []string{"", session.AgentCodex} {
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", Seq: seq, AccountID: "acc", Agent: agent, Cwd: "/work/shop",
			Line: map[string]any{"type": "response_item", "timestamp": at.Format(time.RFC3339Nano)}}}))
		enrichLine(t, s, "s1", seq, "activity-kind", session.Doc{"kind": "result"})
		enrichLine(t, s, "s1", seq, "error-flag", session.Doc{"is_error": true, "error_type": "tool_failure", "tool_use_id": "c1"})
	}
	total := func(counts []session.HourCount) (n int64) {
		for _, c := range counts {
			n += c.Count
		}
		return n
	}
	for _, c := range []struct {
		what  string
		since time.Time
		want  int64
	}{
		{"created within the slack", now.Add(session.LineTimeSlack - time.Hour), 2},
		{"created before the slack", now.Add(session.LineTimeSlack + time.Hour), 0},
	} {
		q := session.CountQuery{AccountID: "acc", Since: c.since}
		eq(t, "errors of lines "+c.what, total(ok(s.ErrorCounts(ctx, q))), c.want)
		eq(t, "activities of lines "+c.what, total(ok(s.ActivityCounts(ctx, q))), c.want)
	}
}

// enrichLine sets an enrichment on the one line of the session at seq.
func enrichLine(t *testing.T, s session.Store, sid string, seq int, enricher string, result session.Doc) {
	t.Helper()
	for _, d := range ok(s.Unenriched(ctx, "transcript_lines", enricher, 0)) {
		if d["session_id"] == sid && num(d["seq"]) == seq {
			must(t, s.SetEnrichment(ctx, "transcript_lines", d["_id"], enricher, result))
			return
		}
	}
	t.Fatalf("no line %s/%d without %s", sid, seq, enricher)
}

func activitiesNameTheFolderOfTheRecord(t *testing.T, s session.Store) {
	_, remote := s.(recordsStayBehind)
	recording := linestore.Wrap(s)
	for seq, l := range []session.TranscriptLine{
		{Line: map[string]any{"type": "user", "cwd": "/work/claude", "message": map[string]any{"role": "user", "content": "hi"}}},
		{Agent: session.AgentCodex, Line: map[string]any{"type": "turn_context", "payload": map[string]any{"cwd": "/work/codex", "model": "gpt-a"}}},
		{Agent: session.AgentCodex, Line: map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "assistant"}}},
	} {
		l.SessionID, l.Seq, l.AccountID, l.Cwd = "s1", seq, "acc", "/work/sent"
		must(t, recording.UpsertTranscriptLines(ctx, []session.TranscriptLine{l}))
		enrichLine(t, s, "s1", seq, "activity-kind", session.Doc{"kind": "other"})
	}
	bySeq := map[int]session.Doc{}
	for _, d := range ok(s.Activities(ctx, session.ActivityQuery{AccountID: "acc"})) {
		bySeq[num(d["seq"])] = d
	}
	eq(t, "rows", len(bySeq), 3)
	eq(t, "fields of a Claude Code line", sortedKeys(bySeq[0]), []string{"created_at", "enrichments", "line", "seq", "session_id"})
	eq(t, "agent", bySeq[1]["agent"], session.AgentCodex)
	eq(t, "agent of a line without a folder", bySeq[2]["agent"], session.AgentCodex)
	if hasKey(bySeq[2], "agent_line") {
		t.Errorf("a record without a folder gives agent_line %#v", bySeq[2]["agent_line"])
	}
	if remote {
		return
	}
	eq(t, "fields of the record", sortedKeys(bySeq[1].Map("agent_line")), []string{"cwd"})
	eq(t, "the folder of the record", bySeq[1].Map("agent_line")["cwd"], "/work/codex")
}

// A failed Codex command shows on up to three lines, each flagged with the
// id of its action (enrichments.error-flag.tool_use_id).
func errorsCountedOnceByAction(t *testing.T, s session.Store) {
	seqs := map[string]int{}
	flagged := func(sid, agent, id string, at time.Time) {
		t.Helper()
		seq := seqs[sid]
		seqs[sid]++
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: sid, Seq: seq, AccountID: "acc", Agent: agent, Cwd: "/work/shop",
			Line: map[string]any{"type": "response_item", "timestamp": at.Format(time.RFC3339Nano)}}}))
		flag := session.Doc{"is_error": true, "error_type": "tool_failure"}
		if id != "" {
			flag["tool_use_id"] = id
		}
		enrichLine(t, s, sid, seq, "error-flag", flag)
		enrichLine(t, s, sid, seq, "activity-kind", session.Doc{"kind": "result"})
	}
	next := hour0.Add(time.Hour)
	// One action, its earliest line not the first stored.
	flagged("s1", session.AgentCodex, "c1", next.Add(time.Minute))
	flagged("s1", session.AgentCodex, "c1", next.Add(-time.Second))
	flagged("s1", session.AgentCodex, "c1", next.Add(2*time.Minute))
	counts := func(q session.CountQuery) []string {
		q.AccountID = "acc"
		return hourCountKeys(ok(s.ErrorCounts(ctx, q)))
	}
	eq(t, "one action", counts(session.CountQuery{}), []string{"10:00/tool_failure=1"})
	eq(t, "a range that starts after its first line", counts(session.CountQuery{Since: next}), []string{})
	eq(t, "a range that ends after its first line", counts(session.CountQuery{Until: next}), []string{"10:00/tool_failure=1"})

	flagged("s2", session.AgentCodex, "c1", next) // another session's action
	flagged("s1", session.AgentCodex, "c2", next) // another action
	flagged("s1", session.AgentCodex, "", next)   // no action
	flagged("s1", session.AgentCodex, "", next)
	eq(t, "several actions", counts(session.CountQuery{}), []string{"10:00/tool_failure=1", "11:00/tool_failure=4"})

	flagged("s3", "", "toolu_1", next) // Claude Code has the id of a refused call
	flagged("s3", "", "toolu_1", next)
	eq(t, "Claude Code lines count one by one", counts(session.CountQuery{}), []string{"10:00/tool_failure=1", "11:00/tool_failure=6"})
	eq(t, "activities count every line", hourCountKeys(ok(s.ActivityCounts(ctx, session.CountQuery{AccountID: "acc"}))), []string{"10:00/result=1", "11:00/result=8"})
}
