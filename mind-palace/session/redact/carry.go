package redact

import "strings"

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
// structuredPatch, the lines of all its hunks.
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
	if p.open == nil {
		s, _ = replacePrivate(s, privateMark, 0)
		return s
	}
	if p.role == line {
		return p.open.maskLine(s)
	}
	s, p.open.after = replacePrivate(s, privateMark, p.open.after)
	return s
}

// maskLine is maskPrivate for a line of a patch. What says whether the line is
// added, removed or neither stays, so that the patch still counts and shows as
// one. The removed lines and the added ones are each read with the lines
// around them, as the file was and as it is: were they read as one text, the
// closing tag of a removed line would end the span of the line added for it.
func (o *spans) maskLine(s string) string {
	if *o == (spans{}) && !strings.Contains(s, openPrivate) {
		return s
	}
	mark := ""
	if s != "" && strings.IndexByte(` +-\`, s[0]) >= 0 {
		mark, s = s[:1], s[1:]
	}
	masked := s
	switch mark {
	case "-":
		masked, o.before = replacePrivate(s, privateMark, o.before)
	case "+":
		masked, o.after = replacePrivate(s, privateMark, o.after)
	default: // in both texts, and private when it is in either
		masked, _ = replacePrivate(s, privateMark, max(o.before, o.after))
		_, o.before = replacePrivate(s, "", o.before)
		_, o.after = replacePrivate(s, "", o.after)
	}
	return mark + masked
}
