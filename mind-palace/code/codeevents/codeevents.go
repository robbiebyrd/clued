// Package codeevents decorates a code.Store so each successful write of the
// collected code and of the activity log is published as an event of the
// open event protocol (events topics code and github).
//
// Visibility follows the design: the events of a client worktree belong to
// the account that owns it (Route.Account is the owner), while those of a
// GitHub-backed worktree (code.Worktree.GitHubBacked: a gh_ id and source
// github, whoever the sync stamped as its owner) and the activity log are
// shared with the project (Route.Account empty, the namespace scopes
// them). A client worktree whose owner is unknown is never published, so
// an event can not become shared by mistake.
//
// Events are published after the inner write succeeded; Publish never
// blocks and a publish failure can not fail a write.
package codeevents

import (
	"context"
	"log/slog"
	"reflect"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/code"
	"github.com/robbiebyrd/clued/mind-palace/events"
)

// MaxPaths is the most paths a code.committed event lists.
const MaxPaths = 100

type store struct {
	code.Store
	pub   events.Publisher
	route events.Route
}

// Wrap returns inner with every write published to p under r (Namespace and
// Project; Account is set per event). A nil p returns inner unchanged, and a
// store already wrapped for the same publisher is returned as it is, so a
// layer that wraps twice publishes once.
func Wrap(inner code.Store, p events.Publisher, r events.Route) code.Store {
	if p == nil {
		return inner
	}
	if s, ok := inner.(*store); ok && comparable(p) && comparable(s.pub) && s.pub == p {
		return s
	}
	return &store{Store: inner, pub: p, route: r}
}

func comparable(p events.Publisher) bool { return reflect.TypeOf(p).Comparable() }

// ownerRoute is the route of an event of a worktree owned by owner, and
// false when it must not be published. A GitHub-backed worktree's event is
// shared (no account) whoever owns it: the GitHub sync stamps the claiming
// account as the owner, and the worktree is the project's. Any other
// worktree's event is private to its owner, whatever it is named: a gh_
// worktree a client created before the transport refused gh_ ids has no
// source github, so the id prefix alone never shares anything. An ownerless
// worktree that is not GitHub-backed publishes nothing.
func (s *store) ownerRoute(owner string, githubBacked bool) (events.Route, bool) {
	r := s.route
	switch {
	case githubBacked:
		r.Account = ""
	case owner != "":
		r.Account = owner
	default:
		return r, false
	}
	return r, true
}

// lookup reads the owner of a worktree from the inner store and whether it
// is GitHub-backed.
func (s *store) lookup(ctx context.Context, id string) (owner string, githubBacked bool) {
	wts, err := s.Store.Worktrees(ctx)
	if err != nil {
		return "", false
	}
	for _, w := range wts {
		if w.ID == id {
			return w.Owner, w.GitHubBacked()
		}
	}
	return "", false
}

func (s *store) publish(typ string, r events.Route, subject string, data any, preview any) {
	ce, err := events.Build(events.Spec{Type: typ, Route: r, Subject: subject, At: time.Now(), Data: data, Preview: preview})
	if err != nil {
		slog.Debug("codeevents: event dropped", "type", typ, "error", err)
		return
	}
	s.pub.Publish(ce)
}

type committedData struct {
	Worktree  string   `json:"worktree"`
	Ref       string   `json:"ref"`
	Seq       int64    `json:"seq"`
	SessionID string   `json:"session_id,omitempty"`
	Upserts   int      `json:"upserts"`
	Deletes   int      `json:"deletes"`
	Full      bool     `json:"full"`
	Paths     []string `json:"paths,omitempty"`
	Truncated bool     `json:"truncated"`
}

func (s *store) Commit(ctx context.Context, c code.Change) (int64, error) {
	seq, err := s.Store.Commit(ctx, c)
	if err != nil {
		return seq, err
	}
	// A gh_ worktree's commit is routed by the worktree (looked up, never
	// c.Owner); a client worktree's id can not be GitHub-backed, and its
	// change carries the owner the transport stamped.
	owner, gh := c.Owner, false
	if code.IsGitHubWorktreeID(c.Worktree) {
		owner, gh = s.lookup(ctx, c.Worktree)
	}
	r, ok := s.ownerRoute(owner, gh)
	if !ok {
		return seq, nil
	}
	d := committedData{Worktree: c.Worktree, Ref: c.Ref, Seq: seq, Upserts: len(c.Upserts), Deletes: len(c.Deletes), Full: c.Full}
	if r.Account != "" {
		// Only the owner's private event lists paths and the session.
		d.SessionID = c.SessionID
		for _, e := range c.Upserts {
			if len(d.Paths) == MaxPaths {
				break
			}
			d.Paths = append(d.Paths, e.Path)
		}
		for _, p := range c.Deletes {
			if len(d.Paths) == MaxPaths {
				break
			}
			d.Paths = append(d.Paths, p)
		}
		d.Truncated = len(c.Upserts)+len(c.Deletes) > MaxPaths
	}
	s.publish("cloud.clued.code.committed", r, c.Worktree, d, nil)
	return seq, nil
}

func (s *store) PutWorktree(ctx context.Context, w code.Worktree) error {
	if err := s.Store.PutWorktree(ctx, w); err != nil {
		return err
	}
	r, ok := s.ownerRoute(w.Owner, w.GitHubBacked())
	if !ok {
		return nil
	}
	source := w.Source
	if source == "" {
		source = code.SourceClient
	}
	s.publish("cloud.clued.code.worktree_updated", r, w.ID, struct {
		Worktree      string   `json:"worktree"`
		Source        string   `json:"source"`
		DefaultBranch string   `json:"default_branch,omitempty"`
		Refs          []string `json:"refs,omitempty"`
	}{w.ID, source, w.DefaultBranch, w.Refs}, nil)
	return nil
}

func (s *store) RemoveWorktree(ctx context.Context, id string) error {
	owner, gh := s.lookup(ctx, id)
	if err := s.Store.RemoveWorktree(ctx, id); err != nil {
		return err
	}
	if r, ok := s.ownerRoute(owner, gh); ok {
		s.publish("cloud.clued.code.worktree_removed", r, id, struct {
			Worktree string `json:"worktree"`
		}{id}, nil)
	}
	return nil
}

func (s *store) RemoveRef(ctx context.Context, worktree, ref string) error {
	owner, gh := s.lookup(ctx, worktree)
	if err := s.Store.RemoveRef(ctx, worktree, ref); err != nil {
		return err
	}
	if r, ok := s.ownerRoute(owner, gh); ok {
		s.publish("cloud.clued.code.ref_removed", r, worktree, struct {
			Worktree string `json:"worktree"`
			Ref      string `json:"ref"`
		}{worktree, ref}, nil)
	}
	return nil
}

// activityData is the payload of github.activity: the allow-listed fields of
// code.Event (never the webhook payload), minus the store-assigned Seq.
type activityData struct {
	Kind        string   `json:"kind"`
	Delivery    string   `json:"delivery,omitempty"`
	Worktree    string   `json:"worktree,omitempty"`
	Repo        string   `json:"repo,omitempty"`
	Ref         string   `json:"ref,omitempty"`
	Commit      string   `json:"commit,omitempty"`
	Before      string   `json:"before,omitempty"`
	Commits     int      `json:"commits,omitempty"`
	Forced      bool     `json:"forced,omitempty"`
	Actor       string   `json:"actor,omitempty"`
	PR          int      `json:"pr,omitempty"`
	BaseRef     string   `json:"base_ref,omitempty"`
	BaseCommit  string   `json:"base_commit,omitempty"`
	Merged      bool     `json:"merged,omitempty"`
	MergeCommit string   `json:"merge_commit,omitempty"`
	Name        string   `json:"name,omitempty"`
	Status      string   `json:"status,omitempty"`
	Conclusion  string   `json:"conclusion,omitempty"`
	URL         string   `json:"url,omitempty"`
	DocKind     string   `json:"doc_kind,omitempty"`
	DocID       string   `json:"doc_id,omitempty"`
	Path        string   `json:"path,omitempty"`
	Action      string   `json:"action,omitempty"`
	Problems    []string `json:"problems,omitempty"`
}

func (s *store) AppendEvents(ctx context.Context, evs []code.Event) error {
	if err := s.Store.AppendEvents(ctx, evs); err != nil {
		return err
	}
	shared := s.route
	shared.Account = ""
	for _, e := range evs {
		d := activityData{
			Kind: e.Kind, Delivery: e.Delivery, Worktree: e.Worktree, Repo: e.Repo, Ref: e.Ref, Commit: e.Commit,
			Before: e.Before, Commits: e.Commits, Forced: e.Forced, Actor: e.Actor, PR: e.PR, BaseRef: e.BaseRef,
			BaseCommit: e.BaseCommit, Merged: e.Merged, MergeCommit: e.MergeCommit, Name: e.Name, Status: e.Status,
			Conclusion: e.Conclusion, URL: e.URL, DocKind: e.DocKind, DocID: e.DocID, Path: e.Path, Action: e.Action,
			Problems: e.Problems,
		}
		preview := d
		preview.Problems = nil
		at := e.At
		if at.IsZero() {
			at = time.Now()
		}
		ce, err := events.Build(events.Spec{Type: "cloud.clued.github.activity", Route: shared, Subject: e.Worktree, At: at, Data: d, Preview: preview})
		if err != nil {
			slog.Debug("codeevents: event dropped", "type", "cloud.clued.github.activity", "error", err)
			continue
		}
		s.pub.Publish(ce)
	}
	return nil
}
