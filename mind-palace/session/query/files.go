package query

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
)

const (
	defaultFileSessionLimit = 10
	defaultErrorLimit       = 20
	fileEventScan           = maxLimit
	filesPerSession         = 10
	errorSnippetChars       = 300
	// errorLinesPerAction is on how many lines another agent than Claude
	// Code can tell of one failure.
	errorLinesPerAction = 3
)

// FileHistoryArgs are the file_history tool parameters. Path is a
// case-insensitive regex over the file path; Limit counts sessions;
// IncludeRejected keeps the calls the harness refused to run.
type FileHistoryArgs struct {
	Path            string `json:"path"`
	IncludeRejected bool   `json:"include_rejected,omitempty"`
	SessionID       string `json:"session_id,omitempty"`
	GitOrigin       string `json:"git_origin,omitempty"`
	ProjectPath     string `json:"project_path,omitempty"`
	Limit           int    `json:"limit,omitempty"`
}

// FileSession is one session that touched the matching files: which files
// (at most ten), how often each operation ran, the lines its edits and
// writes added and removed (from edit-diff-stats-v2), the spans its edits
// touched ("<file> L10-12", newest first, at most twenty, from the
// structured patches the hooks carried), and when it first and last
// touched them.
type FileSession struct {
	SessionID    string         `json:"session_id"`
	ProjectPath  *string        `json:"project_path"`
	GitOrigin    *string        `json:"git_origin"`
	Files        []string       `json:"files"`
	Operations   map[string]int `json:"operations"`
	LinesAdded   int            `json:"lines_added"`
	LinesRemoved int            `json:"lines_removed"`
	Spans        []string       `json:"spans"`
	FirstTouch   time.Time      `json:"first_touch"`
	LastTouch    time.Time      `json:"last_touch"`
}

// spansPerSession bounds FileSession.Spans.
const spansPerSession = 20

// FileHistory returns the sessions that touched files matching the path,
// the one that touched them most recently first, from the newest 500 file
// events of the scope. A session_id that is not the account's yields none.
func (s *Service) FileHistory(ctx context.Context, args FileHistoryArgs) ([]FileSession, error) {
	sessionIDs, scoped, err := s.scope(ctx, args.SessionID, args.GitOrigin, args.ProjectPath)
	if err != nil {
		return nil, err
	}
	if scoped && len(sessionIDs) == 0 {
		return []FileSession{}, nil
	}
	events, err := s.Store.FileEvents(ctx, session.FileQuery{AccountID: s.AccountID, PathRe: args.Path, SessionIDs: sessionIDs, Limit: fileEventScan})
	if err != nil {
		return nil, err
	}
	rejected, err := s.rejectedToolUses(ctx, sessionIDs, args.IncludeRejected)
	if err != nil {
		return nil, err
	}
	limit := withDefault(args.Limit, defaultFileSessionLimit)
	bySession := map[string]*FileSession{}
	order := []string{}
	for _, ev := range events {
		if rejected[ev.CallID] {
			continue
		}
		id := ev.SessionID
		fs := bySession[id]
		if fs == nil {
			if len(order) == limit {
				continue
			}
			fs = &FileSession{SessionID: id, Files: []string{}, Operations: map[string]int{}, Spans: []string{}}
			bySession[id] = fs
			order = append(order, id)
		}
		at := ev.CreatedAt
		if fs.LastTouch.IsZero() || at.After(fs.LastTouch) {
			fs.LastTouch = at
		}
		if fs.FirstTouch.IsZero() || at.Before(fs.FirstTouch) {
			fs.FirstTouch = at
		}
		fs.Operations[ev.Op]++
		fs.LinesAdded += ev.LinesAdded
		fs.LinesRemoved += ev.LinesRemoved
		if ev.Span != "" && len(fs.Spans) < spansPerSession {
			fs.Spans = append(fs.Spans, strings.TrimSpace(ev.Path+" "+ev.Span))
		}
		if ev.Path != "" && len(fs.Files) < filesPerSession && !contains(fs.Files, ev.Path) {
			fs.Files = append(fs.Files, ev.Path)
		}
	}
	out := make([]FileSession, 0, len(order))
	for _, id := range order {
		fs := bySession[id]
		sort.Strings(fs.Files)
		sess, err := s.sessionOrNil(ctx, id)
		if err != nil {
			return nil, err
		}
		fs.ProjectPath, fs.GitOrigin = stringPtr(sess, "project_path"), stringPtr(sess, "git_origin")
		out = append(out, *fs)
	}
	return out, nil
}

// FindErrorsArgs are the find_errors tool parameters.
type FindErrorsArgs struct {
	Type        string `json:"type,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	GitOrigin   string `json:"git_origin,omitempty"`
	ProjectPath string `json:"project_path,omitempty"`
	Limit       int    `json:"limit,omitempty"`
}

// ErrorHit is a transcript line the error-flag enricher marked: its type,
// the start of its text and where it happened.
type ErrorHit struct {
	SessionID   string    `json:"session_id"`
	Seq         int       `json:"seq"`
	Type        string    `json:"type"`
	Text        string    `json:"text"`
	Timestamp   string    `json:"timestamp,omitempty"`
	ProjectPath *string   `json:"project_path"`
	GitOrigin   *string   `json:"git_origin"`
	CreatedAt   time.Time `json:"created_at"`
}

// FindErrors returns the error lines of the scope, newest first, optionally
// of one type (hook_error, api_error, tool_failure, error_text). An agent
// other than Claude Code can tell of one failed call on several lines: they
// are one hit, the newest that has a text.
func (s *Service) FindErrors(ctx context.Context, args FindErrorsArgs) ([]ErrorHit, error) {
	sessionIDs, scoped, err := s.scope(ctx, args.SessionID, args.GitOrigin, args.ProjectPath)
	if err != nil {
		return nil, err
	}
	if scoped && len(sessionIDs) == 0 {
		return []ErrorHit{}, nil
	}
	var types []string
	if args.Type != "" {
		types = []string{args.Type}
	}
	limit := withDefault(args.Limit, defaultErrorLimit)
	q := session.ErrorQuery{AccountID: s.AccountID, Types: types, SessionIDs: sessionIDs, Limit: limit}
	lines, err := s.Store.ErrorLines(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(lines) == limit && limit < maxLimit && slices.ContainsFunc(lines, func(l session.Doc) bool { return failedAction(l) != "" }) {
		// Lines about one failure can have used up the limit, or its line with
		// the text can be past it: read enough for all.
		q.Limit = min(limit*errorLinesPerAction, maxLimit)
		if lines, err = s.Store.ErrorLines(ctx, q); err != nil {
			return nil, err
		}
	}
	failures := oncePerAction(lines)
	failures = failures[:min(len(failures), limit)]
	sessions := map[string]session.Doc{}
	hits := make([]ErrorHit, 0, len(failures))
	for _, l := range failures {
		id, _ := l.String("session_id")
		if _, known := sessions[id]; !known {
			if sessions[id], err = s.sessionOrNil(ctx, id); err != nil {
				return nil, err
			}
		}
		typ, _ := l.Map("enrichments").Map("error-flag").String("error_type")
		ts, _ := l.Line().String("timestamp")
		createdAt, _ := l["created_at"].(time.Time)
		hits = append(hits, ErrorHit{
			SessionID: id, Seq: toInt(l["seq"]), Type: typ,
			Text:      errorText(l),
			Timestamp: ts, ProjectPath: stringPtr(sessions[id], "project_path"), GitOrigin: stringPtr(sessions[id], "git_origin"),
			CreatedAt: createdAt,
		})
	}
	return hits, nil
}

// oncePerAction keeps one of the lines (newest first) in which another agent
// than Claude Code tells of the same failed call: the newest that has a text
// of its own, such as the output of a command, since one of them can hold the
// exit code alone, or else the newest that names the error. Every other line
// stays.
func oncePerAction(lines []session.Doc) []session.Doc {
	type action struct{ session, id string }
	at := map[action]int{}
	out := make([]session.Doc, 0, len(lines))
	for _, l := range lines {
		if id := failedAction(l); id != "" {
			sessionID, _ := l.String("session_id")
			a := action{sessionID, id}
			if i, seen := at[a]; seen {
				if better(l, out[i]) {
					out[i] = l
				}
				continue
			}
			at[a] = len(out)
		}
		out = append(out, l)
	}
	return out
}

// better reports whether the older of two lines about one failure says more
// of it than the newer one.
func better(older, newer session.Doc) bool {
	if agentline.LineText(agentline.OfDoc(newer)) != "" {
		return false
	}
	return agentline.LineText(agentline.OfDoc(older)) != "" || errorText(newer) == "" && errorText(older) != ""
}

// failedAction is the failed call an error line of another agent than Claude
// Code tells of, "" when it names none.
func failedAction(l session.Doc) string {
	if !ofOtherAgent(l) {
		return ""
	}
	id, _ := l.Map("enrichments").Map("error-flag").String("tool_use_id")
	return id
}

// ofOtherAgent reports whether the document, a session or a line, is of
// another agent than Claude Code.
func ofOtherAgent(d session.Doc) bool {
	agent, _ := d.String("agent")
	return agent != "" && agent != session.AgentClaudeCode
}

// errorText is the start of what the line says or, on a line of another agent
// that has no text, of the error in it.
func errorText(l session.Doc) string {
	r := agentline.OfDoc(l)
	text := agentline.LineText(r)
	if text == "" && ofOtherAgent(l) {
		text = errorIn(r)
	}
	return session.Snippet(text, nil, errorSnippetChars)
}

// errorIn is the first error the record names: that of a turn, with its code,
// that of a failed call of an MCP server's tool, with the tool, or the exit
// code of a command, with the command.
func errorIn(r agentline.Record) string {
	for _, e := range r.Events {
		var what, why string
		if e.Step != nil && e.Step.Error != nil {
			what, why = e.Step.Error.Code, e.Step.Error.Message
		} else if a := e.Action; a != nil && a.Canonical != nil && a.Canonical.MCP != nil {
			what = "mcp__" + a.Canonical.MCP.ServerName + "__" + a.Canonical.MCP.ToolName
			if a.Error != nil {
				why = a.Error.Message
			}
		} else if a != nil && a.Canonical != nil && a.Canonical.ShellCommand != nil {
			c := a.Canonical.ShellCommand
			if c.ExitCode != nil {
				why = fmt.Sprintf("exit %d", *c.ExitCode)
			}
			// A long command is cut here, so that its exit code stays.
			what = session.Snippet(c.Command, nil, errorSnippetChars-len("…: ")-len(why))
		}
		if what != "" && why != "" {
			return what + ": " + why
		} else if what+why != "" {
			return what + why
		}
	}
	return ""
}

// toInt reads a stored number whatever its decoded type.
func toInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
