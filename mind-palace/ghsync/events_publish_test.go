package ghsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/code"
	"github.com/robbiebyrd/clued/mind-palace/code/codeevents"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/ghapp"
	"github.com/robbiebyrd/clued/mind-palace/ghapp/ghapptest"
)

// pubCapture is an events.Publisher that stamps like the hub and keeps what
// it was given.
type pubCapture struct {
	mu  sync.Mutex
	evs []events.CloudEvent
}

func (c *pubCapture) Publish(e events.CloudEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e.Seq = int64(len(c.evs) + 1)
	e.Epoch = "7f3c9a1e"
	e.ID = fmt.Sprintf("%s-%d", e.Epoch, e.Seq)
	c.evs = append(c.evs, e)
}

func (c *pubCapture) all() []events.CloudEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]events.CloudEvent(nil), c.evs...)
}

func (c *pubCapture) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.evs = nil
}

func (c *pubCapture) ofType(short string) []events.CloudEvent {
	var out []events.CloudEvent
	for _, e := range c.all() {
		if events.Short(e.Type) == short {
			out = append(out, e)
		}
	}
	return out
}

// shorts lists the short types of the github.sync_* and import events, in order.
func (c *pubCapture) lifecycle() []string {
	var out []string
	for _, e := range c.all() {
		s := events.Short(e.Type)
		if strings.HasPrefix(s, "github.sync_") || strings.HasPrefix(s, "github.import_") {
			out = append(out, s)
		}
	}
	return out
}

func (c *pubCapture) valid(t *testing.T) {
	t.Helper()
	for _, e := range c.all() {
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if err := events.ValidateEvent(raw); err != nil {
			t.Errorf("%s does not validate: %v\n%s", e.Type, err, raw)
		}
	}
}

func dataOf(t *testing.T, e events.CloudEvent) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(e.Data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func hostRoute(target Target, slug string) events.Route {
	return events.Route{Namespace: "ns-" + target.ID, Project: slug}
}

func withEvents(c *pubCapture) codeOpt {
	return func(o *Options) { o.Events, o.Route = c, hostRoute }
}

func TestPushPublishesSyncLifecycle(t *testing.T) {
	c := &pubCapture{}
	env := newCodeEnv(t, withEvents(c))
	env.repo.Commit("main", "init", ghapptest.Put("a.txt", "a"))
	env.importRepo()
	c.reset()

	env.push("main", ghapptest.Put("b.txt", "b"))
	if got := strings.Join(c.lifecycle(), ","); got != "github.sync_started,github.sync_completed" {
		t.Fatalf("lifecycle = %s", got)
	}
	started, done := c.ofType("github.sync_started")[0], c.ofType("github.sync_completed")[0]
	for _, e := range []events.CloudEvent{started, done} {
		if e.Route.Account != "" || e.Route.Namespace != "ns-"+codeTarget.ID || e.Route.Project != codeSlug {
			t.Errorf("route = account %q namespace %q project %q", e.Route.Account, e.Route.Namespace, e.Route.Project)
		}
	}
	d := dataOf(t, done)
	if d["run"] != "code" || d["ref"] != "main" || d["worktree"] != env.worktree() || d["repo"] != "octo/app" {
		t.Errorf("completed data = %v", d)
	}
	rep, _ := d["report"].(map[string]any)
	if rep["changed"] != float64(1) || rep["full"] != false {
		t.Errorf("report = %v", rep)
	}
	c.valid(t)

	// The failure path: the store cannot be opened.
	c.reset()
	env.codeErr = errors.New("open: refused")
	env.f.ResetRequests()
	before := env.repo.Head("main")
	after := env.repo.Commit("main", "more", ghapptest.Put("c.txt", "c"))
	if err := env.svc.Handle(context.Background(), env.delivery(env.repo.PushEvent("main", before, after))); err == nil {
		t.Fatal("Handle succeeded without a store")
	}
	if got := strings.Join(c.lifecycle(), ","); got != "github.sync_started,github.sync_failed" {
		t.Fatalf("failure lifecycle = %s", got)
	}
	if d := dataOf(t, c.ofType("github.sync_failed")[0]); d["error"] != "internal" || d["run"] != "code" {
		t.Errorf("failed data = %v", d)
	}
	c.valid(t)
}

func TestSyncFailedCarriesNoSecrets(t *testing.T) {
	c := &pubCapture{}
	env := newCodeEnv(t, withEvents(c))
	env.repo.Commit("main", "init", ghapptest.Put("a.txt", "a"))
	env.importRepo()
	c.reset()
	tok := "gh" + "s_" + strings.Repeat("A", 36)
	pat := "gh" + "p_" + strings.Repeat("b", 36)
	env.codeErr = errors.New("git clone https://x-access-token:" + tok + "@github.com/octo/app.git failed: token " + pat + " at /var/lib/clued/ns/1/repo 10.0.0.7:5432")
	before := env.repo.Head("main")
	after := env.repo.Commit("main", "more", ghapptest.Put("c.txt", "c"))
	_ = env.svc.Handle(context.Background(), env.delivery(env.repo.PushEvent("main", before, after)))
	if len(c.ofType("github.sync_failed")) != 1 {
		t.Fatalf("no sync_failed: %v", c.lifecycle())
	}
	for _, e := range c.all() {
		raw, _ := json.Marshal(e)
		for _, bad := range []string{tok, pat, "ghs_", "ghp_", "x-access-token", "github.com/octo/app.git", "/var/lib", "10.0.0.7"} {
			if strings.Contains(string(raw), bad) {
				t.Errorf("%s carries %q: %s", e.Type, bad, raw)
			}
		}
	}
}

func TestErrorCodes(t *testing.T) {
	rl := &ghapp.APIError{Status: 403, RateLimited: true}
	cases := []struct {
		err  error
		want string
	}{
		{rl, "rate_limited"},
		{fmt.Errorf("wrap: %w", ghapp.ErrRateLimited), "rate_limited"},
		{fmt.Errorf("x: %w", ghapp.ErrNotFound), "not_found"},
		{ghapp.ErrInstallationNotFound, "not_found"},
		{fmt.Errorf("x: %w", code.ErrNotFound), "not_found"},
		{&ghapp.APIError{Status: 502}, "github_unavailable"},
		{ghapp.ErrUnauthorized, "github_unavailable"},
		{&ghapp.APIError{Status: 409}, "conflict"},
		{errors.New("boom https://x-access-token:abc@github.com/o/r"), "internal"},
	}
	for _, tc := range cases {
		if got := errorCode(tc.err); got != tc.want {
			t.Errorf("errorCode(%v) = %s, want %s", tc.err, got, tc.want)
		}
	}
}

func TestInstallationEventsPerClaimedRepository(t *testing.T) {
	c := &pubCapture{}
	env := newCodeEnv(t, withEvents(c))
	env.repo.Commit("main", "init", ghapptest.Put("a.txt", "a"))
	inst, _ := env.f.Installation(env.inst)
	const unclaimed int64 = 999001
	ev := &ghapp.InstallationEvent{Action: "created", Installation: inst, Repositories: []ghapp.RepositoryRef{
		{ID: env.repo.ID(), FullName: "octo/app"}, {ID: unclaimed, FullName: "octo/other"}}}
	if err := env.svc.Handle(context.Background(), env.delivery(ev)); err != nil {
		t.Fatal(err)
	}
	for _, short := range []string{"github.installation_changed", "github.import_queued"} {
		got := c.ofType(short)
		if len(got) != 1 {
			t.Fatalf("%s published %d times, want 1", short, len(got))
		}
		d := dataOf(t, got[0])
		if d["repository"] != float64(env.repo.ID()) || d["installation"] != float64(env.inst) {
			t.Errorf("%s data = %v", short, d)
		}
		if got[0].Route.Account != "" || got[0].Route.Namespace != "ns-"+codeTarget.ID || got[0].Route.Project != codeSlug {
			t.Errorf("%s route = %q %q %q", short, got[0].Route.Account, got[0].Route.Namespace, got[0].Route.Project)
		}
	}
	if d := dataOf(t, c.ofType("github.installation_changed")[0]); d["action"] != "created" {
		t.Errorf("action = %v", d["action"])
	}
	c.valid(t)

	// A repositories_added delivery announces and queues the same way.
	c.reset()
	ev2 := &ghapp.InstallationRepositoriesEvent{Action: "added", Installation: inst, RepositoriesAdded: []ghapp.RepositoryRef{{ID: env.repo.ID()}}}
	if err := env.svc.Handle(context.Background(), env.delivery(ev2)); err != nil {
		t.Fatal(err)
	}
	if len(c.ofType("github.installation_changed")) != 1 || len(c.ofType("github.import_queued")) != 1 {
		t.Errorf("repositories added: %v", c.all())
	}
}

func TestImportPublishesCompleted(t *testing.T) {
	c := &pubCapture{}
	env := newCodeEnv(t, withEvents(c))
	env.repo.Commit("main", "init", ghapptest.Put("a.txt", "a"))
	env.importRepo()
	// The import's own run wraps the docs run it performs.
	var got []string
	for _, e := range c.all() {
		s := events.Short(e.Type)
		if strings.HasPrefix(s, "github.import_") || (strings.HasPrefix(s, "github.sync_") && dataOf(t, e)["run"] == "import") {
			got = append(got, s)
		}
	}
	if strings.Join(got, ",") != "github.sync_started,github.sync_completed,github.import_completed" {
		t.Fatalf("import lifecycle = %v", got)
	}
	if d := dataOf(t, c.ofType("github.sync_started")[0]); d["run"] != "import" || d["worktree"] != env.worktree() {
		t.Errorf("started = %v", d)
	}
	c.valid(t)
}

func TestDocsActivityPublishes(t *testing.T) {
	c := &pubCapture{}
	env := newCodeEnv(t, withEvents(c))
	env.repo.Commit("main", "init", ghapptest.Put("a.txt", "a"))
	env.importRepo()
	c.reset()
	planPath, plan := planFile("0001-aaa", "First plan", "2026-10-02T10:00:00.000Z")
	env.push("main", ghapptest.Put(planPath, plan))

	var kinds []string
	for _, e := range c.ofType("github.activity") {
		kinds = append(kinds, dataOf(t, e)["kind"].(string))
	}
	if !contains(kinds, code.EventPlanSync) || !contains(kinds, code.EventPush) {
		t.Errorf("activity kinds = %v", kinds)
	}
	var docs []string
	for _, e := range c.all() {
		if s := events.Short(e.Type); strings.HasPrefix(s, "github.sync_") && dataOf(t, e)["run"] == "docs" {
			docs = append(docs, s)
		}
	}
	if strings.Join(docs, ",") != "github.sync_started,github.sync_completed" {
		t.Errorf("docs lifecycle = %v", docs)
	}
	for _, e := range c.ofType("github.sync_completed") {
		if d := dataOf(t, e); d["run"] == "docs" {
			if rep, _ := d["report"].(map[string]any); rep["created"] != float64(1) {
				t.Errorf("docs report = %v", rep)
			}
		}
	}
	c.valid(t)
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestActivityAndCommitsPublishedOnce(t *testing.T) {
	c := &pubCapture{}
	env := newCodeEnv(t, func(o *Options) {
		o.Events, o.Route = c, hostRoute
		// The host's opener wraps its own stores with the same publisher.
		inner := o.Code
		o.Code = func(ctx context.Context, tg Target, slug string) (CodeStore, error) {
			s, err := inner(ctx, tg, slug)
			if err != nil {
				return nil, err
			}
			return codeevents.Wrap(s, c, hostRoute(tg, slug)), nil
		}
	})
	env.repo.Commit("main", "init", ghapptest.Put("a.txt", "a"))
	env.importRepo()
	c.reset()
	env.push("main", ghapptest.Put("b.txt", "b"))
	if n := len(c.ofType("code.committed")); n != 1 {
		t.Errorf("code.committed published %d times", n)
	}
	n := 0
	for _, e := range c.ofType("github.activity") {
		if dataOf(t, e)["kind"] == code.EventPush {
			n++
		}
	}
	if n != 1 {
		t.Errorf("push activity published %d times", n)
	}
}

func TestNoPublisherNoEvents(t *testing.T) {
	for name, opt := range map[string]codeOpt{
		"neither":    func(*Options) {},
		"no route":   func(o *Options) { o.Events = &pubCapture{} },
		"no publish": func(o *Options) { o.Route = hostRoute },
	} {
		t.Run(name, func(t *testing.T) {
			var c *pubCapture
			env := newCodeEnv(t, opt, func(o *Options) {
				if p, ok := o.Events.(*pubCapture); ok {
					c = p
				}
			})
			env.repo.Commit("main", "init", ghapptest.Put("a.txt", "a"))
			env.importRepo()
			env.push("main", ghapptest.Put("b.txt", "b"))
			inst, _ := env.f.Installation(env.inst)
			ev := &ghapp.InstallationEvent{Action: "created", Installation: inst, Repositories: []ghapp.RepositoryRef{{ID: env.repo.ID()}}}
			if err := env.svc.Handle(context.Background(), env.delivery(ev)); err != nil {
				t.Fatal(err)
			}
			if c != nil && len(c.all()) != 0 {
				t.Errorf("published %d events without a route", len(c.all()))
			}
		})
	}
}

// Every type the package emits builds and validates.
func TestEmittedEventsValidate(t *testing.T) {
	c := &pubCapture{}
	s := &Service{events: c, route: hostRoute, now: time.Now, log: slog.Default()}
	s.emit(codeTarget, codeSlug, typeSyncStarted, syncData{Repo: "octo/app", Worktree: "gh_1", Ref: "main", Run: RunCode}, "gh_1")
	s.emit(codeTarget, codeSlug, typeSyncCompleted, syncData{Repo: "octo/app", Worktree: "gh_1", Ref: "main", Run: RunDocs, Report: docsReport{Created: 1}}, "gh_1")
	for _, code := range []string{ErrCodeGitHubUnavailable, ErrCodeRateLimited, ErrCodeNotFound, ErrCodeConflict, ErrCodeInternal} {
		s.emit(codeTarget, codeSlug, typeSyncFailed, syncData{Repo: "octo/app", Worktree: "gh_1", Ref: "main", Run: RunImport, Error: code}, "gh_1")
	}
	s.emit(codeTarget, codeSlug, typeImportQueued, installationData{Installation: 1, Repository: 2}, "")
	s.emit(codeTarget, codeSlug, typeImportCompleted, importData{Repo: "octo/app", Worktree: "gh_1"}, "gh_1")
	s.emit(codeTarget, codeSlug, typeInstallationChanged, installationData{Installation: 1, Action: "created", Repository: 2}, "")
	if n := len(c.all()); n != 10 {
		t.Fatalf("emitted %d events, want 10 (a type failed to build)", n)
	}
	c.valid(t)
}

func TestFailureBeforeConfigIsPublished(t *testing.T) {
	c := &pubCapture{}
	env := newCodeEnv(t, withEvents(c))
	env.repo.Commit("main", "init", ghapptest.Put("a.txt", "a"))
	env.f.RateLimitNext("/repos/octo/app/branches", time.Hour, 1)
	if _, err := env.jobs.Enqueue(context.Background(), Job{Kind: JobImport, Installation: env.inst, Repository: env.repo.ID()}); err != nil {
		t.Fatal(err)
	}
	env.run()
	failed := c.ofType("github.sync_failed")
	if len(failed) != 1 {
		t.Fatalf("sync_failed published %d times: %v", len(failed), c.lifecycle())
	}
	if d := dataOf(t, failed[0]); d["error"] != "rate_limited" || d["run"] != "import" {
		t.Errorf("data = %v", d)
	}
	if r := failed[0].Route; r.Namespace != "ns-"+codeTarget.ID || r.Project != codeSlug {
		t.Errorf("route = %+v", r)
	}
	c.valid(t)
}
