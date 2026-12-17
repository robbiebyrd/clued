package markdown

import (
	"errors"
	"strings"
)

// Checkbox is one task-list item anywhere in a document's content: a bullet
// line (`-`, `*` or `+`) whose text starts with `[ ]`, `[x]` or `[~]`,
// outside fenced code blocks.
type Checkbox struct {
	// Index is the 1-based position among the content's checkboxes, in
	// document order.
	Index int `json:"index"`
	// Line is the 0-based line of the content the checkbox is on.
	Line int `json:"line"`
	// State is open, done or not_applicable.
	State string `json:"state"`
	// Text is what follows the marker, trimmed.
	Text string `json:"text"`
}

var (
	// ErrUnknownCheckbox is returned for an index the content has no
	// checkbox at.
	ErrUnknownCheckbox = errors.New("no checkbox at that index")
	// ErrCheckboxChanged is returned when the checkbox's text is not the
	// expected one: the content changed since the caller read it.
	ErrCheckboxChanged = errors.New("the checkbox's text is not the expected one")
)

// Checkboxes lists every checkbox of the content in document order.
func Checkboxes(content string) []Checkbox {
	var out []Checkbox
	for i, l := range Lines(content) {
		if l.InFence {
			continue
		}
		m := checkItemRe.FindStringSubmatch(l.Text)
		if m == nil {
			continue
		}
		out = append(out, Checkbox{Index: len(out) + 1, Line: i, State: stateOf(m[2]), Text: strings.TrimSpace(m[4])})
	}
	return out
}

// SetCheckbox sets the state of the checkbox at index (1-based, as
// Checkboxes numbers them) and returns the new content; only the marker
// character changes. A non-empty expect must equal the checkbox's text
// (both trimmed), or ErrCheckboxChanged is returned and nothing changes.
func SetCheckbox(content string, index int, state, expect string) (string, error) {
	boxes := Checkboxes(content)
	if index < 1 || index > len(boxes) {
		return "", ErrUnknownCheckbox
	}
	box := boxes[index-1]
	if expect != "" && strings.TrimSpace(expect) != box.Text {
		return "", ErrCheckboxChanged
	}
	lines := strings.Split(content, "\n")
	m := checkItemRe.FindStringSubmatch(lines[box.Line])
	at := len(m[1]) + 1
	text := lines[box.Line]
	lines[box.Line] = text[:at] + markOf(state) + text[at+1:]
	return strings.Join(lines, "\n"), nil
}
