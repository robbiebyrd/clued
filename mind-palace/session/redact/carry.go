package redact

import (
	"regexp"
	"strings"
)

// spans is how deep in private spans the place is where the next string of a list
// begins: in the text from before an edit and in the one from after it, which
// differ only among the lines of a patch.
type spans struct{ before, after depth }

// place is where a value stands in a record, which decides whether a private
// span that an earlier string opened runs on in it. Value and lineText ask it
// for every string, so that a line and its original text are masked alike. It
// is known from what is around the value, and of the fields beside it only from
// the name of a tool (nameOf): in a text, those that follow are not read yet.
//
// A span is carried from item to item of a list, never from field to field of
// an object: fields have no order, and one can be an id or a type. The strings
// carried through are the items themselves, the field "text" of the items that
// are objects (the content blocks of a message or a tool's result), and, in a
// structuredPatch, the lines of all its hunks. A unified_diff is such lines in
// one string, and the input of Codex's tool apply_patch is a patch with those of
// several files. The input of its tool exec is a script, in which a span never
// ends. Nothing runs on into one of these or out of it.
type place struct {
	role role
	open *spans // of the list, nil where nothing is carried
}

type role int

const (
	alone role = iota
	item       // in a list
	text       // the text of an item
	patch      // a structuredPatch, a list of hunks
	hunk
	lines // the lines of a hunk
	line
	diff       // a unified_diff, the lines of all hunks of one file in one string
	patchInput // what apply_patch is called with, in the event of a hook
	patchText  // the patch in it, or in the call of a rollout
	script     // what exec is called with, in the call of a rollout
	nested     // what another tool is called with, or gave back, which can be JSON (holdsJSON)
	nestedItem // an item of such a list
	nestedText // the text of such an item
)

// items is the place of each item of a list that stands at p.
func (p place) items() place {
	switch p.role {
	case patch:
		return place{hunk, &spans{}}
	case lines:
		return place{line, p.open}
	case nested:
		return place{nestedItem, &spans{}}
	}
	return place{item, &spans{}}
}

// The tools of Codex whose input is not read as other texts are: that of
// patchTool is a patch, that of scriptTool a script, which can call patchTool.
const (
	patchTool  = "apply_patch"
	scriptTool = "exec"
)

// nameOf is the field that names the tool beside the one with key, which holds
// the input of a call: in a rollout {"name": …, "input": …}, in the event of a
// hook {"tool_name": …, "tool_input": {"command": …}}. It is "" for every other
// key. No recorded hook has an event for scriptTool.
func nameOf(key string) string {
	switch key {
	case "input":
		return "name"
	case "tool_input":
		return "tool_name"
	}
	return ""
}

// fieldOf is field for the value under key in x, an object that stands at p.
func (p place) fieldOf(x map[string]any, key string) place {
	tool := ""
	if name := nameOf(key); name != "" {
		tool, _ = x[name].(string)
	}
	return p.field(key, tool)
}

// field is the place of the value under key in an object that stands at p.
// tool is the text under nameOf(key) there, "" for none; one that is neither
// patchTool nor scriptTool can be left out.
func (p place) field(key, tool string) place {
	switch {
	case tool == scriptTool && key == "input":
		return place{role: script}
	case tool == patchTool && key == "input", p.role == patchInput && key == "command":
		return place{role: patchText}
	case tool == patchTool:
		return place{role: patchInput}
	case key == "structuredPatch":
		return place{role: patch}
	case key == "unified_diff": // of a file that Codex changed
		return place{role: diff}
	case p.role == hunk && key == "lines":
		return place{lines, p.open}
	case p.role == item && key == "text":
		return place{text, p.open}
	case p.role == nestedItem && key == "text":
		return place{nestedText, p.open}
	case key == "arguments", key == "input", key == "output":
		return place{role: nested}
	}
	return place{}
}

// maskPrivate replaces the private spans of s, a string at p, with [PRIVATE],
// one mark for a span and those inside it, and notes what it leaves open. A
// string wholly inside a span becomes one mark, so a list keeps its length.
func (p place) maskPrivate(s string) string {
	if p.public(s) {
		return s
	}
	return replace(s, p.cuts(s, privateMark))
}

// cuts are the private spans of s, a string at p, as edits that put mark in
// their place, and note what s leaves open.
func (p place) cuts(s, mark string) (cuts []edit) {
	if p.public(s) {
		return nil
	}
	at := 0
	for i, part := range p.keep(s) {
		if i%2 == 1 {
			cuts = append(cuts, edit{at, at + len(part), mark})
		}
		at += len(part)
	}
	return cuts
}

// public reports a string at p that no private span touches, as almost all.
func (p place) public(s string) bool {
	return !p.inside() && !hasOpenTag(s)
}

// inside reports a place that a span of an earlier string runs on into.
func (p place) inside() bool { return p.open != nil && *p.open != spans{} }

// keep is s, a string at p, in parts: what is around its private spans and, each
// between two of these, the spans (keepPublic). It notes what s leaves open.
func (p place) keep(s string) (kept []string) {
	switch {
	case p.role == diff:
		return keepDiff(s)
	case p.role == patchText:
		return keepPatch(s)
	case p.role == script:
		return keepScript(s)
	case p.open == nil:
		kept, _ = keepPublic(s, depth{})
	case p.role == line:
		return p.open.keepLine(s)
	default:
		kept, p.open.after = keepPublic(s, p.open.after)
	}
	return kept
}

// keepLine is keep for a line of a patch. What says whether the line is
// added, removed or neither stays, so that the patch still counts and shows as
// one. The removed lines and the added ones are each read with the lines
// around them, as the file was and as it is: were they read as one text, the
// closing tag of a removed line would end the span of the line added for it.
func (o *spans) keepLine(s string) (kept []string) {
	mark := lineSign(s)
	s = s[len(mark):]
	switch mark {
	case "-":
		kept, o.before = keepPublic(s, o.before)
	case "+":
		kept, o.after = keepPublic(s, o.after)
	default:
		return o.keepBoth(mark, s)
	}
	kept[0] = mark + kept[0]
	return kept
}

// lineSign is the sign that a line of a patch begins with, "" for none.
func lineSign(s string) string {
	if s != "" && strings.IndexByte(` +-\`, s[0]) >= 0 && !beginsWithTag(s) {
		return s[:1]
	}
	return ""
}

// beginsWithTag reports a line without a sign whose first backslash is that of an
// escaped tag.
func beginsWithTag(s string) bool {
	if s[0] != '\\' {
		return false
	}
	t, found := nextTag(s, 0)
	return found && t.From == 0
}

// keepBoth is keep for a line that is in both texts, and private when it is in
// either. mark is what stands before it and stays.
func (o *spans) keepBoth(mark, s string) (kept []string) {
	kept, _ = keepPublic(s, deeper(o.before, o.after))
	_, o.before = keepPublic(s, o.before)
	_, o.after = keepPublic(s, o.after)
	kept[0] = mark + kept[0]
	return kept
}

// keepLines is keep for a text whose lines are each read by keep. The line
// breaks stay.
func keepLines(s string, keep func(line string) []string) (kept []string) {
	var part strings.Builder // what follows the last private span
	for line := range strings.Lines(s) {
		line, ended := strings.CutSuffix(line, "\n")
		for i, text := range keep(line) {
			if i%2 == 1 { // a span
				kept = append(kept, part.String(), text)
				part.Reset()
				continue
			}
			part.WriteString(text)
		}
		if ended {
			part.WriteByte('\n')
		}
	}
	return append(kept, part.String())
}

// hunkHeader is what begins a hunk of a unified diff. A line of the file can
// follow it, which stands above the hunk; Codex writes none.
var hunkHeader = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+\d+(?:,\d+)? @@(?: |$)`)

// keepDiff is keep for a unified diff: each line is read as one of a patch
// (keepLine), and the line breaks and the headers of the hunks stay, so that the
// diff still parses. What looks like the header of a file is read as a removed
// or an added line: Codex writes none, and "--- a" can be the removed "-- a".
func keepDiff(s string) []string {
	var open spans
	return keepLines(s, func(line string) []string {
		header := strings.TrimSuffix(hunkHeader.FindString(line), " ")
		if header != "" && header == line {
			return []string{line}
		}
		kept := open.keepLine(line[len(header):])
		kept[0] = header + kept[0]
		return kept
	})
}

// keepPatch is keep for a patch in Codex's own format (*** Begin Patch). What
// it takes for a header, a line of a file or neither is what codex.ParsePatch
// does, so that the masked patch has the same files, hunks and lines.
func keepPatch(s string) []string {
	var p patchReader
	return keepLines(s, func(line string) []string {
		line, windows := strings.CutSuffix(line, "\r")
		kept := p.keep(line)
		if windows {
			kept[len(kept)-1] += "\r"
		}
		return kept
	})
}

// patchReader reads the lines of a patch in order.
type patchReader struct {
	open   spans // of the file that the line belongs to
	begun  bool  // between *** Begin Patch and *** End Patch
	update bool  // in the part of a file that is changed
	inHunk bool  // after a line of that file, where a header is not indented
}

// updateFile begins the part of a file that is changed, and patchHeaders are
// all headers with a text after them. A span ends with the part of its file.
const updateFile = "*** Update File: "

var patchHeaders = []struct {
	text string
	file bool // it begins the part of a file
}{
	{updateFile, true}, {"*** Add File: ", true}, {"*** Delete File: ", true},
	{"*** Move to: ", false}, {"*** End of File", false}, {"*** Environment ID:", false},
}

// patchHunk is what begins a hunk; codex.ParsePatch reads a single @ as the sign
// of an unchanged line.
var patchHunk = regexp.MustCompile(`^@(?:@ ?)?`)

// keep is what is public of a line. The lines of a file that is changed are
// read as those of a diff are; in the part of a new file, and around the patch,
// there is one text. A blank line stays: it has no sign that could.
func (p *patchReader) keep(line string) (kept []string) {
	if header := p.header(line); header != "" {
		// A name is a text of its own, as it is in agent_event.
		kept, _ = keepPublic(line[len(header):], depth{})
		kept[0] = header + kept[0]
		return kept
	}
	if line == "" || !p.update && strings.TrimSpace(line) == "" {
		return []string{line}
	}
	if line[0] == '@' { // what follows @@ is a line that stands above the hunk
		p.inHunk = !strings.HasPrefix(line, "@@")
		mark := patchHunk.FindString(line)
		if mark == line {
			return []string{line}
		}
		return p.open.keepBoth(mark, line[len(mark):])
	}
	if p.update {
		p.inHunk = true
		return p.open.keepLine(line)
	}
	text := strings.TrimPrefix(line, "+")
	return p.open.keepBoth(line[:len(line)-len(text)], text)
}

// The lines around the parts of a patch.
const patchBegin, patchEnd = "*** Begin Patch", "*** End Patch"

// header is what a line that is none of a file begins with, "" for any other.
func (p *patchReader) header(line string) string {
	text, from := line, 0
	if !p.inHunk {
		text = strings.TrimSpace(line)
		from = strings.Index(line, text)
	}
	switch trimmed := strings.TrimSpace(text); {
	case !strings.HasPrefix(text, "*** "):
		return ""
	case !p.begun:
		if trimmed != patchBegin {
			return ""
		}
		p.begun = true
		return line
	case trimmed == patchEnd:
		p.begun, p.update, p.inHunk = false, false, false
		return line
	}
	for _, h := range patchHeaders {
		if strings.HasPrefix(text, h.text) {
			if h.file {
				p.open, p.update, p.inHunk = spans{}, h.text == updateFile, false
			}
			return line[:from+len(h.text)]
		}
	}
	return ""
}

// keepScript is keep for a script: its first private span has no end. A
// patch in the script can hold the closing tag in a removed line, and which of its
// strings is a patch only running it would tell.
func keepScript(s string) []string {
	for t := range PrivateTags(s) {
		if !t.Close {
			return []string{s[:t.From], s[t.From:], ""}
		}
	}
	return []string{s}
}

// Place is where a value stands in a record, for a reader that walks one as
// Value does and wants to know what is private in it: Items and Field are the
// places of what is in the value. The zero Place is that of a record, or of a
// string alone. The strings of a list are read in its order, each once.
type Place struct{ at place }

// Items is the place of each item of a list at p.
func (p Place) Items() Place { return Place{p.at.items()} }

// Field is the place of the value under key in x, an object at p.
func (p Place) Field(x map[string]any, key string) Place { return Place{p.at.fieldOf(x, key)} }

// Text is the string s at p.
func (p Place) Text(s string) Text {
	t := Text{Public: s, whole: s, cuts: p.at.cuts(s, privateMark), role: p.at.role}
	if len(t.cuts) == 0 {
		return t
	}
	t.spans = t.inPublic(t.cuts)
	t.Public = withoutCuts(s, t.cuts)
	return t
}

// Text is a string of a record without its private spans, tags included.
type Text struct {
	Public string
	spans  []edit // the marks of the spans in it
	whole  string // the string itself
	cuts   []edit // its spans, with their marks
	role   role
}

// withoutCuts is s without its spans.
func withoutCuts(s string, cuts []edit) string {
	var b strings.Builder
	at := 0
	for _, cut := range cuts {
		b.WriteString(s[at:cut.from])
		at = cut.to
	}
	b.WriteString(s[at:])
	return b.String()
}

// inPublic are edits of t.whole, which hide its spans whole or not at all, as
// edits of t.Public.
func (t Text) inPublic(edits []edit) []edit {
	out := make([]edit, 0, len(edits))
	i, gone := 0, 0 // the spans before a place, and their bytes
	public := func(at int) int {
		for i < len(t.cuts) && t.cuts[i].to <= at {
			gone += t.cuts[i].to - t.cuts[i].from
			i++
		}
		return at - gone
	}
	for _, e := range edits {
		from := public(e.from)
		out = append(out, edit{from, public(e.to), e.mark})
	}
	return out
}
