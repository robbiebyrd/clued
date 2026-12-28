// Package redact masks secrets in captured session data before it is
// written: credentials the built-in rules recognise, the user's own
// patterns, and <private>…</private> spans. Store wraps a session.Store so
// every write path (the daemon, the tailer, backfill, the relay's catch-up)
// redacts the same way, and drops what belongs to an excluded path, so
// neither the local store nor a clued server ever holds the original.
package redact

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// WordStart is the part of a credential pattern that matches where a word
// starts, also right after an escape such as \n in JSON, a program or a shell
// command or %0A in an address, whose last letter would hide the start from
// \b. The escape is its group, which a caller writes back in front of the mask.
// KeyStart is the same for a pattern that begins with sk-, without \a: that is
// far more often a folder or a branch, C:\src\ask-first, than a bell. A percent
// code counts when it holds a digit: the others stand for no ASCII character
// and would match a word, as in 100%cask-strength.
const (
	WordStart = `(\\(?:a|` + escapes
	KeyStart  = `(\\(?:` + escapes

	escapes = `[befnrtv]|0?[0-7]{1,3}|x[0-9A-Fa-f]{2}|u[0-9A-Fa-f]{4}|U[0-9A-Fa-f]{8})|%(?:25)*(?:[0-9][0-9A-Fa-f]|[A-Fa-f][0-9])|\b)`
)

// Rule is a named pattern whose matches are replaced by [REDACTED:<name>].
type Rule struct {
	Name string
	Re   *regexp.Regexp
	// has is set for a built-in rule: texts of which every match holds one,
	// which are much faster to look for than the pattern. Group 1 of such a
	// rule's pattern is no part of the credential and stays.
	has []string
	// near is set when the pattern begins with WordStart or KeyStart, goes on
	// with a text of has, and matches only what inRun allows. It then runs only
	// on the parts of a text that maskNear finds.
	near bool
	// masked, when set, does the masking in the place of Re, which is then nil.
	// It masks in passes and calls its argument with the edits of each.
	masked func(string, func([]edit)) string
}

// mask is s with the matches of the rule masked, and whether there were any.
func (rule Rule) mask(s string) (string, bool) {
	if rule.masked != nil {
		masked := rule.masked(s, func([]edit) {})
		return masked, masked != s
	}
	if rule.has != nil && !containsOne(s, rule.has) {
		return s, false
	}
	mask := "[REDACTED:" + rule.Name + "]"
	switch {
	case rule.near:
		return rule.maskNear(s, "${1}"+mask)
	case !rule.Re.MatchString(s):
		return s, false
	case rule.has != nil:
		return rule.Re.ReplaceAllString(s, "${1}"+mask), true
	}
	return rule.Re.ReplaceAllLiteralString(s, mask), true
}

func containsOne(s string, texts []string) bool {
	for _, text := range texts {
		if strings.Contains(s, text) {
			return true
		}
	}
	return false
}

// maskNear is Re.ReplaceAllString(s, mask), and whether there was a match, for
// a rule with near. A match lies within one run of the bytes that inRun allows.
// What is around a run is no part of a word, so \b holds at its ends as at those
// of a text, and each run can be masked alone. A run without a text of has is
// passed, and so is such a text in the middle of a word, unless an escape can be
// before it: no match starts there. Every byte is read a fixed number of times.
func (rule Rule) maskNear(s, mask string) (string, bool) {
	var b strings.Builder
	written := 0
	next := make([]int, len(rule.has)) // where each text of has comes next
	for i := range next {
		next[i] = -1
	}
	for pos := 0; ; {
		at := len(s)
		for i, text := range rule.has {
			if next[i] < pos {
				if next[i] = strings.Index(s[pos:], text); next[i] < 0 {
					next[i] = len(s)
				} else {
					next[i] += pos
				}
			}
			at = min(at, next[i])
		}
		if at == len(s) {
			break
		}
		from, to, escape := at, at, false
		for from > pos && inRun(s[from-1]) {
			from--
			escape = escape || s[from] == '\\' || s[from] == '%'
		}
		if at > 0 && inWord(s[at-1]) && !escape {
			pos = at + 1
			continue
		}
		for to < len(s) && inRun(s[to]) {
			to++
		}
		if masked := rule.Re.ReplaceAllString(s[from:to], mask); masked != s[from:to] {
			b.WriteString(s[written:from])
			b.WriteString(masked)
			written = to
		}
		pos = to
	}
	if written == 0 {
		return s, false
	}
	b.WriteString(s[written:])
	return b.String(), true
}

// inWord reports whether \b takes c for a part of a word, and inRun whether a
// rule with near can match c, the escape before a credential included.
func inWord(c byte) bool { return isAlnum(rune(c)) || c == '_' }
func inRun(c byte) bool  { return inWord(c) || c == '-' || c == '.' || c == '\\' || c == '%' }

// openKey is a private key whose end is cut off: the first line and what follows
// of its text, the headers of an encrypted key included, across line breaks (also
// written ones, with one backslash or more), the signs of a diff, of added and of
// removed lines, and the numbers of lines. It needs 20
// characters of a key and stops where its text does: many programs and guides
// name the first line alone, and what is after that must stay.
const (
	keyBreak = `(?:\s|\\+[nrt]|[-+<>|]|\d{1,6}(?:→|\t|\\+t))*`
	openKey  = `()-----BEGIN [A-Z ]*PRIVATE KEY-----(?:` + keyBreak + `(?:Proc-Type|DEK-Info): ?[A-Za-z0-9,-]+)*(?:` +
		keyBreak + `[A-Za-z0-9+/=]{20,})+(?:` + keyBreak + `[A-Za-z0-9+/=]+)?`
)

// Builtin are the credential rules applied at capture: the privacy-redact
// enricher's API-key, AWS-key and JWT patterns plus GitHub and Slack tokens,
// PEM private keys (whole, then those without an end) and the login in an
// address (LoginRule), which comes last
// because a password can hold the mark of another rule. E-mail addresses are
// not secrets and stay; a redactPatterns entry masks them too when wanted.
var Builtin = []Rule{
	{Name: "private-key", Re: regexp.MustCompile(`()-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`), has: []string{"-----BEGIN "}},
	{Name: "private-key", Re: regexp.MustCompile(openKey), has: []string{"-----BEGIN "}},
	{Name: "api-key", Re: regexp.MustCompile(KeyStart + `sk-[A-Za-z0-9_-]{20,}`), has: []string{"sk-"}, near: true},
	{Name: "aws-key", Re: regexp.MustCompile(WordStart + `AKIA[0-9A-Z]{16}\b`), has: []string{"AKIA"}, near: true},
	{Name: "jwt", Re: regexp.MustCompile(WordStart + `eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b`), has: []string{"eyJ"}, near: true},
	{Name: "github-token", Re: regexp.MustCompile(WordStart + `(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})\b`), has: []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"}, near: true},
	{Name: "slack-token", Re: regexp.MustCompile(WordStart + `xox[abposr]-[A-Za-z0-9-]{10,}`), has: []string{"xox"}, near: true},
	{Name: LoginRule, masked: maskLogins},
}

// PrivateRule is the name recorded for a <private> span.
const PrivateRule = "private"

// Redactor applies the rules; build it with New.
type Redactor struct {
	rules []Rule
}

// New returns the redactor of the built-in rules plus extra, the user's
// redactPatterns (named pattern-1, pattern-2, … in order). A pattern that
// does not compile is skipped and reported in errs; the rest still apply.
func New(extra []string) (r *Redactor, errs []error) {
	rules := slices.Clone(Builtin)
	for i, p := range extra {
		re, err := regexp.Compile(p)
		if err != nil {
			errs = append(errs, fmt.Errorf("redactPatterns[%d]: %w", i, err))
			continue
		}
		rules = append(rules, Rule{Name: fmt.Sprintf("pattern-%d", i+1), Re: re})
	}
	return &Redactor{rules: rules}, errs
}

// OrBuiltin is r, or the redactor of the built-in rules alone when r is nil. What
// always masks (the notes, the roll-ups and the digests of memory) takes its
// redactor from here; elsewhere a nil one masks nothing (see AtCapture).
func OrBuiltin(r *Redactor) *Redactor {
	if r == nil {
		r, _ = New(nil)
	}
	return r
}

// AtCapture is the redactor of what cfg captures, nil when it masks nothing,
// and what is wrong with its patterns.
func AtCapture(cfg session.Config) (r *Redactor, errs []error) {
	if !cfg.RedactsAtCapture() {
		return nil, nil
	}
	return New(cfg.RedactPatterns)
}

// String masks s, returning the masked text and the names of the rules that
// fired (none when nothing matched; the text is then s itself).
func (r *Redactor) String(s string) (string, []string) {
	return apply(r.rules, s, place{})
}

// apply masks s, a string at p: its private spans, then what the rules find in
// the rest.
func apply(rules []Rule, s string, p place) (string, []string) {
	var fired []string
	if masked := p.maskPrivate(s); masked != s {
		s = masked
		fired = append(fired, PrivateRule)
	}
	for _, rule := range rules {
		masked, matched := rule.mask(s)
		if matched {
			s = masked
			if !slices.Contains(fired, rule.Name) {
				fired = append(fired, rule.Name)
			}
		}
	}
	return s, fired
}

// Value masks every string in a JSON-shaped value (maps, slices, strings)
// and returns a copy with the masked strings, and the sorted names of the
// rules that fired. The keys of a map are masked too (see keys). A private span
// can run on through the strings of a list (see place). A value with nothing to
// mask is returned as it is.
func (r *Redactor) Value(v any) (any, []string) {
	fired := map[string]bool{}
	out := walk{
		text: func(s string, at place) string {
			masked, names := apply(r.rules, s, at)
			for _, n := range names {
				fired[n] = true
			}
			return masked
		},
		keys: func(x map[string]any) map[string]string { return keys(x, fired) },
	}.value(v, place{})
	if len(fired) == 0 {
		return v, nil
	}
	names := make([]string, 0, len(fired))
	for n := range fired {
		names = append(names, n)
	}
	slices.Sort(names)
	return out, names
}

// WithoutPrivate is v, a record as Value takes it, without its private spans,
// tags included: they run where Value masks them, and nothing is left in their
// place, as StripPrivate does with a text. A string wholly inside a span is
// empty then, so a list keeps its length, and a line of an edit keeps the sign
// before it. found is false for a record without an opening tag, which is
// returned as it is.
func WithoutPrivate(v any) (public any, found bool) {
	if !anyText(v, func(s string) bool { return strings.Contains(s, openPrivate) }) {
		return v, false
	}
	return walk{
		text: func(s string, at place) string { return Place{at}.Text(s).Public },
		keys: func(x map[string]any) map[string]string { return rename(x, StripPrivate) },
	}.value(v, place{}), true
}

// SpellsPrivate reports whether a string or a key in v has an opening tag as it
// is or with < or > written as an escape of JSON or a program (\u003c, \x3c,
// \u{3c}, \74), behind any number of backslashes. What such a string stands for
// can hold a private span that no reader of the string itself sees.
func SpellsPrivate(v any) bool {
	return anyText(v, func(s string) bool { return strings.Contains(s, "private") && spelledTag.MatchString(s) })
}

var spelledTag = regexp.MustCompile(`(?:<|\\(?:u003[cC]|u\{0*3[cC]\}|x3[cC]|0?74))private(?:>|\\+(?:u003[eE]|u\{0*3[eE]\}|x3[eE]|0?76))`)

// anyText reports whether has is true of a string or a key in v.
func anyText(v any, has func(string) bool) bool {
	switch x := v.(type) {
	case string:
		return has(x)
	case map[string]any:
		for k, e := range x {
			if has(k) || anyText(e, has) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(x, func(e any) bool { return anyText(e, has) })
	case session.Doc:
		return anyText(map[string]any(x), has)
	}
	return false
}

// walk makes a copy of a JSON-shaped value with other strings: text gives the
// one for a string at its place, and keys the new names of those keys of an
// object that get one.
type walk struct {
	text func(s string, at place) string
	keys func(x map[string]any) map[string]string
}

func (w walk) value(v any, at place) any {
	switch x := v.(type) {
	case string:
		return w.text(x, at)
	case map[string]any:
		return w.object(x, at)
	case []any:
		out, items := make([]any, len(x)), at.items()
		for i, e := range x {
			out[i] = w.value(e, items)
		}
		return out
	case session.Doc:
		return session.Doc(w.object(x, at))
	}
	return v
}

func (w walk) object(x map[string]any, at place) map[string]any {
	renamed := w.keys(x)
	out := make(map[string]any, len(x))
	for k, e := range x {
		name := k
		if other, ok := renamed[k]; ok {
			name = other
		}
		out[name] = w.value(e, at.fieldOf(x, k))
	}
	return out
}

// keys gives the masked name of each key of x that holds something to mask.
// Only the built-in rules and <private> spans count: the user's patterns are
// written for texts, and one that matches a name such as "type" would hide
// the field from every reader.
func keys(x map[string]any, fired map[string]bool) map[string]string {
	return rename(x, func(k string) string {
		masked, names := apply(Builtin, k, place{})
		for _, n := range names {
			fired[n] = true
		}
		return masked
	})
}

// rename gives the new name of each key of x that mask changes. A name that
// another key has already gets a number, " (2)" and up, in the order of the
// original keys, so no entry replaces another.
func rename(x map[string]any, mask func(string) string) map[string]string {
	var renamed map[string]string
	for k := range x {
		masked := mask(k)
		if masked == k {
			continue
		}
		if renamed == nil {
			renamed = map[string]string{}
		}
		renamed[k] = masked
	}
	taken, next := map[string]bool{}, map[string]int{}
	for _, k := range slices.Sorted(maps.Keys(renamed)) {
		masked := renamed[k]
		name := masked
		used := func(name string) bool {
			_, has := x[name]
			return has || taken[name]
		}
		n := max(next[masked], 2) // the numbers below are taken
		for ; used(name); n++ {
			name = fmt.Sprintf("%s (%d)", masked, n)
		}
		next[masked] = n
		renamed[k], taken[name] = name, true
	}
	return renamed
}

// Merge adds the names of b to a, sorted and without duplicates.
func Merge(a, b []string) []string {
	if len(b) == 0 {
		return a
	}
	out := append(slices.Clone(a), b...)
	slices.Sort(out)
	return slices.Compact(out)
}

// openPrivate and closePrivate delimit a private span, and privateMark stands
// in the place of one.
const (
	openPrivate  = "<private>"
	closePrivate = "</private>"
	privateMark  = "[PRIVATE]"
)

// cutPrivate cuts s around its first private span, which runs from the first
// opening tag to the closing tag that pairs with it, or to the end of s when
// none does: spans nest. A closing tag that no opening tag precedes is text.
func cutPrivate(s string) (before, span, after string, found bool) {
	before, rest, found := strings.Cut(s, openPrivate)
	if !found {
		return s, "", "", false
	}
	span, after, _ = endPrivate(rest, 1)
	return before, span, after, true
}

// endPrivate cuts s, which begins inside depth private spans, around the
// closing tag that ends the outermost of them. Without one all of s is the
// span, and open is how many are open at its end. It reads s once, up to the
// end of the span: a search for the next tag of one kind would read the rest of
// s again at every tag of the other kind.
func endPrivate(s string, depth int) (span, after string, open int) {
	for i := 0; ; {
		next := strings.IndexByte(s[i:], '<')
		if next < 0 {
			return s, "", depth
		}
		i += next
		switch {
		case strings.HasPrefix(s[i:], openPrivate):
			depth++
			i += len(openPrivate)
		case strings.HasPrefix(s[i:], closePrivate):
			depth--
			if depth == 0 {
				return s[:i], s[i+len(closePrivate):], 0
			}
			i += len(closePrivate)
		default:
			i++
		}
	}
}

// keepPublic is what is around the private spans of s, which begins inside depth
// of them: the text before the first, those between them and the one after the
// last, also when they are empty. open is how many are open at the end of s.
func keepPublic(s string, depth int) (kept []string, open int) {
	if depth > 0 {
		kept = []string{""}
	}
	for {
		if depth == 0 {
			before, rest, found := strings.Cut(s, openPrivate)
			kept = append(kept, before)
			if !found {
				return kept, 0
			}
			s, depth = rest, 1
		}
		if _, s, depth = endPrivate(s, depth); depth > 0 {
			return append(kept, ""), depth
		}
	}
}

// StripPrivate removes every private span from text, tags included, where
// String puts a mark. Memory runs it before anything reaches an engine or the
// store.
func StripPrivate(text string) string {
	return Place{}.Text(text).Public
}

// PrivateTexts returns what each private span of text holds, without its own
// tags but with those of the spans inside it.
func PrivateTexts(text string) []string {
	var texts []string
	for {
		_, span, after, found := cutPrivate(text)
		if !found {
			return texts
		}
		texts, text = append(texts, span), after
	}
}
