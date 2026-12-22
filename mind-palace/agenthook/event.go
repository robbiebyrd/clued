// Package agenthook is the agent-neutral hook library: one event, one
// response, and the rules that merge and lower responses.
package agenthook

import (
	"encoding/json"
	"time"
)

// Kind is the neutral name of a hook event.
type Kind string

const (
	KindSessionStart      Kind = "session.start"
	KindSessionEnd        Kind = "session.end"
	KindPromptSubmitted   Kind = "prompt.submitted"
	KindToolPre           Kind = "tool.pre"
	KindToolPost          Kind = "tool.post"
	KindToolError         Kind = "tool.error"
	KindPermissionRequest Kind = "permission.request"
	KindAgentStop         Kind = "agent.stop"
	KindSubagentStart     Kind = "subagent.start"
	KindSubagentStop      Kind = "subagent.stop"
	KindCompactPre        Kind = "compact.pre"
	KindCompactPost       Kind = "compact.post"
	KindNotification      Kind = "notification"
	KindFileEdited        Kind = "file.edited"
	KindModelRequest      Kind = "model.request"
	KindModelResponse     Kind = "model.response"
	KindOther             Kind = "other"

	KindCwdChanged      Kind = "cwd.changed"
	KindWorktreeCreate  Kind = "worktree.create"
	KindWorktreeRemove  Kind = "worktree.remove"
	KindAgentStopFailed Kind = "agent.stop_failure"
	KindAgentInterrupt  Kind = "agent.interrupt"
	KindPermissionDeny  Kind = "permission.denied"
)

// ToolKind classifies a tool call independent of the agent's tool names.
type ToolKind string

const (
	ToolShell     ToolKind = "shell"
	ToolFileRead  ToolKind = "file.read"
	ToolFileWrite ToolKind = "file.write"
	ToolFileEdit  ToolKind = "file.edit"
	ToolSearch    ToolKind = "search"
	ToolFetch     ToolKind = "fetch"
	ToolTask      ToolKind = "task"
	ToolMCP       ToolKind = "mcp"
	ToolOther     ToolKind = "other"
)

// FileOpKind is what a tool call does to one file.
type FileOpKind string

const (
	OpRead   FileOpKind = "read"
	OpList   FileOpKind = "list"
	OpWrite  FileOpKind = "write"
	OpEdit   FileOpKind = "edit"
	OpDelete FileOpKind = "delete"
	OpMove   FileOpKind = "move"
)

// Hunk is one changed region of a patch with its surrounding lines.
type Hunk struct{ Before, Removed, Added, After []string }

// FileOp is one file a tool call touches.
type FileOp struct {
	Path     string
	Op       FileOpKind
	From     string
	Old, New string
	Hunks    []Hunk
}

// MCPCall names an MCP tool call.
type MCPCall struct{ Server, Tool string }

// Tool is a tool call.
type Tool struct {
	CallID, Name string
	Kind         ToolKind
	MCP          *MCPCall
	Input        json.RawMessage
	// Files is best effort: paths are as the agent wrote them, unvalidated
	// and relative to the session's cwd. A shell tool may carry some (an
	// apply_patch heredoc); empty Files never proves a call edits no files.
	Files []FileOp
	// FilesIncomplete is set when the agent's file operations could not be
	// read in full (a patch that failed to parse, an unterminated heredoc,
	// a file edit that yielded no files): Files then holds only what parsed,
	// possibly nothing. A policy cannot prove such a call stays clear of
	// the paths it protects and must deny or ask when this is set.
	FilesIncomplete bool `json:"filesIncomplete,omitempty"`
	Command         string
	Output          json.RawMessage
	Error           string
}

// Session is what the agent says about its session.
type Session struct {
	ID, TurnID, CWD, TranscriptPath, Model, PermissionMode, Source, Reason string
}

// Subagent names a subagent.
type Subagent struct{ ID, Type string }

// Notification is an agent notification.
type Notification struct{ Type, Message string }

// Event is one hook event in the neutral form.
type Event struct {
	Agent, Variant string
	Kind           Kind
	NativeName     string
	Time           time.Time
	Session        Session
	Subagent       *Subagent
	Tool           *Tool
	Prompt         string
	LastMessage    string
	Notification   *Notification
	CompactTrigger string
	Usage          map[string]any
	StopActive     bool
	Raw            json.RawMessage
}
