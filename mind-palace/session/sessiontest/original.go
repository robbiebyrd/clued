package sessiontest

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

func originalsInOrder(t *testing.T, s session.Store) {
	write := func(account, sid, subagent string, seqs ...int) {
		t.Helper()
		for _, seq := range seqs {
			text := fmt.Sprintf(`{"of":"%s/%s/%s/%d"}`, account, sid, subagent, seq)
			if seq == 2 {
				text = "" // a line without an original
			}
			if subagent == "" {
				must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: sid, Seq: seq, AccountID: account, Line: map[string]any{}, Original: text, OriginalBytes: seq}}))
				continue
			}
			must(t, s.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: sid, SubagentID: subagent, Seq: seq, AccountID: account, Line: map[string]any{}, Original: text, OriginalBytes: seq}))
		}
	}
	write("acc", "s1", "", 3, 0, 2, 1)
	write("acc", "s1", "a", 2, 4, 1)
	write("acc", "s1", "b", 0)
	write("acc", "s2", "", 0)
	write("other", "s3", "", 0)

	line := func(of string, seq int) session.OriginalLine {
		return session.OriginalLine{Seq: seq, Original: fmt.Sprintf(`{"of":"acc/%s/%d"}`, of, seq), OriginalBytes: seq}
	}
	none := session.OriginalLine{Seq: 2, OriginalBytes: 2}
	for name, c := range map[string]struct {
		q    session.OriginalQuery
		want []session.OriginalLine
	}{
		"the transcript":        {session.OriginalQuery{SessionID: "s1"}, []session.OriginalLine{line("s1/", 0), line("s1/", 1), none, line("s1/", 3)}},
		"from a line":           {session.OriginalQuery{SessionID: "s1", FromSeq: 2}, []session.OriginalLine{none, line("s1/", 3)}},
		"from a line, limited":  {session.OriginalQuery{SessionID: "s1", FromSeq: 1, Limit: 2}, []session.OriginalLine{line("s1/", 1), none}},
		"past the end":          {session.OriginalQuery{SessionID: "s1", FromSeq: 4}, []session.OriginalLine{}},
		"a subagent":            {session.OriginalQuery{SessionID: "s1", SubagentID: "a"}, []session.OriginalLine{line("s1/a", 1), none, line("s1/a", 4)}},
		"a subagent, from":      {session.OriginalQuery{SessionID: "s1", SubagentID: "a", FromSeq: 3, Limit: 9}, []session.OriginalLine{line("s1/a", 4)}},
		"an unknown subagent":   {session.OriginalQuery{SessionID: "s1", SubagentID: "c"}, []session.OriginalLine{}},
		"another account's one": {session.OriginalQuery{SessionID: "s3"}, []session.OriginalLine{}},
	} {
		c.q.AccountID = "acc"
		eq(t, name, ok(s.OriginalLines(ctx, c.q)), c.want)
	}

	write("", "s4", "", 0)
	write("", "s4", "a", 1)
	for name, c := range map[string]struct {
		q    session.OriginalQuery
		want []session.OriginalLine
	}{
		"without an account":             {session.OriginalQuery{SessionID: "s4"}, []session.OriginalLine{{Original: `{"of":"/s4//0"}`}}},
		"a subagent without an account":  {session.OriginalQuery{SessionID: "s4", SubagentID: "a"}, []session.OriginalLine{{Seq: 1, Original: `{"of":"/s4/a/1"}`, OriginalBytes: 1}}},
		"an account's, asked without it": {session.OriginalQuery{SessionID: "s3"}, []session.OriginalLine{}},
	} {
		eq(t, name, ok(s.OriginalLines(ctx, c.q)), c.want)
	}
}

func originalsAreLimited(t *testing.T, s session.Store) {
	seqs := func(sid, subagent string, from, limit int) (out []int) {
		t.Helper()
		for _, l := range ok(s.OriginalLines(ctx, session.OriginalQuery{AccountID: "acc", SessionID: sid, SubagentID: subagent, FromSeq: from, Limit: limit})) {
			out = append(out, l.Seq)
		}
		return out
	}
	const mib = 1 << 20
	for seq, size := range []int{5 * mib, 2 * mib, 2 * mib, 1} {
		l := codexLine("big", seq)
		l.Original = strings.Repeat("x", size)
		for _, w := range lineWrites(s)[:2] {
			must(t, w.write(l))
		}
	}
	for _, subagent := range []string{"", "one"} {
		eq(t, "a line above the limit is alone", seqs("big", subagent, 0, 0), []int{0})
		eq(t, "lines of exactly the limit", seqs("big", subagent, 1, 0), []int{1, 2})
		eq(t, "the rest", seqs("big", subagent, 3, 0), []int{3})
	}

	lines := make([]session.TranscriptLine, session.MaxOriginalLines+1)
	for i := range lines {
		lines[i] = codexLine("many", i)
	}
	must(t, s.UpsertTranscriptLines(ctx, lines))
	for _, limit := range []int{0, -1, session.MaxOriginalLines + 1} {
		eq(t, fmt.Sprintf("lines with limit %d", limit), len(seqs("many", "", 0, limit)), session.MaxOriginalLines)
	}
}

func originalsAreHidden(t *testing.T, s session.Store) {
	reads := lineReads(t, s)
	for _, collection := range []string{"transcript_lines", "subagent_lines"} {
		reads["Unenriched "+collection] = ok(s.Unenriched(ctx, collection, "none", 0))
		reads["UnenrichedSince "+collection] = ok(s.UnenrichedSince(ctx, collection, "none", time.Now().Add(-time.Hour), 0))
		reads["UnenrichedAfter "+collection] = ok(s.UnenrichedAfter(ctx, collection, "none", nil, time.Now().Add(time.Hour), 0))
	}
	for name, docs := range reads {
		eq(t, name+": lines", len(docs), 2)
		for _, d := range docs {
			for _, k := range []string{"original", "original_bytes"} {
				if hasKey(d, k) {
					t.Errorf("%s returns %s", name, k)
				}
			}
		}
	}
	for _, subagent := range []string{"", "one"} {
		eq(t, "the originals of subagent "+subagent, ok(s.OriginalLines(ctx, session.OriginalQuery{AccountID: "acc", SessionID: "s1", SubagentID: subagent})),
			[]session.OriginalLine{{Seq: 0, Original: codexText, OriginalBytes: 40}, {Seq: 1}})
	}
}

// original is the original text of the one line that the write w stored.
func original(t *testing.T, s session.Store, w, sid string) session.OriginalLine {
	t.Helper()
	subagent := map[string]string{"UpsertSubagentLine": "one", "UpsertSubagentLines": "many"}[w]
	lines := ok(s.OriginalLines(ctx, session.OriginalQuery{AccountID: "acc", SessionID: sid, SubagentID: subagent}))
	if len(lines) != 1 {
		t.Fatalf("%s: %d lines, want 1", w, len(lines))
	}
	return lines[0]
}

func originalGoesWithItsLine(t *testing.T, s session.Store) {
	for _, w := range lineWrites(s) {
		l := codexLine("s-"+w.name, 0)
		must(t, w.write(l))
		eq(t, w.name, original(t, s, w.name, l.SessionID), session.OriginalLine{Original: codexText, OriginalBytes: 40})
		l.OriginalBytes = 0
		must(t, w.write(l))
		eq(t, w.name+" without a first length", original(t, s, w.name, l.SessionID), session.OriginalLine{Original: codexText})
		l.Original, l.OriginalBytes = "", 0
		must(t, w.write(l))
		eq(t, w.name+" without an original", original(t, s, w.name, l.SessionID), session.OriginalLine{})
	}
}

// maskingWith is s behind the masking of the built-in patterns and more.
func maskingWith(t *testing.T, s session.Store, patterns ...string) session.Store {
	t.Helper()
	on := true
	masked, err := redact.FromConfig(s, session.Config{RedactAtCapture: &on, RedactPatterns: patterns})
	must(t, err)
	return masked
}

func maskingTwiceKeepsTheFirstLength(t *testing.T, s session.Store) {
	const text = `{ "b":"first-1", "a":"second-2" }`
	line := map[string]any{"a": "second-2", "b": "first-1"}
	write := func(t *testing.T, s session.Store, sid string) {
		t.Helper()
		for _, w := range lineWrites(s) {
			must(t, w.write(session.TranscriptLine{SessionID: sid + w.name, AccountID: "acc", Agent: session.AgentCodex, Cwd: "/work/shop", Line: line, Original: text}))
		}
	}
	server := maskingWith(t, s, `none`, `second-[0-9]+`)
	write(t, maskingWith(t, server, `first-[0-9]+`), "twice")
	write(t, server, "once")
	write(t, maskingWith(t, s), "never")
	for _, w := range lineWrites(s) {
		eq(t, w.name+" masked twice", original(t, s, w.name, "twice"+w.name),
			session.OriginalLine{Original: `{ "b":"[REDACTED:pattern-1]", "a":"[REDACTED:pattern-2]" }`, OriginalBytes: len(text)})
		eq(t, w.name+" masked once", original(t, s, w.name, "once"+w.name),
			session.OriginalLine{Original: `{ "b":"first-1", "a":"[REDACTED:pattern-2]" }`, OriginalBytes: len(text)})
		eq(t, w.name+" with nothing to mask", original(t, s, w.name, "never"+w.name), session.OriginalLine{Original: text})
	}
}

func secretIsInNeitherCopy(t *testing.T, s session.Store) {
	text := `{ "type":"response_item", "payload":{ "type":"message", "role":"user", "content":[{"type":"input_text","text":"say \"` + ghToken + `\""}] } }`
	var line any
	must(t, json.Unmarshal([]byte(text), &line))
	for _, w := range lineWrites(maskingWith(t, linestore.Wrap(s))) {
		sid := "s-" + w.name
		must(t, w.write(session.TranscriptLine{SessionID: sid, AccountID: "acc", Agent: session.AgentCodex, Cwd: "/work/shop", Line: line, Original: text}))
		raw, err := json.Marshal(rawLine(t, s, w.collection, sid))
		must(t, err)
		if strings.Contains(string(raw), ghToken) {
			t.Errorf("%s: the secret is in the line", w.name)
		}
		eq(t, w.name, original(t, s, w.name, sid),
			session.OriginalLine{Original: strings.ReplaceAll(text, ghToken, "[REDACTED:github-token]"), OriginalBytes: len(text)})
	}
}
