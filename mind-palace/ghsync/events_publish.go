package ghsync

// The github topic of the open event protocol (plan 0023): a sync run's
// lifecycle and the installation events as shared events, routed by the
// namespace and project the host maps a claim to (the account is left
// empty). github.activity and the code events come from codeevents.Wrap over
// every code store the service opens; the plan and story events of a docs
// sync come from the palace bus (palace.PublishSynced), so neither is
// published here.

import (
	"context"
	"errors"
	"io/fs"

	"github.com/robbiebyrd/clued/mind-palace/code"
	"github.com/robbiebyrd/clued/mind-palace/code/codeevents"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/ghapp"
	"github.com/robbiebyrd/clued/mind-palace/server/projects"
)

const (
	typeSyncStarted         = events.TypePrefix + "github.sync_started"
	typeSyncCompleted       = events.TypePrefix + "github.sync_completed"
	typeSyncFailed          = events.TypePrefix + "github.sync_failed"
	typeImportQueued        = events.TypePrefix + "github.import_queued"
	typeImportCompleted     = events.TypePrefix + "github.import_completed"
	typeInstallationChanged = events.TypePrefix + "github.installation_changed"
)

// The run of a github.sync_* event.
const (
	RunCode   = "code"
	RunDocs   = "docs"
	RunImport = "import"
)

// Error codes of github.sync_failed: a fixed set, never the error's text,
// which can carry credentialed URLs, file paths and addresses that every
// member of a shared namespace would otherwise read. The detail goes to the
// log.
const (
	ErrCodeGitHubUnavailable = "github_unavailable"
	ErrCodeRateLimited       = "rate_limited"
	ErrCodeNotFound          = "not_found"
	ErrCodeConflict          = "conflict"
	ErrCodeInternal          = "internal"
)

type syncData struct {
	Repo     string `json:"repo"`
	Worktree string `json:"worktree"`
	Ref      string `json:"ref"`
	Run      string `json:"run"`
	Report   any    `json:"report,omitempty"`
	Error    string `json:"error,omitempty"`
}

type codeReport struct {
	Changed int  `json:"changed"`
	Full    bool `json:"full"`
}

type docsReport struct {
	Created   int `json:"created"`
	Updated   int `json:"updated"`
	Conflicts int `json:"conflicts"`
	Archived  int `json:"archived"`
	Problems  int `json:"problems"`
}

type importData struct {
	Repo     string `json:"repo"`
	Worktree string `json:"worktree"`
}

type installationData struct {
	Installation int64  `json:"installation"`
	Action       string `json:"action,omitempty"`
	Repository   int64  `json:"repository"`
}

// wrapCode returns open with every store it returns wrapped by
// codeevents.Wrap under the route the host maps the target and slug to; it
// is open itself without a publisher and a route, and a store the host
// already wrapped with the same publisher is not wrapped twice.
func wrapCode(open CodeOpener, pub events.Publisher, route func(Target, string) events.Route) CodeOpener {
	if pub == nil || route == nil {
		return open
	}
	return func(ctx context.Context, t Target, slug string) (CodeStore, error) {
		cs, err := open(ctx, t, slug)
		if err != nil || cs == nil {
			return cs, err
		}
		return codeevents.Wrap(cs, pub, sharedRoute(route(t, slug), slug)), nil
	}
}

// sharedRoute is r as a shared route: no account, the project defaulting to
// slug.
func sharedRoute(r events.Route, slug string) events.Route {
	r.Account = ""
	if r.Project == "" {
		r.Project = slug
	}
	return r
}

// emit publishes one shared event under the host's route for target and
// slug; it does nothing without a publisher and a route, or when the route
// names no namespace. A failure to build one is logged, never returned.
func (s *Service) emit(target Target, slug, typ string, data any, subject string) {
	if s.events == nil || s.route == nil {
		return
	}
	route := sharedRoute(s.route(target, slug), slug)
	if route.Namespace == "" {
		return
	}
	ev, err := events.Build(events.Spec{Type: typ, Route: route, Subject: subject, At: s.now(), Data: data})
	if err != nil {
		s.log.Warn("ghsync: build event", "type", typ, "error", err)
		return
	}
	s.events.Publish(ev)
}

// begin publishes github.sync_started for a run of this repository and
// returns the function that ends it: sync_completed with report, or
// sync_failed with a code for err (the error's text goes to the log).
func (r *repoRun) begin(run, ref string) func(report any, err error) {
	s := r.s
	if s.events == nil || s.route == nil || run == "" {
		return func(any, error) {}
	}
	d := syncData{Repo: r.st.Name, Worktree: r.worktree(), Ref: ref, Run: run}
	target, wt := r.claim.Target, d.Worktree
	s.emit(target, r.slug(), typeSyncStarted, d, wt)
	return func(report any, err error) {
		slug := r.slug() // the config may have named another project since
		if err != nil {
			d.Error = errorCode(err)
			s.log.Warn("ghsync: sync failed", "run", run, "repository", r.st.Repository, "code", d.Error, "err", err)
			s.emit(target, slug, typeSyncFailed, d, wt)
			return
		}
		d.Report = report
		s.emit(target, slug, typeSyncCompleted, d, wt)
	}
}

// slug is the project slug of the run: the config's once it is read, else
// the one derived from the repository name.
func (r *repoRun) slug() string {
	if r.st.Slug != "" || r.st.Name == "" {
		return r.st.Slug
	}
	return projects.Slug("github.com/" + r.st.Name)
}

// errorCode classifies err into one of the ErrCode constants.
func errorCode(err error) string {
	var api *ghapp.APIError
	switch {
	case errors.Is(err, ghapp.ErrRateLimited):
		return ErrCodeRateLimited
	case errors.Is(err, ghapp.ErrNotFound), errors.Is(err, ghapp.ErrInstallationNotFound),
		errors.Is(err, code.ErrNotFound), errors.Is(err, fs.ErrNotExist):
		return ErrCodeNotFound
	case errors.As(err, &api) && (api.Status == 409 || api.Status == 422):
		return ErrCodeConflict
	case errors.As(err, &api), errors.Is(err, ghapp.ErrUnauthorized), errors.Is(err, ghapp.ErrTooLarge):
		return ErrCodeGitHubUnavailable
	}
	return ErrCodeInternal
}

// pushCodeReport is the report of a code run.
func pushCodeReport(res pushResult) codeReport {
	return codeReport{Changed: len(res.changed), Full: !res.compared}
}

// docsReportOf counts what a docs sync did from its events.
func docsReportOf(rep *DocsReport) docsReport {
	var d docsReport
	if rep == nil {
		return d
	}
	for _, e := range rep.Events {
		switch e.Kind {
		case EventPlanSync:
			switch e.Action {
			case DocsCreated:
				d.Created++
			case DocsUpdated:
				d.Updated++
			case DocsArchived:
				d.Archived++
			}
		case EventPlanSyncConflict:
			d.Conflicts++
		case EventPlanSyncProblem:
			d.Problems++
		}
	}
	return d
}

// announceInstallation publishes installation_changed (and import_queued
// when an import was queued) for each listed repository the host has a claim
// for; an unclaimed one has no namespace to route to and publishes nothing.
func (s *Service) announceInstallation(ctx context.Context, installation int64, action string, repos []ghapp.RepositoryRef, queued bool) {
	if s.events == nil || s.route == nil {
		return
	}
	for _, repo := range repos {
		if repo.ID <= 0 {
			continue
		}
		claim, err := s.Claims.Claim(ctx, installation, repo.ID)
		if err != nil {
			if !errors.Is(err, ErrNotClaimed) {
				s.log.Warn("ghsync: claim for installation event", "installation", installation, "repository", repo.ID, "err", err)
			}
			continue
		}
		// The stored slug follows a remote.project override; the default
		// is derived from the name.
		slug := ""
		if st, err := s.State.Load(ctx, claim.Target, repo.ID); err == nil && st != nil {
			slug = st.Slug
		}
		if slug == "" && repo.FullName != "" {
			slug = projects.Slug("github.com/" + repo.FullName)
		}
		s.emit(claim.Target, slug, typeInstallationChanged, installationData{Installation: installation, Action: action, Repository: repo.ID}, "")
		if queued {
			s.emit(claim.Target, slug, typeImportQueued, installationData{Installation: installation, Repository: repo.ID}, "")
		}
	}
}
