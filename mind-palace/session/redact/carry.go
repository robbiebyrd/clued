package redact

import (
	"regexp"
	"strings"
)

// spans is how many private spans are open where the next string of a list
// begins: in the text from before an edit and in the one from after it, which
// differ only among the lines of a patch.
type spans struct{ before, after int }

// place is where a value stands in a record, which decides whether a private
// span that an earlier string opened runs on in it. Value and lineText ask it
// for every string, so that a line and its original text are masked alike. It
// is known from what is around the value alone: in a text, the fields that
// follow are not read yet.
//
// A span is carried from item to item of a list, never from field to field of
// an object: fields have no order, and one can be an id or a type. The strings
// carried through are the items themselves, the field "text" of the items that
// are objects (the content blocks of a message or a tool's result), and, in a
// structuredPatch, the lines of all its hunks. A unified_diff is such lines in
// one string; nothing runs on into it or out of it.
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
	diff // a unified_diff, the lines of all hunks of one file in one string
)

// items is the place of each item of a list that stands at p.
func (p place) items() place {
	switch p.role {
	case patch:
		return place{hunk, &spans{}}
	case lines:
		return place{line, p.open}
	}
	return place{item, &spans{}}
}

// field is the place of the value under key in an object that stands at p.
func (p place) field(key string) place {
	switch {
	case key == "structuredPatch":
		return place{role: patch}
	case key == "unified_diff": // of a file that Codex changed
		return place{role: diff}
	case p.role == hunk && key == "lines":
		return place{lines, p.open}
	case p.role == item && key == "text":
		return place{text, p.open}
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
	return strings.Join(p.keep(s), privateMark)
}

// public reports a string at p that no private span touches, as almost all.
func (p place) public(s string) bool {
	return (p.open == nil || *p.open == spans{}) && !strings.Contains(s, openPrivate)
}

// keep is what is around the private spans of s, a string at p (keepPublic),
// and notes what s leaves open.
func (p place) keep(s string) (kept []string) {
	switch {
	case p.role == diff:
		return keepDiff(s)
	case p.open == nil:
		kept, _ = keepPublic(s, 0)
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
	mark := ""
	if s != "" && strings.IndexByte(` +-\`, s[0]) >= 0 {
		mark, s = s[:1], s[1:]
	}
	switch mark {
	case "-":
		kept, o.before = keepPublic(s, o.before)
	case "+":
		kept, o.after = keepPublic(s, o.after)
	default: // in both texts, and private when it is in either
		kept, _ = keepPublic(s, max(o.before, o.after))
		_, o.before = keepPublic(s, o.before)
		_, o.after = keepPublic(s, o.after)
	}
	kept[0] = mark + kept[0]
	return kept
}

// hunkHeader is what begins a hunk of a unified diff. A line of the file can
// follow it, which stands above the hunk; Codex writes none.
var hunkHeader = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+\d+(?:,\d+)? @@(?: |$)`)

// keepDiff is keep for a unified diff: each line is read as one of a patch
// (keepLine), and the line breaks and the headers of the hunks stay, so that the
// diff still parses. What looks like the header of a file is read as a removed
// or an added line: Codex writes none, and "--- a" can be the removed "-- a".
func keepDiff(s string) (kept []string) {
	var (
		open spans
		part strings.Builder // what follows the last private span
	)
	for line := range strings.Lines(s) {
		line, ended := strings.CutSuffix(line, "\n")
		header := strings.TrimSuffix(hunkHeader.FindString(line), " ")
		part.WriteString(header)
		if line = line[len(header):]; line != "" || header == "" {
			for i, public := range open.keepLine(line) {
				if i > 0 {
					kept = append(kept, part.String())
					part.Reset()
				}
				part.WriteString(public)
			}
		}
		if ended {
			part.WriteByte('\n')
		}
	}
	return append(kept, part.String())
}

// Place is where a value stands in a record, for a reader that walks one as
// Value does and wants to know what is private in it: Items and Field are the
// places of what is in the value. The zero Place is that of a record, or of a
// string alone. The strings of a list are read in its order, each once.
type Place struct{ at place }

// Items is the place of each item of a list at p.
func (p Place) Items() Place { return Place{p.at.items()} }

// Field is the place of the value under key in an object at p.
func (p Place) Field(key string) Place { return Place{p.at.field(key)} }

// Text is the string s at p.
func (p Place) Text(s string) Text {
	if p.at.public(s) {
		return Text{Public: s}
	}
	kept := p.at.keep(s)
	t := Text{Public: strings.Join(kept, "")}
	at := 0
	for _, part := range kept[:len(kept)-1] {
		at += len(part)
		t.spans = append(t.spans, edit{at, at, privateMark})
	}
	return t
}

// Text is a string of a record without its private spans, tags included.
type Text struct {
	Public string
	spans  []edit // the marks of the spans in it
}
