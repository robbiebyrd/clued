package codex

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
)

// Version is the version of this mapping (design 0041-he5, "Mapping:
// Codex"). It goes up when a stored part of a record changes.
const Version = 1

// quietRecords, quietItems, quietEvents and quietTurnItems are the types
// that give no event: the harness's own state, and the copies of what
// another line says. A type that is on no list and has no case in the
// functions below is noted, so that a new one is noticed.
var (
	quietRecords = []string{ // history/src/rollout_payload.rs
		"world_state", "inter_agent_communication_metadata", "dynamic_tools_updated", "retained_context",
		"security_risk_score", "realtime_item",
	}
	quietItems = []string{ // protocol/src/models.rs ResponseItem
		"additional_tools", "configuration_update", "compaction", "compaction_summary", "context_compaction", "compaction_trigger",
	}
	quietEvents = []string{ // rollout/src/policy.rs persisted_event_msg
		"task_started", "turn_started", "token_count", "thread_settings_applied", "thread_goal_updated", "raw_response_completed",
		"user_message", "agent_reasoning", "entered_review_mode", "exited_review_mode",
		"context_compacted",
	}
	quietTurnItems = []string{ // protocol/src/items.rs TurnItem
		"UserMessage", "FunctionCallOutput", "HookPrompt", "Plan", "WebSearch", "ImageGeneration",
		"EnteredReviewMode", "ExitedReviewMode", "ContextCompaction",
	}
)

// decoder reads one line into its record.
type decoder struct {
	record.Record
	seq int
	// envelope is the record's metadata, which stands beside its payload.
	envelope session.Doc
}

func (d *decoder) note(text string) { d.Notes = append(d.Notes, text) }

func (d *decoder) step(s record.Step) { d.Events = append(d.Events, record.Event{Step: &s}) }

func (d *decoder) action(a record.Action) { d.Events = append(d.Events, record.Event{Action: &a}) }

// Decode is the neutral record of one line of a rollout, decoded from JSON
// or read from a store. seq is its number in the thread.
func Decode(seq int, line any) record.Record {
	d := &decoder{Record: record.Record{V: Version, Agent: session.AgentCodex, Native: "other"}, seq: seq}
	d.decode(value.Object(line))
	return d.Record
}

func (d *decoder) decode(l session.Doc) {
	if l == nil {
		d.note("the line is not an object")
		return
	}
	typ := value.Str(l, "type")
	switch {
	case typ == "" && value.Has(l, "raw"): // how capture keeps such a line
		d.note("the line is not JSON")
		return
	case typ == "":
		d.note("the line has no type")
		return
	}
	payload := value.Object(l["payload"])
	d.Native, d.Timestamp, d.envelope = typ, value.Str(l, "timestamp"), value.Object(l["metadata"])
	if typ == "response_item" || typ == "event_msg" {
		for _, sub := range []string{value.Str(payload, "type"), value.Str(value.Object(payload["item"]), "type")} {
			if sub != "" {
				d.Native += ":" + sub
			}
		}
	}
	if payload == nil {
		d.note("the line has no payload")
		return
	}
	// The history a subagent's file starts with is its parent's.
	if d.envelope["inherited_user_message"] == true {
		return
	}
	switch typ {
	case "session_meta":
		if firstOfFile(d.seq, l, payload) {
			d.sessionMeta(payload)
		}
	case "turn_context":
		d.turnContext(payload)
	case "token_usage_record":
		d.usage(payload)
	case "compacted":
		// The model's own summary is a message as well, which is left out.
		d.step(record.Step{Source: record.SourceSystem, Compaction: &record.Compaction{Summary: value.Str(payload, "message")}})
	case "response_item":
		d.responseItem(payload)
	case "event_msg":
		d.event(payload)
	case "inter_agent_communication":
		// An agent_message of an older version: core/src/session/rollout_reconstruction.rs
		// makes one of it.
		content := []any{session.Doc{"type": "input_text", "text": payload["content"]}}
		if payload["encrypted_content"] != nil {
			content = append(content, session.Doc{"type": "encrypted_content"})
		}
		d.agentMessage(value.Str(payload, "author"), content)
	default:
		if !slices.Contains(quietRecords, typ) {
			d.note("the type of the line is unknown")
		}
	}
}

// firstOfFile tells the session_meta of the file itself from the copy of its
// parent's in a subagent's file. A thread's second file, which goes on from
// a base, does not start at seq 0, but its first ordinal is where the base
// ends.
func firstOfFile(seq int, line, payload session.Doc) bool {
	if seq == 0 {
		return true
	}
	ordinal, ok := value.Number(line["ordinal"])
	base, based := value.Number(value.Object(payload["history_base"])["end_ordinal_exclusive"])
	return ok && based && ordinal == base
}

func (d *decoder) sessionMeta(p session.Doc) {
	d.ThreadID, d.SessionID = value.Str(p, "id"), value.Str(p, "session_id")
	d.AgentVersion, d.Cwd = value.Str(p, "cli_version"), d.folder(value.Str(p, "cwd"))
	d.Entrypoint = value.Str(p, "source")

	t := &record.Trajectory{Environments: []record.Environment{{Name: record.EnvironmentName, Cwd: d.Cwd}}}
	if d.AgentVersion != "" {
		t.Agent = &record.Agent{Version: d.AgentVersion}
	}
	if git := value.Object(p["git"]); git != nil {
		t.Environments[0].VCS = &record.VCS{System: "git", RepoURI: value.Str(git, "repository_url"),
			Branch: value.Str(git, "branch"), Commit: value.Str(git, "commit_hash")}
	}
	// A subagent can be a fork of its parent too; that it is one says more.
	spawn := value.Object(value.Object(value.Object(p["source"])["subagent"])["thread_spawn"])
	parent := firstText(value.Str(p, "parent_thread_id"), value.Str(spawn, "parent_thread_id"))
	if parent == "" && value.Has(value.Object(p["source"]), "subagent") && d.SessionID != d.ThreadID {
		parent = d.SessionID
	}
	if parent != "" {
		t.ParentTrajectoryID, t.ParentReason = parent, "subagent"
	} else if from := value.Str(p, "forked_from_id"); from != "" {
		t.ParentTrajectoryID, t.ParentReason = from, "fork"
	}
	d.Events = append(d.Events, record.Event{Trajectory: t})
}

func (d *decoder) turnContext(p session.Doc) {
	d.Model, d.Cwd = value.Str(p, "model"), d.folder(value.Str(p, "cwd"))
	t := &record.Trajectory{Environments: []record.Environment{{Name: record.EnvironmentName, Cwd: d.Cwd}}}
	if m := (record.Model{Name: d.Model, ReasoningEffort: value.Str(p, "effort")}); m != (record.Model{}) {
		t.Agent = &record.Agent{Model: &m}
	}
	s := record.Sandbox{Type: value.Str(value.Object(p["sandbox_policy"]), "type"), ApprovalMode: value.Str(p, "approval_policy")}
	if value.Has(value.Object(p["approval_policy"]), "granular") {
		s.ApprovalMode = "granular"
	}
	if s != (record.Sandbox{}) {
		t.Environments[0].Sandbox = &s
	}
	d.Events = append(d.Events, record.Event{Trajectory: t})
}

// usage reads the tokens of one model response. The totals beside them are
// left out: a fork's go on from its parent's.
func (d *decoder) usage(p session.Doc) {
	d.Model, d.ThreadID, d.SessionID = value.Str(p, "model"), value.Str(p, "thread_id"), value.Str(p, "session_id")
	u := value.Object(p["usage"])
	if u == nil {
		d.note("the usage record has no usage")
		return
	}
	m := &record.Metrics{
		OutputTokens:     value.Count(u["output_tokens"]),
		CacheReadTokens:  value.Count(u["cached_input_tokens"]),
		CacheWriteTokens: value.Count(u["cache_write_input_tokens"]),
		ReasoningTokens:  value.Count(u["reasoning_output_tokens"]),
		ResponseID:       value.Str(p, "response_id"),
	}
	// Codex's input already includes the cached tokens, as ATIF's does.
	m.InputTokens = max(value.Count(u["input_tokens"]), m.CacheReadTokens+m.CacheWriteTokens)
	d.step(record.Step{Source: record.SourceAgent, Metrics: m})
}

// event reads an event_msg. The paginated history mode writes most as an
// item_completed, the legacy mode as events of their own.
func (d *decoder) event(p session.Doc) {
	switch typ := value.Str(p, "type"); typ {
	case "item_completed":
		if item := value.Object(p["item"]); item != nil {
			d.turnItem(item, timesOf(p))
		} else {
			d.note("the event has no item")
		}
	case "task_complete", "turn_complete", "turn_aborted":
		d.turnEnd(typ, p)
	case "thread_rolled_back":
		if n := value.Count(p["num_turns"]); n > 0 {
			d.Events = append(d.Events, record.Event{Extension: &record.LineFacts{RolledBackTurns: int(n)}})
		} else {
			d.note("the rollback does not say how many turns")
		}
	case "patch_apply_end":
		d.fileChange(value.Str(p, "call_id"), p, times{})
	case "mcp_tool_call_end":
		d.mcpCallEnd(p)
	case "web_search_end":
		d.extension(value.Str(p, "call_id"), extensionSearch, p, times{})
	case "image_generation_end":
		d.extension(value.Str(p, "call_id"), extensionImage, p, times{})
	case "sub_agent_activity":
		d.subagentActivity(value.Str(p, "event_id"), p, times{})
	case "agent_message":
		if value.Str(p, "delivery") == asyncDelivery {
			d.reply([]any{session.Doc{"type": "text", "text": p["message"]}})
		}
	case "agent_reasoning_raw_content":
		d.reasoning(false, p["text"])
	default:
		if !slices.Contains(quietEvents, typ) {
			d.note("the type of the event is unknown")
		}
	}
}

// turnEnd reads the end of a turn. Its last message is a copy. No other line
// tells of an error that ended it (rollout/src/policy.rs), so the error is a
// step of the system's, as Claude Code's API errors are, and comes first.
func (d *decoder) turnEnd(typ string, p session.Doc) {
	s := record.Step{Source: record.SourceAgent, StopReason: "completed"}
	if e := value.Object(p["error"]); e != nil {
		s.StopReason = "errored"
		d.step(record.Step{Source: record.SourceSystem,
			Error: &record.ErrorInfo{Code: errorCode(e["codex_error_info"]), Message: value.Str(e, "message")}})
	}
	if typ == "turn_aborted" {
		s.StopReason = "cancelled"
	}
	d.step(s)
	if _, ok := value.Number(p["duration_ms"]); ok {
		ms := value.Count(p["duration_ms"])
		d.Events = append(d.Events, record.Event{Extension: &record.LineFacts{TurnDurationMs: &ms}})
	}
}

// errorCode is the HTTP status of a CodexErrorInfo (protocol/src/protocol.rs)
// or, without one, its name. A kind with fields is an object with the name
// as its only key.
func errorCode(info any) string {
	if s, ok := info.(string); ok {
		return s
	}
	kinds := value.Object(info)
	if len(kinds) != 1 {
		return ""
	}
	for name, fields := range kinds {
		if status := value.Count(value.Object(fields)["http_status_code"]); status > 0 {
			return strconv.FormatInt(status, 10)
		}
		return name
	}
	return ""
}

// times are the start and the end of an item, "" when the record has none.
type times struct{ start, end string }

func timesOf(p session.Doc) times {
	at := func(key string) string {
		ms := value.Count(p[key])
		if ms == 0 || ms > lastMs {
			return ""
		}
		return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return times{at("started_at_ms"), at("completed_at_ms")}
}

// lastMs is the end of the year 9999, the last one a timestamp can name.
const lastMs = 253402300799999

func firstText(texts ...string) string {
	for _, s := range texts {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
