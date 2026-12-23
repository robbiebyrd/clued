package enrichers

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/structpatch"
)

// ToolResultDetailName is the name of the tool-result-detail enricher.
const ToolResultDetailName = "tool-result-detail"

// The caps on the texts the enricher keeps.
const (
	diffCap   = 16 * 1024
	outputCap = 4 * 1024
)

// truncatedMark ends a text the caps cut.
const truncatedMark = "\n[truncated]"

// The tools a result's shape reveals.
const (
	ResultEdit  = record.ResultEdit
	ResultWrite = record.ResultWrite
	ResultBash  = record.ResultBash
	ResultRead  = record.ResultRead
	ResultTask  = record.ResultTask
	ResultText  = record.ResultText
	ResultOther = record.ResultOther
)

// ToolResultDetail is what the tool-result-detail enricher stores: the
// facts of one tool call's result (of Claude Code, the structured one in the
// line's toolUseResult), by the tool it is of, with a one-line Summary a
// timeline shows.
type ToolResultDetail struct {
	Tool      string `json:"tool" bson:"tool"`
	Summary   string `json:"summary" bson:"summary"`
	ToolUseID string `json:"tool_use_id,omitempty" bson:"tool_use_id,omitempty"`
	// An edit or write. Of a call that changed several files FilePath is the
	// first, Diff holds the diffs one after the other and the line counts are
	// their sums; Hunks and Span, which belong to one file, are left out.
	FilePath     string             `json:"file_path,omitempty" bson:"file_path,omitempty"`
	Hunks        []structpatch.Hunk `json:"hunks,omitempty" bson:"hunks,omitempty"`
	LinesAdded   int                `json:"lines_added,omitempty" bson:"lines_added,omitempty"`
	LinesRemoved int                `json:"lines_removed,omitempty" bson:"lines_removed,omitempty"`
	Span         string             `json:"span,omitempty" bson:"span,omitempty"`
	Diff         string             `json:"diff,omitempty" bson:"diff,omitempty"`
	// A command.
	Stdout      string `json:"stdout,omitempty" bson:"stdout,omitempty"`
	Stderr      string `json:"stderr,omitempty" bson:"stderr,omitempty"`
	ExitCode    *int   `json:"exit_code,omitempty" bson:"exit_code,omitempty"`
	Interrupted bool   `json:"interrupted,omitempty" bson:"interrupted,omitempty"`
	// A read (FilePath and Span as well).
	StartLine  int `json:"start_line,omitempty" bson:"start_line,omitempty"`
	NumLines   int `json:"num_lines,omitempty" bson:"num_lines,omitempty"`
	TotalLines int `json:"total_lines,omitempty" bson:"total_lines,omitempty"`
	// A sub-agent. Status is also set, to record.StatusRunning, on the result
	// of a command or script that had not ended: such a result is neither a
	// success nor a failure, and an exit code on another line of the same call
	// overrules it.
	Description string `json:"description,omitempty" bson:"description,omitempty"`
	Status      string `json:"status,omitempty" bson:"status,omitempty"`
	AgentID     string `json:"agent_id,omitempty" bson:"agent_id,omitempty"`
	Result      string `json:"result,omitempty" bson:"result,omitempty"`
	// A plain-text result (a refusal, an error).
	Text string `json:"text,omitempty" bson:"text,omitempty"`
	// Any other result: its top-level keys.
	Keys []string `json:"keys,omitempty" bson:"keys,omitempty"`
}

// ToolResultDetailEnricher reduces each tool result to the facts a timeline
// shows. Of Claude Code it reads the structured results only.
var ToolResultDetailEnricher = session.Enricher{
	Name:       ToolResultDetailName,
	Collection: "transcript_lines",
	Enabled:    true,
	Matches:    func(doc session.Doc) bool { return resultOf(agentline.OfDoc(doc)) != nil },
	Enrich: func(_ context.Context, doc session.Doc, _ session.Lookup) (any, error) {
		return summarizeResult(resultOf(agentline.OfDoc(doc)), isClaudeCode(doc)), nil
	},
}

func init() { session.Register(ToolResultDetailEnricher) }

// resultOf is the action of the line whose result has a detail, nil when it
// has none: a result with a kind, or the exit code alone.
func resultOf(r agentline.Record) *record.Action {
	for _, e := range r.Events {
		if a := e.Action; a != nil && (a.Extensions.Facts().ResultKind != "" || endsCommand(a)) {
			return a
		}
	}
	return nil
}

// summarizeResult reads the result of the action. The summaries of Claude
// Code's results stay as they always were: a newline at the end of an output
// counts as one more line, and an edit without a span leaves two spaces.
func summarizeResult(a *record.Action, claudeCode bool) ToolResultDetail {
	facts := a.Extensions.Facts()
	d := ToolResultDetail{Tool: facts.ResultKind, ToolUseID: a.NativeID(), Interrupted: facts.Interrupted, Status: facts.Status}
	orOutput := func(s *string) string {
		if s == nil {
			return a.OutputText()
		}
		return *s
	}
	c := a.Canonical
	if c == nil {
		c = &record.Canonical{}
	}
	switch d.Tool {
	case ResultText:
		text := orOutput(facts.Text)
		d.Text = capText(stripANSI(text), outputCap)
		if a.Error != nil && a.Error.Message != "" {
			text = a.Error.Message // what came out before the error is not why it failed
		}
		d.Summary = activityDetail(firstLine(text))
	case ResultEdit, ResultWrite:
		readChanges(&d, c, claudeCode)
	case ResultBash:
		stdout := orOutput(facts.Stdout)
		d.Stdout, d.Stderr = capText(stripANSI(stdout), outputCap), capText(stripANSI(facts.Stderr), outputCap)
		d.ExitCode = exitCode(a)
		lines := countTextLines(stdout)
		if !claudeCode && strings.HasSuffix(stdout, "\n") {
			lines--
		}
		printed := fmt.Sprintf("%d lines", lines)
		if a.Error != nil && a.Error.Code == declinedCode {
			printed = "[declined]" // it never ran
		}
		d.Summary = commandSummary(d, printed, facts.Stderr != "")
	case ResultRead:
		if f := c.FileRead; f != nil {
			d.FilePath, d.StartLine, d.NumLines, d.TotalLines = f.Path, f.LineStart, facts.NumLines, facts.TotalLines
			if d.NumLines == 0 && f.LineEnd > 0 {
				d.NumLines = f.LineEnd - f.LineStart + 1
			}
		}
		if d.NumLines > 0 {
			d.Span = structpatch.SpanOf(d.StartLine, d.StartLine+d.NumLines-1)
		}
		d.Summary = strings.TrimSpace(baseName(d.FilePath) + " " + d.Span)
	case ResultTask:
		d.Description, d.Result = facts.Description, capText(orOutput(facts.Text), outputCap)
		switch {
		case c.Subagent != nil:
			d.AgentID = c.Subagent.TrajectoryID
		case c.TaskStop != nil:
			d.AgentID = c.TaskStop.TaskID
		}
		d.Summary = activityDetail(d.Description)
		if d.Status != "" {
			d.Summary = strings.TrimSpace(d.Summary + " (" + d.Status + ")")
		}
	case ResultOther:
		d.Keys = facts.Keys
		d.Summary = strings.Join(d.Keys, ", ")
	default: // the exit code alone, whose output is on another line
		d.Tool, d.ExitCode = ResultBash, exitCode(a)
		d.Summary = commandSummary(d, "", false)
	}
	return d
}

// commandSummary says how a command ended and how much it printed.
func commandSummary(d ToolResultDetail, printed string, stderr bool) string {
	var parts []string
	if d.ExitCode != nil {
		parts = append(parts, fmt.Sprintf("exit %d", *d.ExitCode))
	}
	if printed != "" {
		parts = append(parts, printed)
	}
	if stderr {
		parts = append(parts, "stderr")
	}
	if d.Interrupted {
		parts = append(parts, "[interrupted]")
	}
	if d.Status == record.StatusRunning {
		parts = append(parts, "[running]")
	}
	return strings.Join(parts, ", ")
}

// readChanges reads what an edit did to its files.
func readChanges(d *ToolResultDetail, c *record.Canonical, claudeCode bool) {
	var diffs []string
	for _, one := range eachChange(c) {
		if w := one.FileWrite; w != nil {
			d.LinesAdded += w.LinesAdded
			d.LinesRemoved += w.LinesDeleted
			if w.Diff != "" {
				diffs = append(diffs, w.Diff)
			}
		}
	}
	var where string
	files := c.ChangedFiles()
	if len(files) > 0 {
		d.FilePath = files[0]
	}
	if len(files) > 1 {
		where = fmt.Sprintf("and %d more", len(files)-1)
		for i, diff := range diffs {
			diffs[i] = strings.TrimSuffix(diff, "\n") + "\n"
		}
	} else if len(diffs) == 1 {
		d.Hunks, d.Span = hunksOf(diffs[0])
		where = d.Span
	}
	d.Diff = capText(strings.Join(diffs, ""), diffCap)
	name := baseName(d.FilePath)
	if where != "" || claudeCode {
		name += " " + where
	}
	d.Summary = strings.TrimSpace(fmt.Sprintf("%s +%d -%d", name, d.LinesAdded, d.LinesRemoved))
}

// hunkHeader begins a hunk of a unified diff; a length that is left out is 1.
// A damaged structuredPatch can have numbers below zero.
var hunkHeader = regexp.MustCompile(`(?m)^@@ -(-?\d+)(?:,(-?\d+))? \+(-?\d+)(?:,(-?\d+))? @@`)

// hunksOf are the hunks of one file's unified diff and the lines they span.
func hunksOf(diff string) ([]structpatch.Hunk, string) {
	var hunks []session.Doc
	for _, m := range hunkHeader.FindAllStringSubmatch(diff, -1) {
		hunk := session.Doc{}
		for i, key := range []string{"oldStart", "oldLines", "newStart", "newLines"} {
			n := 1
			if text := m[i+1]; text != "" {
				n, _ = strconv.Atoi(text)
			}
			hunk[key] = n
		}
		hunks = append(hunks, hunk)
	}
	patch, _ := structpatch.Parse(hunks)
	return patch.Hunks, patch.Span
}

// capText keeps at most n bytes of text (cut at a rune boundary) and marks
// the cut.
func capText(text string, n int) string {
	if len(text) <= n {
		return text
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + truncatedMark
}
