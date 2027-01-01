package cli

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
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
	own := app.ownSessionConfig()
	app.sess.cfg = &own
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
