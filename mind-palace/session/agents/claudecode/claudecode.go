// Package claudecode reads the lines of a Claude Code transcript into
// neutral records (design 0041-he5, "Mapping: Claude Code"). Each line is
// read by itself. A record says what the readers of the original line see,
// down to how a value of the wrong type reads.
package claudecode

import (
	"strconv"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
)

// Version is the version of this mapping. It goes up when a stored part of
// a record changes.
const Version = 1

// copiedRequest is the type of a line that copies a message of a request.
const copiedRequest = "api-request-blob"

// knownTypes are the types of line the mapping has in mind, also those that
// give no event. Another type is noted, so that a new one is noticed.
var knownTypes = map[string]bool{
	"user": true, "assistant": true, "system": true, copiedRequest: true,
	"custom-title": true, "ai-title": true, "slug": true, "permission-mode": true, "mode": true,
	"pr-link": true, "worktree-state": true, "queue-operation": true, "summary": true,
	"attachment": true, "last-prompt": true, "file-history-snapshot": true, "agent-name": true, "progress": true,
}

// Decode is the neutral record of one line, decoded from JSON or read from
// a store. seq is its number in the file.
func Decode(seq int, line any) record.Record {
	r := record.Record{V: Version, Agent: session.AgentClaudeCode, Native: "other"}
	l := value.Object(line)
	if l == nil {
		r.Notes = append(r.Notes, "the line is not an object")
		return r
	}
	note := func(text string) { r.Notes = append(r.Notes, text) }
	typ := value.Str(l, "type")
	switch {
	case typ == "" && value.Has(l, "raw"): // how capture keeps such a line
		note("the line is not JSON")
	case typ == "":
		note("the line has no type")
	case !knownTypes[typ]:
		note("the type of the line is unknown")
	}
	r.Native = nativeType(l, typ)
	r.Timestamp, r.SessionID, r.Cwd = value.Str(l, "timestamp"), value.Str(l, "sessionId"), value.Str(l, "cwd")
	r.AgentVersion, r.Entrypoint = value.Str(l, "version"), value.Str(l, "entrypoint")
	r.SideThread = l["isSidechain"] == true

	msg, structured := value.Object(l["message"]), l["toolUseResult"]
	if typ == "system" {
		readSystem(&r, l)
		if value.Has(msg, "content") {
			note("the message of a system record is not kept")
		}
	} else {
		readSession(&r, typ, l)
		// Search, error-flag and the event excerpts read a message on a line
		// of any type, so it is kept like a copied request's. Native tells
		// the other readers that the line is no part of the conversation.
		if msg != nil {
			if readMessage(&r, seq, typ, l, msg) {
				structured = nil
			}
		} else if typ == "user" || typ == "assistant" || typ == copiedRequest {
			note("the line has no message object")
		}
		if text := lineText(l); text != "" && !hasText(r.Events) {
			r.Events = append(r.Events, record.Event{Extension: &record.LineFacts{Text: text}})
		}
	}
	if structured != nil {
		// tool-result-detail reads it whether or not a block has the result.
		a := record.Action{ActionID: record.MadeUpID(seq, len(value.List(msg["content"])))}
		readStructured(&a, structured, "")
		r.Events = append(r.Events, record.Event{Action: &a})
	}
	return r
}

// hasText reports whether a reader of text finds any in the events.
func hasText(events []record.Event) bool {
	for _, e := range events {
		if s := e.Step; s != nil && (s.Text() != "" || len(s.Actions) > 0) {
			return true
		}
		if a := e.Action; a != nil && strings.TrimSpace(a.OutputText()) != "" {
			return true
		}
	}
	return false
}

// nativeType is the line's type with its subtype and the type of its
// attachment.
func nativeType(line session.Doc, typ string) string {
	native := typ
	for _, sub := range []string{value.Str(line, "subtype"), value.Str(value.Object(line["attachment"]), "type")} {
		if sub != "" {
			native += ":" + sub
		}
	}
	if native == "" {
		return "other"
	}
	return native
}

// lineText is the text a line has beside its message, for a line whose
// message has none: its content and its summary.
func lineText(line session.Doc) string {
	var texts []string
	for _, k := range []string{"content", "summary"} {
		if s := strings.TrimSpace(value.Str(line, k)); s != "" {
			texts = append(texts, s)
		}
	}
	return strings.Join(texts, "\n")
}

// harnessTurn reports whether the harness wrote the line as a turn of the
// user without marking it isMeta: the end of a background task, which Claude
// Code writes as a user message with promptSource "system" and an origin of
// kind "task-notification" (turnOrigin "task_notification"). A prompt the
// user typed, queued or sent through the SDK has an origin of kind "human"
// and another promptSource, and is none.
func harnessTurn(line session.Doc) bool {
	if value.Str(line, "promptSource") == "system" || value.Str(line, "turnOrigin") == "task_notification" {
		return true
	}
	return value.Str(value.Object(line["origin"]), "kind") == "task-notification"
}

// readMessage reads a message: a step for the text and the calls between
// two results, and an action for each result, in the order of the blocks. It
// reports whether there was a result, the first of which has the line's
// toolUseResult.
func readMessage(r *record.Record, seq int, typ string, line, msg session.Doc) (hasResult bool) {
	role := value.Str(msg, "role")
	source, facts := record.SourceSystem, record.StepFacts{}
	switch role {
	case record.RoleAssistant:
		source = record.SourceAgent
	case "user":
		source = record.SourceUser
	case "system":
	default:
		r.Notes = append(r.Notes, "the role of the message is unknown")
	}
	meta := line["isMeta"] == true || harnessTurn(line)
	summary := line["isCompactSummary"] == true && role == "user" && !meta
	if meta || summary {
		source, facts.Injected = record.SourceSystem, &record.Injected{Role: role}
	}
	text, isString := msg["content"].(string)
	facts.StringContent = isString

	var step *record.Step
	open := func() *record.Step {
		if step == nil {
			step = &record.Step{Source: source}
			if facts.Injected != nil || facts.StringContent {
				step.Extensions = record.Extend(facts)
			}
			if summary {
				step.Compaction = &record.Compaction{}
			}
			r.Events = append(r.Events, record.Event{Step: step})
		}
		return step
	}

	if typ == "assistant" || role == record.RoleAssistant {
		open()
	}
	if typ == "assistant" {
		if model := value.Str(msg, "model"); model != session.SyntheticModel {
			r.Model = model
			step.Metrics = metrics(msg)
		}
	}
	if isString {
		if open(); summary {
			step.Compaction.Summary = text
		} else {
			step.Content = append(step.Content, record.TextPart(text))
		}
		return false
	}

	blocks := value.List(msg["content"])
	if blocks == nil {
		r.Notes = append(r.Notes, "the content of the message is neither a text nor a list")
	}
	structured := line["toolUseResult"]
	noted := false
	calls := map[string]bool{}
	for i, item := range blocks {
		block := value.Object(item)
		if block == nil {
			if !noted {
				r.Notes, noted = append(r.Notes, "a block of the message is not an object"), true
			}
			continue
		}
		switch kind := value.Str(block, "type"); kind {
		case "tool_result":
			step = nil
			a := result(seq, i, block, structured)
			structured, hasResult = nil, true
			if meta {
				of := a.Extensions.Facts()
				of.Injected = facts.Injected
				a.Extensions = record.Extend(of)
			}
			r.Events = append(r.Events, record.Event{Action: &a})
		case "tool_use":
			a := call(seq, i, block)
			if a.Arguments == nil && block["input"] != nil {
				a.RawArguments = block["input"]
				r.Notes = append(r.Notes, "the input of a tool_use is not an object")
			}
			if calls[a.ActionID] {
				r.Notes = append(r.Notes, "two calls have the same id")
			}
			calls[a.ActionID] = true
			s := open()
			s.Content = append(s.Content, record.Part{Type: record.PartAction, ActionID: a.ActionID})
			s.Actions = append(s.Actions, a)
		case "text":
			s := open()
			s.Content = append(s.Content, record.TextPart(value.Str(block, "text")))
		case "thinking", "redacted_thinking":
			s := open()
			s.Content = append(s.Content, record.Part{Type: record.PartReasoning, Reasoning: &record.Reasoning{Text: value.Str(block, "thinking")}})
		default:
			s := open()
			s.Content = append(s.Content, otherPart(block, kind))
		}
	}
	return hasResult
}

// metrics is the usage of a message, nil when it has none. Claude Code
// counts the cached tokens apart; ATIF's input includes them.
func metrics(msg session.Doc) *record.Metrics {
	usage := value.Object(msg["usage"])
	if usage == nil {
		return nil
	}
	m := &record.Metrics{
		OutputTokens:     value.Count(usage["output_tokens"]),
		CacheReadTokens:  value.Count(usage["cache_read_input_tokens"]),
		CacheWriteTokens: value.Count(usage["cache_creation_input_tokens"]),
		ResponseID:       value.Str(msg, "id"),
	}
	m.InputTokens = value.Count(usage["input_tokens"]) + m.CacheReadTokens + m.CacheWriteTokens
	if n := value.Count(value.Object(usage["cache_creation"])["ephemeral_1h_input_tokens"]); n > 0 {
		m.Extensions = record.Extend(record.MetricsFacts{CacheWrite1hTokens: n})
	}
	return m
}

// readSystem reads a system record. Its content is a step's text whatever
// the record is about; its summary is apart, since only search reads that.
func readSystem(r *record.Record, line session.Doc) {
	step := &record.Step{Source: record.SourceSystem}
	content := value.Str(line, "content")
	if content != "" {
		step.Content = []record.Part{record.TextPart(content)}
		step.Extensions = record.Extend(record.StepFacts{StringContent: true})
	}
	var facts *record.LineFacts
	switch value.Str(line, "subtype") {
	case "compact_boundary":
		step.Compaction = compaction(line)
	case "api_error":
		step.Error = apiError(line, content)
	case "turn_duration":
		ms := value.Count(firstOf(line, "durationMs", "duration_ms", "duration"))
		facts = &record.LineFacts{TurnDurationMs: &ms}
	case "stop_hook_summary":
		n, _ := value.Number(line["hookCount"])
		facts = &record.LineFacts{HookCount: n, HookError: len(value.List(line["hookErrors"])) > 0}
	}
	if summary := value.Str(line, "summary"); strings.TrimSpace(summary) != "" {
		if facts == nil {
			facts = &record.LineFacts{}
		}
		facts.Text = summary
	}
	if step.Content != nil || step.Compaction != nil || step.Error != nil {
		r.Events = append(r.Events, record.Event{Step: step})
	}
	if facts != nil {
		r.Events = append(r.Events, record.Event{Extension: facts})
	}
}

func compaction(line session.Doc) *record.Compaction {
	meta := value.Object(line["compactMetadata"])
	if meta == nil {
		meta = line
	}
	c := &record.Compaction{
		Trigger:      value.Str(meta, "trigger"),
		TokensBefore: value.Count(firstOf(meta, "preTokens", "pre_tokens")),
		TokensAfter:  value.Count(firstOf(meta, "postTokens", "post_tokens")),
	}
	if c.Trigger == "auto" {
		c.Trigger = record.TriggerLimit
	}
	return c
}

// apiError reads an api_error record, whose shape differs between versions.
// Without a message of its own the error's is the record's content.
func apiError(line session.Doc, content string) *record.ErrorInfo {
	out := &record.ErrorInfo{Message: content}
	nested := value.Object(line["error"])
	for _, v := range []any{line["message"], nested["message"], line["error"]} {
		if s, ok := v.(string); ok {
			out.Message = s
			break
		}
	}
	status := 0
	for _, d := range []session.Doc{line, nested} {
		if status == 0 {
			status, _ = value.Number(firstOf(d, "status", "statusCode", "status_code"))
		}
	}
	if status != 0 {
		out.Code = strconv.Itoa(status)
	}
	if n, _ := value.Number(firstOf(line, "retryAttempt", "retry", "attempt", "retries")); n != 0 {
		out.Extensions = record.Extend(record.ErrorFacts{Retry: n})
	}
	return out
}

// readSession reads a record Claude Code writes beside the messages about
// the session itself.
func readSession(r *record.Record, typ string, line session.Doc) {
	first := func(keys ...string) string {
		for _, k := range keys {
			if s := value.Str(line, k); s != "" {
				return s
			}
		}
		return ""
	}
	var title string
	var facts record.SessionFacts
	switch typ {
	case "custom-title":
		title, facts.TitleKind = first("title", "customTitle"), "custom"
	case "ai-title":
		title, facts.TitleKind = first("title", "aiTitle"), "ai"
	case "slug":
		facts.Slug = first("slug")
	case "permission-mode", "mode":
		facts.PermissionMode = first("permissionMode", "permission_mode", "mode")
	case "pr-link":
		facts.PRLink = first("prUrl", "url", "link", "prLink", "pr_link", "href")
	case "worktree-state":
		facts.Worktree = map[string]any{}
		for k, v := range line {
			switch k {
			case "type", "sessionId", "uuid", "timestamp":
			default:
				facts.Worktree[k] = v
			}
		}
	}
	if title != "" || facts.Slug != "" || facts.PermissionMode != "" || facts.PRLink != "" || len(facts.Worktree) > 0 {
		r.Events = append(r.Events, record.Event{Session: &record.Session{Title: title, Extensions: record.Extend(facts)}})
	}
}
