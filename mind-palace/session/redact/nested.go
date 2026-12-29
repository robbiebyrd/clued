package redact

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// holdsJSON reports a place where clued itself decodes a string that is a JSON
// object (codex.arguments and codex.structured): what a call is given, in
// "arguments" or "input", and what it gave back, in "output" as one text or as
// the texts of a list. It is known by the key alone, as a unified_diff is.
func (p place) holdsJSON() bool {
	switch p.role {
	case nested, nestedItem, nestedText, patchText, script:
		return true
	}
	return false
}

// nestedString is a string or a key, with an escape in it, of a JSON object that
// is itself held in a string: text is what it stands for.
type nestedString struct {
	text    string
	from    int // where it begins in the object, after its quote
	escapes []escape
}

// escape is one of a nestedString, a surrogate pair included: from and to are its
// place in the object, and at and end that of what it stands for in the text.
type escape struct{ from, to, at, end int }

// nestedStrings are the strings of s, a JSON object, whose text is not what s
// holds. ok is false for a text without any and for one that is no JSON object.
func nestedStrings(s string) (found []nestedString, ok bool) {
	if strings.IndexByte(s, '\\') < 0 || !isObject(s) {
		return nil, false
	}
	for at := 0; ; {
		quote := strings.IndexByte(s[at:], '"')
		if quote < 0 {
			return found, true
		}
		from := at + quote + 1
		at = stringEnd(s, from-1)
		if raw := s[from : at-1]; strings.IndexByte(raw, '\\') >= 0 {
			found = append(found, decodeNested(raw, from))
		}
	}
}

// isObject reports whether s is a JSON object.
func isObject(s string) bool {
	return strings.HasPrefix(strings.TrimLeft(s, " \t\r\n"), "{") && json.Valid([]byte(s))
}

// decodeNested decodes raw, what the quotes of a valid JSON string hold, as
// encoding/json does. It begins at from in the object.
func decodeNested(raw string, from int) nestedString {
	n := nestedString{from: from, escapes: make([]escape, 0, strings.Count(raw, `\`))}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; ; {
		next := strings.IndexByte(raw[i:], '\\')
		if next < 0 {
			b.WriteString(raw[i:])
			n.text = b.String()
			return n
		}
		b.WriteString(raw[i : i+next])
		i += next
		e := escape{from: from + i, at: b.Len()}
		switch c := raw[i+1]; c {
		case 'u':
			r := codeUnit(raw[i:])
			i += 6
			if utf16.IsSurrogate(r) {
				pair := utf8.RuneError
				if strings.HasPrefix(raw[i:], `\u`) {
					pair = utf16.DecodeRune(r, codeUnit(raw[i:]))
				}
				if r = pair; r != utf8.RuneError {
					i += 6
				}
			}
			b.WriteRune(r)
		default:
			if at := strings.IndexByte("bfnrt", c); at >= 0 {
				c = "\b\f\n\r\t"[at]
			}
			b.WriteByte(c)
			i += 2
		}
		e.to, e.end = from+i, b.Len()
		n.escapes = append(n.escapes, e)
	}
}

// codeUnit is the number of the escape \uXXXX that s begins with.
func codeUnit(s string) rune {
	n, _ := strconv.ParseUint(s[2:6], 16, 16)
	return rune(n)
}

// inObject is the edits of n.text, in order, as edits of the object. One that
// begins or ends in what an escape stands for takes the whole escape. One that
// hides nothing is left out.
func (n nestedString) inObject(edits []edit) (out []edit) {
	i, shift := 0, n.from // from a place in the text to that in the object, before escape i
	pass := func(at int) {
		for ; i < len(n.escapes) && n.escapes[i].end <= at; i++ {
			shift = n.escapes[i].to - n.escapes[i].end
		}
	}
	for _, e := range edits {
		if e.from == e.to {
			continue
		}
		pass(e.from)
		from := e.from + shift
		if i < len(n.escapes) && n.escapes[i].at < e.from {
			from = n.escapes[i].from
		}
		pass(e.to)
		to := e.to + shift
		if i < len(n.escapes) && n.escapes[i].at < e.to {
			to = n.escapes[i].to
		}
		out = append(out, edit{from, to, e.mark})
	}
	return out
}

// nestedEdits are the replacements in s, a string at a place that holdsJSON, and
// the names of the rules that fired. The rules run on s as it is, as on any
// string, and on the text of each string in it that has an escape; what either
// finds is masked. They do not run on the decoded object as one text: a match
// from one of its strings into the next would take the quotes between them. ok
// is false for a string that is not such an object, which is masked as any other.
func nestedEdits(rules []Rule, s string) (edits []edit, fired []string, ok bool) {
	found, ok := nestedStrings(s)
	if !ok {
		return nil, nil, false
	}
	var inside []edit
	for _, n := range found {
		_, done, names := follow(rules, n.text, nil)
		fired = append(fired, names...)
		inside = append(inside, n.inObject(done)...)
	}
	_, edits, names := follow(rules, s, nil)
	return union(wholeEscapes(edits, found), inside), Merge(fired, names), true
}

// wholeEscapes is edits, in order, of the object that the strings are in, where
// each that begins or ends inside an escape takes all of it: what is left of
// \nme@host without nme@host is a backslash that makes the object invalid. An
// edit that hides nothing goes before the escape.
func wholeEscapes(edits []edit, found []nestedString) []edit {
	if len(edits) == 0 {
		return nil
	}
	var escapes []escape
	for _, n := range found {
		escapes = append(escapes, n.escapes...)
	}
	out, i := slices.Clone(edits), 0
	around := func(at int) (escape, bool) { // the escape that has at inside it
		for i < len(escapes) && escapes[i].to <= at {
			i++
		}
		if i < len(escapes) && escapes[i].from < at {
			return escapes[i], true
		}
		return escape{}, false
	}
	for j, e := range edits {
		if in, is := around(e.from); is {
			out[j].from = in.from
			if e.from == e.to {
				out[j].to = in.from
				continue
			}
		}
		if in, is := around(e.to); is {
			out[j].to = in.to
		}
	}
	return out
}

// union is the edits of a and b, of the same text, as one list in order. Those
// that overlap become one, over all that they hide, with the mark of the longest,
// that of a when they are as long: what b finds within an edit of a changes
// nothing.
func union(a, b []edit) (out []edit) {
	all := slices.Concat(a, b)
	slices.SortStableFunc(all, func(x, y edit) int { return x.from - y.from })
	longest := 0
	for _, e := range all {
		n := e.to - e.from
		if last := len(out) - 1; last >= 0 && e.from < out[last].to {
			out[last].to = max(out[last].to, e.to)
			if n > longest {
				out[last].mark, longest = e.mark, n
			}
			continue
		}
		out, longest = append(out, e), n
	}
	return out
}
