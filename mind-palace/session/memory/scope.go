package memory

import (
	"context"
	"errors"
	"path"
	"regexp"
	"slices"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/digest"
)

// Scope is what a run makes its texts from, for a caller that has to know it before the
// run reads anything for an engine.
type Scope struct {
	// Project is the one that is run, "" for every project.
	Project string
	// Sessions are the records of the sessions that need a note.
	Sessions []session.Doc
	// Projects are those whose notes are rolled up and that none of Sessions is of.
	Projects []string
}

// Scope is that of a Run of the project (every project when "") as things are now.
func (s *Service) Scope(ctx context.Context, project string) (Scope, error) {
	scope := Scope{Project: project}
	ids, err := s.summary().Pending(ctx, s.now().Add(-pendingWindow), pendingIdle, pendingLimit)
	if err != nil {
		return scope, err
	}
	var covered []string
	for _, id := range ids {
		doc, err := s.Store.GetSession(ctx, s.AccountID, id)
		if errors.Is(err, session.ErrNotFound) {
			continue
		}
		if err != nil {
			return scope, err
		}
		if p := projectOf(doc); project == "" || p == project {
			scope.Sessions, covered = append(scope.Sessions, doc), append(covered, p)
		}
	}
	projects := []string{project}
	if project == "" {
		if projects, err = s.projects(ctx); err != nil {
			return scope, err
		}
	}
	for _, p := range projects {
		if !slices.Contains(covered, p) {
			scope.Projects = append(scope.Projects, p)
		}
	}
	return scope, nil
}

// RunScope is Run for no more than the scope: a session that needs a note only since then,
// and a project that has one only since then, are left to the next run.
func (s *Service) RunScope(ctx context.Context, scope Scope, engine digest.Engine, model string) (RunReport, error) {
	return s.run(ctx, scope.Project, &scope, engine, model)
}

func (c *Scope) hasSession(id string) bool {
	return c == nil || slices.ContainsFunc(c.Sessions, func(d session.Doc) bool { sid, _ := d.String("session_id"); return sid == id })
}

func (c *Scope) hasProject(project string) bool {
	return c == nil || slices.Contains(c.Projects, project) ||
		slices.ContainsFunc(c.Sessions, func(d session.Doc) bool { return projectOf(d) == project })
}

// SessionsOf are the records of the project's sessions, the latest first.
func (s *Service) SessionsOf(ctx context.Context, project string) ([]session.Doc, error) {
	// The key is made from the origin or the path, and keeps the last name of either.
	name := regexp.QuoteMeta(path.Base(project))
	var out []session.Doc
	for _, q := range []session.SessionQuery{{GitOriginRe: name}, {ProjectPathRe: name}} {
		q.AccountID, q.Limit = s.AccountID, 500
		found, err := s.Store.FindSessions(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, d := range found {
			if projectOf(d) == project {
				out = append(out, d)
			}
		}
		if len(out) > 0 {
			break
		}
	}
	return out, nil
}
