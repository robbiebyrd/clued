package agenthook

import (
	"path"
	"regexp"
	"strings"
)

// Heredoc is one here-document of a shell script, as bash reads it.
type Heredoc struct {
	// Line is the index of the line holding the <<. Before is the text of
	// its command line before the << and After the rest of that command
	// line from the << on, both with backslash-newlines joined (a command
	// line may span several lines).
	Line          int
	Before, After string
	at            int // offset of the << in the script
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
	// Piped is true when the heredoc's command line holds a pipe (| or |&,
	// not || and not the >| redirection) or a process substitution (<( or
	// >( ), as the scanner read it: anything after it may read the body.
	Piped bool
	// InSubst is true when the << sits inside a command substitution or a
	// backquoted command. For a $( … ) that is a word, or the double-quoted
	// word, of a command at the top of its line, Before starts at the
	// substitution's text (its consumer is the command inside) and Outer
	// holds the words of the command the substitution is an argument of, up
	// to the substitution; Outer is nil for any other substitution.
	InSubst bool
	Outer   []string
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
// terminator lines stay. A quoted body goes whole; an unquoted one, which
// bash expands, stays whole when it holds a $(, a ${ or a backquote
// (continuations joined first), since bash runs those. In a body kept that
// way every # that starts a word becomes a space: a body line is no shell
// code, so a # there comments nothing out, and a guard reading the result
// as a script must still see the expansion after it. An unterminated
// heredoc is left in, which errs on the side of what a scan sees.
func (s ShellScan) Stripped(strip func(Heredoc) bool) string {
	drop := make([]bool, len(s.Lines))
	kept := make([]bool, len(s.Lines))
	for _, h := range s.Heredocs {
		if !h.Terminated || (strip != nil && !strip(h)) {
			continue
		}
		if !h.Quoted {
			body := strings.ReplaceAll(strings.Join(s.Body(h), "\n"), "\\\n", "")
			if strings.Contains(body, "$(") || strings.Contains(body, "${") || strings.Contains(body, "`") {
				for i := h.Start; i < h.End && i < len(kept); i++ {
					kept[i] = true
				}
				continue
			}
		}
		for i := h.Start; i < h.End && i < len(drop); i++ {
			drop[i] = true
		}
	}
	var out []string
	for i, l := range s.Lines {
		switch {
		case drop[i]:
		case kept[i]:
			out = append(out, uncomment(l))
		default:
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// uncomment turns each # of a line that starts a word (at the line's start
// or after a blank or one of ; & | ( ) < > ` " ') into a space, so that
// what follows it is not read as a comment.
func uncomment(line string) string {
	b := []byte(line)
	for i, c := range b {
		if c == '#' && (i == 0 || strings.IndexByte(" \t;&|()<>`\"'", b[i-1]) >= 0) {
			b[i] = ' '
		}
	}
	return string(b)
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
	ctxBracket         // inside $[ … ] (old arithmetic)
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
	opens := []int{-1} // where a $( … )'s text starts, -1 for every other context
	var pending []Heredoc
	line, subscript := 0, 0
	logical := 0   // offset where the current command line starts
	piped := false // the current command line holds a pipe or a process substitution
	joined := func(from, to int) string { return strings.ReplaceAll(script[from:to], "\\\n", "") }
	top := func() int { return stack[len(stack)-1] }
	push := func(c, open int) { stack = append(stack, c); parens = append(parens, 0); opens = append(opens, open) }
	pop := func() {
		if len(stack) > 1 {
			stack, parens, opens = stack[:len(stack)-1], parens[:len(parens)-1], opens[:len(opens)-1]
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
			subscript = 0
			if ctx == ctxDquote || ctx == ctxBrace || ctx == ctxBracket {
				if len(pending) > 0 {
					return unsettled() // the command line goes on inside a quote
				}
				continue
			}
			if len(pending) == 0 {
				logical, piped = i+1, false
				continue
			}
			// The bodies of the pending heredocs follow, one after another.
			next := line
			for _, h := range pending {
				h.After, h.Piped = joined(h.at, i), piped
				h.Start, h.End = next, len(s.Lines)
				for j := next; j < len(s.Lines); j++ {
					l := s.Lines[j]
					// In an unquoted body a backslash-newline joins two lines
					// before bash compares the delimiter.
					for !h.Quoted && oddBackslashes(l) && j+1 < len(s.Lines) {
						if h.Dash {
							return unsettled() // tabs and joins: the order is not settled here
						}
						j++
						l = l[:len(l)-1] + s.Lines[j]
					}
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
			logical, piped = starts[next], false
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
				push(ctxArith, -1)
				i += 2
			case strings.HasPrefix(script[i:], "$("):
				push(ctxSubst, i+2)
				i++
			case strings.HasPrefix(script[i:], "${"):
				push(ctxBrace, -1)
				i++
			case c == '`':
				push(ctxBacktick, -1)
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
				push(ctxDquote, -1)
			case '\'':
				end := strings.IndexByte(script[i+1:], '\'')
				if end < 0 {
					return openQuote()
				}
				line += strings.Count(script[i+1:i+1+end], "\n")
				i += end + 1
			}
			continue
		case ctxBracket:
			switch {
			case c == ']':
				pop()
			case c == '[':
				push(ctxBracket, -1)
			case strings.IndexByte("\\'\"`", c) >= 0 || strings.HasPrefix(script[i:], "$(") ||
				strings.HasPrefix(script[i:], "${") || strings.HasPrefix(script[i:], "<<"):
				return unsettled() // quoting or a substitution inside $[ ]: not followed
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
				push(ctxDquote, -1)
			case strings.HasPrefix(script[i:], "$("):
				push(ctxSubst, -1)
				i++
			}
			continue
		}
		// Code: the top level, $( … ) or ` … `. subscript counts the [ open
		// inside the current word (an array subscript, a glob class).
		if strings.IndexByte(" \t;&|()", c) >= 0 {
			subscript = 0
		}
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
			push(ctxDquote, -1)
		case strings.HasPrefix(script[i:], "$(("):
			push(ctxArith, -1)
			i += 2
		case strings.HasPrefix(script[i:], "(("):
			push(ctxArith, -1)
			i++
		case strings.HasPrefix(script[i:], "$("):
			push(ctxSubst, i+2)
			i++
		case strings.HasPrefix(script[i:], "${"):
			push(ctxBrace, -1)
			i++
		case strings.HasPrefix(script[i:], "$["):
			push(ctxBracket, -1)
			i++
		case c == '[' && !wordStart(i):
			subscript++
		case c == ']' && subscript > 0:
			subscript--
		case c == '`':
			if ctx == ctxBacktick {
				pop()
			} else {
				push(ctxBacktick, -1)
			}
		case c == '(' && ctx == ctxSubst:
			parens[len(parens)-1]++
		case c == ')' && ctx == ctxSubst:
			if parens[len(parens)-1] == 0 {
				pop()
			} else {
				parens[len(parens)-1]--
			}
		case c == '|':
			if i+1 < len(script) && script[i+1] == '|' {
				i++ // ||
			} else if i == 0 || script[i-1] != '>' {
				piped = true // not the >| redirection
			}
		case (c == '<' || c == '>') && i+1 < len(script) && script[i+1] == '(':
			piped = true // a process substitution: code that may read the body
			push(ctxSubst, -1)
			i++
		case strings.HasPrefix(script[i:], "<<<"):
			i += 2
		case strings.HasPrefix(script[i:], "<<"):
			if subscript > 0 {
				return unsettled() // a << inside a subscript: a shift, not a heredoc
			}
			h := Heredoc{Line: line, Before: joined(logical, i), at: i}
			if t := top(); t == ctxSubst || t == ctxBacktick {
				h.InSubst = true
				// Only a $( … ) that is a word of a top-level command (bare, or
				// the whole of a double-quoted word) is read through.
				o := opens[len(opens)-1]
				outerOK := len(stack) == 2 || (len(stack) == 3 && stack[1] == ctxDquote)
				if t == ctxSubst && o >= 2 && o-2 >= logical && outerOK {
					h.Before = joined(o, i)
					outer := joined(logical, o-2)
					if q := strings.LastIndexByte(outer, '"'); len(stack) == 3 && q >= 0 {
						outer = outer[:q] + outer[q+1:] // the quote the substitution opens in
					}
					if words := SimpleCommand(outer); len(words) > 0 {
						h.Outer = words
					}
				}
			}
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
		h.After, h.Piped = joined(h.at, len(script)), piped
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
// an expansion ($, `), a ] (the << may be a shift in a subscript), a quote
// left open, a line break inside the word.
func heredocWord(script string, from int) (word string, quoted bool, end int, ok bool) {
	var b strings.Builder
	k := from
loop:
	for k < len(script) {
		c := script[k]
		switch {
		case strings.IndexByte(" \t\n;&|()<>", c) >= 0:
			break loop
		case c == '$' || c == '`' || c == ']':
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

// oddBackslashes reports whether a line ends in an odd number of
// backslashes: a line continuation.
func oddBackslashes(l string) bool {
	n := len(l) - len(strings.TrimRight(l, "\\"))
	return n%2 == 1
}

// shellWordRe finds a word that runs its input as shell: a shell, source,
// eval, exec, xargs or the . builtin.
var shellWordRe = regexp.MustCompile(`(?:^|[\s;&|(/])(?:(?:ba|z|da|k|mk|fi|a)?sh|source|eval|exec|xargs|\.)(?:[\s;&|)]|$)`)

// RunsShell reports whether a command line names a shell or a word that
// runs its input as one (bash, sh, source, eval, xargs, …).
func RunsShell(text string) bool { return shellWordRe.MatchString(text) }

// inertCommands read a heredoc as data: they print, count, compare or store
// it, and never run it. git, sort and xxd are inert only in the forms
// inertArgs accepts; mind-palace and clued take their input as data for the
// service.
var inertCommands = map[string]bool{
	"cat": true, "tee": true, "git": true, "wc": true, "head": true, "tail": true, "grep": true,
	"sort": true, "uniq": true, "true": true, "echo": true, "printf": true, ":": true, "diff": true,
	"jq": true, "less": true, "more": true, "base64": true, "sha256sum": true, "md5sum": true, "od": true, "xxd": true,
	"mind-palace": true, "clued": true,
}

// unquote drops the quotes and backslashes of a word, as the shell does.
var unquote = strings.NewReplacer("'", "", `"`, "", `\`, "")

// Unquote drops the quotes and backslashes of a text, as the shell does to
// a word; it is the guards' rough reading of what runs.
func Unquote(text string) string { return unquote.Replace(text) }

// CommandWord is the command word of a simple command (SimpleCommand's
// first word) with its quotes and backslashes removed, "" for none.
func CommandWord(words []string) string {
	if len(words) == 0 {
		return ""
	}
	return unquote.Replace(words[0])
}

// Inert reports whether a heredoc's body is only data: its command word is
// a known inert command (cat, tee, grep, …; not an expansion, not an
// assignment) used in a form that reads it as data (inertArgs), and its
// command line pipes nothing (Piped), holds no command or process
// substitution ($(, `, <(, >( ) and, quotes removed, names no shell. Any
// other consumer (a shell, an interpreter, apply_patch, git apply, an
// unknown program) may run it or write it somewhere.
func (s ShellScan) Inert(h Heredoc) bool {
	words := SimpleCommand(h.Before)
	w := CommandWord(words)
	if w == "" || strings.ContainsAny(w, "$`=") || !inertCommands[path.Base(w)] {
		return false
	}
	if h.InSubst && !takesText(h.Outer) {
		return false
	}
	line := h.Before + h.After
	if h.Piped || strings.Contains(line, "$(") || strings.Contains(line, "`") ||
		strings.Contains(line, "<(") || strings.Contains(line, ">(") || RunsShell(unquote.Replace(line)) {
		return false
	}
	return inertArgs(path.Base(w), commandArgs(words[1:], h.After))
}

// FeedsShell reports whether a heredoc's body may run as script: it is not
// Inert. It errs on the side of yes.
func (s ShellScan) FeedsShell(h Heredoc) bool { return !s.Inert(h) }

// redirTokenRe matches a redirection word; group 1 is its target when the
// word carries one.
var redirTokenRe = regexp.MustCompile(`^[0-9]*(?:&>>?|<<<|<<-?|<>|<&|>&|>>|>\||<|>)(.*)$`)

// commandArgs returns the arguments of a heredoc's simple command, quotes
// removed and redirections dropped: the words after the command word before
// the << and those of after (the command line from the << on) up to the
// command's end.
func commandArgs(before []string, after string) []string {
	if cut := separators(after); len(cut) > 0 {
		after = after[:cut[0]]
	}
	var out []string
	words := append(append([]string(nil), before...), strings.Fields(after)...)
	for i := 0; i < len(words); i++ {
		if m := redirTokenRe.FindStringSubmatch(words[i]); m != nil {
			if m[1] == "" {
				i++ // a bare operator: its target is the next word
			}
			continue
		}
		out = append(out, unquote.Replace(words[i]))
	}
	return out
}

// inertArgs reports whether a command that may be inert reads its stdin as
// data with these arguments: git only as git commit -F -, git tag -F - or
// git hash-object --stdin (git apply and git am write files); sort without
// -o or --output (or an abbreviation, --o…); xxd without -r and with no
// operand but -.
func inertArgs(cmd string, args []string) bool {
	switch cmd {
	case "git":
		i := 0
		for i < len(args) && strings.HasPrefix(args[i], "-") {
			switch args[i] {
			case "-c", "-C":
				i += 2
			case "--no-pager", "-P", "--no-optional-locks":
				i++
			default:
				return false
			}
		}
		if i >= len(args) {
			return false
		}
		rest := args[i+1:]
		switch args[i] {
		case "commit", "tag":
			for k, a := range rest {
				if a == "-F-" || a == "--file=-" || ((a == "-F" || a == "--file") && k+1 < len(rest) && rest[k+1] == "-") {
					return true
				}
			}
		case "hash-object":
			for _, a := range rest {
				if a == "--stdin" {
					return true
				}
			}
		}
		return false
	case "sort":
		for _, a := range args {
			if strings.HasPrefix(a, "--o") || shortOption(a, 'o') { // --output and its abbreviations
				return false
			}
		}
	case "xxd":
		operands := 0
		for _, a := range args {
			switch {
			case a == "-r" || strings.HasPrefix(a, "-rev") || shortOption(a, 'r'):
				return false
			case a == "-" || !strings.HasPrefix(a, "-"):
				if a != "-" {
					return false // an output file, or an option's value read as one
				}
				operands++
			}
		}
		return operands <= 1
	}
	return true
}

// takesText reports whether the command a $( … ) is an argument of takes
// it as text, never as code or a path to write. outer is the command's words
// up to the substitution; the substitution must follow a text option
// directly (-m x or --message=x style):
//   - git commit or git tag after -m or --message, with no git -c and no
//     -e (alone or in a short-option cluster) or --edit (or an
//     abbreviation of it) before the substitution (-C <dir>, --no-pager,
//     -P, --no-optional-locks may stand before the subcommand);
//   - gh pr, issue or release create, edit or comment after --body, -b,
//     --title, -t, --notes or -n;
//   - mind-palace and clued anywhere.
//
// No word before the substitution may hold a < or a >, quotes removed: the
// substitution could be, or be glued to, a redirection's target.
//
// The words, = read as a word boundary, may name no shell (. aside, the
// source builtin only as a command word). An assignment
// (x=$( … ), run later as $x), a command word the substitution itself is,
// and any other command do not take text.
func takesText(outer []string) bool {
	w := CommandWord(outer)
	if w == "" || strings.ContainsAny(w, "$`=") {
		return false
	}
	args := make([]string, 0, len(outer))
	for _, a := range outer[1:] {
		args = append(args, unquote.Replace(a))
	}
	for _, a := range args {
		for _, part := range strings.Split(a, "=") {
			if part != "." && RunsShell(part) { // . is the source builtin only as a command word
				return false
			}
		}
	}
	for _, a := range args {
		if strings.ContainsAny(a, "<>") {
			// The substitution may be, or be glued to, a redirection's target
			// (x>"$( … )", a>b"$( … )", > b"$( … )"): fail closed on any < or
			// > in the words before it, quoted or not.
			return false
		}
	}
	last := ""
	if len(args) > 0 {
		last = args[len(args)-1]
	}
	after := func(opts ...string) bool {
		for _, o := range opts {
			if last == o || (strings.HasPrefix(o, "--") && last == o+"=") {
				return true
			}
		}
		return false
	}
	switch path.Base(w) {
	case "mind-palace", "clued":
		return true
	case "gh":
		return len(args) >= 2 && (args[0] == "pr" || args[0] == "issue" || args[0] == "release") &&
			(args[1] == "create" || args[1] == "edit" || args[1] == "comment") &&
			after("--body", "-b", "--title", "-t", "--notes", "-n")
	case "git":
		i := 0
		for i < len(args) && strings.HasPrefix(args[i], "-") {
			switch args[i] {
			case "-C":
				i += 2
			case "--no-pager", "-P", "--no-optional-locks":
				i++
			default:
				return false // -c and any other option before the subcommand
			}
		}
		if i >= len(args) || (args[i] != "commit" && args[i] != "tag") {
			return false
		}
		for _, a := range args[i+1:] {
			if shortOption(a, 'e') || strings.HasPrefix(a, "--e") {
				return false // -e, a cluster holding e (-ae, -se), --edit and any --e… abbreviation
			}
		}
		return after("-m", "--message")
	}
	return false
}

// shortOption reports whether a word is a cluster of short options (-uo)
// holding the letter.
func shortOption(word string, letter byte) bool {
	return len(word) > 1 && word[0] == '-' && word[1] != '-' && strings.IndexByte(word[1:], letter) >= 0
}

// reservedWords may stand before a command word in the same simple command.
var reservedWords = map[string]bool{"then": true, "do": true, "else": true, "elif": true, "!": true, "{": true, "time": true}

// SimpleCommand returns the words of the simple command a command line's
// text ends in (before is the text before a <<): after the last ;, &, |,
// (, ) or line break that is not quoted and not part of a redirection (>&,
// <&, &>, >|), leading reserved words (then, do, !, {, …) dropped. Quoted
// words keep their quotes. Nil when the text ends inside a quote.
func SimpleCommand(before string) []string {
	before = strings.ReplaceAll(before, "\\\n", "")
	cuts := separators(before)
	if cuts == nil {
		return nil
	}
	start := 0
	if len(cuts) > 1 {
		start = cuts[len(cuts)-2] + 1
	}
	words := strings.Fields(before[start:])
	for len(words) > 0 && reservedWords[words[0]] {
		words = words[1:]
	}
	return words
}

// separators returns the offsets of the ;, &, |, (, ) and line breaks of a
// text that end a simple command (not quoted, not part of >&, <&, &> or
// >|), then len(text); nil when the text ends inside a quote.
func separators(text string) []int {
	var out []int
	quote := byte(0)
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else if c == '\\' && quote == '"' {
				i++
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"':
			quote = c
		case c == '&' && ((i > 0 && (text[i-1] == '>' || text[i-1] == '<')) || (i+1 < len(text) && text[i+1] == '>')):
			// >&, <&, &>: a redirection
		case c == '|' && i > 0 && text[i-1] == '>':
			// >|: a redirection
		case strings.IndexByte(";&|()\n", c) >= 0:
			out = append(out, i)
		}
	}
	if quote != 0 {
		return nil
	}
	return append(out, len(text))
}
