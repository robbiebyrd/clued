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
			of := fmt.Sprintf("%s/%s/%s/%d", account, sid, subagent, seq)
			line, text := map[string]any{"of": of}, `{"of":"`+of+`"}`
			if seq == 2 {
				text = "" // a line without an original
			}
			if subagent == "" {
				must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: sid, Seq: seq, AccountID: account, Line: line, Original: text, OriginalBytes: seq}}))
				continue
			}
			must(t, s.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: sid, SubagentID: subagent, Seq: seq, AccountID: account, Line: line, Original: text, OriginalBytes: seq}))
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
	for seq, size := range []int{5 * mib, 2 * mib, 2 * mib, 2} {
		l := withText(t, codexLine("big", seq), `"`+strings.Repeat("x", size-2)+`"`)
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

// withText is l as the line whose exact text is text.
func withText(t *testing.T, l session.TranscriptLine, text string) session.TranscriptLine {
	t.Helper()
	l.Line, l.Original = nil, text
	must(t, json.Unmarshal([]byte(text), &l.Line))
	return l
}

// staleOriginalReadsAsEmpty: a server from before the original text writes a
// line again and leaves the text of the earlier line beside it. That text may
// hold what the line masks now, so it is not given back as the line's.
func staleOriginalReadsAsEmpty(t *testing.T, s session.Store) {
	const text = `{ "z":[1,2.50,-0.0,1e21,true,null,[],{}], "a":{ "n":12345678901234567890, "s":"\u00e9\n<b>" } }`
	for _, w := range lineWrites(s) {
		sid := "s-" + w.name
		own := withText(t, codexLine(sid, 0), text)
		must(t, w.write(own))
		stale := func(seq int, line any, original string) {
			l := codexLine(sid, seq)
			l.Line, l.Original = line, original
			must(t, w.write(l))
		}
		stale(1, map[string]any{"a": "[MASKED]"}, `{"a":"secret"}`)
		stale(2, map[string]any{"a": "x"}, `{"a":"x","b":null}`)
		stale(3, map[string]any{"raw": "no JSON"}, "no JSON")
		// Its size does not end the answer either.
		stale(4, map[string]any{}, `"`+strings.Repeat("x", session.MaxOriginalBytes)+`"`)
		must(t, w.write(withText(t, codexLine(sid, 5), codexText)))
		eq(t, w.name, originalsOf(s, "acc", w.name, sid), []session.OriginalLine{
			{Original: text, OriginalBytes: 40}, {Seq: 1}, {Seq: 2}, {Seq: 3}, {Seq: 4}, {Seq: 5, Original: codexText, OriginalBytes: 40}})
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

// writtenAs is the subagent whose lines each write of lineWrites stores, none
// for the transcript.
var writtenAs = map[string]string{"UpsertSubagentLine": "one", "UpsertSubagentLines": "many"}

// original is the original text of the one line that the write w stored.
func original(t *testing.T, s session.Store, w, sid string) session.OriginalLine {
	t.Helper()
	lines := originalsOf(s, "acc", w, sid)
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

// secretIsInNeitherCopy: whatever a credential stands behind or in, the text
// decodes to the masked line. The writer masks, and so does the store it
// writes to, as a client and its server do.
func secretIsInNeitherCopy(t *testing.T, s session.Store) {
	const mask = "[REDACTED:github-token]"
	for name, c := range map[string]struct{ text, want string }{
		"in a text": {`{ "type":"response_item", "payload":{ "text":"say \"SECRET\"" } }`, `{ "type":"response_item", "payload":{ "text":"say \"MASK\"" } }`},
		"after a written escape": {`{ "n":1.0, "payload":{ "arguments":"{\"cmd\":\"a\\nSECRET\\u000aSECRET %0ASECRET\"}" } }`,
			`{ "n":1.0, "payload":{ "arguments":"{\"cmd\":\"a\\nMASK\\u000aMASK %0AMASK\"}" } }`},
		"in keys": {`{ "payload":{ "SECRETb":{"SECRET":"SECRET"}, "a\\nSECRET":1, "SECRETa":2, "MASK":3 } }`,
			`{ "payload":{ "MASK (3)":{"MASK":"MASK"}, "a\\nMASK":1, "MASK (2)":2, "MASK":3 } }`},
		"in private spans": {`{ "a":"<private>SECRET</private> b <private>SECRET\nc", "<private>1":1, "<private>2":2 }`, `{ "a":"[PRIVATE] b [PRIVATE]", "[PRIVATE]":1, "[PRIVATE] (2)":2 }`},
		"in a span over several strings": {`{ "command":["a","<private>b","SECRET","c</private> d"], "content":[{ "text":"<private>", "id":"i" },{ "id":"j", "text":"SECRET" }], "z":"e" }`,
			`{ "command":["a","[PRIVATE]","[PRIVATE]","[PRIVATE] d"], "content":[{ "text":"[PRIVATE]", "id":"i" },{ "id":"j", "text":"[PRIVATE]" }], "z":"e" }`},
		"in a diff whose removed line closes the span": {`{ "changes":{ "/a":{ "unified_diff":"@@ -1,2 +1,3 @@\n <private>\n-SECRET</private>\n+SECRET\n+SECRET</private> b\n", "type":"update" } } }`,
			`{ "changes":{ "/a":{ "unified_diff":"@@ -1,2 +1,3 @@\n [PRIVATE]\n-[PRIVATE]\n+[PRIVATE]\n+[PRIVATE] b\n", "type":"update" } } }`},
		"in a patch whose removed line closes the span": {`{ "type":"response_item", "payload":{ "type":"custom_tool_call", "name":"apply_patch", "input":"*** Begin Patch\n*** Update File: a\n@@\n <private>\n-SECRET</private>\n+SECRET\n+SECRET</private> b\n*** End Patch\n" } }`,
			`{ "type":"response_item", "payload":{ "type":"custom_tool_call", "name":"apply_patch", "input":"*** Begin Patch\n*** Update File: a\n@@\n [PRIVATE]\n-[PRIVATE]\n+[PRIVATE]\n+[PRIVATE] b\n*** End Patch\n" } }`},
		"in a script with a patch whose removed line closes the span": {`{ "type":"response_item", "payload":{ "type":"custom_tool_call", "input":"const p = \"*** Begin Patch\\n*** Update File: a\\n@@\\n <private>\\n-SECRET</private>\\n+SECRET\\n+SECRET\\n*** End Patch\";\ntext(await tools.apply_patch(p)); // SECRET", "name":"exec" }, "ordinal":1.0 }`,
			`{ "type":"response_item", "payload":{ "type":"custom_tool_call", "input":"const p = \"*** Begin Patch\\n*** Update File: a\\n@@\\n [PRIVATE]", "name":"exec" }, "ordinal":1.0 }`},
		"in private spans whose tags are escaped": {`{ "type":"response_item", "payload":{ "type":"function_call", "name":"exec_command", "arguments":"{\"cmd\":\"a \\u003cprivate\\u003eSECRET\\u003c/private\\u003e b\",\"n\":1.0}" }, "ordinal":1.0 }`,
			`{ "type":"response_item", "payload":{ "type":"function_call", "name":"exec_command", "arguments":"{\"cmd\":\"a [PRIVATE] b\",\"n\":1.0}" }, "ordinal":1.0 }`},
		"in a value written over": {`{ "a":"SECRET", "b":{"SECRET":1}, "a":"kept", "b":2 }`, `{ "a":"MASK", "b":{"MASK":1}, "a":"kept", "b":2 }`},
		"beside half a character": {`{ "a":"\ud800", "b":"\udc00 SECRET" }`, "{ \"a\":\"\\ud800\", \"b\":\"\ufffd MASK\" }"},
		"beside damaged UTF-8":    {"{ \"a\":\"\xff SECRET\" }", ""},
		"in damaged UTF-8":        {"{ \"a\":\"SEC\xffRET SECRET\" }", ""},
	} {
		text := strings.NewReplacer("SECRET", ghToken, "MASK", mask).Replace(c.text)
		want := session.OriginalLine{Original: strings.ReplaceAll(c.want, "MASK", mask), OriginalBytes: len(text)}
		if c.want == "" {
			want = session.OriginalLine{} // the line is kept without its text
		}
		var line any
		must(t, json.Unmarshal([]byte(text), &line))
		for _, w := range lineWrites(maskingWith(t, maskingWith(t, linestore.Wrap(s)))) {
			sid := name + " " + w.name
			must(t, w.write(session.TranscriptLine{SessionID: sid, AccountID: "acc", Agent: session.AgentCodex, Cwd: "/work/shop", Line: line, Original: text}))
			stored := rawLine(t, s, w.collection, sid)
			if all, err := json.Marshal(stored); err != nil || strings.Contains(string(all), ghToken) {
				t.Errorf("%s: the secret is in the line, %v", sid, err)
			}
			got := original(t, s, w.name, sid)
			eq(t, sid, got, want)
			if got.Original == "" {
				continue
			}
			raw, err := json.Marshal(stored["line"])
			must(t, err)
			var a, b any
			must(t, json.Unmarshal(raw, &a))
			must(t, json.Unmarshal([]byte(got.Original), &b))
			eq(t, sid+": what the text decodes to", b, a)
		}
	}
}
