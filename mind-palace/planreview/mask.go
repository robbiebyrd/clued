package planreview

import (
	_ "embed"
	"errors"
	"fmt"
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

	// redactor is what masked Text; Run masks the answers with it.
	redactor *redact.Redactor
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
	return Prompt{Text: text, Bytes: len(text), Masked: names, redactor: redactor}, nil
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
