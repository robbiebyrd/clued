package query

import (
	"context"
	"slices"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

const defaultActivityLimit = 50

// ActivitiesArgs are the get_activities tool parameters. Kinds keeps only
// those activity kinds; Since is an RFC 3339 time or a duration back from
// now ("24h"); empty means no lower bound. IncludeRejected keeps the tool
// calls the harness refused to run, and their results. WithoutPrivate reads
// each line without its private spans, for a caller that passes the activities
// on to an engine or a store of its own; no parameter of a tool sets it. The
// secrets of the lines are then masked with Redact, nil for the built-in rules.
type ActivitiesArgs struct {
	SessionID       string   `json:"session_id,omitempty"`
	GitOrigin       string   `json:"git_origin,omitempty"`
	ProjectPath     string   `json:"project_path,omitempty"`
	Kinds           []string `json:"kinds,omitempty"`
	Since           string   `json:"since,omitempty"`
	IncludeRejected bool     `json:"include_rejected,omitempty"`
	Limit           int      `json:"limit,omitempty"`
	WithoutPrivate  bool     `json:"-"`

	Redact *redact.Redactor `json:"-"`
}

// ActivityState is the kind of the entries made from SessionStateChanged
// events: Label is the state entered (working, waiting, ended), Detail the
// hook event that set it, Seq is -1 and Timestamp the change's time.
const ActivityState = "state"

// Activity is one entry of the timeline: a transcript line's activity-kind
// enrichment, or a session state change, with where it happened. Count is
// how many consecutive lines of the same tool activity (same kind, label,
// detail, files and is_error in one session) the entry stands for; Seq is the newest of
// them (-1 for a state change, which is no line).
type Activity struct {
	SessionID string   `json:"session_id"`
	Seq       int      `json:"seq"`
	Kind      string   `json:"kind"`
	Label     string   `json:"label"`
	Detail    string   `json:"detail"`
	ToolName  string   `json:"tool_name,omitempty"`
	ToolUseID string   `json:"tool_use_id,omitempty"`
	IsError   bool     `json:"is_error,omitempty"`
	Blocks    []string `json:"blocks,omitempty"`
	// Files are the base names of all the files of an edit that changed more
	// than one; Detail is then the first.
	Files []string `json:"files,omitempty"`
	// Author names the agent that wrote a message between agents, such as
	// the answer of a subagent.
	Author string `json:"author,omitempty"`
	// Result is the tool-result-detail enrichment of a line with a result
	// (the tool its shape revealed, the file, span and line counts of an
	// edit, the exit code and interruption of a command, the range of a
	// read, the sub-agent's description) without its diff, output and result
	// texts; the Detail of a result is then that enrichment's summary. A call
	// that holds its result keeps its own Detail.
	Result      session.Doc `json:"result,omitempty"`
	Count       int         `json:"count"`
	Timestamp   string      `json:"timestamp,omitempty"`
	ProjectPath *string     `json:"project_path"`
	GitOrigin   *string     `json:"git_origin"`
	CreatedAt   time.Time   `json:"created_at"`
	// OtherAgent says that the line is of another agent than Claude Code,
	// which can tell of one call on several lines.
	OtherAgent bool `json:"-"`
	// Cwd is the folder the line's neutral record names, of a line of another
	// agent than Claude Code: Codex runs one command in two folders without
	// a word of it in the command.
	Cwd string `json:"-"`
	// SessionCwd is the folder of the session of such a line, its project's
	// when it has none: a call that names no folder ran there.
	SessionCwd string `json:"-"`
	// Repeats are the older activities that the entry stands for besides its
	// own, newest first. They are kept for another agent than Claude Code
	// only: Codex can write calls on adjacent lines and their results later,
	// each with the id of its call.
	Repeats []Activity `json:"-"`
}

// stoppedExit is the exit code Codex gives a command that had none of its own.
const stoppedExit = -1

// Stopped reports whether another agent than Claude Code ended the command
// itself, because the user or the end of the session stopped it. Such a line
// has is_error, but the command neither failed nor succeeded.
func (a Activity) Stopped() bool {
	if !a.OtherAgent {
		return false
	}
	if code := a.Result["exit_code"]; code != nil {
		return toInt(code) == stoppedExit
	}
	interrupted, _ := a.Result["interrupted"].(bool)
	return interrupted
}

// collapsibleKinds are the activities a timeline folds when they repeat
// back to back (the same command run again, a file read three times).
var collapsibleKinds = map[string]bool{"bash": true, "commit": true, "edit": true, "read": true, "task": true, "tool": true}

// Activities returns the timeline of the scope, newest first: the lines the
// activity-kind enricher labelled and the session's state changes
// (SessionStateChanged events, kind "state"), optionally of some kinds and
// after args.Since, with consecutive identical tool activities collapsed
// into one entry carrying their count. The limit bounds the lines and the
// state changes read, each before they are merged and collapsed.
func (s *Service) Activities(ctx context.Context, args ActivitiesArgs) ([]Activity, error) {
	since, err := parseSince(args.Since, time.Now())
	if err != nil {
		return nil, err
	}
	sessionIDs, scoped, err := s.scope(ctx, args.SessionID, args.GitOrigin, args.ProjectPath)
	if err != nil {
		return nil, err
	}
	if scoped && len(sessionIDs) == 0 {
		return []Activity{}, nil
	}
	q := session.ActivityQuery{
		AccountID:  s.AccountID,
		SessionIDs: sessionIDs,
		Since:      since,
		Limit:      withDefault(args.Limit, defaultActivityLimit),
	}
	wantLines, wantStates := len(args.Kinds) == 0, len(args.Kinds) == 0
	for _, k := range args.Kinds {
		if k == ActivityState {
			wantStates = true
		} else {
			wantLines = true
			q.Kinds = append(q.Kinds, k)
		}
	}
	var entries []Activity
	if wantLines {
		lines, err := s.Store.Activities(ctx, q)
		if err != nil {
			return nil, err
		}
		if args.WithoutPrivate {
			if lines, err = s.hidePrivate(ctx, lines, args.Redact); err != nil {
				return nil, err
			}
		}
		for _, l := range lines {
			entries = append(entries, activityOf(l))
		}
	}
	if wantStates {
		changes, err := s.Store.StateChanges(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, c := range changes {
			entries = append(entries, stateActivityOf(c))
		}
		if wantLines {
			slices.SortStableFunc(entries, func(a, b Activity) int { return b.CreatedAt.Compare(a.CreatedAt) })
		}
	}
	rejected, err := s.rejectedToolUses(ctx, sessionIDs, args.IncludeRejected)
	if err != nil {
		return nil, err
	}
	sessions := map[string]session.Doc{}
	out := make([]Activity, 0, len(entries))
	for _, a := range entries {
		if rejected[a.ToolUseID] {
			continue
		}
		if _, known := sessions[a.SessionID]; !known {
			if sessions[a.SessionID], err = s.sessionOrNil(ctx, a.SessionID); err != nil {
				return nil, err
			}
		}
		a.ProjectPath, a.GitOrigin = stringPtr(sessions[a.SessionID], "project_path"), stringPtr(sessions[a.SessionID], "git_origin")
		if a.OtherAgent {
			if a.SessionCwd, _ = sessions[a.SessionID].String("cwd"); a.SessionCwd == "" {
				a.SessionCwd, _ = sessions[a.SessionID].String("project_path")
			}
		}
		if n := len(out); n > 0 && sameActivity(out[n-1], a) {
			out[n-1].Count++
			if a.OtherAgent {
				out[n-1].Repeats = append(out[n-1].Repeats, a)
			}
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

// wholeLines is how many lines hidePrivate reads at a time.
const wholeLines = 100

// hidePrivate gives the lines of Store.Activities without what a private span
// holds and with the secrets masked by r (enrichers.HidePrivate). That is known from the whole line alone, so
// each is read: from the end of the transcript, where the newest activities
// are. A line that is no longer there is left out.
func (s *Service) hidePrivate(ctx context.Context, lines []session.Doc, r *redact.Redactor) ([]session.Doc, error) {
	unread := map[string]map[int]session.Doc{} // by session and seq
	for _, l := range lines {
		id, _ := l.String("session_id")
		if unread[id] == nil {
			unread[id] = map[int]session.Doc{}
		}
		unread[id][toInt(l["seq"])] = l
	}
	for id, activities := range unread {
		for offset := 0; len(activities) > 0; {
			page, err := s.Store.TranscriptLines(ctx, session.LineQuery{AccountID: s.AccountID, SessionID: id, Offset: offset, Limit: wholeLines, Descending: true})
			if err != nil {
				return nil, err
			}
			if len(page) == 0 {
				break
			}
			for _, whole := range page {
				seq := toInt(whole["seq"])
				if a, ok := activities[seq]; ok {
					enrichers.HidePrivate(a, whole, r)
					delete(activities, seq)
				}
			}
			offset += len(page)
		}
	}
	return slices.DeleteFunc(lines, func(l session.Doc) bool {
		id, _ := l.String("session_id")
		_, gone := unread[id][toInt(l["seq"])]
		return gone
	}), nil
}

// stateActivityOf reads a SessionStateChanged event as a timeline entry.
func stateActivityOf(c session.Doc) Activity {
	id, _ := c.String("session_id")
	to, _ := c.String("to")
	reason, _ := c.String("reason")
	createdAt, _ := c["created_at"].(time.Time)
	var ts string
	if at, ok := c["at"].(time.Time); ok {
		ts = at.UTC().Format(time.RFC3339Nano)
	}
	return Activity{SessionID: id, Seq: -1, Kind: ActivityState, Label: to, Detail: reason, Count: 1, Timestamp: ts, CreatedAt: createdAt}
}

// activityOf reads the stored activity of one projected line.
func activityOf(l session.Doc) Activity {
	e := l.Map("enrichments").Map("activity-kind")
	id, _ := l.String("session_id")
	kind, _ := e.String("kind")
	label, _ := e.String("label")
	detail, _ := e.String("detail")
	toolName, _ := e.String("tool_name")
	toolUseID, _ := e.String("tool_use_id")
	author, _ := e.String("author")
	isErr, _ := e["is_error"].(bool)
	ts, _ := l.Line().String("timestamp")
	createdAt, _ := l["created_at"].(time.Time)
	a := Activity{
		SessionID: id, Seq: toInt(l["seq"]), Kind: kind, Label: label, Detail: detail,
		ToolName: toolName, ToolUseID: toolUseID, IsError: isErr, Blocks: stringList(e["blocks"]), Files: stringList(e["files"]), Author: author,
		Count: 1, Timestamp: ts, CreatedAt: createdAt, OtherAgent: ofOtherAgent(l),
	}
	if a.OtherAgent {
		a.Cwd = recordCwd(l)
	}
	if result := l.Map("enrichments").Map("tool-result-detail"); result != nil {
		a.Result = session.Doc{}
		for k, v := range result {
			if !resultTexts[k] {
				a.Result[k] = v
			}
		}
		if summary, _ := result.String("summary"); summary != "" && toolName == "" {
			a.Detail = summary
		}
	}
	return a
}

// resultTexts are the fields of a tool-result-detail a timeline entry
// leaves out: the bodies get_full_session returns with the line.
var resultTexts = map[string]bool{"diff": true, "stdout": true, "stderr": true, "result": true, "text": true, "hunks": true}

// sameActivity reports whether b repeats a: the same tool activity in the
// same session. Of calls that hold their results, one that failed is no
// repeat of one that did not.
func sameActivity(a, b Activity) bool {
	return collapsibleKinds[a.Kind] && a.SessionID == b.SessionID && a.Kind == b.Kind && a.Label == b.Label && a.Detail == b.Detail && a.IsError == b.IsError && slices.Equal(a.Files, b.Files) && (a.Cwd == b.Cwd || a.Cwd == "" || b.Cwd == "") && len(a.Blocks) == 0 && len(b.Blocks) == 0
}

// stringList reads a stored list of strings whatever its decoded type.
func stringList(v any) []string {
	switch list := v.(type) {
	case []string:
		return list
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
