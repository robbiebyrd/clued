package ingest

import (
	"context"
	"errors"
	"fmt"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// RelabelReport is what Relabel found for one agent: the sessions it gave
// the agent (would give, on a dry run), how many of them also got a
// project_path, and the sessions it left alone because their record names
// an agent already or because there is no record of the account's session.
type RelabelReport struct {
	Agent        string               `json:"agent"`
	Relabelled   []session.SessionRef `json:"relabelled"`
	ProjectPaths int                  `json:"project_paths"`
	Labelled     int                  `json:"already_labelled"`
	Missing      int                  `json:"missing"`
}

// Relabel gives the sessions stored before ingest recorded the agent
// their agent: every session whose hook events say agent
// (agent_event.agent or clued_agent, AgentEventSessions) and whose record
// names none is
// set to agent, and, when it has no project_path but a cwd, to the
// project_path ingest gives such a session (session.AgentProjectPath). A
// session whose record names an agent (any, Claude Code's included) is
// left as it is, and so is a stored project_path, so a second run changes
// nothing. With dryRun nothing is written and the report says what would
// be. agent must be one a session record carries (session.RecordedAgent;
// not Claude Code, whose records carry none). It needs a local store: the
// remote one has no AgentEventSessions.
func Relabel(ctx context.Context, store session.Store, agent string, dryRun bool) (RelabelReport, error) {
	rep := RelabelReport{Agent: agent, Relabelled: []session.SessionRef{}}
	if session.RecordedAgent(agent) == "" {
		return rep, fmt.Errorf("relabel: %q is not an agent a session record names", agent)
	}
	refs, err := store.AgentEventSessions(ctx, agent)
	if err != nil {
		return rep, err
	}
	for _, ref := range refs {
		if ref.AccountID == "" {
			rep.Missing++ // an event clued did not stamp names no account's session
			continue
		}
		doc, err := store.GetSession(ctx, ref.AccountID, ref.SessionID)
		if errors.Is(err, session.ErrNotFound) {
			rep.Missing++
			continue
		}
		if err != nil {
			return rep, fmt.Errorf("session %s: %w", ref.SessionID, err)
		}
		if a, _ := doc.String("agent"); a != "" {
			rep.Labelled++
			continue
		}
		fields := session.Doc{"agent": agent}
		if p, _ := doc.String("project_path"); p == "" {
			cwd, _ := doc.String("cwd")
			if path := session.AgentProjectPath(cwd); path != "" {
				fields["project_path"] = path
			}
		}
		if !dryRun {
			if err := store.SetSessionMeta(ctx, ref.AccountID, ref.SessionID, fields); err != nil {
				return rep, fmt.Errorf("session %s: %w", ref.SessionID, err)
			}
		}
		rep.Relabelled = append(rep.Relabelled, ref)
		if _, set := fields["project_path"]; set {
			rep.ProjectPaths++
		}
	}
	return rep, nil
}
