package redact

import (
	"cmp"
	"slices"
	"sort"
	"strings"
)

// maskTagged masks s, a string of role at in which a tag stands: its private spans,
// which are cuts with the mark that each gets, and what the rules find. done are
// the edits of s that make the result. The rules read s three times, and what
// is hidden is all that one of the readings or a span hides:
//
//   - with the marks of the spans in it, as a text without a tag is read;
//   - without its tags, but with what they hold: a credential that somebody
//     wrote a tag into, https://me:pa<private>ss@host, is one again;
//   - as it is, for a rule that matches the signs of a tag too.
//
// No order of spans and rules alone would do. After the spans a rule does not
// know what is left of a credential, and before them it can take the opening tag
// with it, and the rest of the span would show.
//
// Something that a span hides whole keeps the mark of the span, and a span
// within a match gets that of the rule, as ever. Of two that overlap otherwise
// both marks stand side by side, in the order of the text.
func maskTagged(rules []Rule, s string, cuts []edit, at role) (masked string, done []edit, fired []string) {
	if len(cuts) > 0 {
		fired = []string{PrivateRule}
	}
	_, seen, names := read(rules, s, cuts, at)
	fired = append(fired, names...)
	more := unseen(rules, s, at, len(cuts) > 0, seen)
	fired = append(fired, shown(rules, more)...)
	masked, done = compose(s, nil, merge(seen, more))
	if len(more) == 0 && (len(done) == 0 || !hasTag(masked)) {
		return masked, done, distinct(fired)
	}
	// A mark can complete a credential around it, so the rules read a result that
	// is new to them again: one with other marks than theirs, or with a closing tag
	// that is text. What they find in a mark alone is nothing of s, and a pattern
	// that matches nothing at all would do so between all letters of a mark.
	rules = slices.DeleteFunc(slices.Clone(rules), func(rule Rule) bool { return rule.Re != nil && rule.Re.MatchString("") })
	for range 2 {
		if more = unseen(rules, masked, at, true, marksOf(done)); len(more) == 0 {
			break
		}
		fired = append(fired, shown(rules, more)...)
		masked, done = compose(masked, done, merge(nil, more))
	}
	return masked, done, distinct(fired)
}

// shown are the names of the rules whose mark one of the edits has.
func shown(rules []Rule, edits []edit) (names []string) {
	for _, rule := range rules {
		if slices.ContainsFunc(edits, func(e edit) bool { return strings.Contains(e.mark, "[REDACTED:"+rule.Name+"]") }) {
			names = append(names, rule.Name)
		}
	}
	return names
}

// marksOf are the places of the marks in the text that the edits make.
func marksOf(edits []edit) []edit {
	out := make([]edit, len(edits))
	shift := 0
	for i, e := range edits {
		out[i] = edit{from: e.from + shift, to: e.from + shift + len(e.mark)}
		shift += len(e.mark) - e.to + e.from
	}
	return out
}

// distinct is names without those that an earlier one is the same as.
func distinct(names []string) []string {
	var out []string
	for _, name := range names {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// unseen are the matches that the rules have in s without its tags and, when raw
// is set, as it is, as edits of s, but for those that the edits seen hide already.
// In a text of lines a match is masked line by line, so that a patch keeps its
// lines and what begins them, as it does with a span, and in a JSON object string
// by string, so that it stays one.
func unseen(rules []Rule, s string, at role, raw bool, seen []edit) (out []edit) {
	var matches []edit
	if raw {
		_, matches, _ = read(rules, s, nil, at)
	}
	if text, tags := withoutTags(s); len(tags) > 0 {
		_, found, _ := read(rules, text, nil, at)
		for _, e := range found {
			if e.from < e.to {
				matches = append(matches, edit{tags.before(e.from + 1), tags.before(e.to) + 1, e.mark})
			}
		}
	}
	matches = slices.DeleteFunc(slices.Clone(matches), func(e edit) bool { return e.from == e.to || hides(seen, e) })
	if len(matches) == 0 {
		return nil
	}
	parts := func(e edit) []edit { return []edit{e} }
	switch {
	case place{role: at}.holdsJSON() && isObject(s):
		parts = valuesOf(s).parts
	case at == line, at == diff, at == patchText:
		parts = linesOf(s, at)
	}
	for _, e := range matches {
		for _, part := range parts(e) {
			if !hides(seen, part) {
				out = append(out, part)
			}
		}
	}
	return out
}

// tagsOf are the tags of a text, with the place of each in the text without
// them, and how many bytes the tags up to and with it have.
type tagsOf []struct{ at, bytes int }

// withoutTags is s without its tags; what stands between them stays.
func withoutTags(s string) (text string, tags tagsOf) {
	var b strings.Builder
	at, bytes := 0, 0
	for t := range PrivateTags(s) {
		b.WriteString(s[at:t.From])
		at = t.To
		bytes += t.To - t.From
		tags = append(tags, struct{ at, bytes int }{b.Len(), bytes})
	}
	if tags == nil {
		return s, nil
	}
	b.WriteString(s[at:])
	return b.String(), tags
}

// before is the place in the text with the tags of the byte before place i of
// the one without them.
func (tags tagsOf) before(i int) int {
	n := sort.Search(len(tags), func(n int) bool { return tags[n].at >= i })
	if n == 0 {
		return i - 1
	}
	return i - 1 + tags[n-1].bytes
}

// hides reports whether the edits, which are in order and apart, hide all of e.
func hides(edits []edit, e edit) bool {
	for i := sort.Search(len(edits), func(i int) bool { return edits[i].to > e.from }); i < len(edits) && edits[i].from <= e.from; i++ {
		if e.from = max(e.from, edits[i].to); e.from >= e.to {
			return true
		}
	}
	return false
}

// merge is the edits, which are in order and apart, and more, which can overlap
// with them and with each other, as edits that do not. One that lies in another
// is a part of it.
func merge(edits, more []edit) []edit {
	if len(more) == 0 {
		return edits
	}
	all := slices.Concat(edits, more)
	slices.SortStableFunc(all, func(a, b edit) int { return cmp.Or(a.from-b.from, b.to-a.to) })
	out := all[:1]
	for _, e := range all[1:] {
		last := &out[len(out)-1]
		switch {
		case e.from >= last.to:
			out = append(out, e)
		case e.to > last.to:
			last.to = e.to
			if !strings.HasSuffix(last.mark, e.mark) {
				last.mark += e.mark
			}
		}
	}
	return out
}

// linesOf gives the parts of an edit of s, a text of lines of role at, that hide
// what a line has after its first signs (lineStart). It remembers the last line: a
// long one can have many matches.
func linesOf(s string, at role) func(edit) []edit {
	from, start, end, next := 0, 0, 0, 0 // the line, what follows its signs, its end, the next line
	return func(e edit) (out []edit) {
		for i := e.from; i < e.to; i = next {
			if i < from || i >= next {
				from = strings.LastIndexByte(s[:i], '\n') + 1
				text, _, _ := strings.Cut(s[from:], "\n")
				next = from + len(text) + 1
				text = strings.TrimSuffix(text, "\r")
				start, end = from+at.lineStart(text), from+len(text)
			}
			if part := (edit{max(e.from, start), min(e.to, end), e.mark}); part.from < part.to {
				out = append(out, part)
			}
		}
		return out
	}
}

// objectValues are what the strings of a JSON object hold, its keys included, and
// its numbers and words, which are bare, in order.
type objectValues []struct {
	from, to int
	bare     bool
}

func valuesOf(object string) (values objectValues) {
	for i := 0; i < len(object); {
		end, quotes := i+1, 0
		switch {
		case object[i] == '"':
			end, quotes = stringEnd(object, i), 1
		case strings.IndexByte("{}[]:, \t\r\n", object[i]) >= 0:
			i = end
			continue
		default:
			for end < len(object) && strings.IndexByte("}], \t\r\n", object[end]) < 0 {
				end++
			}
		}
		values = append(values, struct {
			from, to int
			bare     bool
		}{i + quotes, end - quotes, quotes == 0})
		i = end
	}
	return values
}

// parts are the parts of e, an edit of the object, within its values, so that what
// is around these stays. A number or a word of which e has a part becomes a string:
// the mark as JSON writes it, so that the object stays one whatever a rule is named.
func (values objectValues) parts(e edit) (out []edit) {
	for i := sort.Search(len(values), func(i int) bool { return values[i].to > e.from }); i < len(values) && values[i].from < e.to; i++ {
		v := values[i]
		if v.bare {
			out = append(out, edit{v.from, v.to, quoted(e.mark)})
		} else if v.from < v.to {
			out = append(out, edit{max(e.from, v.from), min(e.to, v.to), e.mark})
		}
	}
	return out
}

// lineStart is how much of the start of a line says what the line is: its sign,
// or what a header begins with. It is nothing of a file, and stays.
func (at role) lineStart(s string) int {
	switch at {
	case diff:
		if header := hunkHeader.FindString(s); header != "" {
			return len(header)
		}
	case patchText:
		if n := len(patchHunk.FindString(s)); n > 0 {
			return n
		}
		text := strings.TrimLeft(s, " \t")
		for _, h := range patchHeaders {
			if strings.HasPrefix(text, h.text) {
				return len(s) - len(text) + len(h.text)
			}
		}
		if text = strings.TrimSpace(text); text == patchBegin || text == patchEnd {
			return len(s)
		}
	}
	return len(lineSign(s))
}
