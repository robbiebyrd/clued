package ctxsource

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

// Caps of SafeField for what other agents recorded: a path, and a short
// name (host, agent type, live state, branch); and for a note a store
// gives about a part it left out, which may carry what a server answered.
const (
	SafePathMax = 200
	SafeNameMax = 64
	SafeNoteMax = 400
)

// safeNote is SafeField over a store's note, at SafeNoteMax.
func safeNote(s string) string {
	out, _ := SafeField(s, SafeNoteMax)
	return out
}

// SafeField makes a value another agent recorded (a path, a host name, an
// agent type) safe to print into text a model reads: every control or
// format character (Unicode Cc and Cf: newline, carriage return, tab,
// escape, bidi overrides, zero-width marks), line or paragraph separator
// (U+2028, U+2029), variation selector, other default-ignorable code
// point or noncharacter is escaped as \n, \r, \t or
// \u{XXXX}, invalid UTF-8 becomes U+FFFD, and the result is cut to at most
// max bytes at a rune boundary, ending in "…" when cut (max ≤ 0: no cap).
// clean is false when s held a control or format character or invalid
// UTF-8, so a caller can drop the value instead.
func SafeField(s string, max int) (out string, clean bool) {
	clean = true
	var b strings.Builder
	for i, r := range s {
		switch {
		case r == utf8.RuneError && !validAt(s, i):
			clean = false
			b.WriteRune(utf8.RuneError)
		case r == '\n':
			clean = false
			b.WriteString(`\n`)
		case r == '\r':
			clean = false
			b.WriteString(`\r`)
		case r == '\t':
			clean = false
			b.WriteString(`\t`)
		case hidden(r):
			clean = false
			fmt.Fprintf(&b, `\u{%04X}`, r)
		default:
			b.WriteRune(r)
		}
	}
	return capText(b.String(), max), clean
}

// hidden reports a rune that must not reach a model's text as itself:
// control and format characters (Cc, Cf), the line and paragraph
// separators (Zl, Zp: U+2028 and U+2029 break lines like a newline),
// variation selectors and the other default-ignorable code points (shown
// as nothing, so they can hide text), and noncharacters.
func hidden(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp,
		unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point, unicode.Noncharacter_Code_Point)
}

// HasControl reports whether s holds a control or format character or
// invalid UTF-8 (SafeField's clean is false).
func HasControl(s string) bool {
	_, clean := SafeField(s, 0)
	return !clean
}

func validAt(s string, i int) bool {
	r, size := utf8.DecodeRuneInString(s[i:])
	return !(r == utf8.RuneError && size <= 1)
}

// capText cuts s to at most max bytes at a rune boundary, the last of them
// "…" when it was cut.
func capText(s string, max int) string {
	const mark = "…"
	if max <= 0 || len(s) <= max {
		return s
	}
	if max <= len(mark) {
		return mark
	}
	cut := max - len(mark)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + mark
}

// safePaths is SafeField over each path, at SafePathMax.
func safePaths(ps []string) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		s, _ := SafeField(p, SafePathMax)
		out = append(out, s)
	}
	return out
}

// SafePeer returns p with every field another agent recorded passed
// through SafeField: ids and short names at SafeNameMax, directories,
// branches and file paths at SafePathMax. The peers source applies it
// before a template sees the peer.
func SafePeer(p ctxdata.Peer) ctxdata.Peer {
	name := func(s string) string { out, _ := SafeField(s, SafeNameMax); return out }
	long := func(s string) string { out, _ := SafeField(s, SafePathMax); return out }
	p.SessionID, p.AgentID, p.AgentType, p.Agent = name(p.SessionID), name(p.AgentID), name(p.AgentType), name(p.Agent)
	p.LiveState, p.Host = name(p.LiveState), name(p.Host)
	p.Cwd, p.Dir, p.ProjectPath, p.StartedOn = long(p.Cwd), long(p.Dir), long(p.ProjectPath), long(p.StartedOn)
	if p.Files != nil {
		p.Files = safePaths(p.Files)
	}
	if p.Overlap != nil {
		p.Overlap = safePaths(p.Overlap)
	}
	return p
}
