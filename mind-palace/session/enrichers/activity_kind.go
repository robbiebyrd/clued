package enrichers

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

// ActivityKindName is the name of the activity-kind enricher: the key under
// enrichments its result is stored at.
const ActivityKindName = "activity-kind"

// activityDetailChars bounds the detail of an activity (a prompt, a reply, a
// command) so a timeline stays readable.
const activityDetailChars = 300

// The activity kinds. A line's kind is what the agent was doing when it was
// written: the user spoke, the agent replied or thought, or it called a tool
// of a family a timeline tells apart (a shell command, a file edit, a read or
// search, a sub-agent, a commit); the tool's result and everything else
// (system, meta, hook and sidecar lines) have kinds of their own.
const (
	ActivityUser     = "user"
	ActivityResponse = "response"
	ActivityThinking = "thinking"
	ActivityBash     = "bash"
	ActivityCommit   = "commit"
	ActivityEdit     = "edit"
	ActivityRead     = "read"
	ActivityTask     = "task"
	ActivityTool     = "tool"
	ActivityResult   = "result"
	// The system records a timeline shows: a compaction of the context, an
	// API error, the duration of a turn.
	ActivityCompaction = "compaction"
	ActivityAPIError   = "api_error"
	ActivityTurn       = "turn"
	ActivityOther      = "other"
	// ActivityInjected is the label of an "other" line that holds only what
	// the harness added to the conversation: instructions, the surroundings,
	// or a message between agents.
	ActivityInjected = "injected"
)

// ActivityKindResult is what the activity-kind enricher stores. Kind is one
// of the Activity* constants; Label names the activity the way a timeline
// prints it (the tool's name for a tool call, the line's type for an
// "other" line, else the kind); Detail is what it was about: the prompt or
// reply's text, the command, the file's base name, the search pattern, the
// sub-agent's description or the commit message's first line, at most 300
// characters. ToolName and ToolUseID are set for a tool call, ToolUseID and
// IsError for a tool result; a call that holds its result has all three.
// Blocks lists the kinds of the other content blocks when a line holds
// several. Author names the agent a message between agents is from.
type ActivityKindResult struct {
	Kind      string   `json:"kind" bson:"kind"`
	Label     string   `json:"label" bson:"label"`
	Detail    string   `json:"detail" bson:"detail"`
	ToolName  string   `json:"tool_name" bson:"tool_name"`
	ToolUseID string   `json:"tool_use_id" bson:"tool_use_id"`
	IsError   bool     `json:"is_error,omitempty" bson:"is_error,omitempty"`
	Blocks    []string `json:"blocks,omitempty" bson:"blocks,omitempty"`
	Author    string   `json:"author,omitempty" bson:"author,omitempty"`
}

// ActivityKind labels every transcript line with what the agent was doing.
var ActivityKind = session.Enricher{
	Name:       ActivityKindName,
	Collection: "transcript_lines",
	Enabled:    true,
	Matches:    func(session.Doc) bool { return true },
	Enrich: func(_ context.Context, doc session.Doc, _ session.Lookup) (any, error) {
		return classifyActivity(agentline.OfDoc(doc)), nil
	},
}

func init() { session.Register(ActivityKind) }

// classifyActivity is the activity of one transcript line.
func classifyActivity(r agentline.Record) ActivityKindResult {
	if sys, ok := readSystemRecord(r); ok {
		if a, ok := systemActivity(sys); ok {
			return a
		}
	}
	rows, notes := rowsOf(r)
	if len(rows) == 0 {
		return otherActivity(r)
	}
	// The first block decides, but what the harness added to a prompt does
	// not hide the prompt, nor do the pictures another agent than Claude Code
	// writes before the words, or the notes in the place of such pictures.
	at := -1
	if r.Agent != session.AgentClaudeCode {
		at = promptRow(rows, notes)
	}
	if at < 0 {
		at = max(slices.IndexFunc(rows, func(a ActivityKindResult) bool { return a.Label != ActivityInjected }), 0)
	}
	first := rows[at]
	for i, a := range rows {
		if i != at {
			first.Blocks = append(first.Blocks, a.Kind)
		}
	}
	return first
}

// promptRow is the row of the user's that says most about the prompt, -1
// when there is none: the first with words of the user's own, else a note in
// the place of a picture, else a blank one.
func promptRow(rows []ActivityKindResult, notes map[int]bool) int {
	at, best := -1, 0
	for i, a := range rows {
		rank := 3
		switch {
		case a.Kind != ActivityUser:
			continue
		case a.Detail == "":
			rank = 1
		case notes[i]:
			rank = 2
		}
		if rank > best {
			at, best = i, rank
		}
	}
	return at
}

// systemActivity is the activity of a system record a timeline shows: a
// compaction, an API error, a turn's duration.
func systemActivity(r SystemRecord) (a ActivityKindResult, shown bool) {
	switch r.Subtype {
	case subtypeCompaction:
		a.Kind, a.Detail = ActivityCompaction, r.Trigger
		if r.PreTokens > 0 {
			a.Detail = strings.TrimSpace(fmt.Sprintf("%s %d tokens", r.Trigger, r.PreTokens))
		}
	case subtypeAPIError:
		a.Kind, a.Detail = ActivityAPIError, r.Message
		if r.Status > 0 {
			a.Detail = strings.TrimSpace(fmt.Sprintf("%d %s", r.Status, r.Message))
		}
	case subtypeTurn:
		a.Kind, a.Detail = ActivityTurn, (time.Duration(r.DurationMs) * time.Millisecond).String()
	default:
		return a, false
	}
	a.Label = a.Kind
	return a, true
}

// rowsOf are the activities of the line's messages, calls and results in
// their order, nil when it is no part of the conversation: a copied request,
// or a message of an unknown role. notes has the rows that are a note in the
// place of a picture or sound.
func rowsOf(r agentline.Record) (rows []ActivityKindResult, notes map[int]bool) {
	if typ, _, _ := strings.Cut(r.Native, ":"); r.Agent == session.AgentClaudeCode && typ != "user" && typ != "assistant" {
		return nil, nil
	}
	notes = map[int]bool{}
	for _, e := range r.Events {
		switch {
		case e.Step != nil:
			facts := e.Step.Extensions.Facts()
			switch in := facts.Injected; {
			case in != nil && len(in.Kinds) > 0:
				rows = append(rows, injectedActivity(e.Step))
			case e.Step.ShownRole() == record.SourceSystem:
				return nil, nil
			default:
				for _, i := range facts.MediaNotes { // each part is a row
					notes[len(rows)+i] = true
				}
				rows = append(rows, stepActivities(e.Step)...)
			}
		case e.Action == nil:
		case e.Action.Name != "":
			rows = append(rows, callActivity(e.Action))
		case isResult(e.Action):
			rows = append(rows, ActivityKindResult{Kind: ActivityResult, Label: ActivityResult, Detail: activityDetail(e.Action.OutputText()),
				ToolUseID: e.Action.NativeID(), IsError: hasFailed(e.Action)})
		}
	}
	return rows, notes
}

// injectedActivity is the activity of what the harness added. Its text is of
// interest only when another agent wrote it.
func injectedActivity(s *record.Step) ActivityKindResult {
	facts := s.Extensions.Facts()
	a := ActivityKindResult{Kind: ActivityOther, Label: ActivityInjected, Author: facts.Author}
	if slices.Contains(facts.Injected.Kinds, record.InjectedAgentMessage) {
		a.Detail = activityDetail(s.Text())
	}
	return a
}

// stepActivities are the activities of the parts of a message.
func stepActivities(s *record.Step) []ActivityKindResult {
	kind := ActivityResponse
	if s.ShownRole() == record.SourceUser {
		kind = ActivityUser
	}
	if s.Compaction != nil && len(s.Content) == 0 && s.Extensions.Facts().StringContent {
		return []ActivityKindResult{{Kind: kind, Label: kind, Detail: activityDetail(s.Compaction.Summary)}}
	}
	var rows []ActivityKindResult
	calls := s.Actions // one for each action part, in the same order
	for _, p := range s.Content {
		a := ActivityKindResult{Kind: ActivityOther, Label: p.Type}
		if p.Type == record.PartAction && len(calls) > 0 {
			a, calls = callActivity(&calls[0]), calls[1:]
		} else if p.Text != nil {
			a.Kind, a.Label, a.Detail = kind, kind, activityDetail(*p.Text)
		} else if p.Reasoning != nil {
			a.Kind, a.Label, a.Detail = ActivityThinking, ActivityThinking, activityDetail(p.Reasoning.Text)
		} else if p.Type == record.PartData {
			if a.Label, _ = p.Data["type"].(string); a.Label == "" {
				a.Label = ActivityOther
			}
		}
		rows = append(rows, a)
	}
	return rows
}

// otherActivity is the activity of a line of no other kind: its own type,
// and how many turns it takes back.
func otherActivity(r agentline.Record) ActivityKindResult {
	a := ActivityKindResult{Kind: ActivityOther, Label: r.Native}
	if a.Label == "" {
		a.Label = ActivityOther
	}
	for _, e := range r.Events {
		if e.Extension != nil && e.Extension.RolledBackTurns > 0 {
			a.Detail = strconv.Itoa(e.Extension.RolledBackTurns)
		}
	}
	return a
}

// callActivity sorts a tool call into the family a timeline tells apart.
func callActivity(a *record.Action) ActivityKindResult {
	r := ActivityKindResult{Kind: ActivityTool, Label: a.Name, ToolName: a.Name, ToolUseID: a.NativeID(), IsError: hasFailed(a)}
	if r.Label == "" {
		r.Label = ActivityTool
	}
	c, input := a.Canonical, session.Doc(a.Arguments)
	if c == nil {
		c = &record.Canonical{}
	}
	switch c.Type {
	case record.KindShellCommand:
		command := stripANSI(c.ShellCommand.Command)
		if message, ok := commitMessage(command); ok {
			r.Kind, r.Detail = ActivityCommit, activityDetail(message)
		} else {
			r.Kind, r.Detail = ActivityBash, activityDetail(command)
		}
	case record.KindFileWrite, record.KindFileDelete, record.KindFileMove, record.KindMulti:
		r.Kind = ActivityEdit
		if files := changedFiles(c); len(files) > 0 {
			r.Detail = baseName(files[0])
		}
	case record.KindFileRead:
		r.Kind, r.Detail = ActivityRead, baseName(c.FileRead.Path)
	case record.KindFileList:
		r.Kind, r.Detail = ActivityRead, activityDetail(firstText(c.FileList.GlobPattern, c.FileList.Directory))
	case record.KindFileSearch:
		r.Kind, r.Detail = ActivityRead, activityDetail(firstText(c.FileSearch.Query, c.FileSearch.Directory))
	case record.KindSubagent:
		r.Kind, r.Detail = ActivityTask, activityDetail(firstText(c.Reason, firstString(input, "prompt")))
	default:
		r.Detail = activityDetail(firstText(canonicalDetail(c, input),
			firstString(input, "url", "query", "pattern", "description", "skill", "command", "file_path", "prompt")))
	}
	return r
}

// canonicalDetail is what a call of a plain tool was about, "" when only its
// arguments may say it.
func canonicalDetail(c *record.Canonical, input session.Doc) string {
	switch c.Type {
	case record.KindScriptExec:
		return firstString(input, "input")
	case record.KindShellSendInput:
		return c.ShellSendInput.Input
	case record.KindTaskStop:
		return c.TaskStop.TaskID
	case record.KindElicitation:
		return c.Elicitation.Question
	case record.KindSearch:
		return c.Search.Query
	case record.KindWebFetch:
		return c.WebFetch.URL
	case record.KindGenerateMedia:
		return c.GenerateMedia.Prompt
	}
	return ""
}

// changedFiles are the files a call changes, each once and in its order; a
// file that is moved goes by its new name.
func changedFiles(c *record.Canonical) []string {
	var files []string
	seen := map[string]bool{"": true}
	for _, one := range eachChange(c) {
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

// eachChange is what the call does to each file.
func eachChange(c *record.Canonical) []record.Canonical {
	if c.Multi != nil {
		return c.Multi.Actions
	}
	return []record.Canonical{*c}
}

// firstString is the first of the keys present in input as a non-empty
// string.
func firstString(input session.Doc, keys ...string) string {
	for _, k := range keys {
		if s, _ := input.String(k); strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// firstText is the first of the texts that is not blank.
func firstText(texts ...string) string {
	for _, s := range texts {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// baseName is the last element of a file path, with the path's own
// separator or a slash.
func baseName(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		p = p[i+1:]
	}
	return path.Base(p)
}

// activityDetail is text collapsed to one line of at most
// activityDetailChars.
func activityDetail(text string) string {
	return session.Snippet(text, nil, activityDetailChars)
}

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)`)

// stripANSI removes terminal escape sequences from a command.
func stripANSI(s string) string { return ansiEscape.ReplaceAllString(s, "") }

var (
	// gitCommit finds a `git commit` stage of a command (after any global
	// git options such as -C <dir>).
	gitCommit = regexp.MustCompile(`(?s)(?:^|[\s;&|(])git\s+(?:-[-\w]+(?:[=\s]\S+)?\s+)*commit\b(.*)`)
	// commitMessageFlag finds the message flag of a git commit: -m, --message
	// or --message=, followed by the message as a quoted string, a $(cat
	// <<'EOF' … EOF) here-document or a bare word.
	commitMessageFlag = regexp.MustCompile(`(?s)(?:^|\s)(?:-m|--message)(?:=|\s+)?("\$\(cat\s*<<-?\s*['"]?\w+['"]?\n(.*?)\n\w+\n\s*\)"|"((?:[^"\\]|\\.)*)"|'([^']*)'|(\S+))`)
	// hereDocument finds a here-document operator (<<EOF, <<'EOF', <<"EOF",
	// <<-EOF), never a here-string (<<<): group 1 is the tab-stripping dash,
	// groups 2 to 4 the delimiter.
	hereDocument = regexp.MustCompile(`(?:^|[^<])<<(-?)[ \t]*(?:'(\w+)'|"(\w+)"|(\w+))`)
	// stdinMessageFile finds a commit's -F -, --file - or --file=- argument:
	// the message read from standard input.
	stdinMessageFile = regexp.MustCompile(`(?:^|\s)(?:-F|--file)(?:\s+|=)-(?:\s|$)`)
	// stageSeparator ends a shell stage.
	stageSeparator = regexp.MustCompile(`[;&|\n]`)
)

// commitMessage reports whether the command is a git commit and the first
// line of its message when one is given inline or in a here-document read
// with -F -; a commit without one (an editor, -F <file>) reports the
// command's commit stage.
func commitMessage(command string) (string, bool) {
	m := gitCommit.FindStringSubmatch(command)
	if m == nil {
		return "", false
	}
	rest := m[1]
	if message := hereDocumentMessage(rest); message != "" {
		return message, true
	}
	if f := commitMessageFlag.FindStringSubmatch(rest); f != nil {
		for _, candidate := range f[2:] {
			if candidate != "" {
				return firstLine(candidate), true
			}
		}
	}
	return firstLine(strings.TrimSpace("git commit" + rest)), true
}

// hereDocumentMessage is the first line of the here-document a commit stage
// reads its message from (-F -, --file -, --file=-), or "" when the stage
// reads no message from standard input, no here-document feeds it or its
// body is blank. rest is the command after the stage's `commit`.
func hereDocumentMessage(rest string) string {
	loc := hereDocument.FindStringSubmatchIndex(rest)
	if loc == nil {
		return ""
	}
	start := loc[0]
	if rest[start] != '<' {
		start++ // the character before the operator
	}
	args := rest[:start]
	if stageSeparator.MatchString(args) || !stdinMessageFile.MatchString(args+" ") {
		return ""
	}
	stripTabs := loc[3] > loc[2]
	var delimiter string
	for g := 2; g <= 4; g++ {
		if loc[2*g] >= 0 {
			delimiter = rest[loc[2*g]:loc[2*g+1]]
		}
	}
	_, body, ok := strings.Cut(rest[loc[1]:], "\n")
	if !ok {
		return ""
	}
	var lines []string
	for _, l := range strings.Split(body, "\n") {
		if stripTabs {
			l = strings.TrimLeft(l, "\t")
		}
		if l == delimiter {
			break
		}
		lines = append(lines, l)
	}
	return firstLine(strings.Join(lines, "\n"))
}

// firstLine is the first non-empty line of text, trimmed.
func firstLine(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return strings.ReplaceAll(l, `\"`, `"`)
		}
	}
	return ""
}
