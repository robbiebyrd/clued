package redact

import (
	"iter"
	"regexp"
	"strings"
)

// PrivateTag is a tag of a private span: text[From:To] of the text it is in.
type PrivateTag struct {
	From, To int
	Close    bool // it is a closing tag
	// Escaped is set when it is not written as <private> or </private>: a sign
	// of it is an escape of JSON or a program, as in the arguments of a call,
	// which are JSON in a string, or in a script. The sign < can be written
	// \u003c, \u{3c}, \x3c or \74, > and the / of a closing tag in the same ways,
	// and / as \/ too, each behind any number of backslashes: a text in a text in
	// a text has more of them. They all belong to the tag. The word is as it is.
	Escaped bool
}

// PrivateTags are the tags in s, in order, however they are written.
func PrivateTags(s string) iter.Seq[PrivateTag] {
	return func(yield func(PrivateTag) bool) {
		for at := 0; ; {
			t, found := nextTag(s, at)
			if !found || !yield(t) {
				return
			}
			at = t.To
		}
	}
}

const tagWord = "private"

// What stands before the word of a tag, with the sign of a closing one as its
// group, and after it.
var (
	tagStart = regexp.MustCompile(`(?:<|\\+(?:u003[cC]|u\{0*3[cC]\}|x3[cC]|0?74))(/|\\+(?:/|u002[fF]|u\{0*2[fF]\}|x2[fF]|0?57))?$`)
	tagEnd   = regexp.MustCompile(`^\\+(?:u003[eE]|u\{0*3[eE]\}|x3[eE]|0?76)`)
)

// nextTag is the first tag of s[from:]. A text without the word is searched
// once, and every byte of any other is read a fixed number of times.
func nextTag(s string, from int) (tag PrivateTag, found bool) {
	for at := from; ; {
		word := strings.Index(s[at:], tagWord)
		if word < 0 {
			return PrivateTag{}, false
		}
		word += at
		at = word + len(tagWord)
		end := at
		switch {
		case strings.HasPrefix(s[at:], ">"):
			end++
		case strings.HasPrefix(s[at:], `\`):
			end += len(tagEnd.FindString(s[at:]))
		}
		if end == at {
			continue
		}
		if s[at] == '>' { // most tags have no escape
			before := s[from:word]
			if strings.HasSuffix(before, "<") {
				return PrivateTag{From: word - 1, To: end}, true
			}
			if strings.HasSuffix(before, "</") {
				return PrivateTag{From: word - 2, To: end, Close: true}, true
			}
		}
		start := word
		for start > from && inTagStart(s[start-1]) {
			start--
			if s[start] == '<' {
				break
			}
		}
		m := tagStart.FindStringSubmatchIndex(s[start:word])
		if m == nil {
			continue
		}
		return PrivateTag{From: start + m[0], To: end, Close: m[2] >= 0, Escaped: true}, true
	}
}

// inTagStart reports whether tagStart can match c.
func inTagStart(c byte) bool {
	return '0' <= c && c <= '9' || strings.IndexByte(`<\/ux{}cCfF`, c) >= 0
}

// hasTag reports whether s has a tag.
func hasTag(s string) bool {
	_, found := nextTag(s, 0)
	return found
}

// hasOpenTag reports whether s has an opening tag.
func hasOpenTag(s string) bool {
	for t := range PrivateTags(s) {
		if !t.Close {
			return true
		}
	}
	return false
}

// depth is how many private spans are open at a place of a text: by all tags,
// and by those that are written as they are alone. The place is private when
// either says so. An escaped closing tag so never ends a span that <private>
// began: it can be a text in the span that only names the tag, and what follows
// it would be stored in clear.
type depth struct{ all, literal int }

func (d depth) private() bool { return d.all > 0 || d.literal > 0 }

// after is the depth behind t. A closing tag that no opening tag precedes is
// text.
func (d depth) after(t PrivateTag) depth {
	by := 1
	if t.Close {
		by = -1
	}
	d.all = max(d.all+by, 0)
	if !t.Escaped {
		d.literal = max(d.literal+by, 0)
	}
	return d
}

// deeper is the depth of a place that is private where it is so in a or in b.
func deeper(a, b depth) depth {
	return depth{max(a.all, b.all), max(a.literal, b.literal)}
}

// privateSpan is a span of a text: text[from:to] with its tags, and
// text[inFrom:inTo] without. A tag that is not in the text is empty.
type privateSpan struct{ from, inFrom, inTo, to int }

// privateSpans are the private spans of s, which begins at depth d, and the
// depth at its end. Spans nest: one runs from the first opening tag to the
// closing tag that pairs with it, or to the end of s when none does.
func privateSpans(s string, d depth) (spans []privateSpan, end depth) {
	var span privateSpan
	for t := range PrivateTags(s) {
		was := d.private()
		d = d.after(t)
		switch {
		case !was && d.private():
			span = privateSpan{from: t.From, inFrom: t.To}
		case was && !d.private():
			span.inTo, span.to = t.From, t.To
			spans = append(spans, span)
		}
	}
	if d.private() {
		span.inTo, span.to = len(s), len(s)
		spans = append(spans, span)
	}
	return spans, d
}
