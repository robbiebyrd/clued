package agenthook

import (
	"strings"
)

// Heredoc is one here-document of a shell script, as bash reads it.
type Heredoc struct {
	// Line is the index of the line holding the <<, Before that line's text
	// before it.
	Line   int
	Before string
	// Delim is the delimiter word after quote removal; Quoted is true when
	// any part of it was quoted (the body is then literal text); Dash is
	// <<-, whose body and terminator lose their leading tabs.
	Delim  string
	Quoted bool
	Dash   bool
	// Start is the index of the body's first line and End that of the
	// terminator line; an unterminated heredoc runs to the end of the
	// script (End is the number of lines).
	Start, End int
	Terminated bool
}

// ShellScan is what ScanShell found in a script.
type ShellScan struct {
	Lines    []string
	Heredocs []Heredoc
	// Settled is false when the scanner cannot tell, from some point on,
	// what bash reads as a here-document: a delimiter word with an
	// expansion or no word at all, a body line that is almost the
	// terminator, a quote left open. Heredocs then holds only what came
	// before that point, and a guard must not trust the rest of the scan.
	Settled bool
}

// Body returns the lines of a heredoc's body, leading tabs removed for <<-.
func (s ShellScan) Body(h Heredoc) []string {
	body := append([]string(nil), s.Lines[min(h.Start, len(s.Lines)):min(h.End, len(s.Lines))]...)
	if h.Dash {
		for i, l := range body {
			body[i] = strings.TrimLeft(l, "\t")
		}
	}
	return body
}

// Stripped returns the script without the bodies of the terminated heredocs
// strip selects (every one when strip is nil); the << lines and the
// terminator lines stay. An unterminated heredoc is left in, which errs on
// the side of what a scan sees.
func (s ShellScan) Stripped(strip func(Heredoc) bool) string {
	drop := make([]bool, len(s.Lines))
	for _, h := range s.Heredocs {
		if !h.Terminated || (strip != nil && !strip(h)) {
			continue
		}
		for i := h.Start; i < h.End && i < len(drop); i++ {
			drop[i] = true
		}
	}
	var out []string
	for i, l := range s.Lines {
		if !drop[i] {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// StripHeredocBodies returns a shell script without the bodies of its
// heredocs, so a scan sees only what the shell would run. ok is false when
// the script holds a here-document the scanner cannot settle (see
// ShellScan.Settled): a guard must then fail closed.
func StripHeredocBodies(script string) (string, bool) {
	s := ScanShell(script)
	return s.Stripped(nil), s.Settled
}

// scanner contexts.
const (
	ctxCode     = iota // unquoted shell code
	ctxSubst           // inside $( … ): code, closed by )
	ctxBacktick        // inside ` … `: code
	ctxDquote          // inside " … "
	ctxArith           // inside (( … )) or $(( … ))
	ctxBrace           // inside ${ … }
)

// ScanShell finds the here-documents of a script the way bash reads them: a
// << that is not quoted, escaped, commented out, part of <<< or inside an
// arithmetic expression; its delimiter is the whole word that follows, with
// quotes and backslashes removed; the body starts on the line after the
// command line and ends at the first line that is exactly the delimiter
// (after leading tabs for <<-). Whatever it cannot settle stops the scan
// with Settled false.
func ScanShell(script string) ShellScan {
	s := ShellScan{Lines: strings.Split(script, "\n"), Settled: true}
	starts := make([]int, len(s.Lines)) // byte offset of each line
	for i, off := 1, 0; i < len(s.Lines); i++ {
		off += len(s.Lines[i-1]) + 1
		starts[i] = off
	}
	stack := []int{ctxCode}
	parens := []int{0} // open ( inside each context
	var pending []Heredoc
	line := 0
	top := func() int { return stack[len(stack)-1] }
	push := func(c int) { stack = append(stack, c); parens = append(parens, 0) }
	pop := func() {
		if len(stack) > 1 {
			stack, parens = stack[:len(stack)-1], parens[:len(parens)-1]
		}
	}
	unsettled := func() ShellScan { s.Settled = false; return s }
	// openQuote ends the scan at a quote that never closes: unsettled once
	// a heredoc was seen, since the reading of it may be wrong.
	openQuote := func() ShellScan {
		if len(pending)+len(s.Heredocs) > 0 {
			s.Settled = false
		}
		return s
	}
	// wordStart reports whether the byte before i ends a word.
	wordStart := func(i int) bool {
		return i == 0 || strings.IndexByte(" \t\n;&|()", script[i-1]) >= 0
	}
	for i := 0; i < len(script); i++ {
		c := script[i]
		ctx := top()
		if c == '\n' {
			line++
			if ctx == ctxDquote || ctx == ctxBrace {
				if len(pending) > 0 {
					return unsettled() // the command line goes on inside a quote
				}
				continue
			}
			if len(pending) == 0 {
				continue
			}
			// The bodies of the pending heredocs follow, one after another.
			next := line
			for _, h := range pending {
				h.Start, h.End = next, len(s.Lines)
				for j := next; j < len(s.Lines); j++ {
					l := s.Lines[j]
					if h.Dash {
						l = strings.TrimLeft(l, "\t")
					}
					if l == h.Delim {
						h.End, h.Terminated = j, true
						break
					}
					if t := strings.TrimSpace(l); t == h.Delim || strings.HasPrefix(t, h.Delim+")") {
						return unsettled() // almost the terminator: a shell may disagree
					}
					if !h.Quoted && strings.Contains(l, "<<") && (strings.Contains(l, "$(") || strings.Contains(l, "`")) {
						return unsettled() // a substitution in the body with a heredoc of its own
					}
				}
				s.Heredocs = append(s.Heredocs, h)
				if !h.Terminated {
					return s // the rest of the script is body
				}
				next = h.End + 1
			}
			pending = nil
			if next >= len(s.Lines) {
				return s
			}
			line = next
			i = starts[next] - 1
			continue
		}
		switch ctx {
		case ctxDquote:
			switch {
			case c == '\\':
				if i+1 < len(script) && script[i+1] == '\n' {
					line++
				}
				i++
			case c == '"':
				pop()
			case strings.HasPrefix(script[i:], "$(("):
				push(ctxArith)
				i += 2
			case strings.HasPrefix(script[i:], "$("):
				push(ctxSubst)
				i++
			case strings.HasPrefix(script[i:], "${"):
				push(ctxBrace)
				i++
			case c == '`':
				push(ctxBacktick)
			}
			continue
		case ctxBrace:
			switch c {
			case '\\':
				if i+1 < len(script) && script[i+1] == '\n' {
					line++
				}
				i++
			case '}':
				pop()
			case '"':
				push(ctxDquote)
			case '\'':
				end := strings.IndexByte(script[i+1:], '\'')
				if end < 0 {
					return openQuote()
				}
				line += strings.Count(script[i+1:i+1+end], "\n")
				i += end + 1
			}
			continue
		case ctxArith:
			switch {
			case strings.HasPrefix(script[i:], "))") && parens[len(parens)-1] == 0:
				pop()
				i++
			case c == '(':
				parens[len(parens)-1]++
			case c == ')':
				parens[len(parens)-1]--
			case c == '"':
				push(ctxDquote)
			case strings.HasPrefix(script[i:], "$("):
				push(ctxSubst)
				i++
			}
			continue
		}
		// Code: the top level, $( … ) or ` … `.
		switch {
		case c == '\\':
			if i+1 < len(script) && script[i+1] == '\n' {
				line++
			}
			i++
		case c == '#' && wordStart(i):
			if nl := strings.IndexByte(script[i:], '\n'); nl < 0 {
				i = len(script)
			} else {
				i += nl - 1 // the newline is handled next
			}
		case c == '\'':
			end := strings.IndexByte(script[i+1:], '\'')
			if end < 0 {
				return openQuote()
			}
			if len(pending) > 0 && strings.Contains(script[i+1:i+1+end], "\n") {
				return unsettled()
			}
			line += strings.Count(script[i+1:i+1+end], "\n")
			i += end + 1
		case strings.HasPrefix(script[i:], "$'"):
			end := ansiEnd(script, i+2)
			if end < 0 {
				return openQuote()
			}
			if len(pending) > 0 && strings.Contains(script[i:end], "\n") {
				return unsettled()
			}
			line += strings.Count(script[i:end], "\n")
			i = end - 1
		case c == '"':
			push(ctxDquote)
		case strings.HasPrefix(script[i:], "$(("):
			push(ctxArith)
			i += 2
		case strings.HasPrefix(script[i:], "(("):
			push(ctxArith)
			i++
		case strings.HasPrefix(script[i:], "$("):
			push(ctxSubst)
			i++
		case strings.HasPrefix(script[i:], "${"):
			push(ctxBrace)
			i++
		case c == '`':
			if ctx == ctxBacktick {
				pop()
			} else {
				push(ctxBacktick)
			}
		case c == '(' && ctx == ctxSubst:
			parens[len(parens)-1]++
		case c == ')' && ctx == ctxSubst:
			if parens[len(parens)-1] == 0 {
				pop()
			} else {
				parens[len(parens)-1]--
			}
		case strings.HasPrefix(script[i:], "<<<"):
			i += 2
		case strings.HasPrefix(script[i:], "<<"):
			h := Heredoc{Line: line, Before: script[starts[line]:i]}
			j := i + 2
			if j < len(script) && script[j] == '-' {
				h.Dash = true
				j++
			}
			for j < len(script) && (script[j] == ' ' || script[j] == '\t') {
				j++
			}
			delim, quoted, end, ok := heredocWord(script, j)
			if !ok {
				return unsettled()
			}
			h.Delim, h.Quoted = delim, quoted
			pending = append(pending, h)
			i = end - 1
		}
	}
	// The script ends on the command line: those bodies are empty and
	// unterminated (bash reads to the end of input).
	for _, h := range pending {
		h.Start, h.End = len(s.Lines), len(s.Lines)
		s.Heredocs = append(s.Heredocs, h)
	}
	if len(stack) > 1 && len(s.Heredocs) > 0 {
		s.Settled = false // a quote or substitution left open: the reading above may be wrong
	}
	return s
}

// ansiEnd returns the index just past the ' that closes a $'…' string whose
// text starts at from, or -1.
func ansiEnd(script string, from int) int {
	for k := from; k < len(script); k++ {
		switch script[k] {
		case '\\':
			k++
		case '\'':
			return k + 1
		}
	}
	return -1
}

// heredocWord reads the delimiter word of a heredoc starting at from: up to
// an unquoted blank or metacharacter, with quotes and backslashes removed,
// as bash does. ok is false for what the scanner will not settle: no word,
// an expansion ($, `), a quote left open, a line break inside the word.
func heredocWord(script string, from int) (word string, quoted bool, end int, ok bool) {
	var b strings.Builder
	k := from
loop:
	for k < len(script) {
		c := script[k]
		switch {
		case strings.IndexByte(" \t\n;&|()<>", c) >= 0:
			break loop
		case c == '$' || c == '`':
			return "", false, k, false
		case c == '\\':
			if k+1 >= len(script) || script[k+1] == '\n' {
				return "", false, k, false
			}
			b.WriteByte(script[k+1])
			quoted = true
			k += 2
		case c == '\'':
			e := strings.IndexByte(script[k+1:], '\'')
			if e < 0 || strings.Contains(script[k+1:k+1+e], "\n") {
				return "", false, k, false
			}
			b.WriteString(script[k+1 : k+1+e])
			quoted = true
			k += e + 2
		case c == '"':
			k++
			for {
				if k >= len(script) || script[k] == '\n' {
					return "", false, k, false
				}
				d := script[k]
				if d == '"' {
					k++
					break
				}
				if d == '$' || d == '`' {
					return "", false, k, false
				}
				if d == '\\' && k+1 < len(script) && strings.IndexByte("$`\"\\", script[k+1]) >= 0 {
					b.WriteByte(script[k+1])
					k += 2
					continue
				}
				b.WriteByte(d)
				k++
			}
			quoted = true
		default:
			b.WriteByte(c)
			k++
		}
	}
	if b.Len() == 0 {
		return "", false, k, false
	}
	return b.String(), quoted, k, true
}
