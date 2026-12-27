package planreview

import (
	"bytes"
	"cmp"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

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
	private := privateMatchers(redactor, in.Focus, in.Content)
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

// betweenWords matches what strings.Fields takes for white space, which is
// more than \s: the no-break space and the other Unicode spaces too.
const betweenWords = `[\s\v\x{85}\p{Z}]+`

// privateMatchers match what the private spans of the texts hold, each span
// as a whole and line by line, with any white space between its words. A
// reviewer that reads the plan file sees the spans, and may quote them. Each
// is also matched as the redactor leaves it, because maskAnswer runs the
// redactor first.
func privateMatchers(redactor *redact.Redactor, texts ...string) []*regexp.Regexp {
	var patterns []string
	add := func(text string) {
		words := strings.Fields(text)
		if len(strings.Join(words, "")) < minPrivate {
			return
		}
		for i, word := range words {
			words[i] = regexp.QuoteMeta(word)
		}
		patterns = append(patterns, strings.Join(words, betweenWords))
	}
	both := func(text string) {
		add(text)
		if masked, fired := redactor.String(text); len(fired) > 0 {
			add(masked)
		}
	}
	for _, text := range texts {
		for _, span := range privateTexts(text) {
			both(span)
			for line := range strings.Lines(span) {
				both(line)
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

// maskAnswer masks a text that a reviewer wrote: with the rules that masked
// the prompt, then what the private spans held, then the rules once more. The
// rules go first, because a private line found inside a credential would
// break it up and leave its rest unmasked.
func (p Prompt) maskAnswer(s string) string {
	s, _ = p.redactor.String(s)
	for _, private := range p.private {
		s = private.ReplaceAllLiteralString(s, privateMask)
	}
	s, _ = p.redactor.String(s)
	return s
}

// maskAnswerText is maskAnswer for the text of an answer that did not fit the
// format. It is shown, not parsed again, so it need not stay as it was: a
// secret can be written with JSON escapes, which the rules do not see, and
// then the text is masked as it reads once decoded.
func (p Prompt) maskAnswerText(s string) string {
	decoder := json.NewDecoder(strings.NewReader(s))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) == nil && !decoder.More() && onlySpace(decoder.Buffered()) {
		var out bytes.Buffer
		encoder := json.NewEncoder(&out)
		encoder.SetEscapeHTML(false)
		if encoder.Encode(p.maskValue(value)) == nil {
			return p.maskAnswer(strings.TrimSuffix(out.String(), "\n"))
		}
	}
	masked := p.maskAnswer(s)
	decoded := unescapeJSON(s)
	if decoded == s {
		return masked
	}
	// Does the decoded text hold something that the text as written hid?
	if both := p.maskAnswer(decoded); both != unescapeJSON(masked) {
		return both
	}
	return masked
}

// onlySpace reports whether nothing but white space is left to read.
func onlySpace(rest interface{ Read([]byte) (int, error) }) bool {
	var buf [512]byte
	for {
		n, err := rest.Read(buf[:])
		if strings.TrimSpace(string(buf[:n])) != "" {
			return false
		}
		if err != nil {
			return true
		}
	}
}

// maskValue masks every string of a decoded JSON value, the names of an
// object included, and a number that the rules take for a secret.
func (p Prompt) maskValue(value any) any {
	switch v := value.(type) {
	case string:
		return p.maskAnswer(v)
	case json.Number:
		if masked := p.maskAnswer(v.String()); masked != v.String() {
			return masked
		}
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

// unescapeJSON reads the escapes of a JSON string wherever they stand in s,
// as a program would that takes s, or a part of it, for JSON. What is no
// escape stays.
func unescapeJSON(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	simple := map[byte]byte{'"': '"', '\\': '\\', '/': '/', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t'}
	hex := func(at int) (rune, bool) {
		if at+6 > len(s) || s[at] != '\\' || s[at+1] != 'u' {
			return 0, false
		}
		n, err := strconv.ParseUint(s[at+2:at+6], 16, 16)
		return rune(n), err == nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		if c, ok := simple[s[i+1]]; ok {
			b.WriteByte(c)
			i++
			continue
		}
		r, ok := hex(i)
		if !ok {
			b.WriteByte(s[i])
			continue
		}
		i += 5
		if utf16.IsSurrogate(r) {
			if low, ok := hex(i + 1); ok && utf16.DecodeRune(r, low) != utf8.RuneError {
				r = utf16.DecodeRune(r, low)
				i += 6
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}
