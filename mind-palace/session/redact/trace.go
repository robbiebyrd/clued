package redact

import "strings"

// Hidden is a part of a text that masking hides: text[From:To] and, in Mark,
// what stands there instead.
type Hidden struct {
	From, To int
	Mark     string
}

// edit is one replacement in a text: text[from:to] becomes mark.
type edit struct {
	from, to int
	mark     string
}

// Hidden are the parts of t.Public that Value masks where t stands, in order.
// The rules run on the text with the marks of its private spans, as in Value, so
// a rule that needs what is around a match finds it. A nil Redactor hides
// nothing.
func (r *Redactor) Hidden(t Text) []Hidden {
	if r == nil {
		return nil
	}
	_, done := r.trace(t)
	var hidden []Hidden
	for _, e := range done {
		if e.from < e.to { // the mark of a private span hides nothing of what is left
			hidden = append(hidden, Hidden{From: e.from, To: e.to, Mark: e.mark})
		}
	}
	return hidden
}

// trace is t as Value masks it, and the edits of t.Public that make it.
func (r *Redactor) trace(t Text) (masked string, done []edit) {
	masked, done = replace(t.Public, t.spans), t.spans
	for _, rule := range r.rules {
		if rule.masked != nil {
			rule.masked(masked, func(next []edit) { masked, done = compose(masked, done, next) })
		} else if next := rule.edits(masked); len(next) > 0 {
			masked, done = compose(masked, done, next)
		}
	}
	return masked, done
}

// edits are the replacements that mask makes in s, for a rule with Re.
func (rule Rule) edits(s string) []edit {
	if rule.has != nil && !containsOne(s, rule.has) {
		return nil
	}
	var out []edit
	for _, m := range rule.Re.FindAllStringSubmatchIndex(s, -1) {
		from := m[0]
		if rule.has != nil && m[3] >= 0 { // group 1 stays
			from = m[3]
		}
		out = append(out, edit{from, m[1], "[REDACTED:" + rule.Name + "]"})
	}
	return out
}

// replace makes the edits, which are in order and apart, in s.
func replace(s string, edits []edit) string {
	var b strings.Builder
	at := 0
	for _, e := range edits {
		b.WriteString(s[at:e.from])
		b.WriteString(e.mark)
		at = e.to
	}
	b.WriteString(s[at:])
	return b.String()
}

// compose makes the edits next in now, which the edits done made of a first
// text, and returns the result with the edits that make it of that first text.
// An edit that reaches into an earlier mark becomes one with it: it hides all
// that the mark hid.
func compose(now string, done, next []edit) (string, []edit) {
	var (
		out      []edit
		shift    = 0 // from a place in the first text to the same one in now
		i, j     = 0, 0
		from, to int
		start    = func() int { return done[i].from + shift } // of the mark i in now
		takeMark = func() {
			to = max(to, start()+len(done[i].mark))
			shift += len(done[i].mark) - done[i].to + done[i].from
			i++
		}
		takeEdit    = func() { to = max(to, next[j].to); j++ }
		anotherMark = func() bool { return i < len(done) && start() < to }
		anotherEdit = func() bool { return j < len(next) && next[j].from < to }
	)
	for i < len(done) || j < len(next) {
		before, edits := shift, j
		if j == len(next) || i < len(done) && (start() < next[j].from || start() == next[j].from && next[j].to > next[j].from) {
			from, to = start(), start()
			takeMark()
		} else {
			from, to = next[j].from, next[j].from
			takeEdit()
		}
		for anotherMark() || anotherEdit() {
			if anotherMark() {
				takeMark()
			} else {
				takeEdit()
			}
		}
		inside := make([]edit, 0, j-edits)
		for _, e := range next[edits:j] {
			inside = append(inside, edit{e.from - from, e.to - from, e.mark})
		}
		out = append(out, edit{from - before, to - shift, replace(now[from:to], inside)})
	}
	return replace(now, next), out
}
