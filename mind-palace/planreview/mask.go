package planreview

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

//go:embed prompt.md
var promptTemplate string

// noFocus stands in the prompt when the user gave no focus.
const noFocus = "None given: judge the whole plan."

// Prompt is the text that leaves the machine.
type Prompt struct {
	// Text is the masked prompt, with the focus and the plan in it.
	Text string `json:"prompt"`
	// Bytes is the size of Text.
	Bytes int `json:"bytes"`
	// Masked names the masking rules that fired, sorted; never nil.
	Masked []string `json:"masked"`

	// redactor is what masked Text, and private matches what the private
	// spans held; Run masks the answers with both.
	redactor *redact.Redactor
	private  []*regexp.Regexp
}

// BuildPrompt returns the exact text that Run sends to every reviewer for the
// same input and patterns. It contacts nobody. The whole text is masked with
// the built-in rules, the <private> spans and patterns, the user's
// redactPatterns. An invalid pattern is an error: what it was meant to hide
// would be sent.
func BuildPrompt(in Input, patterns []string) (Prompt, error) {
	redactor, errs := redact.New(patterns)
	if len(errs) > 0 {
		return Prompt{}, fmt.Errorf("nothing was sent, because a masking pattern is invalid: %w", errors.Join(errs...))
	}
	// A <private> tag left open in the focus would run on to a closing tag in
	// the plan and take the markers with it, so the focus is masked alone first.
	focus, fired := maskBuiltin(strings.TrimSpace(in.Focus))
	if focus == "" {
		focus = noFocus
	}
	// One pass, so that a placeholder in the focus or the plan stays as it is.
	text, masked := redactor.String(strings.NewReplacer(
		"{{marker}}", marker(focus, in.Content),
		"{{focus}}", focus,
		"{{plan}}", strings.TrimRight(in.Content, "\n"),
	).Replace(promptTemplate))
	names := redact.Merge(append([]string{}, masked...), fired)
	private := privateMatchers(in.Focus, in.Content)
	return Prompt{Text: text, Bytes: len(text), Masked: names, redactor: redactor, private: private}, nil
}

// maskBuiltin masks with the rules that need no configuration.
func maskBuiltin(s string) (string, []string) {
	redactor, _ := redact.New(nil)
	return redactor.String(s)
}

// marker is a mark that none of the texts contains, so that no text can end
// itself early. The same texts always get the same mark: a dry run shows what
// a run sends.
func marker(texts ...string) string {
	all := strings.Join(texts, "\n")
	for n := 1; ; n++ {
		if mark := fmt.Sprintf("CLUED-REVIEW-%d", n); !strings.Contains(all, mark) {
			return mark
		}
	}
}

// The tags of a private span, as session/redact reads them.
const (
	openPrivate  = "<private>"
	closePrivate = "</private>"
	// privateMask stands where session/redact took a private span out.
	privateMask = "[PRIVATE]"
	// minPrivate is the least text of a private span that is looked for in an
	// answer, in bytes without spaces: less would mask common words.
	minPrivate = 6
)

// privateTexts returns what the private spans of s hold, read as
// session/redact masks them: up to the closing tag, and to the end of the
// line once no closing tag follows.
func privateTexts(s string) []string {
	var texts []string
	closed := true // a closing tag may follow
	for {
		_, rest, found := strings.Cut(s, openPrivate)
		if !found {
			return texts
		}
		if closed {
			if span, after, ok := strings.Cut(rest, closePrivate); ok {
				texts, s = append(texts, span), after
				continue
			}
			closed = false
		}
		line, after, more := strings.Cut(rest, "\n")
		texts = append(texts, line)
		if !more {
			return texts
		}
		s = after
	}
}

// privateMatchers match what the private spans of the texts hold, each span
// as a whole and line by line, with any white space between its words. A
// reviewer that reads the plan file sees the spans, and may quote them.
func privateMatchers(texts ...string) []*regexp.Regexp {
	var patterns []string
	add := func(text string) {
		words := strings.Fields(text)
		if len(strings.Join(words, "")) < minPrivate {
			return
		}
		for i, word := range words {
			words[i] = regexp.QuoteMeta(word)
		}
		patterns = append(patterns, strings.Join(words, `\s+`))
	}
	for _, text := range texts {
		for _, span := range privateTexts(text) {
			add(span)
			for line := range strings.Lines(span) {
				add(line)
			}
		}
	}
	// The longest first, so that a whole span goes before its lines.
	slices.SortFunc(patterns, func(a, b string) int { return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(a, b)) })
	patterns = slices.Compact(patterns)
	matchers := make([]*regexp.Regexp, len(patterns))
	for i, pattern := range patterns {
		matchers[i] = regexp.MustCompile(pattern)
	}
	return matchers
}

// maskAnswer masks a text that a reviewer wrote: what the private spans held,
// then the rules that masked the prompt.
func (p Prompt) maskAnswer(s string) string {
	for _, private := range p.private {
		s = private.ReplaceAllLiteralString(s, privateMask)
	}
	s, _ = p.redactor.String(s)
	return s
}

// maskAnswerText is maskAnswer for a text that may be JSON, in which a secret
// can be written with escapes that the rules do not see: its strings are
// masked as they read once decoded.
func (p Prompt) maskAnswerText(s string) string {
	var value any
	if json.Unmarshal([]byte(s), &value) == nil {
		if raw, err := json.Marshal(p.maskValue(value)); err == nil {
			return string(raw)
		}
	}
	return p.maskAnswer(s)
}

// maskValue masks every string of a decoded JSON value, the names of an
// object included.
func (p Prompt) maskValue(value any) any {
	switch v := value.(type) {
	case string:
		return p.maskAnswer(v)
	case []any:
		for i := range v {
			v[i] = p.maskValue(v[i])
		}
	case map[string]any:
		masked := make(map[string]any, len(v))
		for name, member := range v {
			masked[p.maskAnswer(name)] = p.maskValue(member)
		}
		return masked
	}
	return value
}
