package hookguard

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/kind"
)

// patternChars mark a word whose path bash works out at run time: a glob, a
// brace list, a parameter expansion or a substitution.
const patternChars = "*?[{$`"

// maxPatternWords bounds the words a brace list expands to; past it the
// word is read as a glob.
const maxPatternWords = 64

// patternDenial applies the rule for a write whose path is a pattern (a
// glob, a brace list, an expansion): in each simple command of text that
// writes (shellWriteRe, writersRe: every word; a command that writes only
// by redirection: its redirection targets, see redirectTargets), a word
// holding one of patternChars is denied when its literal parts can reach a managed
// directory: docs/p*/x, docs/{plans,x}/y, docs/$d/x and, from docs, p*.
// Expansions and substitutions are read as *, brace lists are expanded,
// and each path component is matched against the managed directory's
// (case ignored). At least one component the word itself spells with a
// literal character must meet the managed directory, so *.tmp, "$tmp" and
// build/* stay allowed. Relative words are placed from every base; when
// unsure (the directory the script runs in is not known, see backstop) and
// for the superpowers plans directory, which counts wherever it appears,
// the word is also matched at every depth of the managed directory's path
// from cwd (*/plans/*).
func patternDenial(text, cwd string, bases []string, unsure bool, dirs Dirs) *Verdict {
	type managed struct {
		comps  []string // absolute directory's components; nil for a relative one
		anchor []string // the components matched at every depth
		denial string
	}
	var ms []managed
	for _, c := range []struct {
		k   *kind.Kind
		dir string
	}{{kind.Must(kind.Plan), dirs.Plans}, {kind.Must(kind.Story), dirs.Stories}} {
		if c.dir == "" {
			continue
		}
		anchor := components(filepath.ToSlash(c.dir))
		if rel, err := filepath.Rel(cwd, c.dir); cwd != "" && err == nil && !strings.HasPrefix(rel, "..") {
			anchor = components(filepath.ToSlash(rel))
		}
		ms = append(ms, managed{components(filepath.ToSlash(c.dir)), anchor, shellDenial(cwd, c.k, c.dir)})
	}
	ms = append(ms, managed{nil, components(SuperpowersPlansDir), superpowersPlansDenial})

	// The text is read as written and with its substitutions already read as
	// *, so a $( … ) inside a word does not split it at its parentheses.
	// >| is read as > so its | does not cut the segment.
	var segs []string
	for _, t := range []string{text, globify(text)} {
		t = strings.ReplaceAll(t, ">|", ">")
		segs = append(segs, strings.FieldsFunc(t, func(r rune) bool { return strings.ContainsRune(";&|()\n", r) })...)
	}
	for _, seg := range segs {
		// A write command's every word is a path it may write; a command
		// that writes only by redirection writes only to the targets.
		var paths []string
		switch {
		case shellWriteRe.MatchString(seg) || writersRe.MatchString(seg):
			for _, w := range strings.Fields(seg) {
				if k := strings.LastIndexAny(w, "<>"); k >= 0 {
					w = w[k+1:]
				}
				if strings.HasPrefix(w, "-") {
					if k := strings.IndexByte(w, '='); k >= 0 {
						w = w[k+1:]
					}
				}
				paths = append(paths, w)
			}
		case strings.Contains(seg, ">"):
			paths = redirectTargets(strings.Fields(seg))
		}
		for _, w := range paths {
			if !strings.ContainsAny(w, patternChars) {
				continue
			}
			for _, alt := range braceExpand(globify(w)) {
				abs := strings.HasPrefix(alt, "/")
				word := components(alt)
				for _, m := range ms {
					if m.comps != nil {
						if abs {
							if reaches(word, 0, m.comps) {
								return deny(m.denial)
							}
						} else {
							for _, b := range bases {
								seq, from := placed(b, word)
								if reaches(seq, from, m.comps) {
									return deny(m.denial)
								}
							}
						}
					}
					if (unsure || m.comps == nil) && !abs {
						for j := range m.anchor {
							if reaches(word, 0, m.anchor[j:]) {
								return deny(m.denial)
							}
						}
					}
				}
			}
		}
	}
	return nil
}

// components splits a slash-separated path into its non-empty components,
// dropping "." ones.
func components(p string) []string {
	var out []string
	for _, c := range strings.Split(p, "/") {
		if c != "" && c != "." {
			out = append(out, c)
		}
	}
	return out
}

// placed returns the components of a relative word read from base, with
// its literal .. components applied, and the index where the word's own
// components start.
func placed(base string, word []string) ([]string, int) {
	seq := components(filepath.ToSlash(absPath(base, ".")))
	from := len(seq)
	for _, c := range word {
		if c == ".." && from > 0 && len(seq) == from {
			seq, from = seq[:len(seq)-1], from-1
			continue
		}
		seq = append(seq, c)
	}
	return seq, from
}

// reaches reports whether a path whose components are seq can name dir or
// a path inside or above it: every component it shares in depth with dir
// matches dir's (a pattern component as a glob, case ignored), and at least
// one of those from index from on (the word's own) holds a literal
// character.
func reaches(seq []string, from int, dir []string) bool {
	n := min(len(seq), len(dir))
	if n == 0 {
		return false
	}
	literal := false
	for i := 0; i < n; i++ {
		comp := bracketsToAny(seq[i])
		ok, err := path.Match(strings.ToLower(comp), strings.ToLower(dir[i]))
		if err == nil && !ok {
			return false // a pattern Match cannot read counts as a match
		}
		if i >= from && strings.NewReplacer("*", "", "?", "").Replace(comp) != "" {
			literal = true
		}
	}
	return literal
}

// bracketsToAny returns a glob component with each bracket expression
// ([abc], [!a-z], [^x], [[:alpha:]], []a]) read as ?, any one character,
// and the rest of the component read as * from a [ that never closes.
func bracketsToAny(comp string) string {
	var b strings.Builder
	for i := 0; i < len(comp); i++ {
		if comp[i] != '[' {
			b.WriteByte(comp[i])
			continue
		}
		k := i + 1
		if k < len(comp) && (comp[k] == '!' || comp[k] == '^') {
			k++
		}
		if k < len(comp) && comp[k] == ']' {
			k++ // a ] first is a member
		}
		for k < len(comp) && comp[k] != ']' {
			if strings.HasPrefix(comp[k:], "[:") || strings.HasPrefix(comp[k:], "[=") || strings.HasPrefix(comp[k:], "[.") {
				end := strings.Index(comp[k+2:], string(comp[k+1])+"]")
				if end < 0 {
					k = len(comp)
					break
				}
				k += end + 4
				continue
			}
			k++
		}
		if k >= len(comp) {
			b.WriteByte('*')
			return b.String()
		}
		b.WriteByte('?')
		i = k
	}
	return b.String()
}

// globify returns a word with each parameter expansion, command
// substitution and backquoted command replaced by *, the glob of whatever
// it expands to.
func globify(w string) string {
	var b strings.Builder
	for i := 0; i < len(w); i++ {
		c := w[i]
		switch {
		case c == '`':
			if end := strings.IndexByte(w[i+1:], '`'); end >= 0 {
				i += end + 1
			} else {
				i = len(w)
			}
			b.WriteByte('*')
		case c == '$' && i+1 < len(w):
			switch d := w[i+1]; {
			case d == '{' || d == '(':
				closer := map[byte]byte{'{': '}', '(': ')'}[d]
				depth, k := 0, i+1
				for ; k < len(w); k++ {
					if w[k] == d {
						depth++
					} else if w[k] == closer {
						depth--
						if depth == 0 {
							break
						}
					}
				}
				i = k
				b.WriteByte('*')
			case d == '_' || d >= 'a' && d <= 'z' || d >= 'A' && d <= 'Z':
				k := i + 1
				for k < len(w) && isWordByte(w[k]) {
					k++
				}
				i = k - 1
				b.WriteByte('*')
			case strings.IndexByte("@*#?!$-0123456789", d) >= 0:
				i++
				b.WriteByte('*')
			default:
				b.WriteByte(c)
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// braceExpand expands a word's brace lists ({a,b}) as bash does, up to
// maxPatternWords words; a sequence ({1..3}) or a list past the bound reads
// as *.
func braceExpand(w string) []string {
	open := -1
	for i := 0; i < len(w); i++ {
		if w[i] != '{' {
			continue
		}
		depth, comma, end := 0, false, -1
		for k := i; k < len(w); k++ {
			switch w[k] {
			case '{':
				depth++
			case '}':
				depth--
			case ',':
				if depth == 1 {
					comma = true
				}
			}
			if depth == 0 {
				end = k
				break
			}
		}
		if end < 0 {
			return []string{w}
		}
		inner := w[i+1 : end]
		if !comma {
			if strings.Contains(inner, "..") {
				return braceExpand(w[:i] + "*" + w[end+1:])
			}
			continue
		}
		open = i
		var alts []string
		depth, start := 0, 0
		for k := 0; k < len(inner); k++ {
			switch inner[k] {
			case '{':
				depth++
			case '}':
				depth--
			case ',':
				if depth == 0 {
					alts = append(alts, inner[start:k])
					start = k + 1
				}
			}
		}
		alts = append(alts, inner[start:])
		var out []string
		for _, a := range alts {
			for _, x := range braceExpand(w[:open] + a + w[end+1:]) {
				if len(out) >= maxPatternWords {
					return []string{w[:open] + "*" + w[end+1:]}
				}
				out = append(out, x)
			}
		}
		return out
	}
	return []string{w}
}
