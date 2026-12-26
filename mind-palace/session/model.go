package session

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

// HostInfo describes the machine a session ran on. IP and MAC are null when unknown.
type HostInfo struct {
	Hostname  string  `json:"hostname" bson:"hostname"`
	IP        *string `json:"ip" bson:"ip"`
	MAC       *string `json:"mac" bson:"mac"`
	Username  string  `json:"username" bson:"username"`
	UID       int     `json:"uid" bson:"uid"`
	Platform  string  `json:"platform" bson:"platform"`
	Arch      string  `json:"arch" bson:"arch"`
	OSRelease string  `json:"os_release" bson:"os_release"`
	OSType    string  `json:"os_type" bson:"os_type"`
}

// Session is the metadata of one agent session (Claude Code unless Agent says otherwise). Empty strings are not written.
type Session struct {
	SessionID      string `json:"session_id" bson:"session_id"`
	TranscriptPath string `json:"transcript_path,omitempty" bson:"transcript_path,omitempty"`
	Cwd            string `json:"cwd,omitempty" bson:"cwd,omitempty"`
	ProjectPath    string `json:"project_path,omitempty" bson:"project_path,omitempty"`
	GitOrigin      string `json:"git_origin,omitempty" bson:"git_origin,omitempty"`
	GitBranch      string `json:"git_branch,omitempty" bson:"git_branch,omitempty"`
	// Agent names the coding agent the session came from (AgentCodex, ...).
	// Empty means Claude Code, whose documents never carry the key; only
	// AgentName turns an empty value into AgentClaudeCode.
	Agent string `json:"agent,omitempty" bson:"agent,omitempty"`
	// RolloutFiles are the Codex files that the session's lines come from,
	// its subagents' among them. An empty list means none is given: a store
	// then keeps the one it has.
	RolloutFiles []RolloutFile `json:"rollout_files,omitempty" bson:"rollout_files,omitempty"`
	// ProjectSlug is the clued server's project slug of the session's
	// repository (projects.Slug of GitOrigin, github.com__owner__repo). The
	// session stores derive it from GitOrigin when it is empty and index it
	// with the account, so SessionQuery.ProjectSlugs selects a project's
	// sessions without a regex.
	ProjectSlug string    `json:"project_slug,omitempty" bson:"project_slug,omitempty"`
	AccountID   string    `json:"account_id,omitempty" bson:"account_id,omitempty"`
	Host        *HostInfo `json:"host,omitempty" bson:"host,omitempty"`
	LastSeen    time.Time `json:"last_seen" bson:"last_seen"`
	// IfMissing is no part of the record. It makes UpsertSession store the
	// session only when there is no record of it, in one step: one that is
	// there stays as it is.
	IfMissing bool `json:"if_missing,omitempty" bson:"-"`
	// KeepAccount goes with IfMissing: a store of one person's (the adapters'
	// WithRestamp) then leaves the account of a stored record too, instead of
	// stamping it with the writer's.
	KeepAccount bool `json:"-" bson:"-"`
}

// SafeID reports whether id is a single safe path element, on every system:
// not empty, not ".", local and without / and \. Session ids name files on both
// sides, so the server refuses any other, and its clients do not send one.
func SafeID(id string) bool {
	return id != "." && filepath.IsLocal(id) && filepath.Base(id) == id && !strings.ContainsAny(id, `/\`)
}

// RolloutFile is one file in which Codex keeps a thread; a thread can have
// several. The line number n of the file, from 0, has the seq FirstSeq + n.
type RolloutFile struct {
	// ThreadID is the session, or the subagent, that the lines belong to.
	ThreadID string `json:"thread_id" bson:"thread_id"`
	// Name is the file's name without its folder.
	Name     string `json:"name" bson:"name"`
	FirstSeq int    `json:"first_seq" bson:"first_seq"`
	// Head is a hash of the file's first line, which changes when Codex
	// writes the file anew.
	Head string `json:"head" bson:"head"`
}

// TranscriptLine is one line of a session transcript, keyed by session and
// sequence number. Line, Agent, AgentLine, Original and OriginalBytes are one
// unit: a write sets those present and removes those absent, so a line written
// again never keeps part of what it was.
type TranscriptLine struct {
	SessionID string    `json:"session_id" bson:"session_id"`
	Seq       int       `json:"seq" bson:"seq"`
	Line      any       `json:"line" bson:"line"`
	AccountID string    `json:"account_id,omitempty" bson:"account_id,omitempty"`
	Host      *HostInfo `json:"host,omitempty" bson:"host,omitempty"`
	// Redacted names the redaction rules that masked part of Line.
	Redacted []string `json:"redacted,omitempty" bson:"redacted,omitempty"`
	// Agent names the coding agent that wrote the line, and so its format.
	// Empty means Claude Code, as in Session.
	Agent string `json:"agent,omitempty" bson:"agent,omitempty"`
	// Cwd is the folder the session was in at this line, sent with the line
	// of an agent whose lines do not name it themselves. It is not stored.
	Cwd string `json:"cwd,omitempty" bson:"-"`
	// AgentLine is the stored form of the line's neutral record
	// (record.Record.Stored). The store that keeps the line has it computed;
	// it never travels, and no read of whole lines returns it.
	AgentLine *record.Record `json:"-" bson:"agent_line,omitempty"`
	// Original is the exact text of the line, for an agent that needs its
	// bytes back (Codex): Line does not keep the order of its keys. It is
	// masked in place, and only Store.OriginalLines returns it.
	Original string `json:"original,omitempty" bson:"original,omitempty"`
	// OriginalBytes is the length of Original before it was first masked,
	// 0 when masking did not change it.
	OriginalBytes int `json:"original_bytes,omitempty" bson:"original_bytes,omitempty"`
}

// SubagentLine is one line of a subagent transcript. Its fields are
// TranscriptLine's, and the unit of its line is the same. SubagentID is the
// name of the file it is from without the extension, for an agent that a
// workflow of Claude Code started WorkflowAgentID, and for Codex the thread.
type SubagentLine struct {
	SessionID  string    `json:"session_id" bson:"session_id"`
	SubagentID string    `json:"subagent_id" bson:"subagent_id"`
	Seq        int       `json:"seq" bson:"seq"`
	Line       any       `json:"line" bson:"line"`
	AccountID  string    `json:"account_id,omitempty" bson:"account_id,omitempty"`
	Host       *HostInfo `json:"host,omitempty" bson:"host,omitempty"`
	// Redacted names the redaction rules that masked part of Line.
	Redacted      []string       `json:"redacted,omitempty" bson:"redacted,omitempty"`
	Agent         string         `json:"agent,omitempty" bson:"agent,omitempty"`
	Cwd           string         `json:"cwd,omitempty" bson:"-"`
	AgentLine     *record.Record `json:"-" bson:"agent_line,omitempty"`
	Original      string         `json:"original,omitempty" bson:"original,omitempty"`
	OriginalBytes int            `json:"original_bytes,omitempty" bson:"original_bytes,omitempty"`
}

// Blob is a stored side file of a session. BlobType is subagent-meta,
// tool-result or file-history; Encoding is utf8 or base64.
type Blob struct {
	SessionID string `json:"session_id" bson:"session_id"`
	BlobType  string `json:"blob_type" bson:"blob_type"`
	Name      string `json:"name" bson:"name"`
	Content   string `json:"content" bson:"content"`
	Encoding  string `json:"encoding" bson:"encoding"`
	AccountID string `json:"account_id,omitempty" bson:"account_id,omitempty"`
	// Redacted names the redaction rules that masked part of Content.
	Redacted []string `json:"redacted,omitempty" bson:"redacted,omitempty"`
}

// OtelEvent is one OpenTelemetry log event Claude Code exported about a
// session (CLAUDE_CODE_ENABLE_TELEMETRY with an OTLP logs exporter): Name
// is its event.name (api_request, api_error, tool_result), Sequence its
// event.sequence and Timestamp its event.timestamp (the record's time when
// absent). Attributes holds the event's attributes the ingest keeps (see
// session/otlp), never the prompt or tool input text. An event is stored
// once per account, session, name, sequence and timestamp, so an exporter's
// retry stores nothing new.
type OtelEvent struct {
	AccountID  string    `json:"account_id,omitempty" bson:"account_id,omitempty"`
	SessionID  string    `json:"session_id" bson:"session_id"`
	PromptID   string    `json:"prompt_id,omitempty" bson:"prompt_id,omitempty"`
	Name       string    `json:"name" bson:"name"`
	Sequence   int64     `json:"sequence" bson:"sequence"`
	Timestamp  time.Time `json:"timestamp" bson:"timestamp"`
	Attributes Doc       `json:"attributes" bson:"attributes"`
	// Redacted names the redaction rules that masked part of Attributes.
	Redacted []string `json:"redacted,omitempty" bson:"redacted,omitempty"`
}

// SyntheticModel is the model Claude Code writes on the lines it makes up
// itself (a local notice, not an answer); it names no model.
const SyntheticModel = "<synthetic>"

// LineModel is the model an assistant transcript line names
// (line.message.model), "" for any other line or a synthetic one. The
// document is a stored line ({"line": …}) or the line itself.
func LineModel(d Doc) string {
	line := d.Line()
	if line == nil {
		line = d
	}
	if t, _ := line.String("type"); t != "assistant" {
		return ""
	}
	model, _ := line.Map("message").String("model")
	if model == SyntheticModel {
		return ""
	}
	return model
}

// ProjectSlugOf is the project_slug the session stores write for s: its
// ProjectSlug when set, else projects.Slug of its GitOrigin ("" without
// one), the slug the clued server files that repository's plans and
// stories under.
func ProjectSlugOf(s Session) string {
	if s.ProjectSlug != "" {
		return s.ProjectSlug
	}
	if s.GitOrigin == "" {
		return ""
	}
	return projects.Slug(s.GitOrigin)
}

// The agents a session can come from.
const (
	AgentClaudeCode = "claude-code"
	AgentCodex      = "codex"
)

// Agents lists the agent names a session may carry.
var Agents = []string{AgentClaudeCode, AgentCodex}

// AgentName is the session's agent, AgentClaudeCode when none is recorded.
func (s Session) AgentName() string {
	if s.Agent == "" {
		return AgentClaudeCode
	}
	return s.Agent
}

// RecordedAgent is the Session.Agent a session of the named agent (an
// adapter's agent name, the clued_agent of its hook events) is stored
// with: "" for Claude Code, whose documents never carry the key, and for a
// name that is not in Agents; the name itself otherwise.
func RecordedAgent(name string) string {
	if name == AgentClaudeCode || !slices.Contains(Agents, name) {
		return ""
	}
	return name
}

// AgentProjectPath is the project_path of a session of an agent that keeps
// no transcript under Claude Code's projects directory (Codex): its cwd in
// the projects directory naming, read back as a path, which is the
// project_path a Claude Code session in the same directory is stored with
// (backfill decodes the directory name), so a repository's sessions of
// both agents group together. "" for an empty cwd.
func AgentProjectPath(cwd string) string {
	if cwd == "" {
		return ""
	}
	return DecodeProjectPath(EncodeProjectPath(filepath.ToSlash(cwd)))
}

// Capabilities is what a clued server's session API advertises at
// GET /api/v1/session/capabilities. A server that predates the route answers
// 404; clients treat that as "no agent support".
type Capabilities struct {
	// Agent is true when the server stores the session's agent and filters
	// find sessions by it.
	Agent bool `json:"agent"`
	// AgentEvents is the version of the agent_event rows the server serves:
	// 1 means /file-events answers []FileRow and /bash-events []CommandRow.
	// Zero (absent) is a server from before them.
	AgentEvents int `json:"agentEvents"`
	// TranscriptLines is the version of the transcript lines the server
	// keeps: 1 means it stores a line's agent and original text, computes its
	// record and serves the text (OriginalLines). Zero (absent) is a server
	// that would read another agent's lines as Claude Code's.
	TranscriptLines int `json:"transcriptLines"`
	// Version is the server's release version ("" when it was not stamped).
	Version string `json:"version"`
}

// AgentEventsVersion is the AgentEvents value this build serves and needs.
const AgentEventsVersion = 1

// TranscriptLinesVersion is the TranscriptLines value this build serves and
// needs.
const TranscriptLinesVersion = 1

// FileRow is one file touch of a hook event, read from its agent_event and
// its v2 enrichments: a tool.pre read or list, or a tool.post write, edit,
// delete or move, measured or not. Agent is agent_event.agent, Kind its kind
// ("tool.pre" or "tool.post"), Tool the tool's name, CallID the tool call's
// id and AgentID and AgentType the subagent that made the call (empty on the
// main thread). Op is the neutral file operation (read, list, write, edit,
// delete, move) and From the source path of a move. LinesAdded, LinesRemoved
// and Span come from enrichments.edit-diff-stats-v2's entry for Path (zero
// and empty on a tool.pre row and until that entry is written; Span is
// Claude Code's only today, as Codex patch hunks carry no line numbers),
// Language and ArtifactType from
// enrichments.file-tracker-v2's.
type FileRow struct {
	SessionID    string    `json:"session_id"`
	AgentID      string    `json:"agent_id,omitempty"`
	AgentType    string    `json:"agent_type,omitempty"`
	Agent        string    `json:"agent"`
	Kind         string    `json:"kind"`
	Tool         string    `json:"tool"`
	CallID       string    `json:"call_id,omitempty"`
	Path         string    `json:"path"`
	Op           string    `json:"op"`
	From         string    `json:"from,omitempty"`
	LinesAdded   int       `json:"lines_added"`
	LinesRemoved int       `json:"lines_removed"`
	Span         string    `json:"span,omitempty"`
	Language     string    `json:"language,omitempty"`
	ArtifactType string    `json:"artifact_type,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// CommandRow is one shell command of a hook event: agent_event.tool.command
// of an event whose agent_event.tool.kind is "shell".
type CommandRow struct {
	SessionID string    `json:"session_id"`
	Agent     string    `json:"agent"`
	CallID    string    `json:"call_id,omitempty"`
	Command   string    `json:"command"`
	CreatedAt time.Time `json:"created_at"`
}
