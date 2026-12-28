package planreview

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	// Digest names Text, for Options.Expect.
	Digest string `json:"digest"`
	// Masked names the masking rules that fired, sorted; never nil.
	Masked []string `json:"masked"`

	// redactor is what masked Text, and private matches what the private
	// spans held; Run masks the answers with both.
	redactor *redact.Redactor
	private  []*regexp.Regexp
}

// What the prompt says of the repository. Every reviewer of a run gets the same
// text, so each of the two is also true for one of kind api.
const (
	withRepository = "If you can read the repository, read only what the plan names and what you need to check a claim. " +
		"Change nothing and run nothing. If you can not read it, do not guess what the code does."
	withoutRepository = "You can not read the repository: this text is all you get, and a folder you may be running in is empty. " +
		"Do not look for files and run nothing. Do not guess what the code does: take your evidence from the plan."
)

// BuildPrompt returns the exact text that Run sends to every reviewer for the
// same input and patterns. It contacts nobody. The whole text is masked with
// the built-in rules, the <private> spans and patterns, the user's
// redactPatterns. An invalid pattern is an error: what it was meant to hide
// would be sent. So are private tags that do not pair up.
func BuildPrompt(in Input, patterns []string) (Prompt, error) {
	redactor, errs := redact.New(patterns)
	if len(errs) > 0 {
		return Prompt{}, fmt.Errorf("nothing was sent, because a masking pattern is invalid: %w", errors.Join(errs...))
	}
	for _, part := range []struct{ name, text string }{{"the focus", in.Focus}, {"the plan", in.Content}} {
		if problem := privateProblem(part.text); problem != "" {
			return Prompt{}, fmt.Errorf("nothing was sent, because the private tags of %s do not pair up: %s "+
				"(lines counted without the front matter). Close the span, or write the tag in another way where the text only names it",
				part.name, problem)
		}
	}
	// A <private> tag left open in the focus would run on to a closing tag in
	// the plan and take the markers with it, so the focus is masked alone first.
	focus, fired := maskBuiltin(strings.TrimSpace(in.Focus))
	if focus == "" {
		focus = noFocus
	}
	repository := withoutRepository
	if in.Dir != "" {
		repository = withRepository
	}
	// One pass, so that a placeholder in the focus or the plan stays as it is.
	text, masked := redactor.String(strings.NewReplacer(
		"{{marker}}", marker(focus, in.Content),
		"{{focus}}", focus,
		"{{repository}}", repository,
		"{{plan}}", strings.TrimRight(in.Content, "\n"),
	).Replace(promptTemplate))
	names := redact.Merge(append([]string{}, masked...), fired)
	private := privateMatchers(redactor, in.Focus, in.Content)
	return Prompt{Text: text, Bytes: len(text), Digest: digestTexts([]string{text}), Masked: names, redactor: redactor, private: private}, nil
}

// digestTexts names what the reviewers of one run are sent, one text for each:
// "sha256:" and the SHA-256 of the text in hex when all get the same one. When
// the texts differ, it is the SHA-256 of the sorted digests of the different
// ones, a line each, so that a change of any of them changes it.
func digestTexts(texts []string) string {
	digests := make([]string, len(texts))
	for i, text := range texts {
		digests[i] = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(text)))
	}
	slices.Sort(digests)
	digests = slices.Compact(digests)
	if len(digests) == 1 {
		return digests[0]
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(strings.Join(digests, "\n"))))
}

var digestForm = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// IsDigest reports whether s has the form of a digest.
func IsDigest(s string) bool { return digestForm.MatchString(s) }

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

// privateProblem says what is wrong with the private tags of text: a span
// opened inside another, one that is never closed, or a closing tag alone.
// session/redact masks a span to its first closing tag, and one without a
// closing tag to the end of its line, so the rest of such a span would be
// sent. The answer quotes no text, only lines.
func privateProblem(text string) string {
	line, opened := 1, 0 // opened is the line of the open span, 0 without one
	for i := 0; i < len(text); {
		switch rest := text[i:]; {
		case strings.HasPrefix(rest, openPrivate):
			if opened > 0 {
				return fmt.Sprintf("line %d opens a span inside the one that line %d opened", line, opened)
			}
			opened = line
			i += len(openPrivate)
		case strings.HasPrefix(rest, closePrivate):
			if opened == 0 {
				return fmt.Sprintf("line %d closes a span that nothing opened", line)
			}
			opened = 0
			i += len(closePrivate)
		default:
			if text[i] == '\n' {
				line++
			}
			i++
		}
	}
	if opened > 0 {
		return fmt.Sprintf("the span that line %d opens is never closed", opened)
	}
	return ""
}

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
		// Not when the rules leave next to nothing of it: their own marks are
		// no private text.
		if masked, fired := redactor.String(text); len(fired) > 0 && len(strings.Join(strings.Fields(redactionMark.ReplaceAllString(masked, "")), "")) >= minPrivate {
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

// redactionMark matches what the rules put in the place of a secret.
var redactionMark = regexp.MustCompile(`\[REDACTED:[^\]]*\]|\[PRIVATE\]`)

// maskAnswer masks a text that a reviewer wrote: with the rules that masked
// the prompt, and what the private spans held. The two can get in each
// other's way: a private line found inside a credential breaks it up and
// leaves its rest, and a rule that fires across the end of a private span
// leaves the rest of the span. Either shows as a difference between the two
// orders, and then nothing of the text is shown.
func (p Prompt) maskAnswer(s string) string {
	rules := func(s string) string {
		s, _ = p.redactor.String(s)
		return s
	}
	spans := func(s string) string {
		for _, private := range p.private {
			s = private.ReplaceAllLiteralString(s, privateMask)
		}
		return s
	}
	rulesFirst := rules(spans(rules(s)))
	if len(p.private) > 0 && rulesFirst != rules(spans(s)) {
		return privateMask
	}
	return rulesFirst
}

// maskAnswerText is maskAnswer for the text of an answer that did not fit the
// format. It is shown, not parsed again, so it need not stay as it was: a
// secret can be written with JSON escapes, which the rules do not see.
//
// JSON is written out again from its decoded values, each string masked as it
// reads. Other text is masked as it is written and as it reads with its
// escapes decoded, and there are two ways to the second: mask and decode, or
// decode and mask. Where two ways differ, one form cut or hid a match of the
// other, and nothing of the text is shown.
//
// This finds what a reviewer quotes as it stands. It does not find a part of
// a private line, or a secret that a reviewer writes in another form.
func (p Prompt) maskAnswerText(s string) string {
	written := p.maskAnswer(s)
	if value, ok := decodeJSON(s); ok {
		shown, ok := p.maskJSON(value)
		switch {
		case !ok:
			return privateMask
		case written == s:
			return shown
		}
		// The rules also found something in the text as it is written. It
		// must come to the same as the decoded values did. When it does not,
		// or when a mask took a part of the JSON itself, neither way is sure
		// to have all that the other found.
		if again, ok := decodeJSON(written); ok {
			if other, ok := p.maskJSON(again); ok && other == shown {
				return shown
			}
		}
		return privateMask
	}
	decoded := unescapeJSON(s)
	if decoded == s {
		return written
	}
	writtenFirst := p.maskAnswer(unescapeJSON(written))
	switch {
	case writtenFirst != p.maskAnswer(decoded):
		return privateMask
	case writtenFirst == unescapeJSON(written):
		return written // decoding brought nothing to light
	}
	return writtenFirst
}

// maskJSON writes a decoded JSON value out with its strings masked, and
// masks what it wrote once more as text.
func (p Prompt) maskJSON(value any) (string, bool) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(p.maskValue(value)) != nil {
		return "", false
	}
	return p.maskAnswer(strings.TrimSuffix(out.String(), "\n")), true
}

// decodeJSON decodes s when it is one JSON value and nothing else. A number
// stays as it is written.
func decodeJSON(s string) (any, bool) {
	decoder := json.NewDecoder(strings.NewReader(s))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return nil, false
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, false
	}
	return value, true
}

// maskValue gives a decoded JSON value with every string masked, the names
// of an object included, and with a number that the rules take for a secret
// masked too. It leaves value as it is.
func (p Prompt) maskValue(value any) any {
	switch v := value.(type) {
	case string:
		return p.maskAnswer(v)
	case json.Number:
		if masked := p.maskAnswer(v.String()); masked != v.String() {
			return masked
		}
	case []any:
		masked := make([]any, len(v))
		for i := range v {
			masked[i] = p.maskValue(v[i])
		}
		return masked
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
