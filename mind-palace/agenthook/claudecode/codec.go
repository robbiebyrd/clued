// Adapted from github.com/speakeasy-api/agenthooks v0.7.7 (codec.go, codec_claudecode.go), Copyright (c) 2026 Speakeasy, MIT licence; see LICENSE.agenthooks.

// Package claudecode is the agenthook adapter for Claude Code: snake_case
// JSON on stdin, camelCase JSON out in a hookSpecificOutput envelope, exit 0
// with an explicit body (blocking is always expressed in the body, never by
// exit code).
//
// Upstream quirks that apply here:
//   - #1 cowork skips async Stop hooks: register Stop with async false.
//   - #17 an empty stdout is not a decision on PreToolUse upstream; clued
//     answers "no opinion" with empty output, which Claude Code treats as
//     pass-through.
//   - #26/#33 hook blind spots (@file reads, Bash file writes, /skill) and
//     Skill output: tool hooks do not see those, so Files is only what the
//     tool input names.
package claudecode

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session/structpatch"
)

// nativeEvents are the hook events hooks/hooks.json registers, in its order.
var nativeEvents = []string{
	"SessionStart", "PreToolUse", "PostToolUse", "PostToolUseFailure", "PostToolBatch",
	"Notification", "UserPromptSubmit", "UserPromptExpansion", "SessionEnd", "Stop",
	"StopFailure", "SubagentStart", "SubagentStop", "PreCompact", "PostCompact",
	"PermissionRequest", "PermissionDenied", "Setup", "TeammateIdle", "TaskCreated",
	"TaskCompleted", "Elicitation", "ElicitationResult", "ConfigChange", "WorktreeCreate",
	"WorktreeRemove", "InstructionsLoaded", "CwdChanged", "FileChanged",
}

var kinds = map[string]agenthook.Kind{
	"SessionStart":       agenthook.KindSessionStart,
	"SessionEnd":         agenthook.KindSessionEnd,
	"UserPromptSubmit":   agenthook.KindPromptSubmitted,
	"PreToolUse":         agenthook.KindToolPre,
	"PostToolUse":        agenthook.KindToolPost,
	"PostToolUseFailure": agenthook.KindToolError,
	"PermissionRequest":  agenthook.KindPermissionRequest,
	"Stop":               agenthook.KindAgentStop,
	"SubagentStart":      agenthook.KindSubagentStart,
	"SubagentStop":       agenthook.KindSubagentStop,
	"PreCompact":         agenthook.KindCompactPre,
	"PostCompact":        agenthook.KindCompactPost,
	"Notification":       agenthook.KindNotification,
	"FileChanged":        agenthook.KindFileEdited,
	"MessageDisplay":     agenthook.KindModelResponse, // approximate upstream mapping
	"CwdChanged":         agenthook.KindCwdChanged,
	"WorktreeCreate":     agenthook.KindWorktreeCreate,
	"WorktreeRemove":     agenthook.KindWorktreeRemove,
	"StopFailure":        agenthook.KindAgentStopFailed,
	"PermissionDenied":   agenthook.KindPermissionDeny,
}

type adapter struct{}

// New returns the Claude Code adapter.
func New() agenthook.Adapter { return adapter{} }

func (adapter) Agent() string                           { return "claude-code" }
func (adapter) Capabilities() agenthook.Capabilities    { return capabilities }
func (adapter) ContextLimit() int                       { return ContextLimit }
func (adapter) NativeEvents() []string                  { return append([]string(nil), nativeEvents...) }
func (adapter) NoOpinion(*agenthook.Event) []byte       { return nil }
func (adapter) ToolNames(k agenthook.ToolKind) []string { return toolNames(k) }
func (adapter) KindOf(native string) agenthook.Kind     { return kindOf(native) }

// NativeEvents returns the 29 events hooks/hooks.json registers, in order.
func NativeEvents() []string { return New().NativeEvents() }

func kindOf(native string) agenthook.Kind {
	if k, ok := kinds[native]; ok {
		return k
	}
	return agenthook.KindOther
}

func toolNames(k agenthook.ToolKind) []string {
	switch k {
	case agenthook.ToolShell:
		return []string{"Bash"}
	case agenthook.ToolFileRead:
		return []string{"Read"}
	case agenthook.ToolFileWrite:
		return []string{"Write"}
	case agenthook.ToolFileEdit:
		return []string{"Edit", "MultiEdit", "NotebookEdit"}
	case agenthook.ToolSearch:
		return []string{"Grep", "Glob"}
	case agenthook.ToolFetch:
		return []string{"WebFetch", "WebSearch"}
	case agenthook.ToolTask:
		return []string{"Task"}
	}
	return nil
}

type in struct {
	SessionID            string          `json:"session_id"`
	TranscriptPath       string          `json:"transcript_path"`
	CWD                  string          `json:"cwd"`
	NewCWD               string          `json:"new_cwd"`
	HookEventName        string          `json:"hook_event_name"`
	PermissionMode       string          `json:"permission_mode"`
	Model                json.RawMessage `json:"model"`
	PromptID             string          `json:"prompt_id"`
	ToolName             string          `json:"tool_name"`
	ToolInput            json.RawMessage `json:"tool_input"`
	ToolUseID            string          `json:"tool_use_id"`
	ToolResponse         json.RawMessage `json:"tool_response"`
	ToolError            string          `json:"tool_error"`
	Error                json.RawMessage `json:"error"` // any JSON value: see errorText
	Prompt               string          `json:"prompt"`
	Message              string          `json:"message"`
	NotificationType     string          `json:"notification_type"`
	LastAssistantMessage string          `json:"last_assistant_message"`
	Source               string          `json:"source"`
	Reason               string          `json:"reason"`
	StopHookActive       bool            `json:"stop_hook_active"`
	Trigger              string          `json:"trigger"`
	AgentID              string          `json:"agent_id"`
	AgentType            string          `json:"agent_type"`
	FilePath             string          `json:"file_path"`
}

// errorText is the payload's error as text: a string as it is, null or
// absent as "", any other JSON value (the field is not documented as a
// string for every event) as its compact JSON, so one odd value never fails
// the whole decode and every reader behind it.
func errorText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return string(raw)
	}
	return b.String()
}

// Decode parses one Claude Code hook payload.
func (adapter) Decode(payload []byte, now time.Time) (*agenthook.Event, error) {
	var p in
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, err
	}
	ev := &agenthook.Event{
		Agent:      "claude-code",
		Kind:       kindOf(p.HookEventName),
		NativeName: p.HookEventName,
		Time:       now,
		Session: agenthook.Session{
			ID: p.SessionID, TurnID: p.PromptID, CWD: p.CWD, TranscriptPath: p.TranscriptPath,
			Model: modelID(p.Model), PermissionMode: p.PermissionMode, Source: p.Source, Reason: p.Reason,
		},
		Raw: json.RawMessage(append([]byte(nil), payload...)),
	}
	if p.AgentID != "" || p.AgentType != "" {
		ev.Subagent = &agenthook.Subagent{ID: p.AgentID, Type: p.AgentType}
	}
	switch ev.Kind {
	case agenthook.KindToolPre, agenthook.KindPermissionRequest, agenthook.KindPermissionDeny:
		ev.Tool = makeTool(&p)
	case agenthook.KindToolPost, agenthook.KindToolError:
		ev.Tool = makeTool(&p)
		ev.Tool.Output = p.ToolResponse
		if ev.Kind == agenthook.KindToolPost {
			addHunks(ev.Tool)
		}
		ev.Tool.Error = p.ToolError
		if ev.Tool.Error == "" && ev.Kind == agenthook.KindToolError {
			// PostToolUseFailure carries the failure as error.
			ev.Tool.Error = errorText(p.Error)
		}
	case agenthook.KindPromptSubmitted:
		ev.Prompt = p.Prompt
	case agenthook.KindAgentStop, agenthook.KindSubagentStop:
		ev.StopActive = p.StopHookActive
		ev.LastMessage = p.LastAssistantMessage
	case agenthook.KindNotification:
		ev.Notification = &agenthook.Notification{Type: p.NotificationType, Message: p.Message}
	case agenthook.KindCompactPre, agenthook.KindCompactPost:
		ev.CompactTrigger = p.Trigger
	case agenthook.KindCwdChanged:
		// The event's directory is the new one; without new_cwd it is none,
		// not the old one.
		ev.Session.CWD = p.NewCWD
	case agenthook.KindFileEdited:
		if p.FilePath != "" {
			ev.Tool = &agenthook.Tool{
				Kind:  agenthook.ToolFileEdit,
				Files: []agenthook.FileOp{{Path: p.FilePath, Op: agenthook.OpEdit}},
			}
		}
	}
	return ev, nil
}

func makeTool(p *in) *agenthook.Tool {
	input := normalizeInput(p.ToolInput)
	t := &agenthook.Tool{
		CallID: p.ToolUseID,
		Name:   p.ToolName,
		Kind:   ToolKindFor(p.ToolName),
		MCP:    ParseMCPName(p.ToolName),
		Input:  input,
	}
	if t.CallID == "" {
		t.CallID = SynthesizeToolID(p.SessionID, p.PromptID, p.ToolName, input)
	}
	var f struct {
		Command      string `json:"command"`
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Path         string `json:"path"`
		Content      string `json:"content"`
		OldString    string `json:"old_string"`
		NewString    string `json:"new_string"`
		NewSource    string `json:"new_source"`
		Edits        []struct {
			Old string `json:"old_string"`
			New string `json:"new_string"`
		} `json:"edits"`
	}
	_ = json.Unmarshal(input, &f) // a non-object input leaves f empty
	t.Command = f.Command
	switch p.ToolName {
	case "Write":
		if f.FilePath != "" {
			t.Files = []agenthook.FileOp{{Path: f.FilePath, Op: agenthook.OpWrite, New: f.Content}}
		}
	case "Edit":
		if f.FilePath != "" {
			t.Files = []agenthook.FileOp{{Path: f.FilePath, Op: agenthook.OpEdit, Old: f.OldString, New: f.NewString}}
		}
	case "MultiEdit":
		if f.FilePath != "" {
			for _, e := range f.Edits {
				t.Files = append(t.Files, agenthook.FileOp{Path: f.FilePath, Op: agenthook.OpEdit, Old: e.Old, New: e.New})
			}
		}
	case "NotebookEdit":
		if f.NotebookPath != "" {
			t.Files = []agenthook.FileOp{{Path: f.NotebookPath, Op: agenthook.OpEdit, New: f.NewSource}}
		}
	case "Read":
		if f.FilePath != "" {
			t.Files = []agenthook.FileOp{{Path: f.FilePath, Op: agenthook.OpRead}}
		}
	case "Glob", "LS":
		path := f.Path
		if f.FilePath != "" {
			path = f.FilePath
		}
		if path != "" {
			t.Files = []agenthook.FileOp{{Path: path, Op: agenthook.OpList}}
		}
	}
	return t
}

// normalizeInput guarantees a JSON object: empty or null becomes {}, a
// non-object value is wrapped as {"value": ...}.
func normalizeInput(in json.RawMessage) json.RawMessage {
	trim := bytes.TrimSpace(in)
	if len(trim) == 0 || bytes.Equal(trim, []byte("null")) {
		return json.RawMessage("{}")
	}
	if trim[0] == '{' && json.Valid(trim) {
		return append(json.RawMessage(nil), trim...)
	}
	wrapped, err := json.Marshal(map[string]json.RawMessage{"value": trim})
	if err != nil {
		return json.RawMessage("{}")
	}
	return wrapped
}

// Encode renders a response in Claude Code's dialect; empty when the
// response carries nothing for this event.
func (adapter) Encode(ev *agenthook.Event, r agenthook.Response) ([]byte, error) {
	out := map[string]any{}
	hso := map[string]any{}
	switch ev.Kind {
	case agenthook.KindPermissionRequest:
		// Differs from upstream, which answered like PreToolUse: Claude Code's
		// PermissionRequest takes a decision object; ask is not supported.
		switch r.Permission {
		case agenthook.PermissionAllow:
			hso["decision"] = map[string]any{"behavior": "allow"}
		case agenthook.PermissionDeny:
			hso["decision"] = map[string]any{"behavior": "deny", "message": r.Reason}
		}
	case agenthook.KindToolPre:
		switch r.Permission {
		case agenthook.PermissionAllow:
			hso["permissionDecision"] = "allow"
			if r.Reason != "" {
				hso["permissionDecisionReason"] = r.Reason
			}
		case agenthook.PermissionDeny:
			hso["permissionDecision"] = "deny"
			hso["permissionDecisionReason"] = r.Reason
		case agenthook.PermissionAsk:
			hso["permissionDecision"] = "ask"
			hso["permissionDecisionReason"] = r.Reason
		}
		if r.Context != "" {
			hso["additionalContext"] = r.Context
		}
	case agenthook.KindPromptSubmitted:
		if r.Permission == agenthook.PermissionDeny {
			out["decision"] = "block"
			out["reason"] = r.Reason
		}
		if r.Context != "" {
			hso["additionalContext"] = r.Context
		}
	case agenthook.KindSessionStart, agenthook.KindToolPost, agenthook.KindToolError:
		if r.Context != "" {
			hso["additionalContext"] = r.Context
		}
	case agenthook.KindAgentStop, agenthook.KindSubagentStop:
		if r.KeepGoing {
			out["decision"] = "block"
			out["reason"] = r.KeepGoingReason
		}
	}
	if r.UserMessage != "" {
		out["systemMessage"] = r.UserMessage
	}
	if r.Halt {
		out["continue"] = false
		if r.HaltReason != "" {
			out["stopReason"] = r.HaltReason
		}
	}
	if len(hso) > 0 {
		hso["hookEventName"] = ev.NativeName
		out["hookSpecificOutput"] = hso
	}
	if len(out) == 0 {
		return nil, nil
	}
	return json.Marshal(out)
}

// addHunks fills the Hunks of a post-edit tool call from the tool_response's
// structuredPatch (Edit, MultiEdit, Write). Only PostToolUse carries one;
// MultiEdit's patch covers the whole file, so it goes on the first FileOp
// (a sum over the call's files counts each hunk once).
func addHunks(t *agenthook.Tool) {
	switch t.Name {
	case "Edit", "MultiEdit", "Write":
	default:
		return
	}
	if len(t.Files) == 0 || len(t.Output) == 0 {
		return
	}
	var resp map[string]any
	if json.Unmarshal(t.Output, &resp) != nil {
		return
	}
	sum, ok := structpatch.Parse(resp["structuredPatch"])
	if !ok {
		return
	}
	for _, lines := range sum.HunkLines {
		var h agenthook.Hunk
		changed := false
		for _, l := range lines {
			switch {
			case strings.HasPrefix(l, "-"):
				h.Removed, changed = append(h.Removed, l[1:]), true
			case strings.HasPrefix(l, "+"):
				h.Added, changed = append(h.Added, l[1:]), true
			default:
				ctx := strings.TrimPrefix(l, " ")
				if changed {
					h.After = append(h.After, ctx)
				} else {
					h.Before = append(h.Before, ctx)
				}
			}
		}
		t.Files[0].Hunks = append(t.Files[0].Hunks, h)
	}
}

// modelID reads the model a payload names: a string, or an object with the
// model's id (the status line's sample shape, model.id).
func modelID(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &o) == nil {
		return o.ID
	}
	return ""
}
