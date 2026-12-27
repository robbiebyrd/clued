package session

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// The query structs travel over the session transport as JSON with the
// camel-case keys below. Go's decoder matches keys case-insensitively, so a
// server or client from before the keys were named, which used the Go field
// names ("ProjectPathRe", "SessionID"), still interoperates. AccountID is
// never sent: the server stamps the principal's account on every query.

// SessionQuery selects sessions. The regexes are case-insensitive; QueryRe
// matches project_path or cwd. Limit is capped at 500.
type SessionQuery struct {
	AccountID     string `json:"-"`
	ProjectPathRe string `json:"projectPathRe"`
	GitOriginRe   string `json:"gitOriginRe"`
	QueryRe       string `json:"queryRe"`
	// TitleRe keeps only sessions whose title matches (case-insensitive).
	TitleRe string `json:"titleRe,omitempty"`
	// ProjectSlugs keeps only sessions whose project_slug is one of these
	// (exact match); empty means no filter.
	ProjectSlugs []string `json:"projectSlugs,omitempty"`
	// LiveStates keeps only sessions whose live_state is one of these
	// (working, waiting, ended); empty means no filter.
	LiveStates []string `json:"liveStates,omitempty"`
	// Agents keeps only sessions from one of these agents (AgentCodex, ...);
	// AgentClaudeCode also matches sessions with no agent recorded. Empty
	// means no filter.
	Agents []string `json:"agents,omitempty"`
	// LastSeenFrom and LastSeenBefore bound last_seen (inclusive from,
	// exclusive before); a zero time is no bound. The query service turns a
	// hotness (hot, warm, cool, cold) into these.
	LastSeenFrom   time.Time `json:"lastSeenFrom,omitempty"`
	LastSeenBefore time.Time `json:"lastSeenBefore,omitempty"`
	Limit          int       `json:"limit"`
}

// LineQuery selects transcript lines. An empty AccountID means no account filter.
type LineQuery struct {
	AccountID  string `json:"-"`
	SessionID  string `json:"sessionId"`
	Offset     int    `json:"offset"`
	Limit      int    `json:"limit"`
	Descending bool   `json:"descending"`
}

// The lists FullSession joins to a session, by the key each has in it.
const (
	ListTranscript = "transcript_lines"
	ListSubagents  = "subagent_lines"
	ListBlobs      = "blobs"
	ListHookEvents = "hook_events"
)

// FullLists are the lists of a full session.
var FullLists = []string{ListTranscript, ListSubagents, ListBlobs, ListHookEvents}

// JoinedLine makes a line of TranscriptLines or SubagentLines what it is in a
// list of FullSession: without the fields that the session has.
func JoinedLine(l Doc) Doc {
	for _, k := range []string{"session_id", "account_id", "host"} {
		delete(l, k)
	}
	return l
}

// HookEventQuery selects a part of the hook events of a session: those that
// come after the page whose Next is After (from the first one when it is
// empty), without the first Offset of them. A reader that has no Next, only a
// position, uses Offset, and what comes in before that position moves it. Limit
// is capped at MaxHookEvents; 0 or less means the cap.
type HookEventQuery struct {
	AccountID string `json:"-"`
	SessionID string `json:"sessionId"`
	After     string `json:"after,omitempty"`
	Offset    int    `json:"offset,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

// MaxHookEvents and MaxHookEventBytes end one page of HookEvents: the events
// it holds and their size together, as the store has them.
const (
	MaxHookEvents     = 500
	MaxHookEventBytes = 4 << 20
)

// Events is the most events a page for q holds.
func (q HookEventQuery) Events() int {
	if q.Limit <= 0 {
		return MaxHookEvents
	}
	return min(q.Limit, MaxHookEvents)
}

// HookEventPage is an answer of HookEvents. Next is the After of the page that
// follows, and empty when there is none.
type HookEventPage struct {
	Events []Doc  `json:"events"`
	Next   string `json:"next,omitempty"`
}

// ErrBadAfter is what HookEvents returns for an After that is no page's Next.
var ErrBadAfter = errors.New("after is not the next of a page of hook events")

// OriginalQuery selects the original text of the lines of a session's
// transcript or, with a SubagentID, of one subagent's, whose seq is FromSeq
// or above. An empty AccountID matches only lines stored without an account or
// with an empty one, never every account's.
// Limit is capped at MaxOriginalLines; 0 or less means the cap.
type OriginalQuery struct {
	AccountID  string `json:"-"`
	SessionID  string `json:"sessionId"`
	SubagentID string `json:"subagentId,omitempty"`
	FromSeq    int    `json:"fromSeq"`
	Limit      int    `json:"limit"`
}

// MaxOriginalLines and MaxOriginalBytes end one answer of OriginalLines: the
// lines it names and the bytes of their texts together.
const (
	MaxOriginalLines = 500
	MaxOriginalBytes = 4 << 20
)

// MaxPartDocs and MaxPartBytes end one part of EachPart: the documents it holds
// and about how many bytes they have together. A longer document stands alone.
const (
	MaxPartDocs  = 500
	MaxPartBytes = 4 << 20
)

// Parts collects documents into the parts that EachPart gives.
type Parts struct {
	fn       func(at int, docs []Doc) error
	at, size int
	docs     []Doc
}

// NewParts gives its parts to fn, the first one at place 0.
func NewParts(fn func(at int, docs []Doc) error) *Parts { return &Parts{fn: fn} }

// Add takes the next document, which has about size bytes.
func (p *Parts) Add(d Doc, size int) error {
	if len(p.docs) == MaxPartDocs || len(p.docs) > 0 && p.size+size > MaxPartBytes {
		if err := p.Flush(); err != nil {
			return err
		}
	}
	p.docs, p.size = append(p.docs, d), p.size+size
	return nil
}

// Flush gives the documents that are left.
func (p *Parts) Flush() error {
	if len(p.docs) == 0 {
		return nil
	}
	docs, at := p.docs, p.at
	p.docs, p.size, p.at = nil, 0, at+len(docs)
	return p.fn(at, docs)
}

// Lines is the most lines an answer to q names.
func (q OriginalQuery) Lines() int {
	if q.Limit <= 0 {
		return MaxOriginalLines
	}
	return min(q.Limit, MaxOriginalLines)
}

// OriginalLine is the original text of one line, "" when the line has none
// or the store holds one that is not its own (see TranscriptLine.Original).
type OriginalLine struct {
	Seq           int    `json:"seq" bson:"seq"`
	Original      string `json:"original" bson:"original"`
	OriginalBytes int    `json:"original_bytes,omitempty" bson:"original_bytes"`
}

// CommandQuery selects the shell tool events (agent_event.tool.kind
// "shell", whichever the agent) whose agent_event.tool.command matches
// PatternRe, case-insensitively, newest first. An empty PatternRe matches
// every command.
type CommandQuery struct {
	AccountID  string   `json:"-"`
	PatternRe  string   `json:"patternRe"`
	SessionIDs []string `json:"sessionIds"`
	Limit      int      `json:"limit"`
}

// MemoryQuery selects MemorySaved events (native memory records, digests
// and the claude-remember records ingested before native memory), newest
// first. PatternRe is a case-insensitive regex over memory.text; empty
// Kinds, SessionIDs, Projects and IDs mean no filter. Projects keeps the
// records whose memory.project is one of them, IDs those whose memory.id
// is; Since (inclusive) and Until (exclusive) bound created_at, a zero time
// being no bound. Records with memory.private true are left out unless
// IncludePrivate is set.
type MemoryQuery struct {
	AccountID      string    `json:"-"`
	PatternRe      string    `json:"patternRe"`
	Kinds          []string  `json:"kinds"`
	SessionIDs     []string  `json:"sessionIds"`
	Projects       []string  `json:"projects,omitempty"`
	Since          time.Time `json:"since,omitzero"`
	Until          time.Time `json:"until,omitzero"`
	IDs            []string  `json:"ids,omitempty"`
	IncludePrivate bool      `json:"includePrivate,omitempty"`
	Limit          int       `json:"limit"`
}

// MemoryDelete selects the account's MemorySaved events to delete: those
// whose memory.id is one of IDs or whose memory.hash is one of Hashes. Both
// empty deletes nothing.
type MemoryDelete struct {
	AccountID string   `json:"-"`
	IDs       []string `json:"ids,omitempty"`
	Hashes    []string `json:"hashes,omitempty"`
}

// Empty reports whether the delete selects nothing.
func (d MemoryDelete) Empty() bool { return len(d.IDs) == 0 && len(d.Hashes) == 0 }

// FileQuery selects file touches, newest first: one FileRow per file of a
// hook event's agent_event.tool.files, for the tool.pre events that read or
// list it and the tool.post events that wrote, edited, deleted or moved it,
// whether or not they were measured (a row's lines and span come from the
// path's entry in enrichments.edit-diff-stats-v2 and are zero and empty
// until it has one). PathRe is a case-insensitive regex over the path; empty matches
// every file. Empty SessionIDs means no session filter.
type FileQuery struct {
	AccountID  string   `json:"-"`
	PathRe     string   `json:"pathRe"`
	SessionIDs []string `json:"sessionIds"`
	Limit      int      `json:"limit"`
}

// ErrorQuery selects the transcript lines the error-flag enricher marked as
// errors (enrichments.error-flag.is_error), newest first. Types keeps only
// those error types (hook_error, tool_failure, error_text); empty Types and
// SessionIDs mean no filter.
type ErrorQuery struct {
	AccountID  string   `json:"-"`
	Types      []string `json:"types"`
	SessionIDs []string `json:"sessionIds"`
	Limit      int      `json:"limit"`
}

// TextQuery searches the indexed text of transcript lines (the search-text
// enricher's enrichments.search-text) for the words of Query, best match
// first. A line matches when it holds any of the words; lines holding more
// of them, more often, rank higher. Words are matched case-insensitively;
// a word starting with "-" excludes the lines holding it and a "quoted
// phrase" must appear as written. Empty SessionIDs means no filter.
type TextQuery struct {
	AccountID  string   `json:"-"`
	Query      string   `json:"query"`
	SessionIDs []string `json:"sessionIds"`
	Limit      int      `json:"limit"`
}

// MaxVectorHits caps VectorQuery.Limit.
const MaxVectorHits = 100

// VectorQuery ranks the account's transcript lines that carry an
// embedding of Model (enrichments.embedding, of len(Vector) numbers) by
// cosine similarity to Vector, best first. Empty SessionIDs means no
// session filter and a zero Since no lower bound on created_at. Limit is
// capped at MaxVectorHits; 0 or less means the cap.
type VectorQuery struct {
	AccountID  string    `json:"-"`
	Model      string    `json:"model"`
	Vector     []float32 `json:"vector"`
	SessionIDs []string  `json:"sessionIds"`
	Since      time.Time `json:"since"`
	Limit      int       `json:"limit"`
}

// ForgetQuery selects the account's sessions to delete with everything
// captured for them (hook events, transcript and subagent lines, blobs,
// OpenTelemetry events). The criteria are ANDed over the session records:
// SessionIDs, a regular expression over the project path, and Before
// (sessions last seen before it). With SessionIDs alone, documents of those
// ids are deleted even when their session record is gone. A query with no
// criterion deletes nothing.
//
// Limit, when above zero and ProjectPathRe or Before is given, bounds one
// call: it deletes at most Limit sessions, the oldest last_seen first, and
// Forgotten.More reports that more match. With SessionIDs alone it is
// ignored. Orphans, with Before and without ProjectPathRe, also deletes the
// captures whose session record is gone (of the SessionIDs when given):
// documents with a session id and the account's stamp, created before
// Before (timestamp for OpenTelemetry events), whose session id has no
// session record in the account. Documents without a session id (a daily
// digest, an account-level memory) are never orphans. Limit bounds the
// orphan session ids each collection contributes to one call. Without
// Before, Orphans is ignored and does not make a query non-empty.
type ForgetQuery struct {
	AccountID     string    `json:"-"`
	SessionIDs    []string  `json:"sessionIds"`
	ProjectPathRe string    `json:"projectPathRe"`
	Before        time.Time `json:"before"`
	Limit         int       `json:"limit,omitempty"`
	Orphans       bool      `json:"orphans,omitempty"`
}

// Empty reports whether the query has no criterion.
func (q ForgetQuery) Empty() bool {
	return len(q.SessionIDs) == 0 && q.ProjectPathRe == "" && q.Before.IsZero()
}

// Forgotten is what DeleteSessions deleted: the session ids (sorted,
// orphaned ones included) and the number of documents across every
// collection. More reports that a Limit cut the call short: calling again
// with the same query deletes the next batch.
type Forgotten struct {
	Sessions  []string `json:"sessions"`
	Documents int64    `json:"documents"`
	More      bool     `json:"more,omitempty"`
}

// LimitQuery selects LimitsSampled events (the context-window and
// usage-limit samples from Claude Code's status line and Codex's session
// files), newest first. Empty SessionIDs mean every session; a zero Since
// means no lower bound on created_at.
type LimitQuery struct {
	AccountID  string    `json:"-"`
	SessionIDs []string  `json:"sessionIds"`
	Since      time.Time `json:"since"`
	Limit      int       `json:"limit"`
}

// ActivityQuery selects the transcript lines the activity-kind enricher has
// labelled (enrichments.activity-kind), newest first. Kinds keeps only
// those activity kinds (user, response, thinking, bash, commit, edit, read,
// task, tool, result, other); empty Kinds and SessionIDs mean no filter and
// a zero Since no lower bound on created_at.
type ActivityQuery struct {
	AccountID  string    `json:"-"`
	SessionIDs []string  `json:"sessionIds"`
	Kinds      []string  `json:"kinds"`
	Since      time.Time `json:"since"`
	Limit      int       `json:"limit"`
}

// OtelQuery selects stored OpenTelemetry events, newest first (timestamp,
// then sequence, descending). Empty SessionIDs and Names mean no filter, an
// empty PromptID every prompt, and a zero Since no lower bound on timestamp.
type OtelQuery struct {
	AccountID  string    `json:"-"`
	SessionIDs []string  `json:"sessionIds"`
	PromptID   string    `json:"promptId"`
	Names      []string  `json:"names"`
	Since      time.Time `json:"since"`
	Limit      int       `json:"limit"`
}

// LimitsEventName is the hook_event_name of a status-line sample (`mind-palace
// hook status`): the context window's fill, the subscription's usage
// windows, the model and the cost of the session at that moment, under
// "context_window", "rate_limits", "model", "version" and "cost".
const LimitsEventName = "LimitsSampled"

// ModelChangedEventName is the hook_event_name of the event recorded when
// the model serving a session changes (the first model seen included):
// "from" (the previous model, "" at first), "to", "seq" (the transcript
// line that named it, absent when a LimitsSampled sample did), "source"
// ("transcript" or "limits") and "at".
const ModelChangedEventName = "ModelChanged"

// StateChangedEventName is the hook_event_name of the event recorded when
// a session's live state changes: "from" (the previous state, "" at
// first), "to" (working, waiting or ended), "reason" (the hook event that
// set it, such as "Stop" or "PreToolUse:AskUserQuestion") and "at".
const StateChangedEventName = "SessionStateChanged"

// MemoryEventName is the hook_event_name of an ingested memory record. Such
// an event carries the record under "memory" with a "hash" that identifies
// its text; a store keeps one event per account and hash.
const MemoryEventName = "MemorySaved"

// CluedRecordNames are the hook_event_names of records clued writes itself
// (not an agent's hook events); their agent_event is agent "clued", kind
// "other". The last is collect/snapshot.EventName (a test keeps them equal).
var CluedRecordNames = []string{LimitsEventName, ModelChangedEventName, StateChangedEventName, MemoryEventName, "ContextCollected"}

// HookContentFields are the hook-event fields that carry what was said or
// done in a session (the prompt, a tool's response, a notification's
// message, the last assistant message, compaction instructions). Metadata-only
// capture never stores them and PurgeContent removes them; tool_input is
// content as well, except its file_path, which is kept (file history works
// on metadata alone). The event name, tool name, ids, cwd and timestamps
// are metadata and stay.
var HookContentFields = []string{"prompt", "tool_response", "message", "last_assistant_message", "custom_instructions"}

// SessionContentFields are the session-record fields that carry content:
// the title (the one Claude Code generated from the conversation, or the
// user's own) and its kind, and the links, which prompts and commands named.
// Metadata-only capture does not set them and
// PurgeContent removes them; the other session metadata stays.
var SessionContentFields = []string{"title", "title_kind", LinksField, UserLinksField}

// LinksField and UserLinksField are the session fields with the tickets, pull
// requests and documents a session is linked to: what clued detected and what
// the user said (package session/links). Each is an object of links by key, a
// link an object of texts.
const (
	LinksField     = "links"
	UserLinksField = "user_links"
)

// EachMetaPath calls set with each value that SetSessionMeta writes and the
// path it goes to. A field replaces the stored one, but the links are merged
// into the stored ones, attribute by attribute: hooks of one session run at
// the same time, and each knows only the links that it found.
func EachMetaPath(fields Doc, set func(path []string, value any)) {
	for field, value := range fields {
		entries := asDoc(value)
		if field != LinksField && field != UserLinksField || entries == nil {
			set([]string{field}, value)
			continue
		}
		for key, entry := range entries {
			for name, v := range asDoc(entry) {
				set([]string{field, key, name}, v)
			}
		}
	}
}

// HookContentEnrichments are the hook-event enrichments that copy content
// (privacy-redact-memory holds a memory record's text, redacted); they go
// with the content.
var HookContentEnrichments = []string{"privacy-redact-memory"}

// WithoutContent returns a copy of the hook event without its content:
// HookContentFields removed, agent_event.tool.command (a shell call's
// command) removed, tool_input reduced to its file_path (removed when it has
// none), a MemorySaved record's memory.text emptied (its hash, kind and ids
// stay) and HookContentEnrichments dropped. ev itself is not changed;
// changed reports whether anything was removed.
func WithoutContent(ev Doc) (out Doc, changed bool) {
	out = make(Doc, len(ev))
	for k, v := range ev {
		out[k] = v
	}
	for _, k := range HookContentFields {
		if _, ok := out[k]; ok {
			delete(out, k)
			changed = true
		}
	}
	if in, ok := out["tool_input"]; ok {
		m := asDoc(in)
		fp, hasPath := m["file_path"]
		switch {
		case hasPath && len(m) == 1:
		case hasPath:
			out["tool_input"] = Doc{"file_path": fp}
			changed = true
		default:
			delete(out, "tool_input")
			changed = true
		}
	}
	if ae := asDoc(out["agent_event"]); ae != nil {
		if tool := asDoc(ae["tool"]); tool != nil {
			if _, ok := tool["command"]; ok {
				ae2 := make(Doc, len(ae))
				for k, v := range ae {
					ae2[k] = v
				}
				tool2 := make(Doc, len(tool))
				for k, v := range tool {
					tool2[k] = v
				}
				delete(tool2, "command")
				ae2["tool"] = tool2
				out["agent_event"] = ae2
				changed = true
			}
		}
	}
	if mem := asDoc(out["memory"]); mem != nil {
		if text, ok := mem["text"]; ok && text != "" {
			copied := make(Doc, len(mem))
			for k, v := range mem {
				copied[k] = v
			}
			copied["text"] = ""
			out["memory"] = copied
			changed = true
		}
	}
	if enr := asDoc(out["enrichments"]); enr != nil {
		copied := make(Doc, len(enr))
		for k, v := range enr {
			copied[k] = v
		}
		for _, k := range HookContentEnrichments {
			if _, ok := copied[k]; ok {
				delete(copied, k)
				changed = true
			}
		}
		if len(copied) != len(enr) {
			out["enrichments"] = copied
		}
	}
	return out, changed
}

// ContentPurged is what PurgeContent removed: the transcript lines,
// subagent lines and blobs it deleted, the hook events it stripped of their
// content and the session records it removed a title from.
type ContentPurged struct {
	Deleted  int64 `json:"deleted"`
	Stripped int64 `json:"stripped"`
	Sessions int64 `json:"sessions"`
}

// ErrNotFound is returned when a session does not exist.
var ErrNotFound = errors.New("session not found")

// MaxDocument is the size, in bytes, of the largest document that MongoDB
// stores and of the largest request that a clued server takes. The content of a
// document is always smaller: no store shortens it, and a request writes it with
// at least as many bytes.
const MaxDocument = 16 << 20

// ErrTooLarge is returned (possibly wrapped) when a store refuses a document
// because its content exceeds the store's size limit, as a remote store does
// for a 413, or because no document of the store can have that content for
// another reason: it is nested too deep, or has a key the store does not take.
// Callers record such a refusal instead of retrying it.
var ErrTooLarge = errors.New("content too large")

// LinesTooLarge is what a write of lines returns when some of them are too
// large to store (ErrTooLarge, with all that it stands for), also without
// their original text and record: Seqs names them, and every other line of the
// write is stored. errors.Is recognises it as ErrTooLarge. The caller counts
// such a line and goes on, since sending it again would give the same answer. A line left out as another account's is
// not named, and a store judges the size before it looks who has the session:
// what is named must be the same whoever that is.
type LinesTooLarge struct{ Seqs []int }

func (e LinesTooLarge) Error() string {
	return fmt.Sprintf("%v: %d transcript lines, by number: %v", ErrTooLarge, len(e.Seqs), e.Seqs)
}

// Is makes errors.Is(err, ErrTooLarge) true.
func (e LinesTooLarge) Is(target error) bool { return target == ErrTooLarge }

// ErrOriginalsNotStored is what a remote store's writes of lines return when
// the server did not say that it got the original text of each line sent with
// one. A server from before them never says so, and would also take the lines
// of another agent for Claude Code's, so the error stands for such lines
// without an original too. The lines are to be sent again later.
var ErrOriginalsNotStored = errors.New("the server did not confirm the original text of every line")

// ErrNoAccount is returned by DeleteAccount, DeleteSessions and
// DeleteMemory for an empty account id.
var ErrNoAccount = errors.New("account id is required")

// ErrUnsupported is returned by a store that cannot perform an operation at
// all, as the remote adapter does for the enrichment methods (enrichment
// runs on the server). Callers must not wire such a store to enrich.Loop.
var ErrUnsupported = errors.New("operation not supported by this store")

// ErrAgentEventsUnsupported is what FileEvents and BashEvents return (by
// errors.Is) from a store that cannot answer typed agent-event rows, as the
// remote adapter does against a server without the agentEvents capability.
// Callers for which those rows are one part among others (the session
// context's top commands, prime's SESSION and peers, the peer guard) leave
// that part out on it; file_history and search_commands report it.
var ErrAgentEventsUnsupported = errors.New("the server has no agent events")

// ErrLinksUnsupported is what SetSessionMeta returns (by errors.Is) for links
// from a store that does not know them, as the remote adapter does against a
// server from before them.
var ErrLinksUnsupported = errors.New("the server does not store session links")

// HookEventFillField is the one hook event field HookEventsWithout and
// SetHookEventFieldIfAbsent accept: the neutral projection of the event.
const HookEventFillField = "agent_event"

// CheckHookEventFillField returns the error those operations give for any
// field but HookEventFillField.
func CheckHookEventFillField(field string) error {
	if field != HookEventFillField {
		return fmt.Errorf("session: hook event field %q is not supported (only %q)", field, HookEventFillField)
	}
	return nil
}

// SessionRef names one session of one account.
type SessionRef struct {
	AccountID string `json:"account_id"`
	SessionID string `json:"session_id"`
}

// Lookup is the read access an enricher gets to the store.
type Lookup interface {
	// HookEventIDsByToolUse returns the ids of the account's events whose
	// agent_event.tool.call_id is one of toolUseIDs (the tool_use_id of a
	// Claude Code transcript line, the call id of a Codex one), in the
	// session or, with an empty sessionID, in any of the account's. An empty
	// accountID matches only events stored without an account or with an
	// empty one, never every account's.
	HookEventIDsByToolUse(ctx context.Context, accountID, sessionID string, toolUseIDs []string) ([]string, error)
	// LastModelBefore is the model named by the newest of the account's lines
	// of the session that names one (its agent_line.model, unless
	// line.payload.thread_id is another thread's; for a line with neither a
	// record nor an agent, session.LineModel) whose seq is below seq (any seq
	// when seq is negative) and whose created_at is not after at (any time
	// when at is zero); "" when there is none. An empty accountID matches only
	// lines stored without an account or with an empty one, never every
	// account's.
	LastModelBefore(ctx context.Context, accountID, sessionID string, seq int, at time.Time) (string, error)
}

// Store is the persistence port for sessions and everything captured with them.
//
// A write never changes a document stored under another account, or, for a
// writer with an account, under none. The upserts (UpsertSession,
// UpsertTranscriptLines, UpsertSubagentLine, UpsertSubagentLines and
// UpsertBlob) are keyed without the account, so one can meet such a
// document: the store leaves it as it is. Telling whose document it is and
// writing are one atomic step. Nor does a store take lines, subagent lines or
// blobs of a session whose record is another account's, so the keys the owner
// has not written yet stay free. The store stores the rest of the batch, logs
// what it left out (LogRefused) and returns nil, since trying again would
// give the same answer. A store of one person's (the adapters' WithRestamp)
// instead stamps the document with the writer's account. A line left out
// keeps all it has: its agent, agent_line, original and original_bytes are
// neither set nor removed.
type Store interface {
	Lookup
	// UpsertSession sets the present fields and sets started_at on insert only.
	// With IfMissing it changes nothing of a session that has a record, but
	// that a store of one person's stamps it with the account, unless
	// KeepAccount is set.
	// A list of rollout files replaces the stored one whole.
	UpsertSession(ctx context.Context, s Session) error
	// TouchSession moves the session's last_seen forward to at; an older at
	// changes nothing. A session the account does not have is left alone.
	// (UpsertSession sets last_seen whatever it was.)
	TouchSession(ctx context.Context, accountID, sessionID string, at time.Time) error
	// SetGitInfoIfMissing writes the git info of the account's session only
	// when git_origin is absent; a session the account does not have is left
	// alone (a store of one person's takes it whatever its account).
	SetGitInfoIfMissing(ctx context.Context, accountID, sessionID, origin, branch string) error
	// SetModel records the model serving the session: when the stored model
	// differs, it sets model and model_changed_at (to at) and reports the
	// previous model ("" when none was stored) with changed true; when it is
	// the same nothing is written and changed is false. An empty model is
	// ignored; a session the account does not have is ErrNotFound.
	SetModel(ctx context.Context, accountID, sessionID, model string, at time.Time) (previous string, changed bool, err error)
	// SetModelIfNewest is SetModel for an event that is stored late. A
	// session without a model takes any. A model that SetModel set, or named
	// again, stays when the session's last_seen or its model_changed_at is
	// after at; one that came late itself stays only when it was named after
	// at (model_late_at, which SetModel removes). One that SetModel set does
	// not become late when at names it again. The stored model is then
	// reported with changed false. Telling that and writing are one atomic
	// step.
	SetModelIfNewest(ctx context.Context, accountID, sessionID, model string, at time.Time) (previous string, changed bool, err error)
	// GetSession returns ErrNotFound when the session does not exist.
	GetSession(ctx context.Context, accountID, sessionID string) (Doc, error)
	// SetLiveState records the session's live state (working, waiting,
	// ended) with the hook event that set it as the reason, in the order
	// of at to the nanosecond: a write older than the latest write the store took (its
	// live_state_seen_at, else its live_state_at) is stale and changes
	// nothing; a write at the same time or later is taken, and an equal
	// time goes to the write that arrives last. When a taken write's state
	// differs from the stored one, it sets live_state, live_state_at (to
	// at) and live_state_reason and reports changed true; the same state
	// only moves live_state_seen_at, keeping when the state was entered.
	// It reports the stored state before the write ("" when none) as
	// previous; changed false covers both the same state and a stale
	// write, so a caller that records a change only on changed true never
	// records a stale one. An empty state is ignored; a session the account
	// does not have is ErrNotFound. Applying the rule is atomic.
	SetLiveState(ctx context.Context, accountID, sessionID, state, reason string, at time.Time) (previous string, changed bool, err error)
	// SetSessionMeta sets the given fields (the session metadata the
	// transcript's sidecar records carry: title, title_kind, slug,
	// permission_mode, pr_link, worktree, entrypoint, claude_version; and
	// memory, "off" when a hook event says CLUED_MEMORY turned memory off,
	// which the memory engine reads to leave the session alone) on
	// the session; empty fields write nothing; a session the account does
	// not have is ErrNotFound. Where the store is local it also takes
	// agent and project_path, which session migrate session-agents
	// (ingest.Relabel) writes; the server's transport does not.
	// LinksField and UserLinksField are merged into the stored ones
	// (EachMetaPath), each write in one atomic step. A remote store whose
	// server does not know them returns ErrLinksUnsupported.
	SetSessionMeta(ctx context.Context, accountID, sessionID string, fields Doc) error
	// FindSessions projects session_id, project_path, git_origin,
	// git_branch, host.hostname (only the host name of host), cwd, model,
	// live_state, live_state_at, live_state_reason, title, title_kind,
	// slug, permission_mode, pr_link, worktree, entrypoint, claude_version,
	// links, user_links, started_at and last_seen, sorted by last_seen descending.
	FindSessions(ctx context.Context, q SessionQuery) ([]Doc, error)
	// InsertHookEvent stores one event as given. A MemorySaved event whose
	// memory.hash the account already holds is dropped without error. An
	// event that the store can never hold is ErrTooLarge, and no other
	// failure is: the caller drops the event on it.
	InsertHookEvent(ctx context.Context, ev Doc) error
	// HookEventsWithout returns hook events, with their _id, whose field
	// holds no value yet (for "agent_event": no agent_event.v), in _id order
	// after the _id after (from the start when nil), at most limit. Only
	// "agent_event" is accepted; any other field is an error naming it. A
	// store persists; it does not choose what. ErrUnsupported on a remote
	// store.
	HookEventsWithout(ctx context.Context, field string, after any, limit int) ([]Doc, error)
	// SetHookEventFieldIfAbsent sets field on the hook event with that _id
	// only while the field is still absent, and reports whether it wrote.
	// Only "agent_event" is accepted. Of concurrent calls on one event
	// exactly one writes. ErrUnsupported on a remote store.
	SetHookEventFieldIfAbsent(ctx context.Context, id any, field string, value any) (bool, error)
	// AgentEventSessions returns the sessions of the hook events whose
	// agent_event.agent or clued_agent (the agent the hook named, so an
	// event the agent_event fill has not reached yet counts) is agent,
	// across accounts: each account and session id once, sorted by account
	// then session id; an event without a session id is left out. It
	// serves the one-off migrations run where the store is (session migrate
	// session-agents) and may scan the collection. ErrUnsupported on a
	// remote store.
	AgentEventSessions(ctx context.Context, agent string) ([]SessionRef, error)
	// HasHookEvent reports whether a hook of agent sent an event of the
	// session: one that names the agent in clued_agent and is no record that
	// clued writes itself (CluedRecordNames). It counts the account's events and those
	// without an account, as an event that a hook left in the write-ahead
	// log is stored. ErrUnsupported on a remote store.
	HasHookEvent(ctx context.Context, accountID, sessionID, agent string) (bool, error)
	// UpsertTranscriptLines is an unordered bulk upsert on {session_id, seq};
	// created_at is set on insert only. Like the two subagent writes it
	// writes line, agent, agent_line, original and original_bytes as one
	// unit: it sets those a line has and removes those it has not.
	UpsertTranscriptLines(ctx context.Context, lines []TranscriptLine) error
	CountTranscriptLines(ctx context.Context, accountID, sessionID string) (int, error)
	// TranscriptLines returns the lines without _id, ordered by seq. No read
	// of whole lines (this one, SubagentLines, ErrorLines, FullSession and
	// the session_full view) returns agent_line, original or original_bytes;
	// agent is on a line that has one.
	TranscriptLines(ctx context.Context, q LineQuery) ([]Doc, error)
	// OriginalLines returns the original text of the lines OriginalQuery
	// selects, by seq; a line without one is in the answer with an empty
	// text, and so is a line whose stored text does not decode to it: a store
	// from before the texts wrote it again. An answer ends at MaxOriginalLines lines or before the line that
	// would take its texts over MaxOriginalBytes, but has at least one line
	// when any is left: the next one starts at the last seq plus one, and an
	// empty answer is the end.
	OriginalLines(ctx context.Context, q OriginalQuery) ([]OriginalLine, error)
	// UpsertSubagentLine upserts one subagent line on {session_id,
	// subagent_id, seq}; created_at is set on insert only.
	UpsertSubagentLine(ctx context.Context, l SubagentLine) error
	// UpsertSubagentLines is UpsertSubagentLine for many lines in one write
	// (unordered, so a failure may leave some of them stored); an empty
	// batch writes nothing.
	UpsertSubagentLines(ctx context.Context, lines []SubagentLine) error
	SubagentIDs(ctx context.Context, accountID, sessionID string) ([]string, error)
	SubagentLines(ctx context.Context, accountID, sessionID, subagentID string) ([]Doc, error)
	// UpsertBlob updates the content; created_at is set on insert only.
	UpsertBlob(ctx context.Context, b Blob) error
	Blobs(ctx context.Context, accountID, sessionID string) ([]Doc, error)
	// BlobsOfType is Blobs limited to one blob_type, sorted by name; an
	// unknown type has none.
	BlobsOfType(ctx context.Context, accountID, sessionID, blobType string) ([]Doc, error)
	// BashEvents returns one CommandRow per shell event CommandQuery
	// selects, newest first (ties in insertion order).
	BashEvents(ctx context.Context, q CommandQuery) ([]CommandRow, error)
	// MemoryEvents projects session_id, cwd, memory and created_at of the
	// MemorySaved events matching the query, newest first.
	MemoryEvents(ctx context.Context, q MemoryQuery) ([]Doc, error)
	// DeleteMemory deletes the account's MemorySaved events MemoryDelete
	// selects and reports how many went; an empty AccountID is
	// ErrNoAccount.
	DeleteMemory(ctx context.Context, d MemoryDelete) (int, error)
	// FileEvents returns one FileRow per matching file of each event
	// FileQuery selects (a Codex patch touching three files gives three
	// rows, each with its own lines), newest first (ties in insertion and
	// file order). A tool.pre read or list row has zero lines and no span,
	// and so has a tool.post row edit-diff-stats-v2 has not measured.
	FileEvents(ctx context.Context, q FileQuery) ([]FileRow, error)
	// ErrorLines projects session_id, seq, line, agent (when the line has
	// one), enrichments.error-flag and created_at of the lines ErrorQuery
	// selects.
	ErrorLines(ctx context.Context, q ErrorQuery) ([]Doc, error)
	// SearchTranscripts projects session_id, seq, score (higher is better),
	// enrichments.search-text and created_at of the lines TextQuery matches.
	SearchTranscripts(ctx context.Context, q TextQuery) ([]Doc, error)
	// SearchVectors projects session_id, seq, score (the cosine
	// similarity, higher is better), enrichments.search-text and
	// created_at of the lines VectorQuery ranks; a line with no
	// embedding, another model's or another length is never returned.
	SearchVectors(ctx context.Context, q VectorQuery) ([]Doc, error)
	// UsageTotals sums enrichments.usage of the lines UsageQuery selects, each
	// message once: one total per group and model, sorted by key and model.
	UsageTotals(ctx context.Context, q UsageQuery) ([]UsageTotal, error)
	// DeleteSessions deletes the sessions ForgetQuery selects and everything
	// captured for them; an empty AccountID is ErrNoAccount.
	DeleteSessions(ctx context.Context, q ForgetQuery) (Forgotten, error)
	// PurgeContent forgets the content of the account's sessions and keeps
	// the sessions: it deletes their transcript lines, subagent lines and
	// blobs, replaces each hook event by WithoutContent of it (tool_input
	// down to its file_path, agent_event.tool.command dropped) and removes
	// SessionContentFields from the session records, leaving the rest of
	// the session metadata, OpenTelemetry events and limit samples as they
	// are (what metadata-only capture would have stored). sessionIDs
	// selects the sessions; none means every document of the account,
	// those of sessions without a session record included. Running it again changes
	// nothing. An empty accountID is ErrNoAccount.
	PurgeContent(ctx context.Context, accountID string, sessionIDs []string) (ContentPurged, error)

	// InsertOtelEvents stores the events, each once: an event whose
	// account, session, name, sequence and timestamp are stored already is
	// left as it is. It reports how many were new.
	InsertOtelEvents(ctx context.Context, events []OtelEvent) (int, error)
	// OtelEvents projects session_id, prompt_id, name, sequence, timestamp,
	// attributes, redacted and created_at of the events OtelQuery selects.
	OtelEvents(ctx context.Context, q OtelQuery) ([]Doc, error)

	// LimitSamples projects session_id, cwd, model, version, context_window,
	// rate_limits, cost, sampled_at and created_at of the LimitsSampled
	// events matching the query, newest first.
	LimitSamples(ctx context.Context, q LimitQuery) ([]Doc, error)
	// Activities projects session_id, seq, line.timestamp, line.cwd (the
	// shell's directory, when the line has one), on a line that names an
	// agent also agent and agent_line.cwd (when its record has one),
	// enrichments.activity-kind, enrichments.tool-result-detail and
	// enrichments.system-record (when present) and created_at of the
	// lines ActivityQuery selects, newest first (created_at, then seq,
	// descending).
	Activities(ctx context.Context, q ActivityQuery) ([]Doc, error)
	// StateChanges projects session_id, from, to, reason, at and
	// created_at of the SessionStateChanged events the query's SessionIDs,
	// Since and Limit select (Kinds is ignored), newest first.
	StateChanges(ctx context.Context, q ActivityQuery) ([]Doc, error)
	// RejectedToolUses projects session_id, seq, enrichments.error-flag
	// and created_at of the transcript lines the error-flag enricher marked
	// rejected (a tool call the harness refused), selected by the query's
	// SessionIDs, Since and Limit (Kinds is ignored), newest first.
	RejectedToolUses(ctx context.Context, q ActivityQuery) ([]Doc, error)
	// ActivityCounts counts the account's transcript lines the
	// activity-kind enricher labelled, per UTC hour of LineTime and kind
	// (enrichments.activity-kind.kind), for the hours of CountQuery,
	// sorted by hour then kind; [] when none.
	ActivityCounts(ctx context.Context, q CountQuery) ([]HourCount, error)
	// ErrorCounts counts the account's transcript lines the error-flag
	// enricher marked as errors, per UTC hour of LineTime and error type,
	// sorted by hour then type; [] when none. The lines of one action of
	// another agent than Claude Code (agent set, the same session and
	// enrichments.error-flag.tool_use_id) count once, at the earliest of
	// those read: with Since, a line created more than LineTimeSlack before
	// it is not, so an action with lines on both sides of that limit counts
	// at its first line after it.
	ErrorCounts(ctx context.Context, q CountQuery) ([]HourCount, error)
	// LimitBuckets sums the account's LimitsSampled events per UTC hour of
	// created_at (see LimitBucket), sorted by hour; [] when none.
	LimitBuckets(ctx context.Context, q CountQuery) ([]LimitBucket, error)
	// FullSession is the session joined with the account's lines, blobs and
	// hook events of it, never what another account stored under its id;
	// ErrNotFound when the account has no such session. lists (of FullLists)
	// are the lists to join, none for all; a list that is not asked for is not
	// read and has no key.
	FullSession(ctx context.Context, accountID, sessionID string, lists ...string) (Doc, error)
	// EachPart calls fn with the documents of one list (of FullLists) of the
	// session, part by part and in the order of the list, so that the reader
	// need not hold a long list. They are the documents FullSession joins, but a blob has
	// its content. at is the place in the list of the part's first document. It
	// is how many documents were given before, or less when a remote store finds
	// that lines came in or went away among those: the reader then drops what it
	// has from at on (ListTranscript only). fn may keep and change the
	// documents, and its error ends the read. The session itself is not looked
	// up: one that the account does not have has no parts.
	EachPart(ctx context.Context, accountID, sessionID, list string, fn func(at int, docs []Doc) error) error
	// HookEvents is one page of the hook events FullSession joins, the same
	// documents in the same order. It ends at the limit or before the event
	// that would take it over MaxHookEventBytes, but has at least one event
	// when any is left. The pages that follow a first one without Offset name
	// each event once, whatever is stored or deleted meanwhile: an event that
	// comes in before the place they have reached is left out. The session
	// itself is not looked up: of one that another account has, or nobody, the
	// page holds the events that this account stored under its id, if any. A
	// remote store whose server has no such route returns ErrUnsupported.
	HookEvents(ctx context.Context, q HookEventQuery) (HookEventPage, error)
	// Unenriched returns documents (including _id) that have none of
	// enrichments.<enricher>, enrichments.<enricher>_failed and
	// enrichments.<enricher>_skipped. Like the two reads below it leaves the
	// original and original_bytes of a line out.
	Unenriched(ctx context.Context, collection, enricher string, limit int) ([]Doc, error)
	// UnenrichedSince is Unenriched restricted to documents stored at or
	// after since, in no particular order; a zero since is Unenriched. It must never
	// leave out a pending document stored after since, and may return some
	// stored up to a second before it (the Mongo store compares ObjectID
	// timestamps, whose precision is a second). It exists so the
	// enrichment loop can poll from an index instead of scanning the
	// collection: a document whose _id carries no store time (not an
	// ObjectID in Mongo) is only found by Unenriched.
	UnenrichedSince(ctx context.Context, collection, enricher string, since time.Time, limit int) ([]Doc, error)
	// UnenrichedAfter is one page of a walk over Unenriched in the store's
	// _id order: the first limit pending documents whose _id comes after
	// after (from the first document when after is nil) and that were
	// stored before before (any time when it is zero), in that order, so
	// the next page starts after the last _id returned. The enrichment
	// loop's sweeps page this way, so a sweep that takes many batches still
	// reads the collection once, and bound it by when it began, so it ends
	// however fast documents arrive. after is an _id this method returned.
	// Like UnenrichedSince it may treat before as up to a second earlier,
	// leaving out documents stored in that second.
	UnenrichedAfter(ctx context.Context, collection, enricher string, after any, before time.Time, limit int) ([]Doc, error)
	SetEnrichment(ctx context.Context, collection string, id any, enricher string, result any) error
	SetEnrichmentFailure(ctx context.Context, collection string, id any, enricher, message string, at time.Time) error
	// SetEnrichmentSkipped marks a document the enricher does not apply to, so
	// it leaves the queue.
	SetEnrichmentSkipped(ctx context.Context, collection string, id any, enricher string) error
	// RequeueSkipped clears enrichments.<enricher>_skipped on the account's
	// documents in the collection, so the next pass considers them again
	// (an account that switched the enricher on), and returns how many it
	// cleared. An empty accountID is ErrNoAccount.
	RequeueSkipped(ctx context.Context, collection, accountID, enricher string) (int64, error)
	// DeleteAccount removes every document stamped with the account
	// (sessions, hook events, transcript and subagent lines, blobs) and
	// returns how many went. An empty accountID is ErrNoAccount: documents
	// without an account are never deleted wholesale.
	DeleteAccount(ctx context.Context, accountID string) (int64, error)
	Close(ctx context.Context) error
}

// noSession is an id that no session has.
const noSession = "00000000-0000-0000-0000-000000000000"

// Answers asks the store for a session that it does not have, and returns the
// error when it does not answer. A store can refuse one session or file and
// take the others: after an error, this tells a command that writes many
// whether to go on.
func Answers(ctx context.Context, store Store, accountID string) error {
	_, err := store.GetSession(ctx, accountID, noSession)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}
