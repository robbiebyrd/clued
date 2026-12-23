package record

import (
	"fmt"
	"regexp"
	"strings"
)

// TextPart is a text part.
func TextPart(text string) Part { return Part{Type: PartText, Text: &text} }

// RoleAssistant is how readers show the source SourceAgent.
const RoleAssistant = "assistant"

// ShownRole is the role a reader shows the step under: that of its source
// (an agent's is "assistant"), but for an injected text the role it was
// written with, or "system" when its parts have kinds.
func (s *Step) ShownRole() string {
	if in := s.Extensions.Facts().Injected; in != nil {
		switch {
		case len(in.Kinds) > 0:
			return SourceSystem
		case in.Role != "":
			return in.Role
		}
	}
	if s.Source == SourceAgent {
		return RoleAssistant
	}
	return s.Source
}

// CheckedTexts are the texts of the step in which error-flag looks for an
// error: its text parts, but none of a message that was a plain string, and
// none that was injected with kinds. Such are the instructions of the
// harness, which speak of errors without being one.
func (s *Step) CheckedTexts() []string {
	facts := s.Extensions.Facts()
	if facts.StringContent || facts.Injected != nil && len(facts.Injected.Kinds) > 0 {
		return nil
	}
	var texts []string
	for _, p := range s.Content {
		if p.Text != nil {
			texts = append(texts, *p.Text)
		}
	}
	return texts
}

// Text is the readable text of the step: its text parts and its compaction
// summary, trimmed, one per line, blank ones left out.
func (s *Step) Text() string {
	var texts []string
	add := func(text string) {
		if text = strings.TrimSpace(text); text != "" {
			texts = append(texts, text)
		}
	}
	for _, p := range s.Content {
		if p.Text != nil {
			add(*p.Text)
		}
	}
	if s.Compaction != nil {
		add(s.Compaction.Summary)
	}
	return strings.Join(texts, "\n")
}

// ActionAt is the call Content[i] stands for, nil when that part is none.
// The two are paired by their order: a damaged line can have two calls with
// one id. It counts the calls before i, so a reader of all parts walks along
// Actions instead.
func (s *Step) ActionAt(i int) *Action {
	if s.Content[i].Type != PartAction {
		return nil
	}
	n := 0
	for _, p := range s.Content[:i] {
		if p.Type == PartAction {
			n++
		}
	}
	if n >= len(s.Actions) {
		return nil
	}
	return &s.Actions[n]
}

// OutputText is the text of the action's result: its text parts as they
// are, joined by newlines.
func (a *Action) OutputText() string {
	var texts []string
	for _, p := range a.Output {
		if p.Text != nil {
			texts = append(texts, *p.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// ChangedFiles are the files a call changes, each once and in its order; a
// file that is moved goes by its new name.
func (c *Canonical) ChangedFiles() []string {
	if c == nil {
		return nil
	}
	changes := []Canonical{*c}
	if c.Multi != nil {
		changes = c.Multi.Actions
	}
	var files []string
	seen := map[string]bool{"": true}
	for _, one := range changes {
		var file string
		switch {
		case one.FileWrite != nil:
			file = one.FileWrite.Path
		case one.FileDelete != nil:
			file = one.FileDelete.Path
		case one.FileMove != nil:
			file = one.FileMove.Destination
		}
		if !seen[file] {
			seen[file] = true
			files = append(files, file)
		}
	}
	return files
}

var madeUpID = regexp.MustCompile(`^seq:-?\d+#\d+$`)

// MadeUpID is the id of an action whose block has none, from the line's seq
// and the block's index: ATIF requires an id, and this one pairs with
// nothing.
func MadeUpID(seq, block int) string { return fmt.Sprintf("seq:%d#%d", seq, block) }

// NativeID is the id the agent gave the action, "" when it gave none and
// ActionID is made up.
func (a *Action) NativeID() string {
	if madeUpID.MatchString(a.ActionID) {
		return ""
	}
	return a.ActionID
}
