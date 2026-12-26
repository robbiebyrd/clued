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
	// has is set for a built-in rule: a text that every match holds, which
	// is much faster to look for than the pattern. Group 1 of such a rule's
	// pattern is no part of the credential and stays.
	has string
	// masked, when set, does the masking in the place of Re, which is then nil.
	masked func(string) string
}

// mask is s with the matches of the rule masked, and whether there were any.
func (rule Rule) mask(s string) (string, bool) {
	if rule.masked != nil {
		masked := rule.masked(s)
		return masked, masked != s
	}
	if !strings.Contains(s, rule.has) || !rule.Re.MatchString(s) {
		return s, false
	}
	mask := "[REDACTED:" + rule.Name + "]"
	if rule.has != "" {
		return rule.Re.ReplaceAllString(s, "${1}"+mask), true
	}
	return rule.Re.ReplaceAllLiteralString(s, mask), true
}

// Builtin are the credential rules applied at capture: the privacy-redact
// enricher's API-key, AWS-key and JWT patterns plus GitHub and Slack tokens,
// PEM private keys and the login in an address (LoginRule), which comes last
// because a password can hold the mark of another rule. E-mail addresses are
// not secrets and stay; a redactPatterns entry masks them too when wanted.
var Builtin = []Rule{
	{Name: "private-key", Re: regexp.MustCompile(`()-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`), has: "-----BEGIN "},
	{Name: "api-key", Re: regexp.MustCompile(KeyStart + `sk-[A-Za-z0-9_-]{20,}`), has: "sk-"},
	{Name: "aws-key", Re: regexp.MustCompile(WordStart + `AKIA[0-9A-Z]{16}\b`), has: "AKIA"},
	{Name: "jwt", Re: regexp.MustCompile(WordStart + `eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b`), has: "eyJ"},
	{Name: "github-token", Re: regexp.MustCompile(WordStart + `(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})\b`), has: "_"},
	{Name: "slack-token", Re: regexp.MustCompile(WordStart + `xox[abposr]-[A-Za-z0-9-]{10,}`), has: "xox"},
	{Name: LoginRule, masked: MaskLogins},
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

// String masks s, returning the masked text and the names of the rules that
// fired (none when nothing matched; the text is then s itself).
func (r *Redactor) String(s string) (string, []string) { return apply(r.rules, s) }

func apply(rules []Rule, s string) (string, []string) {
	var fired []string
	if strings.Contains(s, openPrivate) {
		s = maskPrivate(s)
		fired = append(fired, PrivateRule)
	}
	for _, rule := range rules {
		masked, matched := rule.mask(s)
		if matched {
			s = masked
			fired = append(fired, rule.Name)
		}
	}
	return s, fired
}

// maskPrivate replaces each <private>…</private> span of s with [PRIVATE]; an
// unclosed one runs to the end of its line. It reads s once: a regular
// expression looks for the closing tag up to the end of the text again at
// every unclosed one.
func maskPrivate(s string) string {
	var b strings.Builder
	closed := true // a closing tag may follow
	for {
		before, rest, found := strings.Cut(s, openPrivate)
		b.WriteString(before)
		if !found {
			return b.String()
		}
		b.WriteString("[PRIVATE]")
		if closed {
			if _, s, closed = strings.Cut(rest, closePrivate); closed {
				continue
			}
		}
		line := strings.IndexByte(rest, '\n')
		if line < 0 {
			return b.String()
		}
		s = rest[line:]
	}
}

// Value masks every string in a JSON-shaped value (maps, slices, strings)
// and returns a copy with the masked strings, and the sorted names of the
// rules that fired. The keys of a map are masked too (see keys). A value with
// nothing to mask is returned as it is.
func (r *Redactor) Value(v any) (any, []string) {
	fired := map[string]bool{}
	out := r.walk(v, fired)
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

func (r *Redactor) walk(v any, fired map[string]bool) any {
	switch x := v.(type) {
	case string:
		masked, names := r.String(x)
		for _, n := range names {
			fired[n] = true
		}
		return masked
	case map[string]any:
		return r.object(x, fired)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = r.walk(e, fired)
		}
		return out
	case session.Doc:
		return session.Doc(r.object(x, fired))
	}
	return v
}

func (r *Redactor) object(x map[string]any, fired map[string]bool) map[string]any {
	renamed := keys(x, fired)
	out := make(map[string]any, len(x))
	for k, e := range x {
		if masked, ok := renamed[k]; ok {
			k = masked
		}
		out[k] = r.walk(e, fired)
	}
	return out
}

// keys gives the masked name of each key of x that holds something to mask.
// Only the built-in rules and <private> spans count: the user's patterns are
// written for texts, and one that matches a name such as "type" would hide
// the field from every reader. A name that another key has already gets a
// number, " (2)" and up, in the order of the original keys, so no entry
// replaces another.
func keys(x map[string]any, fired map[string]bool) map[string]string {
	var renamed map[string]string
	for k := range x {
		masked, names := apply(Builtin, k)
		if len(names) == 0 {
			continue
		}
		if renamed == nil {
			renamed = map[string]string{}
		}
		renamed[k] = masked
		for _, n := range names {
			fired[n] = true
		}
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

// openPrivate and closePrivate delimit a private span.
const (
	openPrivate  = "<private>"
	closePrivate = "</private>"
)

// StripPrivate removes every <private>…</private> span from text, tags
// included. Spans nest: the text stays private until every opened span is
// closed, and an unclosed span drops the rest of the text. Memory runs it
// before anything reaches an engine or the store.
func StripPrivate(text string) string {
	if !strings.Contains(text, openPrivate) {
		return text
	}
	var b strings.Builder
	depth := 0
	for len(text) > 0 {
		open := strings.Index(text, openPrivate)
		if depth == 0 {
			if open < 0 {
				b.WriteString(text)
				break
			}
			b.WriteString(text[:open])
			text = text[open+len(openPrivate):]
			depth = 1
			continue
		}
		end := strings.Index(text, closePrivate)
		if end < 0 {
			break // unclosed: the rest is private
		}
		if open >= 0 && open < end {
			depth++
			text = text[open+len(openPrivate):]
			continue
		}
		depth--
		text = text[end+len(closePrivate):]
	}
	return b.String()
}
