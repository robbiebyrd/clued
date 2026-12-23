package agentline

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

// OfDoc is the neutral record of a stored or listed line, decoded from its
// agent, seq and line. A document that names no agent is Claude Code's.
func OfDoc(d session.Doc) Record {
	agent, _ := d.String("agent")
	return Decode(agent, d.Int("seq"), d["line"])
}

// InjectedSearchChars is how many characters of a part the harness added,
// one with kinds, LineText takes: such instructions would otherwise crowd
// the search. A message between agents is none and is taken whole.
const InjectedSearchChars = 1024

// inputBytes is where LineText cuts the arguments of a call.
const inputBytes = 500

// LineText is the readable text of the line: its texts, calls and results,
// trimmed, in their order, one per line, without thoughts. A call reads
// "<name> <arguments as JSON>".
func LineText(r Record) string {
	return LineTextCut(r, func(_ string, at int) int { return at }, func(encoded string) string { return encoded })
}

// LineTextCut is LineText for a caller that must not split some words of it:
// a text LineText cuts at byte at is cut at end(text, at) instead. The
// arguments of a call, encoded as JSON, are replaced by arguments(encoded)
// before the cut, because an escape such as \n hides where a word starts.
func LineTextCut(r Record, end func(text string, at int) int, arguments func(encoded string) string) string {
	var texts []string
	add := func(text string) {
		if text = strings.TrimSpace(text); text != "" {
			texts = append(texts, text)
		}
	}
	for _, e := range r.Events {
		switch {
		case e.Step != nil:
			addStep(add, e.Step, end, arguments)
		case e.Action != nil:
			if e.Action.Name != "" { // else it is a result, or adds to a call
				add(callText(e.Action, end, arguments))
			}
			add(e.Action.OutputText())
		case e.Extension != nil:
			add(e.Extension.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func addStep(add func(string), s *record.Step, end func(string, int) int, arguments func(string) string) {
	in := s.Extensions.Facts().Injected
	cutParts := in != nil && len(in.Kinds) > 0 && !slices.Contains(in.Kinds, record.InjectedAgentMessage)
	calls := s.Actions // one for each action part, in the same order
	for _, p := range s.Content {
		switch {
		case p.Type == record.PartAction && len(calls) > 0:
			add(callText(&calls[0], end, arguments))
			calls = calls[1:]
		case p.Text != nil && cutParts:
			text := strings.TrimSpace(*p.Text)
			if at := charsLen(text, InjectedSearchChars); at < len(text) {
				text = text[:end(text, at)]
			}
			add(text)
		case p.Text != nil:
			add(*p.Text)
		}
	}
	if s.Compaction != nil {
		add(s.Compaction.Summary)
	}
}

func callText(a *record.Action, end func(string, int) int, arguments func(string) string) string {
	input, _ := json.Marshal(a.Arguments)
	text := arguments(string(input))
	if len(text) > inputBytes {
		at := inputBytes
		for at > 0 && !utf8.RuneStart(text[at]) {
			at--
		}
		text = text[:end(text, at)] + "…"
	}
	return a.Name + " " + text
}

// charsLen is the length in bytes of the first n characters of s.
func charsLen(s string, n int) int {
	for i := range s {
		if n == 0 {
			return i
		}
		n--
	}
	return len(s)
}
