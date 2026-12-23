package summary

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

// The sections of a session's material, in order. ExtractEngine keeps all
// but the timeline.
const (
	sectionRequest  = "## First request"
	sectionCommits  = "## Commits"
	sectionFiles    = "## Files edited"
	sectionErrors   = "## Unresolved errors"
	sectionReply    = "## Last reply"
	sectionTimeline = "## Timeline"
)

// Bounds of the material.
const (
	requestChars = 300
	replyChars   = 400
	rowChars     = 160
	maxFiles     = 10
	maxCommits   = 10
	maxErrors    = 5
)

// Material renders a session's activities (newest first, as
// query.Service.Activities returns them) as the input of its note: the
// first request, the commit subjects, the ten files edited most, the
// errors no later run of the same call fixed, the head of the last reply
// and the timeline, oldest first. It is deterministic. The texts are cut as
// they are: a Service masks them first.
func Material(sessionID string, acts []query.Activity) string {
	return materialOf(sessionID, acts, func(text string) string { return text })
}

// materialOf is Material with each text masked before it is cut: half a
// credential, or half a private span, is not recognised as one afterwards.
func materialOf(sessionID string, acts []query.Activity, mask func(string) string) string {
	cut := func(s string, n int) string { return cutMasked(s, n, mask) }
	ordered := make([]query.Activity, len(acts))
	for i, a := range acts {
		ordered[len(acts)-1-i] = a
	}
	var request, reply string
	var commits []string
	failed := map[string]bool{} // the calls of another agent a line says failed
	for _, a := range acts {
		if a.OtherAgent && a.IsError && a.ToolUseID != "" {
			failed[a.ToolUseID] = true
		}
	}
	edits := map[string]int{}
	calls := map[string]query.Activity{}
	var rows []string
	for _, a := range ordered {
		switch a.Kind {
		case "user":
			if request == "" {
				request = cut(a.Detail, requestChars)
			}
		case "response":
			reply = a.Detail
		case "commit":
			if len(commits) < maxCommits {
				commits = append(commits, cut(a.Detail, rowChars))
			}
		case "edit":
			files, times := a.Files, max(a.Count, 1)
			if len(files) == 0 && a.Detail != "" {
				files = []string{a.Detail}
			}
			for _, c := range append([]query.Activity{a}, a.Repeats...) {
				if failed[c.ToolUseID] {
					times-- // the patch changed nothing
				}
			}
			for _, f := range files {
				if times > 0 {
					edits[f] += times
				}
			}
		}
		if a.Kind != "result" {
			for _, c := range append([]query.Activity{a}, a.Repeats...) {
				if c.ToolUseID != "" {
					calls[c.ToolUseID] = c
				}
			}
		}
		if a.Kind == "state" {
			continue
		}
		rows = append(rows, fmt.Sprintf("[%s] %s: %s", activityTime(a).UTC().Format("15:04"), label(a), cut(a.Detail, rowChars)))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "<session id=%q>\n", sessionID)
	section := func(head string, lines []string) {
		if len(lines) == 0 {
			return
		}
		b.WriteString(head + "\n")
		for _, l := range lines {
			b.WriteString(l + "\n")
		}
	}
	if request != "" {
		section(sectionRequest, []string{request})
	}
	section(sectionCommits, bullets(commits))
	section(sectionFiles, topFiles(edits))
	section(sectionErrors, unresolved(ordered, calls, cut))
	if reply != "" {
		section(sectionReply, []string{cut(reply, replyChars)})
	}
	section(sectionTimeline, rows)
	b.WriteString("</session>")
	return b.String()
}

func label(a query.Activity) string {
	if a.Label != "" && a.Label != a.Kind {
		return a.Kind + " " + a.Label
	}
	return a.Kind
}

func bullets(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = "- " + l
	}
	return out
}

// topFiles lists the files edited most, at most maxFiles, by count then
// name.
func topFiles(edits map[string]int) []string {
	files := make([]string, 0, len(edits))
	for f := range edits {
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool {
		if edits[files[i]] != edits[files[j]] {
			return edits[files[i]] > edits[files[j]]
		}
		return files[i] < files[j]
	})
	if len(files) > maxFiles {
		files = files[:maxFiles]
	}
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = fmt.Sprintf("- %s (%d)", f, edits[f])
	}
	return out
}

// unresolved lists the failed calls (a result marked as an error) whose last
// outcome is still a failure: no later successful result of the same call
// (same kind and detail) fixed them; oldest first, at most maxErrors.
//
// Another agent than Claude Code can have the result on the line of the call,
// or tell of one call on several lines, of which only one need say that it
// failed. Its commands that still ran or were stopped have no outcome.
// Codex writes the outputs of a response's calls after all of them ended, and
// the output of a failed MCP call reads like a success. So a call that failed
// clears nothing, and of calls that do the same, such as two of one MCP tool,
// the outcome of the newest call stands: at most one error is listed for them.
// A command that Codex ran in two folders did not do the same; one that names
// no folder ran in the session's.
func unresolved(ordered []query.Activity, calls map[string]query.Activity, cut func(string, int) string) []string {
	type failure struct {
		call, what, why string // no what once it is fixed
		seq             int    // of the line of the call
	}
	folders := map[string]string{} // of the calls: what one of their lines names, or the session's
	for _, a := range ordered {
		for _, c := range append([]query.Activity{a}, a.Repeats...) {
			folder := c.Cwd
			if folder == "" && folders[c.ToolUseID] == "" {
				folder = c.SessionCwd
			}
			if folder != "" {
				folders[c.ToolUseID] = path.Clean(folder)
			}
		}
	}
	var order []string
	failed := map[string]bool{} // the ids of the calls that failed
	last := map[string]failure{}
	for _, a := range ordered {
		why := a.Detail
		if a.Kind != "result" {
			if !a.OtherAgent || a.ToolUseID == "" || a.Result == nil && !a.IsError {
				continue // no call, or one whose result is on another line
			}
			why, _ = a.Result.String("summary")
		}
		if a.OtherAgent && (a.Stopped() || !a.IsError && a.Result["status"] == record.StatusRunning && a.Result["exit_code"] == nil) {
			continue
		}
		call, known := calls[a.ToolUseID]
		key := "id\x00" + a.ToolUseID
		if known {
			key = callKey(call) + "\x00" + folders[a.ToolUseID]
		}
		before, seen := last[key]
		again := a.OtherAgent && a.ToolUseID != "" && before.call == a.ToolUseID // one more line about the failed call
		if !a.IsError {
			if seen && !(a.OtherAgent && (failed[a.ToolUseID] || call.Seq < before.seq)) {
				last[key] = failure{seq: call.Seq}
			}
			continue
		}
		if a.OtherAgent && a.ToolUseID != "" {
			failed[a.ToolUseID] = true
			if call.Seq < before.seq {
				continue // a newer call has an outcome
			}
		}
		if a.OtherAgent && why == "" {
			why = "failed"
			if again {
				why = before.why
			}
		}
		what := "a call"
		if known {
			what = label(call) + " " + cut(call.Detail, 80)
		}
		if !seen {
			order = append(order, key)
		}
		last[key] = failure{a.ToolUseID, what, why, call.Seq}
	}
	var out []string
	for _, k := range order {
		if f := last[k]; f.what != "" {
			out = append(out, fmt.Sprintf("- %s: %s", f.what, cut(f.why, rowChars)))
		}
	}
	if len(out) > maxErrors {
		out = out[len(out)-maxErrors:]
	}
	return out
}

// callKey is the same for two calls that do the same. Most tools of an MCP
// server have no detail, so those of another agent than Claude Code are told
// apart by their name as well.
func callKey(call query.Activity) string {
	key := call.Kind + "\x00" + call.Detail
	if call.OtherAgent && call.Kind == "tool" {
		key += "\x00" + call.Label
	}
	return key
}

func activityTime(a query.Activity) time.Time {
	if at, err := time.Parse(time.RFC3339Nano, a.Timestamp); err == nil {
		return at
	}
	return a.CreatedAt
}

// cutMasked keeps at most n characters of the masked text on one line,
// marking the cut.
func cutMasked(s string, n int, mask func(string) string) string {
	s = mask(strings.Join(strings.Fields(s), " "))
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// Clip fits material into at most n bytes: the sections before the
// timeline are kept, and the timeline keeps its newest rows that fit after
// a line saying how many earlier ones were left out. Material that still
// does not fit is cut.
func Clip(material string, n int) string {
	if len(material) <= n {
		return material
	}
	if n <= 0 {
		return ""
	}
	head, timeline, found := strings.Cut(material, sectionTimeline+"\n")
	if found {
		rows := strings.Split(strings.TrimSuffix(strings.TrimSuffix(timeline, "</session>"), "\n"), "\n")
		tail := "</session>"
		for keep := len(rows); keep >= 0; keep-- {
			out := head + sectionTimeline + "\n"
			if dropped := len(rows) - keep; dropped > 0 {
				out += fmt.Sprintf("… (%d earlier rows left out)\n", dropped)
			}
			if keep > 0 {
				out += strings.Join(rows[len(rows)-keep:], "\n") + "\n"
			}
			out += tail
			if len(out) <= n {
				return out
			}
		}
		material = head + tail
	}
	if len(material) <= n {
		return material
	}
	cutAt := n
	for cutAt > 0 && !utf8.RuneStart(material[cutAt]) {
		cutAt--
	}
	return material[:cutAt]
}

// ExtractEngine is the free engine: it writes a note without a model,
// deterministically, from the prompt's <input> block. For a session's
// material it keeps every section but the timeline; for roll-up input
// (<note label="…"> blocks) it keeps the label and the first lines of each
// note. It costs nothing.
type ExtractEngine struct{}

// Name is "extract".
func (ExtractEngine) Name() string { return "extract" }

// Lines kept of each note in a roll-up, and the longest roll-up.
const (
	extractNoteLines = 8
	extractMaxChars  = 6000
)

// Run returns the note of the prompt's input.
func (ExtractEngine) Run(_ context.Context, prompt, _ string) (string, float64, error) {
	input := prompt
	if _, rest, ok := strings.Cut(prompt, "<input>\n"); ok {
		input, _, _ = strings.Cut(rest, "</input>")
	}
	input = strings.TrimSpace(input)
	if strings.Contains(input, "<note ") {
		return extractNotes(input), 0, nil
	}
	if head, _, ok := strings.Cut(input, sectionTimeline+"\n"); ok {
		input = head
	} else if head, _, ok := strings.Cut(input, sectionTimeline); ok {
		input = head
	}
	var lines []string
	for _, l := range strings.Split(input, "\n") {
		if strings.HasPrefix(l, "<session ") || l == "</session>" {
			continue
		}
		lines = append(lines, l)
	}
	text := strings.TrimSpace(strings.Join(lines, "\n"))
	if text == "" {
		text = "(no activity captured)"
	}
	return text, 0, nil
}

// extractNotes condenses <note label="…">…</note> blocks: a "### label"
// heading and the note's first lines each, headings turned into labels.
func extractNotes(input string) string {
	var b strings.Builder
	for rest := input; ; {
		start := strings.Index(rest, "<note ")
		if start < 0 {
			break
		}
		rest = rest[start:]
		headEnd := strings.Index(rest, ">")
		if headEnd < 0 {
			break
		}
		head := rest[:headEnd]
		body := rest[headEnd+1:]
		end := strings.Index(body, "</note>")
		if end < 0 {
			end = len(body)
		}
		rest = body[min(end+len("</note>"), len(body)):]
		label := attr(head, "label")
		if label == "" {
			label = attr(head, "id")
		}
		fmt.Fprintf(&b, "### %s\n", label)
		type line struct {
			text    string
			heading bool
		}
		var kept []line
		for _, l := range strings.Split(strings.TrimSpace(body[:end]), "\n") {
			l = strings.TrimSpace(l)
			if l == "" {
				continue
			}
			heading := false
			if h, ok := strings.CutPrefix(strings.TrimLeft(l, "#"), " "); ok && strings.HasPrefix(l, "#") {
				l, heading = h+":", true
			} else if !strings.HasPrefix(l, "- ") && !strings.HasPrefix(l, "* ") && strings.HasSuffix(l, ":") {
				// A heading an earlier roll-up already turned into a label.
				heading = true
			}
			if kept = append(kept, line{l, heading}); len(kept) >= extractNoteLines {
				break
			}
		}
		// A block never ends on a heading with nothing under it.
		for len(kept) > 0 && kept[len(kept)-1].heading {
			kept = kept[:len(kept)-1]
		}
		for _, l := range kept {
			b.WriteString(l.text + "\n")
		}
		b.WriteString("\n")
	}
	out := strings.TrimSpace(b.String())
	if len(out) > extractMaxChars {
		out = Clip(out, extractMaxChars)
	}
	return out
}

// attr reads name="value" from a tag head.
func attr(head, name string) string {
	_, rest, ok := strings.Cut(head, name+`="`)
	if !ok {
		return ""
	}
	v, _, _ := strings.Cut(rest, `"`)
	return v
}
