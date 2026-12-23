package agentline

import (
	"encoding/json"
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
// the search.
const InjectedSearchChars = 1024

// inputBytes is where LineText cuts the arguments of a call.
const inputBytes = 500

// LineText is the readable text of the line: its texts, calls and results,
// trimmed, in their order, one per line, without thoughts. A call reads
// "<name> <arguments as JSON>".
func LineText(r Record) string {
	var texts []string
	add := func(text string) {
		if text = strings.TrimSpace(text); text != "" {
			texts = append(texts, text)
		}
	}
	for _, e := range r.Events {
		switch {
		case e.Step != nil:
			addStep(add, e.Step)
		case e.Action != nil:
			if e.Action.Name != "" { // else it is a result, or adds to a call
				add(callText(e.Action))
			}
			add(e.Action.OutputText())
		case e.Extension != nil:
			add(e.Extension.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func addStep(add func(string), s *record.Step) {
	in := s.Extensions.Facts().Injected
	cutParts := in != nil && len(in.Kinds) > 0
	calls := s.Actions // one for each action part, in the same order
	for _, p := range s.Content {
		switch {
		case p.Type == record.PartAction && len(calls) > 0:
			add(callText(&calls[0]))
			calls = calls[1:]
		case p.Text != nil && cutParts:
			add(firstChars(strings.TrimSpace(*p.Text), InjectedSearchChars))
		case p.Text != nil:
			add(*p.Text)
		}
	}
	if s.Compaction != nil {
		add(s.Compaction.Summary)
	}
}

func callText(a *record.Action) string {
	input, _ := json.Marshal(a.Arguments)
	text := string(input)
	if len(text) > inputBytes {
		n := inputBytes
		for n > 0 && !utf8.RuneStart(text[n]) {
			n--
		}
		text = text[:n] + "…"
	}
	return a.Name + " " + text
}

// firstChars is s up to its n-th character.
func firstChars(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
