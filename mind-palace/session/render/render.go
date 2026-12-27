// Package render turns a captured session into a document people read: a
// Markdown file or a self-contained HTML page (inline CSS, no scripts). Both
// come from one model of the conversation, so they say the same thing:
// a header (project, repository, branch, times, usage) and the turns, with
// tool calls reduced to their name and a summary, tool results collapsed
// and errors marked. Thinking, snapshots and other bookkeeping lines are
// left out.
package render

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

// Usage is the usage summary the header shows.
type Usage struct {
	Messages     int64
	InputTokens  int64
	OutputTokens int64
	CacheTokens  int64
	CostUSD      *float64
}

// Input is what is rendered: the session record (as the store returns it),
// its transcript lines in seq order, and optionally its usage.
type Input struct {
	Session session.Doc
	Lines   []session.Doc
	Usage   *Usage
}

// Kind is what an entry of a turn is.
type Kind string

// The kinds of entry.
const (
	Text   Kind = "text"
	Tool   Kind = "tool"
	Result Kind = "result"
)

// Entry is one part of a turn: text, a tool call (Name and Summary), or a
// tool result (Body, Error). A result with an Author is what that other agent
// wrote to this one.
type Entry struct {
	Kind    Kind
	Name    string
	Summary string
	Body    string
	Error   bool
	Author  string
}

// Turn is the consecutive entries of one role.
type Turn struct {
	Role    string
	Time    string
	Entries []Entry
}

// Model is the document both formats render.
type Model struct {
	Title    string
	Facts    [][2]string
	Turns    []Turn
	Redacted bool
}

// resultChars caps a tool result's body; the rest is summarised.
const resultChars = 2000

// Build reads the input into the model.
func Build(in Input) Model {
	var b Builder
	for _, doc := range in.Lines {
		b.Add(doc)
	}
	return b.Model(in.Session, in.Usage)
}

// Builder makes the model of a session whose lines come one after the other. It
// keeps of a line only what the document shows.
type Builder struct{ lines []shownLine }

// shownLine is what one line adds to the document.
type shownLine struct {
	role      string
	at        string
	entries   []Entry
	unsettled []unsettled
	failed    []string // the calls that it says failed, without their output
	redacted  bool
}

// unsettled is a result that its own line does not call failed. Another line
// can.
type unsettled struct {
	entry int
	call  string
	body  string // what the result says if it failed
}

// Add takes the next line, in seq order.
func (b *Builder) Add(doc session.Doc) {
	r := agentline.OfDoc(doc)
	var l shownLine
	_, l.redacted = doc["redacted"]
	for _, e := range r.Events {
		if a := e.Action; a != nil && a.Output == nil && a.Errored && a.NativeID() != "" {
			l.failed = append(l.failed, a.NativeID())
		}
	}
	l.role, l.entries, l.unsettled = entriesOf(r)
	if len(l.entries) > 0 {
		l.at = when(r.Timestamp)
	}
	b.lines = append(b.lines, l)
}

// Truncate drops all lines but the first n.
func (b *Builder) Truncate(n int) { b.lines = b.lines[:n] }

// Model is the document of the session record s with the lines added so far.
func (b *Builder) Model(s session.Doc, u *Usage) Model {
	m := Model{Title: str(s, "project_path")}
	if m.Title == "" {
		m.Title = str(s, "session_id")
	}
	fact := func(label, value string) {
		if value != "" {
			m.Facts = append(m.Facts, [2]string{label, value})
		}
	}
	fact("Session", str(s, "session_id"))
	fact("Repository", str(s, "git_origin"))
	fact("Branch", str(s, "git_branch"))
	fact("Started", when(s["started_at"]))
	fact("Last seen", when(s["last_seen"]))
	if u != nil && u.Messages > 0 {
		usage := fmt.Sprintf("%d messages, %d input, %d cache and %d output tokens", u.Messages, u.InputTokens, u.CacheTokens, u.OutputTokens)
		if u.CostUSD != nil {
			usage += fmt.Sprintf(", about $%.2f", *u.CostUSD)
		}
		fact("Usage", usage)
	}
	failed := map[string]bool{}
	for _, l := range b.lines {
		for _, call := range l.failed {
			failed[call] = true
		}
	}
	for _, l := range b.lines {
		m.Redacted = m.Redacted || l.redacted
		if len(l.entries) == 0 {
			continue
		}
		entries := slices.Clone(l.entries)
		for _, u := range l.unsettled {
			if failed[u.call] {
				entries[u.entry].Error, entries[u.entry].Body = true, u.body
			}
		}
		role := l.role
		// A user line made only of tool results belongs to the assistant's
		// turn that called the tools.
		if role == record.SourceUser && allResults(entries) && len(m.Turns) > 0 && m.Turns[len(m.Turns)-1].Role == record.RoleAssistant {
			role = record.RoleAssistant
		}
		if n := len(m.Turns); n > 0 && m.Turns[n-1].Role == role {
			m.Turns[n-1].Entries = append(m.Turns[n-1].Entries, entries...)
			continue
		}
		m.Turns = append(m.Turns, Turn{Role: role, Time: l.at, Entries: entries})
	}
	return m
}

func allResults(entries []Entry) bool {
	for _, e := range entries {
		if e.Kind != Result {
			return false
		}
	}
	return true
}

// entriesOf reads what one line shows and whose turn it is: no entries when
// the line is no part of the conversation. open are the results that another line
// can still call failed.
func entriesOf(r record.Record) (role string, entries []Entry, open []unsettled) {
	claudeCode := r.Agent == session.AgentClaudeCode
	role = record.RoleAssistant // who calls the tools
	if claudeCode {
		// The type of the line, which is also the role of a message that
		// names none.
		if role, _, _ = strings.Cut(r.Native, ":"); role != record.SourceUser && role != record.RoleAssistant {
			return "", nil, nil // a system record, or the copy of a request
		}
	}
	for _, e := range r.Events {
		switch {
		case e.Step != nil && ofAnotherAgent(e.Step):
			if text := strings.TrimSpace(e.Step.Text()); text != "" {
				entries = append(entries, Entry{Kind: Result, Author: e.Step.Extensions.Facts().Author, Body: clip(text, resultChars)})
			}
		case e.Step != nil && isShown(e.Step, claudeCode):
			if shown := e.Step.ShownRole(); shown != record.SourceSystem {
				role = shown
			}
			entries = append(entries, stepEntries(e.Step, claudeCode)...)
		case e.Action != nil && e.Action.Extensions.Facts().Injected == nil:
			a := e.Action
			if a.Extensions.Facts().ByUser {
				role = record.SourceUser
			}
			if a.Name != "" {
				entries = append(entries, callEntry(a, claudeCode))
			}
			if a.Output != nil {
				entry := Entry{Kind: Result, Body: strings.TrimRight(a.OutputText(), "\n"), Error: a.Errored || a.Error != nil}
				ifFailed := entry.Body
				if ifFailed == "" && !claudeCode {
					ifFailed = failureOf(a)
				}
				entry.Body, ifFailed = clip(entry.Body, resultChars), clip(ifFailed, resultChars)
				if entry.Error {
					entry.Body = ifFailed
				} else if id := a.NativeID(); id != "" {
					open = append(open, unsettled{len(entries), id, ifFailed})
				}
				entries = append(entries, entry)
			}
		}
	}
	return role, entries, open
}

// stoppedExit is the exit code Codex gives a command that had none of its own.
const stoppedExit = -1

// failureOf says how a call without an output failed, "" when it is unknown.
func failureOf(a *record.Action) string {
	if a.Error != nil {
		if a.Error.Message != "" {
			return a.Error.Message
		}
		return a.Error.Code
	}
	if c := a.Canonical; c != nil && c.ShellCommand != nil && c.ShellCommand.ExitCode != nil {
		if code := *c.ShellCommand.ExitCode; code != stoppedExit {
			return fmt.Sprintf("exit %d", code)
		}
		return "stopped"
	}
	return ""
}

// ofAnotherAgent reports whether the step is a message between agents, such as
// what a subagent answered.
func ofAnotherAgent(s *record.Step) bool {
	in := s.Extensions.Facts().Injected
	return in != nil && slices.Contains(in.Kinds, record.InjectedAgentMessage)
}

// isShown reports whether the step is something the user or the agent said:
// neither the harness's own words nor what it added to a prompt. Claude Code
// writes the summary of a compaction as a prompt of the user's, which is
// shown, and so is a message of it that names no role.
func isShown(s *record.Step, claudeCode bool) bool {
	if s.Extensions.Facts().Injected != nil {
		return claudeCode && s.Compaction != nil
	}
	return claudeCode || s.Source != record.SourceSystem
}

// stepEntries are the texts and the calls of a step, without its thoughts.
func stepEntries(s *record.Step, claudeCode bool) []Entry {
	var entries []Entry
	add := func(text string) {
		if text = strings.TrimSpace(text); text != "" {
			entries = append(entries, Entry{Kind: Text, Body: text})
		}
	}
	calls := s.Actions // one for each action part, in the same order
	for _, p := range s.Content {
		switch {
		case p.Type == record.PartAction && len(calls) > 0:
			entries = append(entries, callEntry(&calls[0], claudeCode))
			calls = calls[1:]
		case p.Text != nil:
			add(*p.Text)
		}
	}
	if s.Compaction != nil {
		add(s.Compaction.Summary)
	}
	return entries
}

func callEntry(a *record.Action, claudeCode bool) Entry {
	e := Entry{Kind: Tool, Name: a.Name}
	if !claudeCode {
		e.Summary = summaryOf(a)
	}
	if e.Summary == "" {
		e.Summary = toolSummary(a, claudeCode)
	}
	return e
}

// summaryOf says what a call of another agent than Claude Code did, whose
// arguments have names of its own; "" when only they can say it.
func summaryOf(a *record.Action) string {
	text := str(a.Arguments, "input") // the text of a tool that takes no object
	if c := a.Canonical; c != nil {
		switch {
		case c.ShellCommand != nil:
			text = c.ShellCommand.Command
		case c.Subagent != nil:
			text = c.Reason
		case c.Elicitation != nil:
			text = c.Elicitation.Question
		default:
			if files := c.ChangedFiles(); len(files) > 0 {
				text = strings.Join(files, ", ")
			}
		}
	}
	return clip(firstLine(strings.TrimSpace(text)), 200)
}

// toolSummary is the one argument that says what a tool call did, else its
// input cut short.
func toolSummary(a *record.Action, claudeCode bool) string {
	for _, k := range []string{"command", "file_path", "path", "pattern", "url", "query", "description", "prompt"} {
		if v := strings.TrimSpace(str(a.Arguments, k)); v != "" {
			return clip(firstLine(v), 200)
		}
	}
	input := a.RawArguments
	if len(a.Arguments) > 0 {
		input = a.Arguments
	}
	if input == nil {
		return ""
	}
	return clip(agentline.EncodeInput(input, claudeCode), 200)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}

// clip cuts s to n runes, saying how much was left out.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + fmt.Sprintf(" …[%d more characters]", len(r)-n)
}

func str(d session.Doc, key string) string {
	s, _ := d.String(key)
	return s
}

// when formats a stored time (time.Time or RFC 3339 text) in UTC.
func when(v any) string {
	switch t := v.(type) {
	case time.Time:
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format("2006-01-02 15:04 UTC")
	case string:
		if at, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return at.UTC().Format("2006-01-02 15:04 UTC")
		}
	}
	return ""
}
