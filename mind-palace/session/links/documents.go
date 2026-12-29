package links

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/model"
)

// providerClued is the provider of the stories and plans, which clued keeps.
const providerClued = "clued"

// IsDocument reports whether the link is one of clued's own stories or plans.
// Such a link has the document's id and no address or title: those of the
// document as it is now are read where the link is shown.
func (l Link) IsDocument() bool { return isDocument(l.Kind) }

func isDocument(kind string) bool { return kind == KindStory || kind == KindPlan }

const documentID = `[0-9]{4}-[a-z0-9]{3}`

var (
	// documentFile is the path of a story's or a plan's file: the folder tells
	// which it is.
	documentFile = regexp.MustCompile(`(?:^|[^\w-])(plans|stories)/(?:archive/)?(` + documentID + `)-[a-z0-9]`)
	// documentNamed is an id in a prompt after the word for what it is.
	documentNamed = regexp.MustCompile("(?i)\\b(plan|story)\\s+[`\"'(#]?(" + documentID + `)(?:[^\w-]|-[a-z]|$)`)
	// documentCommand is a call of the command line, up to the document it is
	// about: `mind-palace story set-status 0002-a3f`, `clued" plan claim …`.
	documentCommand = regexp.MustCompile(`(?:mind-palace|clued)["']?(?:[ \t]+--?[\w-]+(?:=\S+)?)*[ \t]+(plans?|story|stories)[ \t]+([a-z-]+)([^\n;&|]*)`)
	documentTool    = regexp.MustCompile(`(?:^|_)(plan|story)_([A-Za-z]+)$`)
	anyDocumentID   = regexp.MustCompile(`(?:^|[\s"'/=])([0-9]{1,4}-[a-z0-9]{3})(?:[\s"'-]|$)`)
	createdID       = regexp.MustCompile(`\\?"id\\?"\s*:\s*\\?"(` + documentID + `)\\?"`)
)

// notWork are the operations, as the commands and the tools name them, that
// only read a document or are not about one. To look something up in a story
// does not make the session about it.
var notWork = map[string]bool{
	"get": true, "list": true, "criteria": true, "progress": true, "ready": true, "dependencies": true,
	"transitions": true, "validate": true, "schema": true, "ops": true, "template": true, "help": true,
	"delete": true, "reviewers": true, "listTemplates": true,
}

func worksOn(op string) bool {
	return !notWork[op] && !strings.HasPrefix(op, "get") && !strings.HasSuffix(op, "Template")
}

func kindOf(word string) string {
	if strings.HasPrefix(strings.ToLower(word), "plan") {
		return KindPlan
	}
	return KindStory
}

// document is the link of t[from:to], the id of a document; none when masking
// hides any of it.
func (s *Scanner) document(t *text, from, to int, kind, source string) []Link {
	if len(t.hidden(from, to)) > 0 {
		return nil
	}
	l := Link{Kind: kind, Provider: providerClued, ID: model.NormalizeID(strings.ToLower(t.string[from:to])), Source: source}
	if l, ok := maskedAlone(l, t.masks, FromURL); ok {
		return []Link{l}
	}
	return nil
}

// documentsNamed are the stories and plans a prompt names: by their file, or by
// the word story or plan and the id. An id alone does not say which it is.
func (s *Scanner) documentsNamed(t *text) []Link {
	var out []Link
	for _, re := range []*regexp.Regexp{documentFile, documentNamed} {
		for _, m := range re.FindAllStringSubmatchIndex(t.string, maxFound) {
			out = append(out, s.document(t, m[4], m[5], kindOf(t.string[m[2]:m[3]]), SourcePrompt)...)
		}
	}
	return out
}

// documentsOfCommand are the stories and plans that a shell command makes or
// changes with clued's own command line: of each call the first one it names,
// as those after it are what it is linked to.
func (s *Scanner) documentsOfCommand(command *text, output json.RawMessage) []Link {
	var out []Link
	for _, m := range documentCommand.FindAllStringSubmatchIndex(command.string, maxFound) {
		kind, op := kindOf(command.string[m[2]:m[3]]), command.string[m[4]:m[5]]
		if op == "create" {
			out = append(out, s.documentMade(output, kind, SourceCommand)...)
		} else if worksOn(op) {
			if at := anyDocumentID.FindStringSubmatchIndex(command.string[m[6]:m[7]]); at != nil {
				out = append(out, s.document(command, m[6]+at[2], m[6]+at[3], kind, SourceCommand)...)
			}
		}
	}
	return out
}

// documentsOfTool is the story or plan that a call of a plan_* or story_* tool
// makes or changes.
func (s *Scanner) documentsOfTool(name string, input map[string]any, output json.RawMessage) []Link {
	m := documentTool.FindStringSubmatch(name)
	if m == nil {
		return nil
	}
	kind := kindOf(m[1])
	if m[2] == "create" {
		return s.documentMade(output, kind, SourceTool)
	}
	if !worksOn(m[2]) {
		return nil
	}
	for _, arg := range []string{m[1], "document"} {
		if ref, ok := input[arg].(string); ok {
			t := s.textOf(ref)
			if at := anyDocumentID.FindStringSubmatchIndex(t.string); at != nil {
				return s.document(t, at[2], at[3], kind, SourceTool)
			}
		}
	}
	return nil
}

// documentMade is the document that the answer of a create names first: its
// own path or id comes before those it links to.
func (s *Scanner) documentMade(output json.RawMessage, kind, source string) []Link {
	t := s.texts(output)
	if m := documentFile.FindStringSubmatchIndex(t.string); m != nil && kindOf(t.string[m[2]:m[3]]) == kind {
		return s.document(t, m[4], m[5], kind, source)
	}
	if m := createdID.FindStringSubmatchIndex(t.string); m != nil {
		return s.document(t, m[2], m[3], kind, source)
	}
	return nil
}

// documentsWritten are the stories and plans whose files a call wrote.
func (s *Scanner) documentsWritten(files []agenthook.FileOp) []Link {
	var out []Link
	for _, f := range files {
		if f.Op != agenthook.OpWrite && f.Op != agenthook.OpEdit {
			continue
		}
		t := s.textOf(strings.ReplaceAll(f.Path, `\`, "/"))
		if m := documentFile.FindStringSubmatchIndex(t.string); m != nil {
			out = append(out, s.document(t, m[4], m[5], kindOf(t.string[m[2]:m[3]]), SourceTool)...)
		}
	}
	return out
}

// parseDocument reads a story or plan as a user names it: by its file, or by
// its id with the kind. ok is false for a ref that names none.
func parseDocument(ref, kind string) (l Link, ok bool, err error) {
	id := model.NormalizeID(strings.ToLower(ref))
	if m := documentFile.FindStringSubmatch(ref); m != nil && webURL(ref) == nil {
		if of := kindOf(m[1]); kind == "" {
			kind = of
		} else if kind != of {
			return Link{}, true, fmt.Errorf("%q is a %s, not a %s", ref, of, kind)
		}
		id = m[2]
	}
	if !model.IDRe.MatchString(id) {
		if isDocument(kind) {
			return Link{}, true, fmt.Errorf("%q is not the id (0002-a3f) or the file of a %s", ref, kind)
		}
		return Link{}, false, nil
	}
	if !isDocument(kind) {
		return Link{}, true, fmt.Errorf("%q names a story or a plan: give the kind, %s or %s", ref, KindStory, KindPlan)
	}
	return Link{Kind: kind, Provider: providerClued, ID: id}, true, nil
}

// Capped is found, in its order, with at most n stories and plans and at most n
// other links, so that many of one leave room for the other.
func Capped[L any](found []L, n int, of func(L) Link) []L {
	documents, others := 0, 0
	return slices.DeleteFunc(found, func(l L) bool {
		count := &others
		if of(l).IsDocument() {
			count = &documents
		}
		*count++
		return *count > n
	})
}

// WithoutDocuments are the links that are no stories or plans, for a server
// from before those; had says that there were any.
func WithoutDocuments(found []Link) (rest []Link, had bool) {
	for _, l := range found {
		if !l.IsDocument() {
			rest = append(rest, l)
		}
	}
	return rest, len(rest) < len(found)
}
