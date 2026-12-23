// Package record holds the neutral record of one transcript line: a header
// and the line's events, in the names of ATIF v2.0
// (https://github.com/harbor-framework/atif), with clued's own facts in the
// ATIF extension com.robbiebyrd.clued (design 0041-he5). The reading rules
// every reader shares are here too. Package agentline decodes a line into a
// Record; the types are apart from it so that it can import the adapters
// and the adapters the types.
package record

// Record is the neutral record of one line. Decode fills every field;
// Stored says which of them are kept beside the line.
type Record struct {
	// V is the version of the agent's adapter, from 1; 0 when the agent has
	// none.
	V     int    `json:"v" bson:"v"`
	Agent string `json:"agent" bson:"agent"`
	// Native is the line's own type, its parts joined by ":". For Claude
	// Code it is the label activity-kind prints for a line of no other kind.
	// It alone tells the steps of the conversation (types user and
	// assistant) from those of a copied request or an unknown type.
	Native string `json:"native,omitempty" bson:"native,omitempty"`
	// Model is set only when the line names a real model.
	Model string `json:"model,omitempty" bson:"model,omitempty"`
	Cwd   string `json:"cwd,omitempty" bson:"cwd,omitempty"`
	// Timestamp is as written: it may be absent or no time at all.
	Timestamp    string  `json:"timestamp,omitempty" bson:"timestamp,omitempty"`
	SessionID    string  `json:"session_id,omitempty" bson:"session_id,omitempty"`
	ThreadID     string  `json:"thread_id,omitempty" bson:"thread_id,omitempty"`
	SideThread   bool    `json:"side_thread,omitempty" bson:"side_thread,omitempty"`
	AgentVersion string  `json:"agent_version,omitempty" bson:"agent_version,omitempty"`
	Entrypoint   string  `json:"entrypoint,omitempty" bson:"entrypoint,omitempty"`
	Events       []Event `json:"events,omitempty" bson:"events,omitempty"`
	// Notes say what the adapter could not read, for a caller to count and
	// log. They never quote the line.
	Notes []string `json:"-" bson:"-"`
}

// Event holds exactly one payload: one of ATIF's, or in Extension the facts
// of a line that is none of these.
type Event struct {
	Session    *Session    `json:"session,omitempty" bson:"session,omitempty"`
	Trajectory *Trajectory `json:"trajectory,omitempty" bson:"trajectory,omitempty"`
	Step       *Step       `json:"step,omitempty" bson:"step,omitempty"`
	Action     *Action     `json:"action,omitempty" bson:"action,omitempty"`
	Extension  *LineFacts  `json:"extension,omitempty" bson:"extension,omitempty"`
}

// Session is a change to what is known of the session.
type Session struct {
	Title      string                    `json:"title,omitempty" bson:"title,omitempty"`
	Extensions *Extensions[SessionFacts] `json:"extensions,omitempty" bson:"extensions,omitempty"`
}

// Trajectory is a change to the thread's agent, surroundings or parent.
type Trajectory struct {
	Agent              *Agent        `json:"agent,omitempty" bson:"agent,omitempty"`
	Environments       []Environment `json:"environments,omitempty" bson:"environments,omitempty"`
	ParentTrajectoryID string        `json:"parent_trajectory_id,omitempty" bson:"parent_trajectory_id,omitempty"`
	ParentReason       string        `json:"parent_reason,omitempty" bson:"parent_reason,omitempty"`
}

// Agent is the version and the model of the thread's agent.
type Agent struct {
	Version string `json:"version,omitempty" bson:"version,omitempty"`
	Model   *Model `json:"model,omitempty" bson:"model,omitempty"`
}

// Model is a model and how hard it was told to think.
type Model struct {
	Name            string `json:"name,omitempty" bson:"name,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty" bson:"reasoning_effort,omitempty"`
}

// EnvironmentName is the name of every environment. ATIF merges entries by
// name and replaces the whole list for one without.
const EnvironmentName = "main"

// Environment is where the agent works.
type Environment struct {
	Name    string   `json:"name" bson:"name"`
	Cwd     string   `json:"cwd,omitempty" bson:"cwd,omitempty"`
	VCS     *VCS     `json:"vcs,omitempty" bson:"vcs,omitempty"`
	Sandbox *Sandbox `json:"sandbox,omitempty" bson:"sandbox,omitempty"`
}

// VCS is the state of the environment's repository.
type VCS struct {
	System  string `json:"system,omitempty" bson:"system,omitempty"`
	RepoURI string `json:"repo_uri,omitempty" bson:"repo_uri,omitempty"`
	Branch  string `json:"branch,omitempty" bson:"branch,omitempty"`
	Commit  string `json:"commit,omitempty" bson:"commit,omitempty"`
}

// Sandbox is what limits the agent's commands.
type Sandbox struct {
	Type         string `json:"type,omitempty" bson:"type,omitempty"`
	ApprovalMode string `json:"approval_mode,omitempty" bson:"approval_mode,omitempty"`
}

// The sources of a step.
const (
	SourceUser   = "user"
	SourceAgent  = "agent"
	SourceSystem = "system"
)

// Step is something the user, the agent or the harness said, with the calls
// the agent made in it: one of Actions for each action part of Content, in
// the same order.
type Step struct {
	Source     string                 `json:"source" bson:"source"`
	Content    []Part                 `json:"content,omitempty" bson:"content,omitempty"`
	Actions    []Action               `json:"actions,omitempty" bson:"actions,omitempty"`
	Metrics    *Metrics               `json:"metrics,omitempty" bson:"metrics,omitempty"`
	Compaction *Compaction            `json:"compaction,omitempty" bson:"compaction,omitempty"`
	Error      *ErrorInfo             `json:"error,omitempty" bson:"error,omitempty"`
	StopReason string                 `json:"stop_reason,omitempty" bson:"stop_reason,omitempty"`
	Extensions *Extensions[StepFacts] `json:"extensions,omitempty" bson:"extensions,omitempty"`
}

// The types of a content part.
const (
	PartText      = "text"
	PartReasoning = "reasoning"
	PartAction    = "action"
	PartData      = "data"
	PartImage     = "image"
	PartAudio     = "audio"
	PartDocument  = "document"
)

// Part is one part of a step's content or an action's output. Type says
// which of the other fields is set.
type Part struct {
	Type string `json:"type" bson:"type"`
	// Text is set, perhaps to "", on every text part and on no other.
	Text      *string    `json:"text,omitempty" bson:"text,omitempty"`
	Reasoning *Reasoning `json:"reasoning,omitempty" bson:"reasoning,omitempty"`
	ActionID  string     `json:"action_id,omitempty" bson:"action_id,omitempty"`
	Source    *Media     `json:"source,omitempty" bson:"source,omitempty"`
	// Data is a block ATIF has no part for, with its own type under "type".
	Data map[string]any `json:"data,omitzero" bson:"data,omitempty"`
}

// Reasoning is a thought. It has no text when the agent withheld it.
type Reasoning struct {
	Text       string `json:"text,omitempty" bson:"text,omitempty"`
	Summarized bool   `json:"summarized,omitempty" bson:"summarized,omitempty"`
}

// Media names a picture, sound or document by digest or address, never by its
// bytes.
type Media struct {
	MediaType string `json:"media_type" bson:"media_type"`
	Digest    string `json:"digest,omitempty" bson:"digest,omitempty"`
	URI       string `json:"uri,omitempty" bson:"uri,omitempty"`
}

// Action is a tool call, its result, or both. A result on a line of its own
// has no name and is paired with its call by ActionID; an action that holds
// a result needs no second line. A result always has an Output, perhaps
// empty, and a call never has one. With neither a name nor an Output it is no
// row of its own: it holds the structured result of a line without a result,
// or adds to a call something known before its result.
type Action struct {
	ActionID string `json:"action_id" bson:"action_id"`
	Name     string `json:"name,omitempty" bson:"name,omitempty"`
	// Arguments is nil when the call had none, unlike an empty object.
	Arguments  map[string]any           `json:"arguments,omitzero" bson:"arguments,omitempty"`
	Output     []Part                   `json:"output,omitzero" bson:"output,omitempty"`
	Errored    bool                     `json:"errored,omitempty" bson:"errored,omitempty"`
	Error      *ErrorInfo               `json:"error,omitempty" bson:"error,omitempty"`
	Approval   *Approval                `json:"approval,omitempty" bson:"approval,omitempty"`
	StartTime  string                   `json:"start_time,omitempty" bson:"start_time,omitempty"`
	EndTime    string                   `json:"end_time,omitempty" bson:"end_time,omitempty"`
	Canonical  *Canonical               `json:"canonical,omitempty" bson:"canonical,omitempty"`
	Extensions *Extensions[ActionFacts] `json:"extensions,omitempty" bson:"extensions,omitempty"`
}

// The decision and the authorities of an approval.
const (
	DecisionRejected = "rejected"
	AuthorityUser    = "user"
	AuthorityPolicy  = "policy"
)

// Approval is the answer to whether a call may run.
type Approval struct {
	Decision  string `json:"decision" bson:"decision"`
	Authority string `json:"authority" bson:"authority"`
	Reason    string `json:"reason,omitempty" bson:"reason,omitempty"`
}

// The kinds of a canonical action.
const (
	KindShellCommand      = "shell_command"
	KindShellSendInput    = "shell_send_input"
	KindScriptExec        = "script_exec"
	KindFileWrite         = "file_write"
	KindFileDelete        = "file_delete"
	KindFileMove          = "file_move"
	KindFileRead          = "file_read"
	KindFileSearch        = "file_search"
	KindFileList          = "file_list"
	KindSubagent          = "subagent"
	KindMessageRead       = "message_read"
	KindTaskStop          = "task_stop"
	KindElicitation       = "elicitation"
	KindSearch            = "search"
	KindWebFetch          = "web_fetch"
	KindGenerateMedia     = "generate_media"
	KindResourceDiscovery = "resource_discovery"
	KindMCPTool           = "mcp_tool"
	KindMulti             = "multi"
)

// Canonical says what an action does whatever its tool is called: Type
// names the one kind that is set.
type Canonical struct {
	Type              string             `json:"type" bson:"type"`
	Reason            string             `json:"reason,omitempty" bson:"reason,omitempty"`
	ShellCommand      *ShellCommand      `json:"shell_command,omitempty" bson:"shell_command,omitempty"`
	ShellSendInput    *ShellSendInput    `json:"shell_send_input,omitempty" bson:"shell_send_input,omitempty"`
	ScriptExec        *ScriptExec        `json:"script_exec,omitempty" bson:"script_exec,omitempty"`
	FileWrite         *FileWrite         `json:"file_write,omitempty" bson:"file_write,omitempty"`
	FileDelete        *FileDelete        `json:"file_delete,omitempty" bson:"file_delete,omitempty"`
	FileMove          *FileMove          `json:"file_move,omitempty" bson:"file_move,omitempty"`
	FileRead          *FileRead          `json:"file_read,omitempty" bson:"file_read,omitempty"`
	FileSearch        *FileSearch        `json:"file_search,omitempty" bson:"file_search,omitempty"`
	FileList          *FileList          `json:"file_list,omitempty" bson:"file_list,omitempty"`
	Subagent          *Subagent          `json:"subagent,omitempty" bson:"subagent,omitempty"`
	MessageRead       *MessageRead       `json:"message_read,omitempty" bson:"message_read,omitempty"`
	TaskStop          *TaskStop          `json:"task_stop,omitempty" bson:"task_stop,omitempty"`
	Elicitation       *Elicitation       `json:"elicitation,omitempty" bson:"elicitation,omitempty"`
	Search            *Search            `json:"search,omitempty" bson:"search,omitempty"`
	WebFetch          *WebFetch          `json:"web_fetch,omitempty" bson:"web_fetch,omitempty"`
	GenerateMedia     *GenerateMedia     `json:"generate_media,omitempty" bson:"generate_media,omitempty"`
	ResourceDiscovery *ResourceDiscovery `json:"resource_discovery,omitempty" bson:"resource_discovery,omitempty"`
	MCP               *MCP               `json:"mcp,omitempty" bson:"mcp,omitempty"`
	Multi             *Multi             `json:"multi,omitempty" bson:"multi,omitempty"`
}

// Multi is one call that does several things, such as a patch of many files.
type Multi struct {
	Actions []Canonical `json:"actions" bson:"actions"`
}

// ShellCommand is a command run in a shell.
type ShellCommand struct {
	Command  string `json:"command,omitempty" bson:"command,omitempty"`
	Cwd      string `json:"cwd,omitempty" bson:"cwd,omitempty"`
	ExitCode *int   `json:"exit_code,omitempty" bson:"exit_code,omitempty"`
}

// ShellSendInput is input for a command that is still running, which TaskID
// names.
type ShellSendInput struct {
	TaskID string `json:"task_id,omitempty" bson:"task_id,omitempty"`
	Input  string `json:"input,omitempty" bson:"input,omitempty"`
}

// ScriptExec is a script run in an interpreter. Its text is in the action's
// arguments.
type ScriptExec struct {
	Language string `json:"language,omitempty" bson:"language,omitempty"`
}

// The operations of a FileWrite.
const (
	WriteCreate = "create"
	WriteEdit   = "edit"
)

// FileWrite is a change to a file. Diff is unified; its "@@" headers give
// the hunks.
type FileWrite struct {
	Path         string `json:"path,omitempty" bson:"path,omitempty"`
	Operation    string `json:"operation,omitempty" bson:"operation,omitempty"`
	Diff         string `json:"diff,omitempty" bson:"diff,omitempty"`
	LinesAdded   int    `json:"lines_added,omitempty" bson:"lines_added,omitempty"`
	LinesDeleted int    `json:"lines_deleted,omitempty" bson:"lines_deleted,omitempty"`
}

// FileDelete is the removal of a file.
type FileDelete struct {
	Path string `json:"path,omitempty" bson:"path,omitempty"`
}

// FileMove is a new name for a file.
type FileMove struct {
	Source      string `json:"source,omitempty" bson:"source,omitempty"`
	Destination string `json:"destination,omitempty" bson:"destination,omitempty"`
}

// FileRead is the reading of a file; its lines count from 1.
type FileRead struct {
	Path      string `json:"path,omitempty" bson:"path,omitempty"`
	LineStart int    `json:"line_start,omitempty" bson:"line_start,omitempty"`
	LineEnd   int    `json:"line_end,omitempty" bson:"line_end,omitempty"`
}

// FileSearch is a search in the text of files.
type FileSearch struct {
	Query     string `json:"query,omitempty" bson:"query,omitempty"`
	Directory string `json:"directory,omitempty" bson:"directory,omitempty"`
}

// FileList is a search for files by name.
type FileList struct {
	Directory   string `json:"directory,omitempty" bson:"directory,omitempty"`
	GlobPattern string `json:"glob_pattern,omitempty" bson:"glob_pattern,omitempty"`
}

// Subagent is work given to another agent, whose thread TrajectoryID names.
type Subagent struct {
	TrajectoryID string `json:"trajectory_id,omitempty" bson:"trajectory_id,omitempty"`
}

// MessageRead is a look at what other agents sent; with Wait, until something
// arrives.
type MessageRead struct {
	Wait bool `json:"wait,omitempty" bson:"wait,omitempty"`
}

// TaskStop ends work that was given away.
type TaskStop struct {
	TaskID string `json:"task_id,omitempty" bson:"task_id,omitempty"`
}

// Elicitation is a question to the user.
type Elicitation struct {
	Question string   `json:"question,omitempty" bson:"question,omitempty"`
	Choices  []string `json:"choices,omitempty" bson:"choices,omitempty"`
}

// Search is a search outside the files; Source says where, such as "web".
type Search struct {
	Query  string `json:"query,omitempty" bson:"query,omitempty"`
	Source string `json:"source,omitempty" bson:"source,omitempty"`
}

// WebFetch is the reading of a web page.
type WebFetch struct {
	URL string `json:"url,omitempty" bson:"url,omitempty"`
}

// GenerateMedia is the making of a picture or the like.
type GenerateMedia struct {
	Modality string `json:"modality,omitempty" bson:"modality,omitempty"`
	Prompt   string `json:"prompt,omitempty" bson:"prompt,omitempty"`
}

// ResourceDiscovery is a search for tools the agent could use.
type ResourceDiscovery struct {
	Query string   `json:"query,omitempty" bson:"query,omitempty"`
	Types []string `json:"types,omitempty" bson:"types,omitempty"`
}

// MCP is a call of an MCP server's tool.
type MCP struct {
	ServerName string `json:"server_name" bson:"server_name"`
	ToolName   string `json:"tool_name" bson:"tool_name"`
}

// Metrics is the token usage of one model response. As ATIF requires,
// InputTokens includes the cache reads and writes.
type Metrics struct {
	InputTokens      int64  `json:"input_tokens" bson:"input_tokens"`
	OutputTokens     int64  `json:"output_tokens" bson:"output_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens,omitempty" bson:"cache_read_tokens,omitempty"`
	CacheWriteTokens int64  `json:"cache_write_tokens,omitempty" bson:"cache_write_tokens,omitempty"`
	ReasoningTokens  int64  `json:"reasoning_tokens,omitempty" bson:"reasoning_tokens,omitempty"`
	ResponseID       string `json:"response_id,omitempty" bson:"response_id,omitempty"`

	Extensions *Extensions[MetricsFacts] `json:"extensions,omitempty" bson:"extensions,omitempty"`
}

// TriggerLimit is ATIF's word for a compaction the harness started because
// the context was full ("auto" in Claude Code).
const TriggerLimit = "limit"

// Compaction is a replacement of the context by a summary.
type Compaction struct {
	Trigger      string `json:"trigger,omitempty" bson:"trigger,omitempty"`
	TokensBefore int64  `json:"tokens_before,omitempty" bson:"tokens_before,omitempty"`
	TokensAfter  int64  `json:"tokens_after,omitempty" bson:"tokens_after,omitempty"`
	Summary      string `json:"summary,omitempty" bson:"summary,omitempty"`
}

// ErrorInfo is what went wrong. Code is a word or an HTTP status.
type ErrorInfo struct {
	Code       string                  `json:"code,omitempty" bson:"code,omitempty"`
	Message    string                  `json:"message,omitempty" bson:"message,omitempty"`
	Extensions *Extensions[ErrorFacts] `json:"extensions,omitempty" bson:"extensions,omitempty"`
}
