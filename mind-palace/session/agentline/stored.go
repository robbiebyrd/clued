package agentline

import (
	"encoding/json"
	"regexp"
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
// "<name> <arguments as JSON>", see CallInput.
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
			addStep(add, r.Agent, e.Step, end, arguments)
		case e.Action != nil:
			if e.Action.Name != "" { // else it is a result, or adds to a call
				add(callText(r.Agent, e.Action, end, arguments))
			}
			add(e.Action.OutputText())
		case e.Extension != nil:
			add(e.Extension.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func addStep(add func(string), agent string, s *record.Step, end func(string, int) int, arguments func(string) string) {
	in := s.Extensions.Facts().Injected
	cutParts := in != nil && len(in.Kinds) > 0 && !slices.Contains(in.Kinds, record.InjectedAgentMessage)
	calls := s.Actions // one for each action part, in the same order
	for _, p := range s.Content {
		switch {
		case p.Type == record.PartAction && len(calls) > 0:
			add(callText(agent, &calls[0], end, arguments))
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

// CallInput is what a call was given: its arguments as JSON or, of Claude
// Code, whatever it wrote in their place, "null" for nothing. A call of
// another agent without arguments, such as a patch a script applied, reads as
// the files it changes, "" for none.
func CallInput(agent string, a *record.Action) string {
	input := a.RawArguments
	if a.Arguments != nil {
		input = a.Arguments
	} else if input == nil && agent != session.AgentClaudeCode {
		return strings.Join(a.Canonical.ChangedFiles(), ", ")
	}
	return EncodeInput(input, agent == session.AgentClaudeCode)
}

// EncodeInput is the input of a call as JSON. That of Claude Code has <, >
// and & escaped (html), as it always was; of another agent it reads as the
// model wrote it.
func EncodeInput(input any, html bool) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(html)
	_ = enc.Encode(input) // leaves b empty, as json.Marshal does
	return strings.TrimSuffix(b.String(), "\n")
}

// These find base64: long texts in the places where a picture's is, and
// elsewhere what is too long and too mixed to be a word (see isData). A field
// named data can hold a hash too, so its text must be mixed as well.
var (
	pictureAddress = regexp.MustCompile(`(;base64,)[A-Za-z0-9+/_-]{64,}={0,2}`)
	pictureField   = regexp.MustCompile(`\\*"data\\*":\s*\\*"[A-Za-z0-9+/_-]{64,}={0,2}`)
	longData       = regexp.MustCompile(`[A-Za-z0-9+/_-]{256,}={0,2}`)
)

// WithoutPictures is text with each picture written into it as base64
// replaced by "…": a script of Codex's can print the picture of an MCP tool.
// Mask the credentials in the text first, for half of one is not recognised.
func WithoutPictures(text string) string {
	text = pictureAddress.ReplaceAllString(text, "$1…")
	text = pictureField.ReplaceAllStringFunc(text, func(field string) string {
		at := strings.LastIndex(field, `"`) + 1
		if !isMixed(field[at:]) {
			return field
		}
		return field[:at] + "…"
	})
	return longData.ReplaceAllStringFunc(text, func(run string) string {
		if !isData(run) {
			return run
		}
		return "…"
	})
}

// isData tells base64 from a long number, hash, rule or path: it has capital
// and small letters and digits everywhere.
func isData(run string) bool {
	const part = 128
	for ; len(run) >= part; run = run[part:] {
		if !isMixed(run[:part]) {
			return false
		}
	}
	return true
}

func isMixed(text string) bool {
	return strings.ContainsAny(text, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") && strings.ContainsAny(text, "abcdefghijklmnopqrstuvwxyz") &&
		strings.ContainsAny(text, "0123456789")
}

func callText(agent string, a *record.Action, end func(string, int) int, arguments func(string) string) string {
	text := arguments(CallInput(agent, a))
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
