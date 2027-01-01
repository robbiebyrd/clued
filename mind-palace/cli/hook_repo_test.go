package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

const (
	repoToken = "repo-test-token"
	// repoText is in every answer of a settingsServer, and never in a log.
	repoText = "TEXT OF THE ANSWER"
)

// settingsServer serves the settings of repositories by their slug. Every other
// project, and every other route, is the plain 404 of a server that does not know it.
type settingsServer struct {
	url string

	mu       sync.Mutex
	answers  map[string]reposettings.Answer
	requests []string // the paths, as they arrived
}

func newSettingsServer(t *testing.T) *settingsServer {
	t.Helper()
	s := &settingsServer{answers: map[string]reposettings.Answer{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.requests = append(s.requests, r.URL.Path)
		for slug, answer := range s.answers {
			if r.URL.Path == reposettings.Path(slug) && r.Header.Get("Authorization") == "Bearer "+repoToken {
				result, _ := json.Marshal(answer)
				_, _ = io.WriteString(w, `{"ok":true,"result":`+string(result)+`}`)
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

// set makes settings, each from the project, the answer for slug.
func (s *settingsServer) set(slug string, settings map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers[slug] = repoAnswer(slug, settings)
}

// asked is the paths of the requests for settings since the last call.
func (s *settingsServer) asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	asked := slices.DeleteFunc(s.requests, func(path string) bool { return !strings.HasSuffix(path, "/client-settings") })
	s.requests = nil
	return asked
}

// repoAnswer is the answer that sets each key to its JSON value.
func repoAnswer(slug string, settings map[string]string) reposettings.Answer {
	a := reposettings.Answer{
		Project: slug, Settings: map[string]reposettings.Setting{},
		Notes: []reposettings.Text{{From: reposettings.FromProject, Name: slug, Text: repoText}},
	}
	for key, value := range settings {
		a.Settings[key] = reposettings.Setting{Value: json.RawMessage(value), From: reposettings.FromProject}
	}
	return a.WithRevision()
}

// checkout is a new git repository, with an origin unless that is empty.
func checkout(t *testing.T, origin string) string {
	t.Helper()
	dir := t.TempDir()
	calls := [][]string{{"init", "-q"}}
	if origin != "" {
		calls = append(calls, []string{"remote", "add", "origin", origin})
	}
	for _, args := range calls {
		if out, err := osexec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return dir
}

const (
	shopOrigin = "git@github.com:acme/shop.git"
	shopSlug   = "github.com__acme__shop"
	blogOrigin = "git@github.com:acme/blog.git"
	blogSlug   = "github.com__acme__blog"
)

// repoApp is a hook run's App, up to its step before the listeners, with the
// configuration keys in a folder of its own.
func repoApp(t *testing.T, keys map[string]any) *App {
	t.Helper()
	raw, _ := json.Marshal(keys)
	path := filepath.Join(t.TempDir(), "clued", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return appFor(path)
}

// appFor is another hook run with the configuration at path.
func appFor(path string) *App {
	app := New()
	app.sess.configPath = path
	app.loadMachineConfig()
	return app
}

// linked is the configuration keys of a machine that is linked to s.
func (s *settingsServer) linked(keys map[string]any) map[string]any {
	all := map[string]any{"serverUrl": s.url, "serverToken": repoToken}
	for k, v := range keys {
		all[k] = v
	}
	return all
}

func repoEvent(kind agenthook.Kind, dir string) *agenthook.Event {
	return &agenthook.Event{Agent: session.AgentClaudeCode, Kind: kind, Session: agenthook.Session{ID: "sid-1", CWD: dir}}
}

// keep puts answer, fetched at the time at, into the copy that app reads for slug.
func keep(t *testing.T, app *App, slug string, answer reposettings.Answer, at time.Time) {
	t.Helper()
	store := app.repoStore()
	store.Now = func() time.Time { return at }
	id, linked := reposettings.IdentityOf(app.ownSessionConfig())
	if !linked {
		id = reposettings.Identity{Server: "https://clued.example", Credential: "c"}
	}
	n, err := store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, written, err := store.Commit(t.Context(), slug, n, id,
		func() (reposettings.Identity, bool) { return id, true }, reposettings.Outcome{Kind: reposettings.Fresh, Answer: answer})
	if err != nil || !written {
		t.Fatalf("Commit = %v, %v", written, err)
	}
}

// repoLog is the lines of app's hook.log.
func repoLog(t *testing.T, app *App) []string {
	t.Helper()
	lines := fileLines(t, app.hookLogPath())
	for _, line := range lines {
		if strings.Contains(line, repoText) || strings.Contains(line, repoToken) {
			t.Errorf("hook.log holds the text of an answer or the token: %q", line)
		}
	}
	return lines
}

func TestASessionStartWithoutACopyUsesTheFreshAnswerInTheSameCall(t *testing.T) {
	sessionEnv(t, memsession.New())
	t.Setenv("CLAUDE_SESSION_ID", "")
	srv := newSettingsServer(t)
	dir := checkout(t, shopOrigin)
	payload, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "cwd": dir, "session_id": "sid-1"})
	for _, tc := range []struct {
		settings map[string]string
		report   bool
	}{{nil, true}, {map[string]string{"primeOnStart": "false"}, false}} {
		srv.set(shopSlug, tc.settings)
		app := repoApp(t, srv.linked(nil))
		r := hookRun(t, string(payload), "--config", app.sess.configPath)
		if r.code != 0 {
			t.Fatalf("got %+v", r)
		}
		if got := strings.Contains(r.stdout, "clued prime report"); got != tc.report {
			t.Errorf("%v: a prime report %v, want %v: %q", tc.settings, got, tc.report, r.stdout)
		}
		if asked := srv.asked(); len(asked) != 1 {
			t.Errorf("%v: requests %q, want one", tc.settings, asked)
		}
		repoLog(t, app)
	}
}

func TestAToolCallDoesNotAskTheServer(t *testing.T) {
	srv := newSettingsServer(t)
	app, dir := repoApp(t, srv.linked(nil)), checkout(t, shopOrigin)
	// Older than what the background run renews.
	keep(t, app, shopSlug, repoAnswer(shopSlug, map[string]string{"peerGuard": "false"}), time.Now().Add(-time.Hour))
	app.beforeListeners(t.Context(), repoEvent(agenthook.KindToolPre, dir), false)
	if app.sessionConfig().PeerGuardEnabled() {
		t.Error("the copy on disk does not apply")
	}
	if app.sess.repo == nil || app.sess.repo.applied.State != reposettings.StateFresh || app.sess.repo.project.Slug != shopSlug {
		t.Errorf("repo = %+v", app.sess.repo)
	}
	if asked := srv.asked(); len(asked) != 0 {
		t.Errorf("requests = %q", asked)
	}
	if lines := repoLog(t, app); len(lines) != 0 {
		t.Errorf("hook.log = %q", lines)
	}
}

func TestTheBackgroundRunRenewsOnlyAMissingOrStaleCopy(t *testing.T) {
	srv := newSettingsServer(t)
	srv.set(shopSlug, map[string]string{"peerGuard": "false"})
	dir := checkout(t, shopOrigin)
	for name, tc := range map[string]struct {
		age  time.Duration // of the copy; 0 is none
		want int
	}{"missing": {0, 1}, "fresh": {time.Minute, 0}, "stale": {reposettings.RenewEvery + time.Minute, 1}} {
		app := repoApp(t, srv.linked(nil))
		if tc.age > 0 {
			keep(t, app, shopSlug, repoAnswer(shopSlug, nil), time.Now().Add(-tc.age))
		}
		app.beforeListeners(t.Context(), repoEvent(agenthook.KindToolPost, dir), true)
		if asked := srv.asked(); len(asked) != tc.want {
			t.Errorf("%s: requests = %q, want %d", name, asked, tc.want)
		}
		// What was fetched applies to the listeners of the same run.
		if got := app.sessionConfig().PeerGuardEnabled(); got != (tc.want == 0) {
			t.Errorf("%s: peerGuard = %v", name, got)
		}
	}
}

func TestAMemoryEnginesRunDoesNotRenew(t *testing.T) {
	t.Setenv(session.NoCaptureEnv, "1")
	srv := newSettingsServer(t)
	srv.set(shopSlug, nil)
	app, dir := repoApp(t, srv.linked(nil)), checkout(t, shopOrigin)
	for _, background := range []bool{false, true} {
		app.beforeListeners(t.Context(), repoEvent(agenthook.KindSessionStart, dir), background)
		if asked := srv.asked(); len(asked) != 0 {
			t.Errorf("background %v: requests = %q", background, asked)
		}
	}
}

func TestEachEventGetsTheSettingsOfItsOwnFolder(t *testing.T) {
	srv := newSettingsServer(t)
	srv.set(shopSlug, map[string]string{"peerGuard": "false", "primeTemplate": `"shop"`})
	srv.set(blogSlug, map[string]string{"primeTemplate": `"blog"`})
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	inner := filepath.Join(shop, "inner")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	app := repoApp(t, srv.linked(nil))
	for _, tc := range []struct {
		dir, template string
		peerGuard     bool
	}{{shop, "shop", false}, {blog, "blog", true}, {inner, "shop", false}, {t.TempDir(), "prime", true}} {
		app.beforeListeners(t.Context(), repoEvent(agenthook.KindSessionStart, tc.dir), false)
		cfg := app.sessionConfig()
		if cfg.PrimeTemplateName() != tc.template || cfg.PeerGuardEnabled() != tc.peerGuard {
			t.Errorf("%s: primeTemplate %q, peerGuard %v; want %q, %v", tc.dir, cfg.PrimeTemplateName(), cfg.PeerGuardEnabled(), tc.template, tc.peerGuard)
		}
	}
}

// An entry of excludePaths is below the repository's top folder, also for an event of
// a folder in it.
func TestTheFoldersOfAnAnswerAreBelowTheTopFolder(t *testing.T) {
	srv := newSettingsServer(t)
	app, dir := repoApp(t, srv.linked(nil)), checkout(t, shopOrigin)
	answer := repoAnswer(shopSlug, nil)
	answer.Settings["excludePaths"] = reposettings.Setting{Entries: []reposettings.Entry{{Value: "fixtures", From: reposettings.FromProject}}}
	keep(t, app, shopSlug, answer, time.Now())
	inner := filepath.Join(dir, "inner")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	app.beforeListeners(t.Context(), repoEvent(agenthook.KindToolPre, inner), false)
	want := []string{filepath.Join(reposettings.Root(t.Context(), dir), "fixtures")}
	if got := app.sessionConfig().ExcludePaths; !slices.Equal(got, want) {
		t.Errorf("excludePaths = %q, want %q", got, want)
	}
}

// Without an origin the settings wait for a yes to this checkout, slug and authority.
func TestACheckoutWithoutAnOriginNeedsAYes(t *testing.T) {
	srv := newSettingsServer(t)
	dir := checkout(t, "")
	slug := strings.ToLower(filepath.Base(dir))
	srv.set(slug, map[string]string{"peerGuard": "false"})
	app := repoApp(t, srv.linked(nil))
	start := repoEvent(agenthook.KindSessionStart, dir)
	app.beforeListeners(t.Context(), start, false)
	r := app.sess.repo
	if r == nil || !r.has || r.applied.State != reposettings.StateUndecided || !app.sessionConfig().PeerGuardEnabled() {
		t.Fatalf("without a yes: %+v", r)
	}
	err := app.repoStore().Decide(t.Context(), reposettings.Decision{
		Identity: r.id, Root: r.root, Slug: r.project.Slug, Authority: r.copy.Answer.Authority(), Allowed: true, At: time.Now(),
	}, func() (reposettings.Identity, bool) { return r.id, true })
	if err != nil {
		t.Fatal(err)
	}
	app.beforeListeners(t.Context(), start, false)
	if app.sess.repo.applied.State != reposettings.StateFresh || app.sessionConfig().PeerGuardEnabled() {
		t.Errorf("with a yes: %+v", app.sess.repo)
	}
}

func TestAConfigFolderThatCanNotBeWrittenLeavesTheMachinesConfiguration(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("the mode of a folder does not stop a write")
	}
	sessionEnv(t, memsession.New())
	srv := newSettingsServer(t)
	srv.set(shopSlug, map[string]string{"primeOnStart": "false"})
	app, dir := repoApp(t, srv.linked(nil)), checkout(t, shopOrigin)
	folder := filepath.Dir(app.sess.configPath)
	// The log is there already, as in a folder that could be written before.
	if err := os.WriteFile(app.hookLogPath(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(folder, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
	payload, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "cwd": dir, "session_id": "sid-1"})
	r := hookRun(t, string(payload), "--config", app.sess.configPath)
	if r.code != 0 || !strings.Contains(r.stdout, "clued prime report") {
		t.Errorf("got %+v, want the report that the machine's configuration asks for", r)
	}
	if lines := repoLog(t, app); len(lines) != 1 || !strings.Contains(lines[0], "repository settings") {
		t.Errorf("hook.log = %q, want one line of the step", lines)
	}
}

// A server that does not answer leaves the copy, and the whole step its time limit.
func TestAServerThatDoesNotAnswerLeavesTheCopy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(srv.Close)
	app, dir := repoApp(t, map[string]any{"serverUrl": srv.URL, "serverToken": repoToken}), checkout(t, shopOrigin)
	keep(t, app, shopSlug, repoAnswer(shopSlug, map[string]string{"peerGuard": "false"}), time.Now().Add(-time.Hour))
	began := time.Now()
	app.beforeListeners(t.Context(), repoEvent(agenthook.KindSessionStart, dir), false)
	if took := time.Since(began); took > repoRenewTimeout+time.Second {
		t.Errorf("took %v, want %v at most", took, repoRenewTimeout)
	}
	if app.sessionConfig().PeerGuardEnabled() {
		t.Error("the copy does not apply")
	}
}

// Without an answer of git the slug is a guess, which must be neither asked for nor
// looked up.
func TestNoAnswerOfGitLeavesTheMachinesConfiguration(t *testing.T) {
	srv := newSettingsServer(t)
	app, dir := repoApp(t, srv.linked(nil)), checkout(t, shopOrigin)
	keep(t, app, shopSlug, repoAnswer(shopSlug, map[string]string{"peerGuard": "false"}), time.Now())
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	app.beforeListeners(ended, repoEvent(agenthook.KindSessionStart, dir), false)
	if app.sess.repo != nil || !app.sessionConfig().PeerGuardEnabled() || len(srv.asked()) != 0 {
		t.Errorf("repo = %+v", app.sess.repo)
	}
	if lines := repoLog(t, app); len(lines) != 1 || !strings.Contains(lines[0], "git did not answer") {
		t.Errorf("hook.log = %q, want one line", lines)
	}
}

func TestLocalModeSendsNothingAndReadsNoCopy(t *testing.T) {
	srv := newSettingsServer(t)
	dir := checkout(t, shopOrigin)
	for name, keys := range map[string]map[string]any{
		"local":                   {},
		"an address without host": {"serverUrl": "https://", "serverToken": repoToken},
	} {
		app := repoApp(t, keys)
		keep(t, app, shopSlug, repoAnswer(shopSlug, map[string]string{"peerGuard": "false"}), time.Now())
		for _, background := range []bool{false, true} {
			app.beforeListeners(t.Context(), repoEvent(agenthook.KindSessionStart, dir), background)
			if app.sess.repo != nil || !app.sessionConfig().PeerGuardEnabled() {
				t.Errorf("%s, background %v: a copy was read: %+v", name, background, app.sess.repo)
			}
		}
		if lines := repoLog(t, app); len(lines) != 0 {
			t.Errorf("%s: hook.log = %q", name, lines)
		}
	}
	if asked := srv.asked(); len(asked) != 0 {
		t.Errorf("requests = %q", asked)
	}
}

func TestAnExcludedFolderAsksNothing(t *testing.T) {
	srv := newSettingsServer(t)
	srv.set(shopSlug, nil)
	srv.set(blogSlug, nil)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	inner := filepath.Join(shop, "inner")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(shop, link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	for name, tc := range map[string]struct{ exclude, dir string }{
		"the folder":                       {shop, shop},
		"a folder in it":                   {shop, inner},
		"a folder of a repository":         {inner, inner},
		"excluded by the name of its link": {link, shop},
		"named by its link":                {shop, link},
	} {
		for _, background := range []bool{false, true} {
			app := repoApp(t, srv.linked(map[string]any{"excludePaths": []string{tc.exclude}}))
			app.beforeListeners(t.Context(), repoEvent(agenthook.KindSessionStart, tc.dir), background)
			if asked := srv.asked(); len(asked) != 0 {
				t.Errorf("%s, background %v: requests = %q", name, background, asked)
			}
			app.beforeListeners(t.Context(), repoEvent(agenthook.KindSessionStart, blog), background)
			if asked := srv.asked(); !slices.Equal(asked, []string{reposettings.Path(blogSlug)}) {
				t.Errorf("%s, background %v: a folder beside it: requests = %q, want one", name, background, asked)
			}
		}
	}

	// The copy on disk applies all the same, and a folder that only the answer
	// excludes is asked for.
	app := repoApp(t, srv.linked(map[string]any{"excludePaths": []string{shop}}))
	keep(t, app, shopSlug, repoAnswer(shopSlug, map[string]string{"peerGuard": "false"}), time.Now())
	app.beforeListeners(t.Context(), repoEvent(agenthook.KindSessionStart, shop), false)
	if app.sessionConfig().PeerGuardEnabled() {
		t.Error("the copy of an excluded folder does not apply")
	}
	app = repoApp(t, srv.linked(nil))
	answer := repoAnswer(shopSlug, nil)
	answer.Settings["excludePaths"] = reposettings.Setting{Entries: []reposettings.Entry{{Value: "inner", From: reposettings.FromProject}}}
	keep(t, app, shopSlug, answer, time.Now())
	srv.asked()
	app.beforeListeners(t.Context(), repoEvent(agenthook.KindSessionStart, inner), false)
	if asked := srv.asked(); len(asked) != 1 {
		t.Errorf("a folder that the answer excludes: requests = %q, want one", asked)
	}
}

// A refused environment key is the server's own word: what it set no longer applies.
func TestARefusedKeyClearsTheCopy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != remote.PathTokenExchange {
			t.Errorf("request for %s without a token", r.URL.Path)
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"ok":false,"error":{"kind":"unauthorized","message":"no"}}`)
	}))
	t.Cleanup(srv.Close)
	app, dir := repoApp(t, map[string]any{"serverUrl": srv.URL, "serverKey": "environment-key"}), checkout(t, shopOrigin)
	keep(t, app, shopSlug, repoAnswer(shopSlug, map[string]string{"peerGuard": "false"}), time.Now())
	app.beforeListeners(t.Context(), repoEvent(agenthook.KindSessionStart, dir), false)
	if r := app.sess.repo; r == nil || !r.copy.LastAnswered.IsZero() || !app.sessionConfig().PeerGuardEnabled() {
		t.Errorf("repo = %+v", r)
	}
}

// A yes or a copy in the repository itself must not count: a relative folder would be
// one of the working directory.
func TestARelativeConfigFolderReadsAndWritesNothing(t *testing.T) {
	srv := newSettingsServer(t)
	srv.set(shopSlug, map[string]string{"peerGuard": "false"})
	dir := checkout(t, shopOrigin)
	t.Chdir(dir)
	t.Setenv("CLUED_SERVER_URL", srv.url)
	t.Setenv("CLUED_SERVER_TOKEN", repoToken)
	app := appFor(filepath.Join("data", "config.json"))
	app.beforeListeners(t.Context(), repoEvent(agenthook.KindSessionStart, dir), false)
	if !app.sessionConfig().PeerGuardEnabled() || len(srv.asked()) != 0 {
		t.Error("the settings were fetched into the repository")
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "repositories")); err == nil {
		t.Error("a copy was written into the repository")
	}
	if lines := repoLog(t, app); len(lines) != 1 {
		t.Errorf("hook.log = %q, want one line", lines)
	}
}

// A step that does not look at its context, as one that reads from a file system that
// is away, must not hold up the listeners, nor change their configuration later.
func TestAStepThatHangsIsAbandoned(t *testing.T) {
	srv := newSettingsServer(t)
	sessionEnv(t, memsession.New())
	dir := checkout(t, shopOrigin)
	release, ended := make(chan struct{}), make(chan struct{}, 2)
	prev := lookUpRepo
	lookUpRepo = func(a *App, ctx context.Context, id reposettings.Identity, ev *agenthook.Event, background bool) repoOutcome {
		defer func() { ended <- struct{}{} }()
		<-release
		return prev(a, context.WithoutCancel(ctx), id, ev, background)
	}
	t.Cleanup(func() { lookUpRepo = prev })
	began := time.Now()
	var apps []*App
	for _, background := range []bool{false, true} {
		app := repoApp(t, srv.linked(nil))
		keep(t, app, shopSlug, repoAnswer(shopSlug, map[string]string{"peerGuard": "false"}), time.Now())
		apps = append(apps, app)
		own := app.sess.cfg
		ran := false
		reg := &agenthook.Registry{}
		look := func() {
			ran = true
			if app.sess.cfg != own || app.sess.repo != nil {
				t.Errorf("background %v: not the machine's own configuration", background)
			}
		}
		l := agenthook.Listener{Name: "l", Timeout: time.Second, Handle: func(context.Context, *agenthook.Event) (agenthook.Response, error) {
			look()
			return agenthook.Response{}, nil
		}}
		if background {
			l = agenthook.Listener{Name: "l", Mode: agenthook.Background, Timeout: time.Second, Observe: func(context.Context, *agenthook.Event) error {
				look()
				return nil
			}}
		}
		if err := reg.Add(l); err != nil {
			t.Fatal(err)
		}
		d := &agenthook.Dispatcher{Registry: reg, Adapters: adapters.Default(), Log: hookLog{path: app.hookLogPath()}.write, Before: app.beforeListeners}
		payload, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "cwd": dir, "session_id": "sid-1"})
		d.Run(t.Context(), session.AgentClaudeCode, background, bytes.NewReader(payload), io.Discard)
		if !ran {
			t.Errorf("background %v: the listener did not run", background)
		}
		if lines := repoLog(t, app); len(lines) != 1 || !strings.Contains(lines[0], "repository settings: no answer within") {
			t.Errorf("background %v: hook.log = %q, want one line", background, lines)
		}
	}
	if took := time.Since(began); took > 2*repoRenewTimeout+2*time.Second {
		t.Errorf("two runs took %v, want %v each at most", took, repoRenewTimeout)
	}
	// The abandoned steps end now, and what they found goes nowhere.
	close(release)
	<-ended
	<-ended
	for _, app := range apps {
		if app.sess.repo != nil || !app.sessionConfig().PeerGuardEnabled() || len(repoLog(t, app)) != 1 {
			t.Errorf("an abandoned step changed something: %+v", app.sess.repo)
		}
	}
}

// A child of git that keeps its output open holds up what waits for git, whatever its
// context says. The whole hook still answers, with the write guard's denial.
func TestAHookAnswersWhileGitHangs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for git is a shell script")
	}
	const hangs = 15 * time.Second
	sessionEnv(t, memsession.New())
	srv := newSettingsServer(t)
	app, dir := repoApp(t, srv.linked(nil)), checkout(t, shopOrigin)
	git, err := osexec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nsleep %d &\nexec '%s' \"$@\"\n", int(hangs.Seconds()), git)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// Only the write guard looks at a shell command.
	payload, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse", "cwd": dir, "session_id": "sid-1", "tool_name": "Bash",
		"tool_input": map[string]any{"command": "echo x > docs/plans/0009-abc-impl-new.md"},
	})
	began := time.Now()
	r := hookRun(t, string(payload), "--config", app.sess.configPath)
	if took, limit := time.Since(began), repoRenewTimeout+writeGuardTimeout+time.Second; took > limit {
		t.Errorf("took %v, want %v at most", took, limit)
	}
	if r.code != 0 || !strings.Contains(r.stdout, `"permissionDecision":"deny"`) {
		t.Errorf("got %+v, want the write guard's denial", r)
	}
	if lines := repoLog(t, app); len(lines) != 1 || !strings.Contains(lines[0], "repository settings: no answer within") {
		t.Errorf("hook.log = %q, want one line", lines)
	}
}

func TestAPanicInTheStepIsOneLine(t *testing.T) {
	srv := newSettingsServer(t)
	app := repoApp(t, srv.linked(nil))
	prev := lookUpRepo
	lookUpRepo = func(*App, context.Context, reposettings.Identity, *agenthook.Event, bool) repoOutcome {
		panic(repoText)
	}
	t.Cleanup(func() { lookUpRepo = prev })
	app.beforeListeners(t.Context(), repoEvent(agenthook.KindToolPre, t.TempDir()), false)
	if lines := repoLog(t, app); len(lines) != 1 || !strings.Contains(lines[0], "panic") || app.sess.repo != nil {
		t.Errorf("hook.log = %q, want one line without the value", lines)
	}
}

// renewRepo and repoFor are the step's two halves for a caller that is no hook.
func TestTheSettingsOfAFolderOutsideAHook(t *testing.T) {
	srv := newSettingsServer(t)
	srv.set(shopSlug, map[string]string{"peerGuard": "false"})
	app, dir := repoApp(t, srv.linked(nil)), checkout(t, shopOrigin)
	use := reposettings.Use{Now: time.Now().Add(time.Minute)}
	if r := app.repoFor(t.Context(), dir, use); r == nil || r.has || r.applied.State != reposettings.StateNone {
		t.Errorf("without a copy: %+v", r)
	}
	if !app.renewRepo(t.Context(), dir, repoRenewTimeout) || len(srv.asked()) != 1 {
		t.Error("not renewed")
	}
	if r := app.repoFor(t.Context(), dir, use); r == nil || !r.has || r.applied.Config.PeerGuardEnabled() {
		t.Errorf("with a copy: %+v", r)
	}
	if !app.sessionConfig().PeerGuardEnabled() || app.sess.repo != nil {
		t.Error("looking at a repository changed the configuration of the process")
	}
	local := repoApp(t, nil)
	if local.repoFor(t.Context(), dir, use) != nil || local.renewRepo(t.Context(), dir, repoRenewTimeout) {
		t.Error("local mode has settings of a repository")
	}
}

// What does not load or is no address of a server is one line that names no content.
func TestAProblemOfTheStepIsOneLine(t *testing.T) {
	srv := newSettingsServer(t)
	for name, tc := range map[string]struct {
		keys map[string]any
		yaml string
	}{
		"the repository's configuration": {srv.linked(nil), "remote: [" + repoToken},
		"the server's address":           {map[string]any{"serverUrl": "http://me:" + repoToken + "@clued.example", "serverToken": repoToken}, ""},
	} {
		app, dir := repoApp(t, tc.keys), checkout(t, shopOrigin)
		if tc.yaml != "" {
			if err := os.WriteFile(filepath.Join(dir, "mind-palace.config.yaml"), []byte(tc.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		app.beforeListeners(t.Context(), repoEvent(agenthook.KindSessionStart, dir), false)
		if lines := repoLog(t, app); len(lines) != 1 || !strings.Contains(lines[0], "repository settings: ") {
			t.Errorf("%s: hook.log = %q, want one line of the step", name, lines)
		}
	}
	if asked := srv.asked(); len(asked) != 0 {
		t.Errorf("requests = %q", asked)
	}
}

// excludingAnswer is an answer for slug that excludes folders of its repository.
func excludingAnswer(slug string, folders ...string) reposettings.Answer {
	a := repoAnswer(slug, nil)
	if len(folders) > 0 {
		var s reposettings.Setting
		for _, folder := range folders {
			s.Entries = append(s.Entries, reposettings.Entry{Value: folder, From: reposettings.FromProject})
		}
		a.Settings["excludePaths"] = s
	}
	return a.WithRevision()
}

// folderIn is the folder name of the checkout dir, as the client resolves it.
func folderIn(t *testing.T, dir, name string) string {
	t.Helper()
	return filepath.Join(reposettings.Root(t.Context(), dir), name)
}

// hookIn is the App of a hook of its own in dir, after its step before the listeners.
func hookIn(t *testing.T, path, dir string) *App {
	t.Helper()
	app := appFor(path)
	app.beforeListeners(t.Context(), repoEvent(agenthook.KindToolPre, dir), false)
	return app
}

func wantExcluded(t *testing.T, app *App, want ...string) {
	t.Helper()
	if got := app.sessionConfig().ExcludePaths; !slices.Equal(got, want) {
		t.Errorf("excludePaths = %q, want %q", got, want)
	}
}

func TestAFolderExcludedInOneRepositoryIsExcludedInAHookOfAnother(t *testing.T) {
	srv := newSettingsServer(t)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	secrets, drafts := folderIn(t, blog, "secrets"), folderIn(t, shop, "drafts")
	// The last one is an entry of the machine's too.
	own := []string{"/z/own", "/a/own", folderIn(t, blog, "both")}
	first := repoApp(t, srv.linked(map[string]any{"excludePaths": own}))
	path := first.sess.configPath
	keep(t, first, blogSlug, excludingAnswer(blogSlug, "secrets", "both"), time.Now())
	keep(t, first, shopSlug, excludingAnswer(shopSlug, "drafts"), time.Now())
	hookIn(t, path, blog)
	inShop := hookIn(t, path, shop)
	inBlog := hookIn(t, path, blog)
	added := []string{secrets, drafts}
	slices.Sort(added)
	want := slices.Concat(own, added)
	wantExcluded(t, inShop, want...)
	wantExcluded(t, inBlog, want...)
	wantExcluded(t, hookIn(t, path, t.TempDir()), want...) // in no repository
	if a, b := exclusion.RulesHash(inShop.sessionConfig().ExcludePaths), exclusion.RulesHash(inBlog.sessionConfig().ExcludePaths); a != b {
		t.Errorf("the hash of the list is %s in one repository and %s in the other", a, b)
	}
	// A command has no repository.
	command := New()
	command.sess.configPath = path
	wantExcluded(t, command, want...)
	// What the repository's own copy does is what it did before.
	for _, c := range inShop.sess.repo.applied.Changes {
		if value := slices.Concat(own, []string{drafts}); c.Key == "excludePaths" && !slices.Equal(c.Value.([]string), value) {
			t.Errorf("the change names %q, want %q", c.Value, value)
		}
	}
	if lines := repoLog(t, first); len(lines) != 0 {
		t.Errorf("hook.log = %q", lines)
	}
}

func TestTheFoldersHoldWhenTheRepositoryCannotBeTold(t *testing.T) {
	srv := newSettingsServer(t)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	secrets := folderIn(t, blog, "secrets")
	first := repoApp(t, srv.linked(map[string]any{"excludePaths": []string{"/own"}}))
	path := first.sess.configPath
	keep(t, first, blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
	keep(t, first, shopSlug, repoAnswer(shopSlug, map[string]string{"peerGuard": "false"}), time.Now())
	hookIn(t, path, blog)

	check := func(name string, app *App) {
		t.Helper()
		if app.sess.repo != nil || !app.sessionConfig().PeerGuardEnabled() {
			t.Errorf("%s: the settings of a repository apply: %+v", name, app.sess.repo)
		}
		wantExcluded(t, app, "/own", secrets)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	noGit := appFor(path)
	noGit.beforeListeners(ended, repoEvent(agenthook.KindToolPre, shop), false)
	check("git does not answer", noGit)

	release, prev := make(chan struct{}), lookUpRepo
	left := make(chan struct{})
	lookUpRepo = func(*App, context.Context, reposettings.Identity, *agenthook.Event, bool) repoOutcome {
		defer close(left)
		<-release
		return repoOutcome{}
	}
	t.Cleanup(func() { lookUpRepo = prev })
	check("an abandoned step", hookIn(t, path, shop))
	close(release)
	<-left
}

// retired is the folders that app's machine keeps although no answer excludes them.
func retired(t *testing.T, app *App) []reposettings.RetiredFolder {
	t.Helper()
	id, _ := reposettings.IdentityOf(app.ownSessionConfig())
	list, err := app.repoStore().Retired(id)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestAnAnswerWithoutTheFolderKeepsItUntilItIsFreed(t *testing.T) {
	srv := newSettingsServer(t)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	secrets := folderIn(t, blog, "secrets")
	for name, lose := range map[string]func(t *testing.T, app *App){
		"another answer": func(t *testing.T, app *App) { keep(t, app, blogSlug, excludingAnswer(blogSlug), time.Now()) },
		"a cleared copy": func(t *testing.T, app *App) {
			id, _ := reposettings.IdentityOf(app.ownSessionConfig())
			store := app.repoStore()
			n, err := store.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			current := func() (reposettings.Identity, bool) { return id, true }
			if _, written, err := store.Commit(t.Context(), blogSlug, n, id, current, reposettings.Outcome{Kind: reposettings.Gone}); err != nil || !written {
				t.Fatal(written, err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			app := repoApp(t, srv.linked(nil))
			path := app.sess.configPath
			keep(t, app, blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
			hookIn(t, path, blog)
			wantExcluded(t, hookIn(t, path, shop), secrets)
			lose(t, app)
			wantExcluded(t, hookIn(t, path, blog), secrets)
			wantExcluded(t, hookIn(t, path, shop), secrets)
			shown := retired(t, app)
			if len(shown) != 1 || shown[0].Folder != secrets || shown[0].Slug != blogSlug {
				t.Fatalf("Retired = %+v, want %q", shown, secrets)
			}
			id, _ := reposettings.IdentityOf(app.ownSessionConfig())
			current := func() (reposettings.Identity, bool) { return id, true }
			if err := app.repoStore().FreeFolders(t.Context(), id, shown, current); err != nil {
				t.Fatal(err)
			}
			wantExcluded(t, hookIn(t, path, blog))
			wantExcluded(t, hookIn(t, path, shop))
		})
	}
}

// Of a checkout without an origin the folders count once there is a yes to it. A later no
// retires them, and a yes that cannot be read does not.
func TestACheckoutThatIsNotAllowedRetiresItsFolders(t *testing.T) {
	srv := newSettingsServer(t)
	dir := checkout(t, "")
	secrets, slug := folderIn(t, dir, "secrets"), strings.ToLower(filepath.Base(dir))
	app := repoApp(t, srv.linked(nil))
	path := app.sess.configPath
	answer := excludingAnswer(slug, "secrets")
	keep(t, app, slug, answer, time.Now())
	wantExcluded(t, hookIn(t, path, dir))
	id, _ := reposettings.IdentityOf(app.ownSessionConfig())
	decide := func(allowed bool) {
		t.Helper()
		err := app.repoStore().Decide(t.Context(), reposettings.Decision{
			Identity: id, Root: reposettings.Root(t.Context(), dir), Slug: slug, Authority: answer.Authority(), Allowed: allowed, At: time.Now(),
		}, func() (reposettings.Identity, bool) { return id, true })
		if err != nil {
			t.Fatal(err)
		}
	}
	decide(true)
	wantExcluded(t, hookIn(t, path, dir), secrets)
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "repositories-allowed.json"), []byte("["), 0o600); err != nil {
		t.Fatal(err)
	}
	wantExcluded(t, hookIn(t, path, dir), secrets)
	if lines := repoLog(t, app); len(lines) != 1 || !strings.Contains(lines[0], "decisions") {
		t.Errorf("hook.log = %q, want one line", lines)
	}
	if got := retired(t, app); len(got) != 0 {
		t.Errorf("a yes that cannot be read retired %+v", got)
	}
	decide(false)
	wantExcluded(t, hookIn(t, path, dir), secrets)
	if got := retired(t, app); len(got) != 1 {
		t.Errorf("Retired = %+v, want the folder", got)
	}
}

// A damaged copy must not free a folder, nor the one that is written in its place while
// the server does not answer.
func TestADamagedCopyFreesNoFolder(t *testing.T) {
	away := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	t.Cleanup(away.Close)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	secrets := folderIn(t, blog, "secrets")
	app := repoApp(t, map[string]any{"serverUrl": away.URL, "serverToken": repoToken})
	path, file := app.sess.configPath, app.repoStore().Path(blogSlug)
	keep(t, app, blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
	hookIn(t, path, blog)
	for name, damage := range map[string]func() error{
		"damaged": func() error { return os.WriteFile(file, []byte("{"), 0o600) },
		"missing": func() error { return os.Remove(file) },
	} {
		if err := damage(); err != nil {
			t.Fatal(err)
		}
		wantExcluded(t, hookIn(t, path, blog), secrets)
		background := appFor(path)
		background.beforeListeners(t.Context(), repoEvent(agenthook.KindToolPost, blog), true)
		if r := background.sess.repo; r == nil || !r.has || !r.copy.LastAnswered.IsZero() {
			t.Fatalf("%s: no copy without an answer was written: %+v", name, r)
		}
		wantExcluded(t, background, secrets)
		wantExcluded(t, hookIn(t, path, shop), secrets)
		if got := retired(t, app); len(got) != 0 {
			t.Errorf("%s: retired %+v", name, got)
		}
	}
}

// The process's own checkout counts also when it cannot be kept for the others.
func TestTheFoldersOfTheCheckoutCountWithoutTheLock(t *testing.T) {
	srv := newSettingsServer(t)
	blog := checkout(t, blogOrigin)
	app := repoApp(t, srv.linked(nil))
	path := app.sess.configPath
	keep(t, app, blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
	release, held, err := statefile.TryLock(filepath.Join(filepath.Dir(path), "repositories.lock"))
	if err != nil || held {
		t.Fatal(held, err)
	}
	defer release()
	wantExcluded(t, hookIn(t, path, blog), folderIn(t, blog, "secrets"))
	if lines := repoLog(t, app); len(lines) != 1 || !strings.Contains(lines[0], reposettings.ErrLocked.Error()) {
		t.Errorf("hook.log = %q, want one line of the lock", lines)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "repositories-folders.json")); !os.IsNotExist(err) {
		t.Errorf("the folders were written without the lock (%v)", err)
	}
}

func TestLocalModeReadsNoFolders(t *testing.T) {
	srv := newSettingsServer(t)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	app := repoApp(t, srv.linked(nil))
	path := app.sess.configPath
	keep(t, app, blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
	hookIn(t, path, blog)
	wantExcluded(t, hookIn(t, path, shop), folderIn(t, blog, "secrets"))
	if err := os.WriteFile(path, []byte(`{"excludePaths": ["/own"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{shop, blog} {
		wantExcluded(t, hookIn(t, path, dir), "/own")
	}
}

func TestACloudExcludedFolderIsStillAskedFor(t *testing.T) {
	srv := newSettingsServer(t)
	blog := checkout(t, blogOrigin)
	secrets := filepath.Join(blog, "secrets")
	if err := os.Mkdir(secrets, 0o755); err != nil {
		t.Fatal(err)
	}
	app := repoApp(t, srv.linked(nil))
	path := app.sess.configPath
	keep(t, app, blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
	wantExcluded(t, hookIn(t, path, blog), folderIn(t, blog, "secrets"))
	srv.set(blogSlug, nil)
	start := appFor(path)
	start.beforeListeners(t.Context(), repoEvent(agenthook.KindSessionStart, secrets), false)
	if asked := srv.asked(); !slices.Equal(asked, []string{reposettings.Path(blogSlug)}) {
		t.Errorf("requests = %q, want one for the repository", asked)
	}
	if got := retired(t, app); len(got) != 1 { // by the new answer, which excludes nothing
		t.Errorf("Retired = %+v, want the folder", got)
	}
}

// In one session of Claude Code: what is sent while its events are in another repository
// than the one with the folder that it was in.
func TestASessionThatLeftAFolderCluedCloudExcludesStaysExcluded(t *testing.T) {
	work, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	secrets := filepath.Join(blog, "secrets")
	// relay is a machine after a hook of another session in the repository blog.
	relay := func(t *testing.T, copied bool) *claudeRelay {
		r := newClaudeRelay(t, nil)
		if copied {
			keep(t, appFor(r.configPath), blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
		}
		raw, _ := json.Marshal(map[string]any{"hook_event_name": "PostToolUse", "session_id": "sid-other", "cwd": blog, "tool_name": "Bash"})
		runRelay(t, r.configPath, string(raw))
		r.writes()
		return r
	}
	// nothing checks that no request stored anything. The context cache of the
	// repository asks the server with two kinds of POST.
	nothing := func(t *testing.T, r *claudeRelay) {
		t.Helper()
		stores := slices.DeleteFunc(r.writes(), func(request string) bool {
			return strings.HasSuffix(request, "/memory-events") || strings.HasSuffix(request, "/sessions/find")
		})
		if len(stores) != 0 {
			t.Errorf("requests = %q, want none that stores", stores)
		}
	}
	t.Run("a line was inside", func(t *testing.T) {
		r := relay(t, true)
		r.line(secrets, "line a")
		r.step(work, "b")
		r.event("SessionEnd", work, "event c")
		nothing(t, r)
		r.want("")
		r.waiting(0)
	})
	t.Run("only an event was inside", func(t *testing.T) {
		r := relay(t, true)
		r.event("PostToolUse", secrets, "event a")
		r.step(work, "b")
		nothing(t, r)
		r.want("")
	})
	t.Run("the step before the listeners is abandoned", func(t *testing.T) {
		r := relay(t, true)
		prev := lookUpRepo
		release, left := make(chan struct{}), make(chan struct{})
		lookUpRepo = func(*App, context.Context, reposettings.Identity, *agenthook.Event, bool) repoOutcome {
			defer close(left)
			<-release
			return repoOutcome{}
		}
		t.Cleanup(func() { lookUpRepo = prev })
		r.line(secrets, "line a")
		r.step(work, "b")
		nothing(t, r)
		r.want("")
		close(release)
		<-left
	})
	t.Run("without the copy it is sent", func(t *testing.T) {
		r := relay(t, false)
		r.line(secrets, "line a")
		r.step(work, "b")
		r.want("b | a b")
	})
}

// A hook that read a copy before another process renewed it must not put the folders of
// the older answer in place of those of the present one.
func TestAHookWithAnOlderCopyKeepsNoFolders(t *testing.T) {
	srv := newSettingsServer(t)
	blog := checkout(t, blogOrigin)
	app := repoApp(t, srv.linked(nil))
	path := app.sess.configPath
	store := app.repoStore()
	keep(t, app, blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
	release, held, err := statefile.TryLock(filepath.Join(store.Dir, "repositories.lock"))
	if err != nil || held {
		t.Fatal(held, err)
	}
	var hook sync.WaitGroup
	hook.Go(func() { hookIn(t, path, blog) })
	// Time for the hook to read the copy and wait for the lock. With too little of it the
	// hook reads the new copy, which gives no folders either.
	time.Sleep(200 * time.Millisecond)
	c, _ := store.Read(blogSlug)
	c.Fetch++
	c.Answer = excludingAnswer(blogSlug)
	raw, _ := json.Marshal(c)
	if err := statefile.WriteFile(store.Path(blogSlug), raw); err != nil {
		t.Fatal(err)
	}
	release()
	hook.Wait()
	wantExcluded(t, hookIn(t, path, t.TempDir()))
	if lines := repoLog(t, app); len(lines) != 0 {
		t.Errorf("hook.log = %q", lines)
	}
}

// Two projects of one checkout: an event in a subfolder has the slug of that folder when
// there is no origin, and that of the configuration which the subfolder has.
func TestAnotherProjectOfACheckoutFreesNoFolder(t *testing.T) {
	srv := newSettingsServer(t)
	for name, tc := range map[string]struct{ origin, yaml, innerSlug string }{
		"without an origin":               {"", "", "inner"},
		"a configuration in the checkout": {shopOrigin, "remote:\n  project: other\n", "other"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := checkout(t, tc.origin)
			slug := shopSlug
			if tc.origin == "" {
				slug = strings.ToLower(filepath.Base(dir))
			}
			inner := filepath.Join(dir, "inner")
			if err := os.Mkdir(inner, 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.yaml != "" {
				if err := os.WriteFile(filepath.Join(inner, "mind-palace.config.yaml"), []byte(tc.yaml), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			app := repoApp(t, srv.linked(nil))
			path := app.sess.configPath
			id, _ := reposettings.IdentityOf(app.ownSessionConfig())
			allow := func(slug string, answer reposettings.Answer) {
				t.Helper()
				keep(t, app, slug, answer, time.Now())
				err := app.repoStore().Decide(t.Context(), reposettings.Decision{
					Identity: id, Root: reposettings.Root(t.Context(), dir), Slug: slug, Authority: answer.Authority(), Allowed: true, At: time.Now(),
				}, func() (reposettings.Identity, bool) { return id, true })
				if err != nil {
					t.Fatal(err)
				}
			}
			allow(slug, excludingAnswer(slug, "secrets"))
			allow(tc.innerSlug, excludingAnswer(tc.innerSlug, "drafts"))
			secrets, drafts := folderIn(t, dir, "secrets"), folderIn(t, dir, "drafts")
			wantExcluded(t, hookIn(t, path, dir), secrets)
			in := hookIn(t, path, inner)
			if r := in.sess.repo; r == nil || r.project.Slug != tc.innerSlug || r.root != reposettings.Root(t.Context(), dir) {
				t.Fatalf("repo = %+v, want %q in the same checkout", r, tc.innerSlug)
			}
			wantExcluded(t, in, drafts, secrets)
			wantExcluded(t, hookIn(t, path, dir), drafts, secrets)
			if got := retired(t, app); len(got) != 0 {
				t.Errorf("one project retired the folder of the other: %+v", got)
			}
		})
	}
}

// A folder that the machine's own list and the answer exclude stays when the machine's
// entry goes, in every repository.
func TestAFolderOfBothListsOutlivesTheMachinesEntry(t *testing.T) {
	srv := newSettingsServer(t)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	secrets := folderIn(t, blog, "secrets")
	app := repoApp(t, srv.linked(map[string]any{"excludePaths": []string{secrets}}))
	path := app.sess.configPath
	keep(t, app, blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
	wantExcluded(t, hookIn(t, path, blog), secrets)
	withConfig(t, path, map[string]any{"excludePaths": []string{}})
	wantExcluded(t, hookIn(t, path, shop), secrets)
}

// A process that does not know the folders of other repositories says so once, goes on
// with what it knows, and can tell.
func TestFoldersThatCannotBeReadAreToldOnce(t *testing.T) {
	srv := newSettingsServer(t)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	for name, spoil := range map[string]func(file string) error{
		"damaged":        func(file string) error { return os.WriteFile(file, []byte("["), 0o600) },
		"cannot be read": func(file string) error { return errors.Join(os.Remove(file), os.Mkdir(file, 0o700)) },
	} {
		t.Run(name, func(t *testing.T) {
			app := repoApp(t, srv.linked(map[string]any{"excludePaths": []string{"/own"}}))
			path := app.sess.configPath
			keep(t, app, blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
			hookIn(t, path, blog)
			if app.sess.foldersErr != nil {
				t.Errorf("foldersErr = %v before", app.sess.foldersErr)
			}
			if err := spoil(filepath.Join(filepath.Dir(path), "repositories-folders.json")); err != nil {
				t.Fatal(err)
			}
			check := func(where string, app *App, want ...string) {
				t.Helper()
				wantExcluded(t, app, want...)
				if !errors.Is(app.sess.foldersErr, reposettings.ErrFoldersUnknown) {
					t.Errorf("%s: foldersErr = %v, want ErrFoldersUnknown", where, app.sess.foldersErr)
				}
				lines := repoLog(t, app)
				if len(lines) != 1 || !strings.Contains(lines[0], "repositories-folders.json") || !strings.Contains(lines[0], "other repositories are not known") || strings.Contains(lines[0], filepath.Dir(path)) {
					t.Errorf("%s: hook.log = %q, want one line of the file", where, lines)
				}
				if err := os.Remove(app.hookLogPath()); err != nil {
					t.Fatal(err)
				}
			}
			check("its own repository", hookIn(t, path, blog), "/own", folderIn(t, blog, "secrets"))
			check("another one", hookIn(t, path, shop), "/own")
			ended, cancel := context.WithCancel(t.Context())
			cancel()
			noGit := appFor(path)
			noGit.beforeListeners(ended, repoEvent(agenthook.KindToolPre, shop), false)
			if noGit.sess.foldersErr == nil {
				t.Error("git does not answer: foldersErr is not set")
			}
			if lines := repoLog(t, noGit); len(lines) != 2 {
				t.Errorf("git does not answer: hook.log = %q, want a line of each problem", lines)
			}
			if err := os.Remove(app.hookLogPath()); err != nil {
				t.Fatal(err)
			}
			command := New()
			command.sess.configPath = path
			check("a command", command, "/own")
		})
	}
}
