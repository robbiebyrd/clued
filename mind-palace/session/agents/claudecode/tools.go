package claudecode

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
	"github.com/robbiebyrd/clued/mind-palace/session/structpatch"
)

// call reads a tool_use block.
func call(seq, block int, b session.Doc) record.Action {
	input := value.Object(b["input"])
	a := record.Action{ActionID: value.Str(b, "id"), Name: value.Str(b, "name"), Arguments: input}
	if a.ActionID == "" {
		a.ActionID = record.MadeUpID(seq, block)
	}
	a.Canonical = canonicalCall(a.Name, input)
	return a
}

// canonicalCall is what a call of the tool does, nil for a tool no reader
// tells apart.
func canonicalCall(tool string, input session.Doc) *record.Canonical {
	switch tool {
	case "Bash":
		return &record.Canonical{Type: record.KindShellCommand, ShellCommand: &record.ShellCommand{Command: value.Str(input, "command")}}
	case "Write":
		// Only the result says whether the file was new.
		return &record.Canonical{Type: record.KindFileWrite, FileWrite: &record.FileWrite{Path: writePath(input)}}
	case "Edit", "MultiEdit", "NotebookEdit":
		return &record.Canonical{Type: record.KindFileWrite, FileWrite: &record.FileWrite{Path: writePath(input), Operation: record.WriteEdit}}
	case "Read":
		return &record.Canonical{Type: record.KindFileRead, FileRead: &record.FileRead{Path: value.Str(input, "file_path")}}
	case "Grep":
		return &record.Canonical{Type: record.KindFileSearch, FileSearch: &record.FileSearch{Query: value.Str(input, "pattern"), Directory: value.Str(input, "path")}}
	case "Glob":
		return &record.Canonical{Type: record.KindFileList, FileList: &record.FileList{GlobPattern: value.Str(input, "pattern"), Directory: value.Str(input, "path")}}
	case "Task", "Agent":
		return &record.Canonical{Type: record.KindSubagent, Reason: value.Str(input, "description"), Subagent: &record.Subagent{}}
	}
	return nil
}

func writePath(input session.Doc) string {
	if path := value.Str(input, "file_path"); strings.TrimSpace(path) != "" {
		return path
	}
	return value.Str(input, "notebook_path")
}

// exitCodeText is how a failed command's result begins.
var exitCodeText = regexp.MustCompile(`^(?:Error: )?Exit code (\d+)\b`)

// result reads a tool_result block with the line's toolUseResult, nil when
// that is absent or another block's.
func result(seq, block int, b session.Doc, structured any) record.Action {
	a := record.Action{ActionID: value.Str(b, "tool_use_id"), Output: outputParts(b["content"]), Errored: b["is_error"] == true}
	if a.ActionID == "" {
		a.ActionID = record.MadeUpID(seq, block)
	}
	text := a.OutputText()
	reason, refused := refusal(text)
	if refused {
		a.Approval = &record.Approval{Decision: record.DecisionRejected, Authority: record.AuthorityPolicy, Reason: reason}
		if reason == userDeclined {
			a.Approval.Authority = record.AuthorityUser
		}
	}
	if structured != nil {
		readStructured(&a, structured, text)
	}
	// Claude Code gives a failed command's code in the text only, and then
	// the structured result, if any, is a text too.
	kind := a.Extensions.Facts().ResultKind
	if a.Errored && !refused && (kind == "" || kind == record.ResultText) {
		if m := exitCodeText.FindStringSubmatch(strings.TrimSpace(text)); m != nil {
			if code, err := strconv.Atoi(m[1]); err == nil {
				a.Canonical = &record.Canonical{Type: record.KindShellCommand, ShellCommand: &record.ShellCommand{ExitCode: &code}}
			}
		}
	}
	return a
}

// outputParts are the parts of a result's content, never nil.
func outputParts(content any) []record.Part {
	out := []record.Part{}
	if s, ok := content.(string); ok {
		if s != "" {
			out = append(out, record.TextPart(s))
		}
		return out
	}
	for _, item := range value.List(content) {
		b := value.Object(item)
		if b == nil {
			continue
		}
		if text, ok := b["text"].(string); ok {
			out = append(out, record.TextPart(text))
			continue
		}
		out = append(out, otherPart(b, value.Str(b, "type")))
	}
	return out
}

// readStructured adds what the tool's structured result says. The result
// does not name its tool; its shape tells the kind.
func readStructured(a *record.Action, raw any, output string) {
	var facts record.ActionFacts
	// A text the output already holds is not repeated.
	unlessOutput := func(s string) *string {
		if s == output {
			return nil
		}
		return &s
	}
	defer func() { a.Extensions = record.Extend(facts) }()

	if s, ok := raw.(string); ok {
		facts.ResultKind, facts.Text = record.ResultText, unlessOutput(s)
		return
	}
	r := value.Object(raw)
	file := value.Object(r["file"])
	switch {
	case r["structuredPatch"] != nil:
		facts.ResultKind = record.ResultEdit
		w := &record.FileWrite{Path: value.Str(r, "filePath"), Operation: record.WriteEdit}
		if value.Str(r, "type") == "create" {
			facts.ResultKind, w.Operation = record.ResultWrite, record.WriteCreate
		}
		if s, ok := structpatch.Parse(plain(r["structuredPatch"])); ok {
			w.Diff, w.LinesAdded, w.LinesDeleted = s.Diff, s.LinesAdded, s.LinesRemoved
		}
		a.Canonical = &record.Canonical{Type: record.KindFileWrite, FileWrite: w}
	case value.Has(r, "stdout") || value.Has(r, "stderr") || value.Has(r, "interrupted"):
		facts.ResultKind = record.ResultBash
		facts.Stdout, facts.Stderr = unlessOutput(value.Str(r, "stdout")), value.Str(r, "stderr")
		facts.Interrupted = r["interrupted"] == true
		c := &record.ShellCommand{}
		if code, ok := firstNumber(r, "exitCode", "exit_code", "code"); ok {
			c.ExitCode = &code
		}
		a.Canonical = &record.Canonical{Type: record.KindShellCommand, ShellCommand: c}
	case value.Has(file, "startLine") || value.Has(file, "numLines"):
		facts.ResultKind = record.ResultRead
		start, _ := value.Number(file["startLine"])
		n, _ := value.Number(file["numLines"])
		read := &record.FileRead{Path: value.Str(file, "filePath"), LineStart: max(start, 0)}
		if n > 0 {
			read.LineEnd = max(start+n-1, 0)
		}
		if read.LineEnd == 0 && n != 0 || read.LineEnd > 0 && read.LineEnd-read.LineStart+1 != n {
			facts.NumLines = n
		}
		facts.TotalLines, _ = value.Number(file["totalLines"])
		a.Canonical = &record.Canonical{Type: record.KindFileRead, FileRead: read}
	case value.Has(r, "agentId") || value.Has(r, "description") && value.Has(r, "prompt"):
		facts.ResultKind = record.ResultTask
		facts.Description, facts.Status = value.Str(r, "description"), value.Str(r, "status")
		text := value.Str(r, "result")
		if text == "" {
			text = (&record.Action{Output: outputParts(r["content"])}).OutputText()
		}
		facts.Text = unlessOutput(text)
		a.Canonical = &record.Canonical{Type: record.KindSubagent, Subagent: &record.Subagent{TrajectoryID: value.Str(r, "agentId")}}
	default:
		facts.ResultKind, facts.Keys = record.ResultOther, slices.Sorted(maps.Keys(r))
	}
}
