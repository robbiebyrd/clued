package record

// Namespace is the ATIF extension that holds clued's own facts. MongoDB
// cannot query below a key with dots, so nothing queried goes there.
const Namespace = "com.robbiebyrd.clued"

// Extensions is an ATIF extensions object with clued's namespace in it.
type Extensions[T any] struct {
	Clued T `json:"com.robbiebyrd.clued" bson:"com.robbiebyrd.clued"`
}

// Extend puts facts in an extensions object.
func Extend[T any](facts T) *Extensions[T] { return &Extensions[T]{Clued: facts} }

// Facts are the facts of an extensions object, zero when there is none.
func (e *Extensions[T]) Facts() T {
	if e == nil {
		var none T
		return none
	}
	return e.Clued
}

// SessionFacts are the facts of a Session.
type SessionFacts struct {
	// TitleKind is "custom" or "ai".
	TitleKind      string         `json:"title_kind,omitempty" bson:"title_kind,omitempty"`
	Slug           string         `json:"slug,omitempty" bson:"slug,omitempty"`
	PermissionMode string         `json:"permission_mode,omitempty" bson:"permission_mode,omitempty"`
	PRLink         string         `json:"pr_link,omitempty" bson:"pr_link,omitempty"`
	Worktree       map[string]any `json:"worktree,omitempty" bson:"worktree,omitempty"`
}

// StepFacts are the facts of a Step.
type StepFacts struct {
	Injected *Injected `json:"injected,omitempty" bson:"injected,omitempty"`
	// StringContent marks a text that was a plain string, not blocks: a
	// prompt, or the content of a system record. error-flag skips it.
	StringContent bool `json:"string_content,omitempty" bson:"string_content,omitempty"`
	// Author names the agent a message between agents is from. For Codex it
	// is the task_name in the output of the call that spawned the agent:
	// nothing else joins what a subagent returned to that call.
	Author string `json:"author,omitempty" bson:"author,omitempty"`
	// MediaNotes are the places in Content, in their order, of the texts the
	// harness put where a picture or sound of the user could not be used.
	MediaNotes []int `json:"media_notes,omitempty" bson:"media_notes,omitempty"`
}

// Injected marks what the harness wrote into the conversation: the role it
// was written with and, for Codex, the kinds of its parts.
type Injected struct {
	Role  string   `json:"role,omitempty" bson:"role,omitempty"`
	Kinds []string `json:"kinds,omitempty" bson:"kinds,omitempty"`
}

// InjectedAgentMessage is the kind of a message between agents, such as what
// a subagent answered. The user did not write it, but neither did the
// harness.
const InjectedAgentMessage = "agent_message"

// MetricsFacts are the facts of Metrics.
type MetricsFacts struct {
	CacheWrite1hTokens int64 `json:"cache_write_1h_tokens,omitempty" bson:"cache_write_1h_tokens,omitempty"`
}

// ErrorFacts are the facts of a step's ErrorInfo.
type ErrorFacts struct {
	Retry int `json:"retry,omitempty" bson:"retry,omitempty"`
}

// The kinds of a structured result.
const (
	ResultEdit  = "edit"
	ResultWrite = "write"
	ResultBash  = "bash"
	ResultRead  = "read"
	ResultTask  = "task"
	ResultText  = "text"
	ResultOther = "other"
)

// StatusRunning is the status of a command or script that had not ended when
// its result was written. Such a result is no outcome, neither a success nor
// a failure: how a command ended is in a later update of the same action, or
// in the result of the input that was sent to it. The later line does not
// clear this status, so an exit code on any line of the action overrules it.
const StatusRunning = "running"

// ActionFacts are the facts of a result. Only results have them: ATIF
// replaces a whole namespace, so a call's would be lost to its result's.
type ActionFacts struct {
	// Injected marks a result readers do not show, as it does a step.
	Injected *Injected `json:"injected,omitempty" bson:"injected,omitempty"`
	// ByUser marks a command the user typed, which is no call of the model's.
	ByUser bool `json:"by_user,omitempty" bson:"by_user,omitempty"`
	// ResultKind is set on a result with structure, which the fields after
	// it describe.
	ResultKind string `json:"result_kind,omitempty" bson:"result_kind,omitempty"`
	// Stdout and Text are the command's output and the text of the result;
	// nil when the same as the action's OutputText.
	Stdout      *string `json:"stdout,omitempty" bson:"stdout,omitempty"`
	Text        *string `json:"text,omitempty" bson:"text,omitempty"`
	Stderr      string  `json:"stderr,omitempty" bson:"stderr,omitempty"`
	Interrupted bool    `json:"interrupted,omitempty" bson:"interrupted,omitempty"`
	Description string  `json:"description,omitempty" bson:"description,omitempty"`
	// Status is the agent's own word, or StatusRunning.
	Status string `json:"status,omitempty" bson:"status,omitempty"`
	// NumLines is how many lines were read, set only when the range of the
	// FileRead does not say it.
	NumLines   int      `json:"num_lines,omitempty" bson:"num_lines,omitempty"`
	TotalLines int      `json:"total_lines,omitempty" bson:"total_lines,omitempty"`
	Keys       []string `json:"keys,omitempty" bson:"keys,omitempty"`
}

// LineFacts are the facts of a line that is no session, step or action.
type LineFacts struct {
	// TurnDurationMs is set, perhaps to 0, on a line that ends a turn.
	TurnDurationMs  *int64 `json:"turn_duration_ms,omitempty" bson:"turn_duration_ms,omitempty"`
	HookCount       int    `json:"hook_count,omitempty" bson:"hook_count,omitempty"`
	HookError       bool   `json:"hook_error,omitempty" bson:"hook_error,omitempty"`
	RolledBackTurns int    `json:"rolled_back_turns,omitempty" bson:"rolled_back_turns,omitempty"`
	// Text is the readable text of a line whose message has none, or that
	// has no message.
	Text string `json:"text,omitempty" bson:"text,omitempty"`
}
