package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/repocall"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
	"github.com/robbiebyrd/clued/mind-palace/session/wal"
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
	down     bool     // each request is answered by something in between that has no server
}

func newSettingsServer(t *testing.T) *settingsServer {
	t.Helper()
	s := &settingsServer{answers: map[string]reposettings.Answer{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.requests = append(s.requests, r.URL.Path)
		if s.down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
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

// goDown leaves every later request without an answer.
func (s *settingsServer) goDown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = true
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
	app.proc.LoadMachine()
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
	store := app.proc.Copies()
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

// aMinuteLater moves the last request for slug that brought no answer back in time, so that
// the next one may ask.
func aMinuteLater(t *testing.T, app *App, slug string) {
	t.Helper()
	store := app.proc.Copies()
	path := store.Path(slug)
	var was any
	if c, ok := store.Read(slug); ok {
		c.Checked = c.Checked.Add(-reposettings.RetryAfter)
		was = c
	} else {
		path = strings.TrimSuffix(path, ".json") + ".failed"
		raw, err := os.ReadFile(path)
		var f reposettings.Failure
		if err != nil || json.Unmarshal(raw, &f) != nil {
			t.Fatalf("no request for %s failed: %v", slug, err)
		}
		f.At = f.At.Add(-reposettings.RetryAfter)
		was = f
	}
	raw, err := json.Marshal(was)
	if err == nil {
		err = statefile.WriteFile(path, raw)
	}
	if err != nil {
		t.Fatal(err)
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
	if app.proc.Repo == nil || app.proc.Repo.Applied.State != reposettings.StateFresh || app.proc.Repo.Project.Slug != shopSlug {
		t.Errorf("repo = %+v", app.proc.Repo)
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
	r := app.proc.Repo
	if r == nil || !r.Has || r.Applied.State != reposettings.StateUndecided || !app.sessionConfig().PeerGuardEnabled() {
		t.Fatalf("without a yes: %+v", r)
	}
	err := app.proc.Copies().Decide(t.Context(), reposettings.Decision{
		Identity: r.ID, Root: r.Root, Slug: r.Project.Slug, Authority: r.Copy.Answer.Authority(), Allowed: true, At: time.Now(),
	}, func() (reposettings.Identity, bool) { return r.ID, true })
	if err != nil {
		t.Fatal(err)
	}
	app.beforeListeners(t.Context(), start, false)
	if app.proc.Repo.Applied.State != reposettings.StateFresh || app.sessionConfig().PeerGuardEnabled() {
		t.Errorf("with a yes: %+v", app.proc.Repo)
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
	if took := time.Since(began); took > repocall.RenewTimeout+time.Second {
		t.Errorf("took %v, want %v at most", took, repocall.RenewTimeout)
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
	if app.proc.Repo != nil || !app.sessionConfig().PeerGuardEnabled() || len(srv.asked()) != 0 {
		t.Errorf("repo = %+v", app.proc.Repo)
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
			if app.proc.Repo != nil || !app.sessionConfig().PeerGuardEnabled() {
				t.Errorf("%s, background %v: a copy was read: %+v", name, background, app.proc.Repo)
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
	if r := app.proc.Repo; r == nil || !r.Copy.LastAnswered.IsZero() || !app.sessionConfig().PeerGuardEnabled() {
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
	lookUpRepo = func(a *repocall.Process, ctx context.Context, id reposettings.Identity, ev *agenthook.Event, background bool) repocall.Outcome {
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
		own := app.proc.Cfg
		ran := false
		reg := &agenthook.Registry{}
		look := func() {
			ran = true
			if app.proc.Cfg != own || app.proc.Repo != nil {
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
		if lines := repoLog(t, app); len(lines) != 1 || !strings.Contains(lines[0], "repository settings") || !strings.Contains(lines[0], ": no answer within") {
			t.Errorf("background %v: hook.log = %q, want one line", background, lines)
		}
	}
	if took := time.Since(began); took > 2*repocall.RenewTimeout+2*time.Second {
		t.Errorf("two runs took %v, want %v each at most", took, repocall.RenewTimeout)
	}
	// The abandoned steps end now, and what they found goes nowhere.
	close(release)
	<-ended
	<-ended
	for _, app := range apps {
		if app.proc.Repo != nil || !app.sessionConfig().PeerGuardEnabled() || len(repoLog(t, app)) != 1 {
			t.Errorf("an abandoned step changed something: %+v", app.proc.Repo)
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
	if took, limit := time.Since(began), repocall.RenewTimeout+writeGuardTimeout+time.Second; took > limit {
		t.Errorf("took %v, want %v at most", took, limit)
	}
	if r.code != 0 || !strings.Contains(r.stdout, `"permissionDecision":"deny"`) {
		t.Errorf("got %+v, want the write guard's denial", r)
	}
	if lines := repoLog(t, app); len(lines) != 1 || !strings.Contains(lines[0], "repository settings") || !strings.Contains(lines[0], ": no answer within") {
		t.Errorf("hook.log = %q, want one line", lines)
	}
}

func TestAPanicInTheStepIsOneLine(t *testing.T) {
	srv := newSettingsServer(t)
	app := repoApp(t, srv.linked(nil))
	prev := lookUpRepo
	lookUpRepo = func(*repocall.Process, context.Context, reposettings.Identity, *agenthook.Event, bool) repocall.Outcome {
		panic(repoText)
	}
	t.Cleanup(func() { lookUpRepo = prev })
	app.beforeListeners(t.Context(), repoEvent(agenthook.KindToolPre, t.TempDir()), false)
	if lines := repoLog(t, app); len(lines) != 1 || !strings.Contains(lines[0], "panic") || app.proc.Repo != nil {
		t.Errorf("hook.log = %q, want one line without the value", lines)
	}
}

// RenewFor and StateFor are the step's two halves for a caller that is no hook.
func TestTheSettingsOfAFolderOutsideAHook(t *testing.T) {
	srv := newSettingsServer(t)
	srv.set(shopSlug, map[string]string{"peerGuard": "false"})
	app, dir := repoApp(t, srv.linked(nil)), checkout(t, shopOrigin)
	use := reposettings.Use{Now: time.Now().Add(time.Minute)}
	if r := app.proc.StateFor(t.Context(), dir, use); r == nil || r.Has || r.Applied.State != reposettings.StateNone {
		t.Errorf("without a copy: %+v", r)
	}
	if !app.proc.RenewFor(t.Context(), dir, repocall.RenewTimeout) || len(srv.asked()) != 1 {
		t.Error("not renewed")
	}
	if r := app.proc.StateFor(t.Context(), dir, use); r == nil || !r.Has || r.Applied.Config.PeerGuardEnabled() {
		t.Errorf("with a copy: %+v", r)
	}
	if !app.sessionConfig().PeerGuardEnabled() || app.proc.Repo != nil {
		t.Error("looking at a repository changed the configuration of the process")
	}
	local := repoApp(t, nil)
	if local.proc.StateFor(t.Context(), dir, use) != nil || local.proc.RenewFor(t.Context(), dir, repocall.RenewTimeout) {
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
		if lines := repoLog(t, app); len(lines) != 1 || !strings.Contains(lines[0], "repository settings session=sid-1: ") {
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
	for _, c := range inShop.proc.Repo.Applied.Changes {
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
		if app.proc.Repo != nil || !app.sessionConfig().PeerGuardEnabled() {
			t.Errorf("%s: the settings of a repository apply: %+v", name, app.proc.Repo)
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
	lookUpRepo = func(*repocall.Process, context.Context, reposettings.Identity, *agenthook.Event, bool) repocall.Outcome {
		defer close(left)
		<-release
		return repocall.Outcome{}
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
	list, err := app.proc.Copies().Retired(id)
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
			store := app.proc.Copies()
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
			if err := app.proc.Copies().FreeFolders(t.Context(), id, shown, reposettings.Told{At: time.Now()}, current); err != nil {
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
		err := app.proc.Copies().Decide(t.Context(), reposettings.Decision{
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
	// It sends nothing, so it goes on with what it has.
	synchronous := appFor(path)
	synchronous.beforeListeners(t.Context(), repoEvent(agenthook.KindToolPre, dir), false)
	if r := synchronous.proc.Repo; r == nil || synchronous.proc.Untold {
		t.Errorf("the synchronous run has no repository")
	}
	decide(false)
	wantExcluded(t, hookIn(t, path, dir), secrets)
	if got := retired(t, app); len(got) != 1 {
		t.Errorf("Retired = %+v, want the folder", got)
	}
}

// A damaged copy must not free a folder, nor the one without an answer that is written where
// there is none while the server does not answer.
func TestADamagedCopyFreesNoFolder(t *testing.T) {
	away := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	t.Cleanup(away.Close)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	secrets := folderIn(t, blog, "secrets")
	app := repoApp(t, map[string]any{"serverUrl": away.URL, "serverToken": repoToken})
	path, file := app.sess.configPath, app.proc.Copies().Path(blogSlug)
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
		if r := background.proc.Repo; name == "damaged" {
			if r != nil || !background.proc.HoldsBack() {
				t.Errorf("the call goes on with %+v, want it to hold back", r)
			}
		} else if r == nil || !r.Has || !r.Copy.LastAnswered.IsZero() {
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
		lookUpRepo = func(*repocall.Process, context.Context, reposettings.Identity, *agenthook.Event, bool) repocall.Outcome {
			defer close(left)
			<-release
			return repocall.Outcome{}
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
	store := app.proc.Copies()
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
				err := app.proc.Copies().Decide(t.Context(), reposettings.Decision{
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
			if r := in.proc.Repo; r == nil || r.Project.Slug != tc.innerSlug || r.Root != reposettings.Root(t.Context(), dir) {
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
			if app.proc.FoldersErr != nil {
				t.Errorf("foldersErr = %v before", app.proc.FoldersErr)
			}
			if err := spoil(filepath.Join(filepath.Dir(path), "repositories-folders.json")); err != nil {
				t.Fatal(err)
			}
			check := func(where string, app *App, want ...string) {
				t.Helper()
				wantExcluded(t, app, want...)
				if !errors.Is(app.proc.FoldersErr, reposettings.ErrFoldersUnknown) {
					t.Errorf("%s: foldersErr = %v, want ErrFoldersUnknown", where, app.proc.FoldersErr)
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
			if noGit.proc.FoldersErr == nil {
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

// gitThat puts a stand-in for git on the PATH, until back is called: a shell script of
// which %s is the real one.
func gitThat(t *testing.T, script string) (back func()) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for git is a shell script")
	}
	git, err := osexec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, path := t.TempDir(), os.Getenv("PATH")
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\n"+strings.ReplaceAll(script, "%s", "'"+git+"'")+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+path)
	return func() { t.Setenv("PATH", path) }
}

const gitHangs = "exec sleep 15"

// gitHangsIn is a git that answers everywhere but in the folder dir.
func gitHangsIn(dir string) string {
	return fmt.Sprintf(`case "$2" in '%s'*) exec sleep 15;; esac; exec %%s "$@"`, dir)
}

// wait leaves an event of the session id in the write-ahead log, as it came.
func (r *claudeRelay) wait(id, cwd string, more map[string]any) {
	r.t.Helper()
	doc := session.Doc{"session_id": id, "cwd": cwd, "hook_event_name": "UserPromptSubmit", "clued_agent": session.AgentClaudeCode,
		"created_at": time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)}
	maps.Copy(doc, more)
	if err := wal.Append(r.wal, doc); err != nil {
		r.t.Fatal(err)
	}
}

// eventsOf is what the server has of the session id: its events but for the records of
// its state, and its record, as JSON; "" for none.
func (r *claudeRelay) eventsOf(id string) (events, record string) {
	r.t.Helper()
	full, err := r.backing.FullSession(context.Background(), testAccount, id)
	if errors.Is(err, session.ErrNotFound) {
		return "", ""
	} else if err != nil {
		r.t.Fatal(err)
	}
	for _, ev := range full["hook_events"].([]session.Doc) {
		if ev["hook_event_name"] != session.StateChangedEventName {
			raw, _ := json.Marshal(session.JSONTimes(ev))
			events += string(raw) + "\n"
		}
	}
	maps.DeleteFunc(full, func(key string, _ any) bool { return slices.Contains(session.FullLists, key) })
	raw, _ := json.Marshal(session.JSONTimes(full))
	return events, string(raw)
}

func (r *claudeRelay) log() []string { return fileLines(r.t, filepath.Join(r.configDir, "hook.log")) }

// requests is all the requests since the last call.
func (r *claudeRelay) requests() []string {
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	out := r.srv.order
	r.srv.order = nil
	return out
}

// masking is an answer for slug with the settings, and one pattern to mask at capture.
func masking(slug, pattern string, settings map[string]string) reposettings.Answer {
	a := repoAnswer(slug, settings)
	a.Settings["redactAtCapture"] = reposettings.Setting{Value: json.RawMessage("true"), From: reposettings.FromProject}
	a.Settings["redactPatterns"] = reposettings.Setting{Entries: []reposettings.Entry{{Value: pattern, From: reposettings.FromProject}}}
	return a.WithRevision()
}

// The hook that sends a waiting event is not in its repository.
func TestAWaitingEventOfAnotherRepositoryKeepsItsSettings(t *testing.T) {
	const customer = "CUSTOMER-123"
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	t.Run("masked and without content", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, map[string]string{"captureContent": "false"}), time.Now())
		r.wait("sid-b", blog, map[string]any{"prompt": "the words of a prompt for ACME-9", "permission_mode": customer})
		r.event("PostToolUse", shop, "echo "+customer)
		events, record := r.eventsOf("sid-b")
		if strings.Count(events, "\n") != 1 || strings.Contains(events+record, "words of a prompt") || strings.Contains(events+record, customer) || strings.Contains(record, "ACME-9") {
			t.Errorf("the waiting event = %s, its session = %s; want it masked and without content", events, record)
		}
		if own, _ := r.eventsOf(claudeSession); !strings.Contains(own, "echo "+customer) {
			t.Errorf("the hook's own event = %s, want it as it is", own)
		}
		r.waiting(0)
		if lines := r.log(); len(lines) != 0 {
			t.Errorf("hook.log = %q", lines)
		}
	})
	t.Run("without links", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, map[string]string{"captureLinks": "false"}), time.Now())
		r.wait("sid-b", blog, map[string]any{"prompt": "see ACME-9"})
		r.wait("sid-c", shop, map[string]any{"prompt": "see ACME-9"})
		r.event("PostToolUse", shop, "ls")
		if _, record := r.eventsOf("sid-b"); record == "" || strings.Contains(record, "ACME-9") {
			t.Errorf("the session in the repository without links = %s", record)
		}
		if _, record := r.eventsOf("sid-c"); !strings.Contains(record, "ACME-9") {
			t.Errorf("the session in the hook's repository = %s, want its link", record)
		}
	})
	t.Run("the repository of a folder that is gone", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), time.Now())
		r.wait("sid-b", filepath.Join(blog, "was", "here"), map[string]any{"prompt": customer})
		r.wait("sid-c", t.TempDir(), map[string]any{"prompt": customer})
		r.wait("sid-d", filepath.Join(t.TempDir(), "gone"), map[string]any{"prompt": customer})
		r.event("PostToolUse", shop, "ls")
		if events, _ := r.eventsOf("sid-b"); events == "" || strings.Contains(events, customer) {
			t.Errorf("of a folder of the checkout = %s, want it masked", events)
		}
		if events, _ := r.eventsOf("sid-c"); !strings.Contains(events, customer) {
			t.Errorf("of a folder in no repository = %s, want the machine's own configuration", events)
		}
		if events, _ := r.eventsOf("sid-d"); events == "" || strings.Contains(events, customer) {
			t.Errorf("of a folder that is gone, in no checkout = %s, want it masked as any copy asks", events)
		}
	})
	t.Run("git does not answer there", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), time.Now())
		r.wait("sid-b", blog, map[string]any{"prompt": customer})
		r.wait("sid-c", shop, map[string]any{"prompt": "later"})
		r.wait("sid-d", blog, map[string]any{"prompt": customer})
		before := fileLines(t, r.wal)
		back := gitThat(t, gitHangsIn(blog))
		r.event("PostToolUse", shop, "ls")
		if got := fileLines(t, r.wal); !slices.Equal(got, []string{before[0], before[2]}) {
			t.Errorf("events.wal = %q, want the two of the other repository as they were", got)
		}
		if events, _ := r.eventsOf("sid-c"); events == "" {
			t.Error("the event of the hook's repository was not sent")
		}
		if lines := r.log(); len(lines) != 1 || strings.Count(lines[0], repocall.ErrUntold.Error()) != 1 || strings.Contains(lines[0], blog) {
			t.Errorf("hook.log = %q, want one line without the folder", lines)
		}
		back()
		r.event("PostToolUse", shop, "ls")
		r.waiting(0)
		if events, _ := r.eventsOf("sid-d"); events == "" || strings.Contains(events, customer) {
			t.Errorf("sent later = %s, want it masked", events)
		}
	})
}

// Without an origin the project has the name of the folder, so a subfolder has one of its own.
func TestAWaitingEventOfASubfolderWithoutAnOriginGoesByItsOwnProject(t *testing.T) {
	const word = "TOP-1 SUB-1"
	slugOf := func(dir string) string { return strings.ToLower(filepath.Base(dir)) }
	for _, from := range []string{"the top folder", "the subfolder", "another repository"} {
		t.Run(from, func(t *testing.T) {
			r, top := newClaudeRelay(t, nil), checkout(t, "")
			sub := filepath.Join(top, "inner")
			if err := os.Mkdir(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			for dir, pattern := range map[string]string{top: "TOP-[0-9]", sub: "SUB-[0-9]"} {
				answer := masking(slugOf(dir), pattern, nil)
				keep(t, appFor(r.configPath), slugOf(dir), answer, time.Now())
				decide(t, appFor(r.configPath), dir, slugOf(dir), answer, true)
			}
			r.wait("sid-top", top, map[string]any{"prompt": word})
			r.wait("sid-sub", sub, map[string]any{"prompt": word})
			r.event("PostToolUse", map[string]string{"the top folder": top, "the subfolder": sub, "another repository": checkout(t, shopOrigin)}[from], "ls")
			r.waiting(0)
			for id, masked := range map[string]string{"sid-top": "TOP-1", "sid-sub": "SUB-1"} {
				events, _ := r.eventsOf(id)
				if strings.Count(events, "\n") != 1 || strings.Contains(events, masked) || strings.Contains(events, "TOP-1") == strings.Contains(events, "SUB-1") {
					t.Errorf("sent of %s = %s, want one event in which only %s is masked", id, events, masked)
				}
			}
		})
	}
}

// A hook of Codex sends what is new of every session, in any repository.
func TestARolloutFileOfAnotherRepositoryKeepsItsSettings(t *testing.T) {
	const customer = "CUSTOMER-123"
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	in := func(id, dir string) string { return strings.ReplaceAll(rolloutMeta(id), "/work", dir) }
	c := newCodexRelay(t, nil)
	keep(t, appFor(c.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), time.Now())
	own := c.write(codexFile, in(codexSession, shop)+codexSays(customer))
	c.write("rollout-2026-12-22T10-00-00-"+codexSubagent+".jsonl", in(codexSubagent, blog)+codexSays(customer)+codexTokens(time.Now(), 100))
	event := strings.Replace(codexEvent(codexSession, own), "/work", shop, 1)
	back := gitThat(t, gitHangsIn(blog))
	c.hook(event)
	if got := c.stored(codexSubagent, ""); got != "" {
		t.Errorf("sent while git does not answer: %q", got)
	}
	if lines := fileLines(t, c.logPath); len(lines) != 1 || strings.Count(lines[0], repocall.ErrUntold.Error()) != 1 || strings.Contains(lines[0], blog) {
		t.Errorf("hook.log = %q, want one line without the folder", lines)
	}
	back()
	c.hook(event)
	if got := c.stored(codexSubagent, ""); strings.Count(got, "\n") != 3 || strings.Contains(got, customer) {
		t.Errorf("of the other repository = %q, want three lines, masked", got)
	}
	if got := c.stored(codexSession, ""); !strings.Contains(got, customer) {
		t.Errorf("of the hook's own = %q, want it as it is", got)
	}
	if got := c.samples(codexSubagent); len(got) != 1 {
		t.Errorf("limits samples = %v, want one", got)
	}
}

func TestAWaitingEventOfAnExcludedSessionIsNotSent(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	secrets := filepath.Join(blog, "secrets")
	for name, tc := range map[string]struct {
		folders []string
		kept    bool // a hook in blog has run since the copy came
	}{
		"the excluded folder first":        {[]string{secrets, shop}, true},
		"the excluded folder last":         {[]string{shop, secrets}, true},
		"the folders are kept in the call": {[]string{secrets, shop}, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newClaudeRelay(t, nil)
			keep(t, appFor(r.configPath), blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
			if tc.kept {
				hookIn(t, r.configPath, blog)
			}
			for _, dir := range tc.folders {
				r.wait("sid-x", dir, map[string]any{"prompt": "words"})
			}
			for range 2 {
				r.event("PostToolUse", shop, "ls")
				if events, record := r.eventsOf("sid-x"); events != "" || record != "" {
					t.Errorf("sent = %s, %s; want nothing of the session", events, record)
				}
			}
			r.waiting(0)
		})
	}
}

// kept is what the hooks keep of the sessions, by file.
func (r *claudeRelay) kept() map[string]string {
	r.t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(r.configDir, func(path string, d fs.DirEntry, err error) error {
		name := filepath.Base(path)
		if err != nil || d.IsDir() || name == "hook.log" || strings.HasPrefix(name, "events.wal") {
			return err
		}
		raw, err := os.ReadFile(path)
		files[path] = string(raw)
		return err
	})
	if err != nil {
		r.t.Fatal(err)
	}
	return files
}

// countMemoryRuns counts the memory runs that are started.
func countMemoryRuns(t *testing.T) *int {
	t.Helper()
	n, prev := 0, startMemoryRun
	startMemoryRun = func([]string) error { n++; return nil }
	t.Cleanup(func() { startMemoryRun = prev })
	return &n
}

// heldBack checks that the hook run of an event sent nothing and changed nothing of what
// the hooks keep, that n events wait and that one line says why: of this run, or of one
// before it when nothing has changed since.
func (r *claudeRelay) heldBack(n int, why string, run func()) {
	r.t.Helper()
	r.requests()
	before, lines := r.kept(), len(r.log())
	run()
	if got := r.requests(); len(got) != 0 {
		r.t.Errorf("requests = %q, want none", got)
	}
	if got := r.kept(); !maps.Equal(got, before) {
		r.t.Errorf("the state changed: %v, was %v", got, before)
	}
	r.waiting(n)
	got := r.log()
	if len(got) > lines {
		got = got[lines:]
	} else {
		got = slices.DeleteFunc(got, func(line string) bool { return !strings.Contains(line, why) })
	}
	if len(got) != 1 || !strings.Contains(got[0], why) || !strings.Contains(got[0], "the capture waits") || strings.Contains(got[0], r.configDir) || strings.Contains(got[0], "words") {
		r.t.Errorf("hook.log = %q, want one line: %s", got, why)
	}
}

func TestACallThatCannotTellItsRepositoryHoldsItsCaptureBack(t *testing.T) {
	shop := checkout(t, shopOrigin)
	runs := countMemoryRuns(t)
	// With excludePaths the hooks keep more of a session, and a session start cleans it.
	r := newClaudeRelay(t, map[string]any{"excludePaths": []string{"/own"}, "codeSync": true})
	keep(t, appFor(r.configPath), shopSlug, masking(shopSlug, `CUSTOMER-[0-9]+`, nil), time.Now())
	r.step(shop, "a")
	r.want("a | a")

	back := gitThat(t, gitHangs)
	r.line(shop, "line b CUSTOMER-123")
	r.heldBack(1, "git did not answer in time", func() { r.event("PostToolUse", shop, "event b CUSTOMER-123 words") })
	r.heldBack(2, "git did not answer in time", func() { r.event("SessionEnd", shop, "") })
	r.heldBack(3, "git did not answer in time", func() { r.event("SessionStart", shop, "") })
	if *runs != 0 {
		t.Errorf("%d memory runs were started", *runs)
	}
	var waits session.Doc
	if err := json.Unmarshal([]byte(fileLines(t, r.wal)[0]), &waits); err != nil || waits["account_id"] == "" || waits["host"] == nil || waits["created_at"] == nil || waits["clued_agent"] != session.AgentClaudeCode {
		t.Errorf("the event in the log = %v, %v; want it with its stamps", waits, err)
	}

	back()
	r.event("PostToolUse", shop, "event c")
	r.waiting(0)
	if got := r.sent(); strings.Contains(got, "CUSTOMER-123") || !strings.HasPrefix(got, "a b ") || !strings.Contains(got, " words c | a b ") {
		t.Errorf("the server has %q, want what waited, masked", got)
	}
}

func TestACallOfCodexThatCannotTellItsRepositoryHoldsItsCaptureBack(t *testing.T) {
	shop := checkout(t, shopOrigin)
	c := newCodexRelay(t, nil)
	path := c.write(codexFile, strings.ReplaceAll(rolloutMeta(codexSession), "/work", shop)+codexSays("hello"))
	event := strings.Replace(codexEvent(codexSession, path), "/work", shop, 1)
	back := gitThat(t, gitHangs)
	c.hook(event)
	if got := c.requests; len(got) != 0 {
		t.Errorf("requests = %q, want none", got)
	}
	if _, err := os.Stat(filepath.Join(c.configDir, catchupDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("there is a state of the rollout files: %v", err)
	}
	if got := fileLines(t, filepath.Join(c.configDir, "events.wal")); len(got) != 1 {
		t.Errorf("events.wal = %q, want the event", got)
	}
	back()
	c.hook(event)
	if got := c.stored(codexSession, ""); strings.Count(got, "\n") != 2 {
		t.Errorf("stored = %q, want the lines", got)
	}
	if got := fileLines(t, filepath.Join(c.configDir, "events.wal")); len(got) != 0 {
		t.Errorf("events.wal = %q, want it empty", got)
	}
}

// The reasons for which a call cannot tell its repository, and what is no such reason.
func TestWhenTheRepositoryOfACallIsUntold(t *testing.T) {
	srv := newSettingsServer(t)
	shop, broken := checkout(t, shopOrigin), checkout(t, blogOrigin)
	if err := os.WriteFile(filepath.Join(broken, "mind-palace.config.yaml"), []byte("remote: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	allowed, damaged := checkout(t, ""), func(name string) func(*App) {
		return func(app *App) {
			if err := os.WriteFile(filepath.Join(app.proc.Copies().Dir, name), []byte("["), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for name, tc := range map[string]struct {
		ctx    context.Context
		dir    string
		untold bool
		spoil  func(app *App)
	}{
		"git does not answer":                {ended, shop, true, nil},
		"its configuration does not load":    {t.Context(), broken, true, nil},
		"no copy yet":                        {t.Context(), shop, false, nil},
		"a folder that is gone":              {t.Context(), filepath.Join(t.TempDir(), "gone"), false, nil},
		"a folder in no repository":          {t.Context(), t.TempDir(), false, nil},
		"a checkout that nobody allowed":     {t.Context(), checkout(t, ""), false, nil},
		"a folder that the machine excludes": {t.Context(), filepath.Join(shop, "own"), false, nil},
		"damaged decisions":                  {t.Context(), allowed, true, damaged("repositories-allowed.json")},
		"damaged decisions of no matter":     {t.Context(), shop, false, damaged("repositories-allowed.json")},
		"a damaged copy, and no answer":      {t.Context(), allowed, true, damaged(filepath.Join("repositories", strings.ToLower(filepath.Base(allowed))+".json"))},
	} {
		app := repoApp(t, srv.linked(map[string]any{"excludePaths": []string{filepath.Join(shop, "own")}}))
		if tc.spoil != nil {
			slug := strings.ToLower(filepath.Base(allowed))
			keep(t, app, slug, repoAnswer(slug, nil), time.Now())
			tc.spoil(app)
		}
		app.beforeListeners(tc.ctx, repoEvent(agenthook.KindToolPost, tc.dir), true)
		if app.proc.Untold != tc.untold || app.proc.HoldsBack() != tc.untold {
			t.Errorf("%s: untold %v, holds back %v, want %v", name, app.proc.Untold, app.proc.HoldsBack(), tc.untold)
		}
		waits := strings.Contains(strings.Join(repoLog(t, app), "\n"), "the capture waits")
		if waits != tc.untold {
			t.Errorf("%s: hook.log = %q", name, repoLog(t, app))
		}
	}
}

func TestTheSynchronousListenersStillRun(t *testing.T) {
	sessionEnv(t, memsession.New())
	srv := newSettingsServer(t)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	first := repoApp(t, srv.linked(map[string]any{"excludePaths": []string{"/own"}}))
	path := first.sess.configPath
	keep(t, first, blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
	keep(t, first, shopSlug, repoAnswer(shopSlug, map[string]string{"peerGuard": "false"}), time.Now())
	hookIn(t, path, blog)
	gitThat(t, gitHangs)
	payload, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse", "cwd": shop, "session_id": "sid-1", "tool_name": "Bash",
		"tool_input": map[string]any{"command": "echo x > docs/plans/0009-abc-impl-new.md"},
	})
	if r := hookRun(t, string(payload), "--config", path); r.code != 0 || !strings.Contains(r.stdout, `"permissionDecision":"deny"`) {
		t.Errorf("got %+v, want the write guard's denial", r)
	}
	if lines := repoLog(t, first); len(lines) != 1 || strings.Contains(lines[0], "the capture waits") {
		t.Errorf("hook.log = %q, want one line, and nothing of a capture, which this run has none of", lines)
	}
	app := hookIn(t, path, shop)
	if !app.proc.Untold || app.proc.Repo != nil || !app.sessionConfig().PeerGuardEnabled() {
		t.Errorf("untold = %v, repo = %+v, want the machine's own configuration", app.proc.Untold, app.proc.Repo)
	}
	wantExcluded(t, app, "/own", folderIn(t, blog, "secrets"))
}

func TestLocalModeHoldsNothingBack(t *testing.T) {
	shop := checkout(t, shopOrigin)
	gitThat(t, gitHangs)
	runs := countMemoryRuns(t)
	configPath, _ := relayConfig(t, "", "")
	payload, _ := json.Marshal(map[string]any{"hook_event_name": "SessionEnd", "cwd": shop, "session_id": "sid-1"})
	runRelay(t, configPath, string(payload))
	waits := fileLines(t, filepath.Join(filepath.Dir(configPath), "events.wal")) // no daemon runs
	if len(waits) != 1 || strings.Contains(waits[0], "account_id") || *runs != 1 {
		t.Errorf("events.wal = %q, %d memory runs; want the event as it came, and the run", waits, *runs)
	}
	if lines := fileLines(t, filepath.Join(filepath.Dir(configPath), "hook.log")); len(lines) != 0 {
		t.Errorf("hook.log = %q", lines)
	}
	app := appFor(configPath)
	app.beforeListeners(t.Context(), repoEvent(agenthook.KindToolPost, shop), true)
	if app.proc.Untold || app.proc.HoldsBack() {
		t.Error("local mode holds something back")
	}
}

// gitCalls is a git that writes a line for each call, and how many there were since the
// last time.
func gitCalls(t *testing.T) func() int {
	t.Helper()
	file := filepath.Join(t.TempDir(), "calls")
	gitThat(t, fmt.Sprintf(`echo "$*" >> '%s'; exec %%s "$@"`, file))
	return func() int {
		n := len(fileLines(t, file))
		_ = os.Remove(file)
		return n
	}
}

func TestTheStoreOfARepositoryIsBuiltOnce(t *testing.T) {
	sessionEnv(t, memsession.New())
	opened, prev := 0, openSessionStore
	openSessionStore = func(ctx context.Context, cfg session.Config) (session.Store, error) { opened++; return prev(ctx, cfg) }
	t.Cleanup(func() { openSessionStore = prev })
	srv := newSettingsServer(t)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	nested := filepath.Join(shop, "nested")
	for _, dir := range []string{nested, filepath.Join(shop, "sub", "folder"), filepath.Join(blog, "sub")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := osexec.Command("git", "-C", nested, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	override := filepath.Join(shop, "override")
	if err := os.Mkdir(override, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(override, "mind-palace.config.yaml"), []byte("remote: {project: other}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(shop, link); err != nil {
		t.Skip(err)
	}
	app := hookIn(t, repoApp(t, srv.linked(nil)).sess.configPath, filepath.Join(shop, "sub"))
	calls := gitCalls(t)
	storeOf := func(dir string) session.Store {
		t.Helper()
		st, err := app.proc.StoreFor(t.Context(), dir)
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		return st
	}
	own, err := app.sessionStore(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{shop, filepath.Join(shop, "sub", "folder"), filepath.Join(shop, "gone"), link} {
		if storeOf(dir) != own {
			t.Errorf("%s: not the hook's own store", dir)
		}
	}
	if n := calls(); n != 0 {
		t.Errorf("%d calls of git for the hook's own repository", n)
	}
	of := storeOf(blog)
	if of == own || storeOf(filepath.Join(blog, "sub")) != of || storeOf(blog) != of {
		t.Error("the other repository has not one store of its own")
	}
	if n := calls(); n != 2 { // its top folder, and its origin
		t.Errorf("%d calls of git for the other repository, want 2", n)
	}
	for _, dir := range []string{nested, override, ""} {
		if st := storeOf(dir); st == own || st == of {
			t.Errorf("%q: has the store of another repository", dir)
		}
	}
	if opened != 1 {
		t.Errorf("the store was opened %d times", opened)
	}
	app.closeSessionStore()
	if again := storeOf(blog); again == of || opened != 2 {
		t.Error("the store of a repository outlives the one it is built over")
	}
}

// Folders of which git says nothing take a second in all, once.
func TestTheTimeForOtherFoldersIsBounded(t *testing.T) {
	sessionEnv(t, memsession.New())
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	var others []string
	for range 5 {
		others = append(others, checkout(t, blogOrigin))
	}
	app := hookIn(t, repoApp(t, srv.linked(nil)).sess.configPath, shop)
	// A child that keeps the output open holds up what waits for git.
	back := gitThat(t, "sleep 15 &\nexec %s \"$@\"")
	began := time.Now()
	for range 2 {
		for _, dir := range others {
			if _, err := app.proc.StoreFor(t.Context(), dir); !errors.Is(err, repocall.ErrUntold) || strings.Contains(err.Error(), dir) ||
				errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				t.Errorf("err = %v, want repocall.ErrUntold alone, without the folder", err)
			}
		}
	}
	if took, limit := time.Since(began), repocall.FoldersTimeout+repocall.FoldersTimeout/2; took > limit {
		t.Errorf("took %v, want %v at most", took, limit)
	}
	back()
	if st, err := app.proc.StoreFor(t.Context(), filepath.Join(shop, "sub")); err != nil || st == nil {
		t.Errorf("the hook's own repository after that: %v", err)
	}
}

func TestFoldersThatAreNotKnownHoldTheCaptureBack(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	secrets := filepath.Join(blog, "secrets")
	runs := countMemoryRuns(t)
	r := newClaudeRelay(t, map[string]any{"excludePaths": []string{"/own"}})
	keep(t, appFor(r.configPath), blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
	keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
	hookIn(t, r.configPath, blog)
	r.step(shop, "a")
	r.want("a | a")
	r.wait("sid-x", secrets, map[string]any{"prompt": "words"})
	r.wait("sid-y", shop, map[string]any{"prompt": "words"})
	file := filepath.Join(r.configDir, "repositories-folders.json")
	whole, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("["), 0o600); err != nil {
		t.Fatal(err)
	}
	r.line(shop, "line b")
	r.heldBack(3, "other repositories are not known", func() { r.event("PostToolUse", shop, "event b") })
	r.heldBack(4, "repositories-folders.json", func() { r.event("SessionEnd", shop, "") })
	r.heldBack(5, "remove the file to end this", func() { r.event("SessionStart", shop, "") })
	if *runs != 0 {
		t.Errorf("%d memory runs were started", *runs)
	}
	payload, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse", "cwd": shop, "session_id": claudeSession, "tool_name": "Bash",
		"tool_input": map[string]any{"command": "echo x > docs/plans/0009-abc-impl-new.md"},
	})
	if r := hookRun(t, string(payload), "--config", r.configPath); !strings.Contains(r.stdout, `"permissionDecision":"deny"`) {
		t.Errorf("got %+v, want the write guard's denial", r)
	}
	if err := os.WriteFile(file, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	r.event("PostToolUse", shop, "event c")
	r.waiting(0)
	r.want("a b c | a b")
	if events, record := r.eventsOf("sid-x"); events != "" || record != "" {
		t.Errorf("sent = %s, %s; want nothing of the session in the excluded folder", events, record)
	}
	if events, _ := r.eventsOf("sid-y"); events == "" {
		t.Error("what waited in no excluded folder was not sent")
	}
}

// What cannot be read could ask for more care than the machine's own configuration, so
// the data waits. What is not there asks for nothing.
func TestDataWaitsWhenTheSettingsOfItsRepositoryCannotBeRead(t *testing.T) {
	sessionEnv(t, memsession.New())
	srv := newSettingsServer(t)
	shop, blog, broken, undecided := checkout(t, shopOrigin), checkout(t, blogOrigin), checkout(t, blogOrigin), checkout(t, "")
	if err := os.WriteFile(filepath.Join(broken, "mind-palace.config.yaml"), []byte("remote: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	app := hookIn(t, repoApp(t, srv.linked(nil)).sess.configPath, shop)
	path := app.sess.configPath
	slug := strings.ToLower(filepath.Base(undecided))
	keep(t, app, slug, repoAnswer(slug, nil), time.Now())
	store := app.proc.Copies()
	write := func(t *testing.T, file, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(file) })
	}
	for name, tc := range map[string]struct {
		dir    string
		spoil  func(t *testing.T)
		untold bool
	}{
		"no copy":                         {blog, nil, false},
		"a damaged copy":                  {blog, func(t *testing.T) { write(t, store.Path(blogSlug), "{") }, true},
		"a checkout without a yes":        {undecided, nil, false},
		"damaged decisions":               {undecided, func(t *testing.T) { write(t, filepath.Join(store.Dir, "repositories-allowed.json"), "[") }, true},
		"damaged folders":                 {blog, func(t *testing.T) { write(t, filepath.Join(store.Dir, "repositories-folders.json"), "[") }, true},
		"damaged folders, and no folder":  {"", func(t *testing.T) { write(t, filepath.Join(store.Dir, "repositories-folders.json"), "[") }, true},
		"a configuration that is no YAML": {broken, nil, true},
		"no folder":                       {"", nil, false},
		"a folder of another system":      {`C:\work`, nil, false},
		"a damaged copy, and no folder":   {"", func(t *testing.T) { write(t, store.Path(blogSlug), "{") }, true},
		"a file system that is away": {filepath.Join(blog, "away"), func(t *testing.T) {
			t.Cleanup(realpath.Replace(func(dir string) (string, error) { return "", syscall.EIO }))
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			app := hookIn(t, path, shop)
			if tc.spoil != nil {
				tc.spoil(t)
			}
			st, err := app.proc.StoreFor(t.Context(), tc.dir)
			if untold := errors.Is(err, repocall.ErrUntold); untold != tc.untold || (st == nil) != tc.untold || err != nil && !untold {
				t.Errorf("StoreFor = %v, %v; want it untold: %v", st, err, tc.untold)
			}
			if err != nil && tc.dir != "" && strings.Contains(err.Error(), tc.dir) {
				t.Errorf("the error names the folder: %v", err)
			}
		})
	}
	app = hookIn(t, path, shop)
	byPath, err := app.proc.StoreFor(t.Context(), blog)
	byAddress, err2 := app.proc.StoreFor(t.Context(), "file://"+filepath.ToSlash(blog))
	if err != nil || err2 != nil || byPath != byAddress {
		t.Errorf("a folder and its address have two stores: %v, %v", err, err2)
	}
}

// answers has the relay's server answer for the settings of slug, and returns how many
// requests for settings of it there were. status 0 is an answer, else the request fails so.
func (r *claudeRelay) answers(slug string, answer reposettings.Answer, status int) (asked func() int) {
	n := 0
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
		if req.URL.Path != reposettings.Path(slug) {
			return false
		}
		r.srv.mu.Lock()
		n++
		r.srv.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			return true
		}
		result, _ := json.Marshal(answer)
		_, _ = io.WriteString(w, `{"ok":true,"result":`+string(result)+`}`)
		return true
	}
	return func() int {
		r.srv.mu.Lock()
		defer r.srv.mu.Unlock()
		return n
	}
}

// lines is the seqs and the texts of the session's transcript lines on the server.
func (r *claudeRelay) lines() string {
	r.t.Helper()
	docs, err := r.backing.TranscriptLines(context.Background(), session.LineQuery{AccountID: testAccount, SessionID: claudeSession, Limit: 1000})
	if err != nil {
		r.t.Fatal(err)
	}
	var out []string
	for _, d := range docs {
		line, _ := d["line"].(map[string]any)
		message, _ := line["message"].(map[string]any)
		out = append(out, fmt.Sprintf("%v:%v", d["seq"], cmp.Or[any](message["content"], line["text"])))
	}
	return strings.Join(out, " ")
}

// A session that was in two repositories is caught up by a hook in one of them.
func TestALineOfAnotherRepositoryKeepsItsSettings(t *testing.T) {
	const customer = "CUSTOMER-123"
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	moved := func(t *testing.T, settings map[string]string) *claudeRelay {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, settings), time.Now())
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
		r.line(shop, "a")
		r.line(blog, "b-"+customer)
		appendLine(t, r.transcript, `{"type":"system","text":"c-`+customer+`"}`)
		r.line(shop, "d-"+customer)
		return r
	}
	t.Run("masked", func(t *testing.T) {
		r := moved(t, nil)
		r.event("PostToolUse", shop, "ls")
		got := r.lines()
		if parts := strings.Fields(got); len(parts) != 4 || parts[0] != "0:a" || !strings.HasPrefix(parts[1], "1:b-[REDACTED") || !strings.HasPrefix(parts[2], "2:c-[REDACTED") || parts[3] != "3:d-"+customer {
			t.Errorf("lines = %q, want those of the other repository masked", got)
		}
	})
	t.Run("without content", func(t *testing.T) {
		r := moved(t, map[string]string{"captureContent": "false"})
		r.event("PostToolUse", shop, "ls")
		r.event("PostToolUse", shop, "ls")
		if got := r.lines(); got != "0:a 3:d-"+customer {
			t.Errorf("lines = %q, want none of the other repository", got)
		}
		if lines := r.log(); len(lines) != 0 {
			t.Errorf("hook.log = %q", lines)
		}
	})
	t.Run("git does not answer there", func(t *testing.T) {
		r := moved(t, nil)
		back := gitThat(t, gitHangsIn(blog))
		for range 2 {
			r.event("PostToolUse", shop, "ls")
			if got := r.lines(); got != "0:a" {
				t.Errorf("lines = %q, want what is before the line", got)
			}
			if lines := r.log(); len(lines) != 1 || strings.Count(lines[0], repocall.ErrUntold.Error()) != 1 || strings.Contains(lines[0], blog) {
				t.Errorf("hook.log = %q, want a line for the session, without the folder", lines)
			}
		}
		back()
		r.event("PostToolUse", shop, "ls")
		if got := r.lines(); strings.Count(got, customer) != 1 || !strings.HasSuffix(got, "3:d-"+customer) {
			t.Errorf("lines = %q, want all, those of the other repository masked", got)
		}
	})
	t.Run("a session that stays", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
		r.step(shop, "a")
		r.requests()
		for _, text := range []string{"b", "c", "d"} {
			r.line(shop, "line "+text)
		}
		r.line(filepath.Join(shop, "sub"), "line e")
		calls := gitCalls(t)
		r.event("PostToolUse", shop, "event b")
		want := []string{"POST /api/v1/session/hook-events", "POST /api/v1/session/sessions/sid-c/state", "POST /api/v1/session/sessions/sid-c/touch", "PUT /api/v1/session/sessions", "PUT /api/v1/session/transcript-lines"}
		got := r.requests()
		slices.Sort(got)
		if n := calls(); !slices.Equal(got, want) || n != stayingGitCalls {
			t.Errorf("requests = %q, git was called %d times; want %q and %d", got, n, want, stayingGitCalls)
		}
	})
}

// stayingGitCalls is how often a tool call of a session that never moved asks git.
const stayingGitCalls = 4

// Nothing tells the repository of such data, now or later, so it gets the care that any
// of them asks for.
func TestDataOfNoKnownFolderIsAsStrictAsAnyCopy(t *testing.T) {
	const customer = "CUSTOMER-123"
	shop := checkout(t, shopOrigin)
	for name, tc := range map[string]struct{ cwd, record string }{
		"no folder":                  {"", ""},
		"a folder that is gone":      {filepath.Join(t.TempDir(), "gone"), ""},
		"a folder of another system": {`C:\work\blog`, ""},
		"a part of a path":           {"work", ""},
		"an address without one":     {"file:work", ""},
		"a masked folder":            {filepath.Join(shop, "[REDACTED:customer]"), ""},
		"a masked folder, recorded":  {"", filepath.Join(shop, "[PRIVATE]", "sub")},
	} {
		t.Run(name, func(t *testing.T) {
			relay := func(t *testing.T) *claudeRelay {
				r := newClaudeRelay(t, nil)
				if tc.record != "" {
					if err := r.backing.UpsertSession(t.Context(), session.Session{SessionID: "sid-x", AccountID: testAccount, Cwd: tc.record, LastSeen: time.Now().Add(-time.Hour)}); err != nil {
						t.Fatal(err)
					}
				}
				r.wait("sid-x", tc.cwd, map[string]any{"prompt": "the words", "permission_mode": customer})
				return r
			}
			r := relay(t)
			keep(t, appFor(r.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, map[string]string{"captureContent": "false"}), time.Now())
			r.event("PostToolUse", shop, "echo "+customer)
			if events, _ := r.eventsOf("sid-x"); events == "" || strings.Contains(events, customer) || strings.Contains(events, "the words") {
				t.Errorf("sent = %s, want it masked and without content", events)
			}
			if own, _ := r.eventsOf(claudeSession); !strings.Contains(own, "echo "+customer) {
				t.Errorf("the hook's own event = %s, want it as it is", own)
			}
			r.waiting(0)

			r = relay(t)
			r.event("PostToolUse", shop, "ls")
			if events, _ := r.eventsOf("sid-x"); !strings.Contains(events, customer) || !strings.Contains(events, "the words") {
				t.Errorf("without a copy: sent = %s, want it as the machine's own configuration has it", events)
			}

			r = relay(t)
			file := appFor(r.configPath).proc.Copies().Path(blogSlug)
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			r.event("PostToolUse", shop, "ls")
			r.waiting(1)
			if events, _ := r.eventsOf("sid-x"); events != "" {
				t.Errorf("with a damaged copy: sent = %s, want it to wait", events)
			}
			if lines := r.log(); len(lines) != 1 || strings.Count(lines[0], repocall.ErrUntold.Error()) != 1 {
				t.Errorf("hook.log = %q, want one line", lines)
			}
		})
	}
}

// The folder of the present event can be gone too, as a worktree that was removed.
func TestAHookInAFolderThatIsGone(t *testing.T) {
	const customer = "CUSTOMER-123"
	blog := checkout(t, blogOrigin)
	for name, tc := range map[string]struct {
		dir     string
		content bool
	}{
		"in no checkout": {filepath.Join(t.TempDir(), "gone"), false},
		"in a checkout":  {filepath.Join(blog, "gone"), true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newClaudeRelay(t, nil)
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, map[string]string{"captureContent": "false"}), time.Now())
			keep(t, appFor(r.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), time.Now())
			r.step(tc.dir, customer)
			events, _ := r.eventsOf(claudeSession)
			if events == "" || strings.Contains(events+r.lines(), customer) || strings.Contains(events, "tool_input") != tc.content || (r.lines() != "") != tc.content {
				t.Errorf("sent = %s, %s; want it masked, with content: %v", events, r.lines(), tc.content)
			}
			if lines := r.log(); len(lines) != 0 {
				t.Errorf("hook.log = %q", lines)
			}
		})
	}
	t.Run("a damaged copy", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		file := appFor(r.configPath).proc.Copies().Path(shopSlug)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		r.heldBack(1, "cannot be read", func() { r.event("PostToolUse", filepath.Join(t.TempDir(), "gone"), "words") })
	})
}

// A waiting event of a repository that this machine has no settings of: its session can
// have begun while the server was away.
func TestARepositoryWithoutACopyIsAskedForBeforeItsDataGoesOut(t *testing.T) {
	const customer = "CUSTOMER-123"
	shop, blog, clone := checkout(t, shopOrigin), checkout(t, blogOrigin), checkout(t, blogOrigin)
	strict := masking(blogSlug, `CUSTOMER-[0-9]+`, map[string]string{"captureContent": "false"})
	waits := func(r *claudeRelay) {
		r.wait("sid-b", blog, map[string]any{"prompt": "the words", "permission_mode": customer})
		r.wait("sid-b2", filepath.Join(blog, "sub"), map[string]any{"prompt": "the words", "permission_mode": customer})
		r.wait("sid-d", clone, map[string]any{"prompt": "the words", "permission_mode": customer})
	}
	// sent is the events that arrived of the three sessions, one text for each.
	sent := func(r *claudeRelay) (out []string) {
		for _, id := range []string{"sid-b", "sid-b2", "sid-d"} {
			if events, _ := r.eventsOf(id); events != "" {
				out = append(out, events)
			}
		}
		return out
	}
	as := func(t *testing.T, r *claudeRelay, free bool) {
		t.Helper()
		got := sent(r)
		for _, events := range got {
			if strings.Contains(events, customer) != free || strings.Contains(events, "the words") != free {
				t.Errorf("sent = %s, want it as it came: %v", events, free)
			}
		}
		if len(got) != 3 {
			t.Errorf("events of %d sessions arrived, want 3", len(got))
		}
	}
	strictly := func(t *testing.T, r *claudeRelay) { t.Helper(); as(t, r, false) }
	freely := func(t *testing.T, r *claudeRelay) { t.Helper(); as(t, r, true) }
	t.Run("an answer", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		asked := r.answers(blogSlug, strict, 0)
		waits(r)
		r.event("PostToolUse", shop, "ls")
		strictly(t, r)
		r.event("PostToolUse", shop, "ls")
		if n := asked(); n != 1 {
			t.Errorf("%d requests, want one", n)
		}
	})
	t.Run("a copy of another login", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, nil), time.Now())
		c, _ := appFor(r.configPath).proc.Copies().Read(blogSlug)
		c.Identity.Credential = "another"
		raw, _ := json.Marshal(c)
		if err := statefile.WriteFile(appFor(r.configPath).proc.Copies().Path(blogSlug), raw); err != nil {
			t.Fatal(err)
		}
		asked := r.answers(blogSlug, strict, 0)
		waits(r)
		r.event("PostToolUse", shop, "ls")
		strictly(t, r)
		if n := asked(); n != 1 {
			t.Errorf("%d requests, want one", n)
		}
	})
	t.Run("no answer", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		asked := r.answers(blogSlug, strict, http.StatusServiceUnavailable)
		waits(r)
		r.event("PostToolUse", shop, "ls")
		freely(t, r)
		if n := asked(); n != 1 {
			t.Errorf("%d requests, want one for the process", n)
		}
	})
	t.Run("no answer before, and one now", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		r.answers(blogSlug, strict, http.StatusServiceUnavailable)
		hookIn(t, r.configPath, blog)
		runRelay(t, r.configPath, `{"hook_event_name":"PostToolUse","session_id":"sid-z","cwd":"`+blog+`"}`)
		asked := r.answers(blogSlug, strict, 0)
		aMinuteLater(t, appFor(r.configPath), blogSlug)
		waits(r)
		r.event("PostToolUse", shop, "ls")
		strictly(t, r)
		if n := asked(); n != 1 {
			t.Errorf("%d requests, want one", n)
		}
	})
	t.Run("an answer that takes longer than git may", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		asked := r.answers(blogSlug, strict, 0)
		answer := r.srv.answer
		r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
			if req.URL.Path == reposettings.Path(blogSlug) {
				time.Sleep(repocall.FoldersTimeout + 50*time.Millisecond)
			}
			return answer(w, req)
		}
		waits(r)
		r.event("PostToolUse", shop, "ls")
		strictly(t, r)
		if n := asked(); n != 1 {
			t.Errorf("%d requests, want one", n)
		}
	})
	t.Run("a server without the route", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		asked := r.answers(blogSlug, strict, http.StatusNotFound)
		waits(r)
		r.event("PostToolUse", shop, "ls")
		freely(t, r)
		r.wait("sid-e", blog, nil)
		r.event("PostToolUse", shop, "ls")
		r.waiting(0)
		if n := asked(); n != 1 {
			t.Errorf("%d requests, want none for an hour after the 404", n)
		}
	})
	t.Run("a folder that the machine excludes", func(t *testing.T) {
		r := newClaudeRelay(t, map[string]any{"excludePaths": []string{blog, clone}})
		asked := r.answers(blogSlug, strict, 0)
		waits(r)
		r.event("PostToolUse", shop, "ls")
		if got := sent(r); len(got) != 0 {
			t.Errorf("sent = %s", got)
		}
		app := hookIn(t, r.configPath, shop)
		if _, err := app.proc.StoreFor(t.Context(), blog); err != nil {
			t.Error(err)
		}
		if n := asked(); n != 0 {
			t.Errorf("%d requests, want none", n)
		}
	})
	// holding has the lock of the copies taken from the moment of the request on.
	holding := func(t *testing.T, r *claudeRelay) (release func()) {
		t.Helper()
		release = func() {}
		answer := r.srv.answer
		r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
			if req.URL.Path == reposettings.Path(blogSlug) {
				free, held, err := statefile.TryLock(filepath.Join(r.configDir, "repositories.lock"))
				if held || err != nil {
					t.Error(held, err)
				} else {
					release = free
				}
			}
			return answer(w, req)
		}
		return func() { release(); r.srv.answer = answer }
	}
	t.Run("an answer that cannot be kept", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
		asked := r.answers(blogSlug, strict, 0)
		release := holding(t, r)
		waits(r)
		r.event("PostToolUse", shop, "ls")
		release()
		strictly(t, r)
		if n := asked(); n != 1 {
			t.Errorf("%d requests, want one", n)
		}
	})
	t.Run("no answer, and that cannot be kept", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
		asked := r.answers(blogSlug, strict, http.StatusServiceUnavailable)
		release := holding(t, r)
		waits(r)
		r.event("PostToolUse", shop, "ls")
		release()
		freely(t, r)
		if n := asked(); n != 1 {
			t.Errorf("%d requests, want one", n)
		}
	})
	t.Run("the answer for the hook's own repository cannot be kept", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		r.answers(blogSlug, strict, 0)
		release := holding(t, r)
		r.step(blog, customer)
		release()
		r.waiting(0)
		if lines := r.log(); r.lines() != "" || strings.Contains(strings.Join(lines, "\n"), "waits") || !strings.Contains(strings.Join(lines, "\n"), "the server's answer could not be kept") {
			t.Errorf("sent = %q, hook.log = %q; want no content, and why it is not kept", r.lines(), lines)
		}
		if events, _ := r.eventsOf(claudeSession); events == "" || strings.Contains(events, customer) {
			t.Errorf("sent = %s, want it masked", events)
		}
	})
	t.Run("a checkout that the machine excludes, and one that it does not", func(t *testing.T) {
		r := newClaudeRelay(t, map[string]any{"excludePaths": []string{blog}})
		asked := r.answers(blogSlug, strict, 0)
		app := hookIn(t, r.configPath, shop)
		for _, dir := range []string{blog, clone} {
			if _, err := app.proc.StoreFor(t.Context(), dir); err != nil {
				t.Error(err)
			}
			if n, want := asked(), map[string]int{blog: 0, clone: 1}[dir]; n != want {
				t.Errorf("%d requests, want %d", n, want)
			}
		}
		if got, err := app.proc.ConfigFor(t.Context(), clone); err != nil || got.CapturesContent() {
			t.Error("the settings that the server gave do not apply in the second checkout")
		}
	})
	t.Run("another login during the request", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		r.answers(blogSlug, strict, 0)
		answer := r.srv.answer
		r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
			if req.URL.Path == reposettings.Path(blogSlug) {
				raw, err := os.ReadFile(r.configPath)
				if err == nil {
					err = os.WriteFile(r.configPath, bytes.Replace(raw, []byte(relayToken), []byte("another"), 1), 0o600)
				}
				if err != nil {
					t.Error(err)
				}
			}
			return answer(w, req)
		}
		if _, err := hookIn(t, r.configPath, shop).proc.StoreFor(t.Context(), blog); !errors.Is(err, repocall.ErrUntold) {
			t.Errorf("err = %v, want the data to wait", err)
		}
	})
	t.Run("the copies cannot be written", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
		release, held, err := statefile.TryLock(filepath.Join(r.configDir, "repositories.lock"))
		if err != nil || held {
			t.Fatal(held, err)
		}
		asked := r.answers(blogSlug, strict, 0)
		r.wait("sid-b", blog, map[string]any{"prompt": customer})
		r.wait("sid-d", clone, map[string]any{"prompt": customer})
		r.event("PostToolUse", shop, "ls")
		r.waiting(2) // the second asks for nothing, and has the same problem
		release()
		if n := asked(); n != 0 {
			t.Errorf("%d requests", n)
		}
		r.event("PostToolUse", shop, "ls")
		r.waiting(0)
		if got := sent(r); len(got) != 2 || strings.Contains(strings.Join(got, ""), customer) {
			t.Errorf("sent = %s, want both masked", got)
		}
	})
}

// An event without a folder belongs to the folder in which the agent ran the hook.
func TestAHeldEventKeepsTheFolderOfItsCall(t *testing.T) {
	const customer = "CUSTOMER-123"
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	r := newClaudeRelay(t, nil)
	keep(t, appFor(r.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), time.Now())
	keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, map[string]string{"captureContent": "false"}), time.Now())
	t.Chdir(blog)
	back := gitThat(t, gitHangs)
	runRelay(t, r.configPath, `{"hook_event_name":"UserPromptSubmit","session_id":"sid-b","prompt":"the words of `+customer+`"}`)
	back()
	t.Chdir(shop)
	r.waiting(1)
	r.event("PostToolUse", shop, "ls")
	r.waiting(0)
	events, record := r.eventsOf("sid-b")
	if !strings.Contains(events, "the words of [REDACTED") || strings.Contains(events+record, wal.FolderField) || strings.Contains(events, blog) {
		t.Errorf("sent = %s, %s; want it by the settings of its folder, and as it came", events, record)
	}
}

// The folder of the call says whether its session was in an excluded one, as the folder
// that an event names itself does.
func TestAnEventWithoutAFolderFromAnExcludedFolderIsNotSent(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	secrets := filepath.Join(blog, "secrets")
	if err := os.MkdirAll(secrets, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, cloud := range map[string]bool{"the machine's own": false, "one of Clued Cloud": true} {
		t.Run(name, func(t *testing.T) {
			var own map[string]any
			if !cloud {
				own = map[string]any{"excludePaths": []string{secrets}}
			}
			r := newClaudeRelay(t, own)
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			if cloud {
				keep(t, appFor(r.configPath), blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
				hookIn(t, r.configPath, blog)
			}
			call := func(id, cwd string) {
				raw, _ := json.Marshal(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": id, "prompt": "words"})
				if cwd != "" {
					raw, _ = json.Marshal(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": id, "prompt": "words", "cwd": cwd})
				}
				runRelay(t, r.configPath, string(raw))
			}
			check := func(id string) {
				t.Helper()
				if events, record := r.eventsOf(id); events != "" || record != "" {
					t.Errorf("sent = %s, %s; want nothing of the session", events, record)
				}
				marker := func(id string) string {
					raw, _ := os.ReadFile(filepath.Join(r.configDir, catchupDirName, id+"-excluded.json"))
					return string(raw)
				}
				if got, want := marker(id), marker("sid-named"); got == "" || got != want {
					t.Errorf("the marker = %q, want that of an event that names the folder, %q", got, want)
				}
			}
			t.Chdir(secrets)
			back := gitThat(t, gitHangs)
			call("sid-held", "")
			call("sid-named", secrets)
			back()
			r.waiting(2)
			t.Chdir(shop)
			r.event("PostToolUse", shop, "ls")
			r.waiting(0)
			check("sid-held")
			// Later events of it can name another folder.
			call("sid-held", shop)
			check("sid-held")

			t.Chdir(secrets)
			call("sid-present", "")
			check("sid-present")
			r.waiting(0)
		})
	}
}

// What a transcript begins with was written where the session began.
func TestTheFirstLinesOfATranscriptGoByTheFirstFolder(t *testing.T) {
	const customer = "CUSTOMER-123"
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	r := newClaudeRelay(t, nil)
	keep(t, appFor(r.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), time.Now())
	keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
	appendLine(t, r.transcript, `{"type":"queue-operation","text":"a-`+customer+`"}`)
	appendLine(t, r.transcript, `{"type":"last-prompt","text":"b-`+customer+`"}`)
	r.line(blog, "c")
	r.line(shop, "d-"+customer)
	r.event("PostToolUse", shop, "ls")
	if parts := strings.Fields(r.lines()); len(parts) != 4 || !strings.HasPrefix(parts[0], "0:a-[REDACTED") || !strings.HasPrefix(parts[1], "1:b-[REDACTED") || parts[3] != "3:d-"+customer {
		t.Errorf("lines = %q, want the first ones masked", parts)
	}
}

// holdCopies holds the lock of the copies, as another process that writes them does.
func holdCopies(t *testing.T, configDir string) (release func()) {
	t.Helper()
	release, held, err := statefile.TryLock(filepath.Join(configDir, "repositories.lock"))
	if err != nil || held {
		t.Fatal(held, err)
	}
	return sync.OnceFunc(release)
}

// While another process has the lock the server cannot be asked. That holds back what
// there can be settings for, and nothing else.
func TestACallThatCannotAskNowHoldsItsCaptureBack(t *testing.T) {
	const customer = "CUSTOMER-123"
	blog, plain := checkout(t, blogOrigin), checkout(t, "")
	strict := masking(blogSlug, `CUSTOMER-[0-9]+`, nil)
	t.Run("a repository without a copy", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		asked := r.answers(blogSlug, strict, 0)
		release := holdCopies(t, r.configDir)
		r.line(blog, "line "+customer)
		r.heldBack(1, reposettings.ErrAskLater.Error(), func() { r.event("PostToolUse", blog, "words "+customer) })
		release()
		r.event("PostToolUse", blog, "ls")
		r.waiting(0)
		events, _ := r.eventsOf(claudeSession)
		if strings.Count(events, "\n") != 2 || strings.Contains(events+r.lines(), customer) || !strings.Contains(r.lines(), "[REDACTED") || asked() != 1 {
			t.Errorf("sent = %s, %s after %d requests; want both events and the line masked", events, r.lines(), asked())
		}
	})
	t.Run("one with a stale answer", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, strict, time.Now().Add(-time.Hour))
		defer holdCopies(t, r.configDir)()
		r.event("PostToolUse", blog, customer)
		r.waiting(0)
		if events, _ := r.eventsOf(claudeSession); events == "" || strings.Contains(events, customer) {
			t.Errorf("sent = %s, want it at once by the copy", events)
		}
	})
	for name, dir := range map[string]string{"a checkout without its yes": plain, "no repository": t.TempDir()} {
		t.Run(name, func(t *testing.T) {
			r := newClaudeRelay(t, nil)
			defer holdCopies(t, r.configDir)()
			r.wait("sid-x", checkout(t, ""), map[string]any{"prompt": customer}) // and as another one's
			r.event("PostToolUse", dir, customer)
			r.waiting(0)
			for _, id := range []string{claudeSession, "sid-x"} {
				if events, _ := r.eventsOf(id); !strings.Contains(events, customer) {
					t.Errorf("sent of %s = %s, want it at once as the machine's own configuration has it", id, events)
				}
			}
		})
	}
	t.Run("a checkout with its yes", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		app := appFor(r.configPath)
		id, _ := reposettings.IdentityOf(app.ownSessionConfig())
		place, err := app.proc.Place(t.Context(), plain)
		if err != nil {
			t.Fatal(err)
		}
		if err := app.proc.Copies().Decide(t.Context(), reposettings.Decision{Identity: id, Root: place.Root, Slug: place.Project.Slug, Authority: "project:x", Allowed: true, At: time.Now()},
			func() (reposettings.Identity, bool) { return id, true }); err != nil {
			t.Fatal(err)
		}
		defer holdCopies(t, r.configDir)()
		r.heldBack(1, reposettings.ErrAskLater.Error(), func() { r.event("PostToolUse", plain, "words") })
	})
	t.Run("not linked", func(t *testing.T) {
		path, _ := relayConfig(t, "", "")
		defer holdCopies(t, filepath.Dir(path))()
		app := appFor(path)
		app.beforeListeners(t.Context(), repoEvent(agenthook.KindToolPost, blog), true)
		if lines := fileLines(t, filepath.Join(filepath.Dir(path), "hook.log")); app.proc.HoldsBack() || len(lines) != 0 {
			t.Errorf("holds back: %v, hook.log = %q", app.proc.HoldsBack(), lines)
		}
	})
}

// Each way in which a request ends has its value.
func TestHowARenewalEnded(t *testing.T) {
	blog := checkout(t, blogOrigin)
	for name, tc := range map[string]struct {
		how      repocall.Renewal
		requests int
		with     func(t *testing.T, r *claudeRelay, place *repocall.Place, id *reposettings.Identity) context.Context
	}{
		"an answer": {repocall.Asked, 1, nil},
		"a folder that the machine excludes": {repocall.AskNothing, 0, func(t *testing.T, r *claudeRelay, place *repocall.Place, _ *reposettings.Identity) context.Context {
			raw, _ := os.ReadFile(r.configPath)
			raw = bytes.Replace(raw, []byte("{"), []byte(`{"excludePaths":["`+blog+`"],`), 1)
			if err := os.WriteFile(r.configPath, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			return t.Context()
		}},
		"no slug": {repocall.AskNothing, 0, func(t *testing.T, _ *claudeRelay, place *repocall.Place, _ *reposettings.Identity) context.Context {
			place.Project.Slug = ""
			return t.Context()
		}},
		"the lock is held": {repocall.AskLater, 0, func(t *testing.T, r *claudeRelay, _ *repocall.Place, _ *reposettings.Identity) context.Context {
			t.Cleanup(holdCopies(t, r.configDir))
			return t.Context()
		}},
		"no time is left": {repocall.AskLater, 0, func(t *testing.T, _ *claudeRelay, _ *repocall.Place, _ *reposettings.Identity) context.Context {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			return ctx
		}},
		"whether the machine excludes it cannot be told": {repocall.AskLater, 0, func(t *testing.T, r *claudeRelay, place *repocall.Place, _ *reposettings.Identity) context.Context {
			withConfig(t, r.configPath, map[string]any{"excludePaths": []string{"/own"}})
			place.Dir = filepath.Join(blog, "away")
			t.Cleanup(realpath.Replace(func(string) (string, error) { return "", syscall.EIO }))
			return t.Context()
		}},
		"one of its folders is excluded, and the other cannot be told": {repocall.AskNothing, 0, func(t *testing.T, r *claudeRelay, place *repocall.Place, _ *reposettings.Identity) context.Context {
			withConfig(t, r.configPath, map[string]any{"excludePaths": []string{blog}})
			place.Dir = filepath.Join(t.TempDir(), "away")
			t.Cleanup(realpath.Replace(func(string) (string, error) { return "", syscall.EIO }))
			return t.Context()
		}},
		"no time is left, and the machine excludes folders": {repocall.AskLater, 0, func(t *testing.T, r *claudeRelay, _ *repocall.Place, _ *reposettings.Identity) context.Context {
			withConfig(t, r.configPath, map[string]any{"excludePaths": []string{"/own"}})
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			return ctx
		}},
		"another login": {repocall.AskLater, 0, func(t *testing.T, _ *claudeRelay, _ *repocall.Place, id *reposettings.Identity) context.Context {
			id.Credential = "another"
			return t.Context()
		}},
		"a 503": {repocall.Asked, 1, func(t *testing.T, r *claudeRelay, _ *repocall.Place, _ *reposettings.Identity) context.Context {
			r.srv.answer = func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(503); return true }
			return t.Context()
		}},
		"no answer in time": {repocall.Asked, 1, func(t *testing.T, r *claudeRelay, _ *repocall.Place, _ *reposettings.Identity) context.Context {
			r.srv.answer = func(_ http.ResponseWriter, req *http.Request) bool { <-req.Context().Done(); return true }
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			t.Cleanup(cancel)
			return ctx
		}},
		"an answer that cannot be kept": {repocall.AskedNotKept, 1, func(t *testing.T, r *claudeRelay, _ *repocall.Place, _ *reposettings.Identity) context.Context {
			answer := r.srv.answer
			r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
				t.Cleanup(holdCopies(t, r.configDir))
				return answer(w, req)
			}
			return t.Context()
		}},
		"an answer whose number is gone": {repocall.AskedNotKept, 1, func(t *testing.T, r *claudeRelay, _ *repocall.Place, _ *reposettings.Identity) context.Context {
			answer := r.srv.answer
			r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
				_ = os.Remove(filepath.Join(r.configDir, "repositories.seq"))
				return answer(w, req)
			}
			return t.Context()
		}},
		"no answer, and the number is gone": {repocall.Asked, 1, func(t *testing.T, r *claudeRelay, _ *repocall.Place, _ *reposettings.Identity) context.Context {
			r.srv.answer = func(w http.ResponseWriter, _ *http.Request) bool {
				_ = os.Remove(filepath.Join(r.configDir, "repositories.seq"))
				w.WriteHeader(503)
				return true
			}
			return t.Context()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newClaudeRelay(t, nil)
			r.answers(blogSlug, repoAnswer(blogSlug, nil), 0)
			app, ctx := appFor(r.configPath), t.Context()
			id, _ := reposettings.IdentityOf(app.ownSessionConfig())
			place, err := app.proc.Place(ctx, blog)
			if err != nil {
				t.Fatal(err)
			}
			if tc.with != nil {
				ctx = tc.with(t, r, &place, &id)
			}
			how, _, err := app.proc.Renew(ctx, place, id)
			if n := len(r.requests()); how != tc.how || n != tc.requests {
				t.Errorf("Renew = %v, %v after %d requests, want %v after %d", how, err, n, tc.how, tc.requests)
			}
		})
	}
}

// What a hook has asked for and got protects its data, also when it may not be written: the
// number of the fetch is what shows that the machine forgot its settings meanwhile.
func TestAHookGoesByTheAnswerOfAFetchWhoseNumberIsGone(t *testing.T) {
	const customer = "CUSTOMER-123"
	shop := checkout(t, shopOrigin)
	answer := masking(shopSlug, `CUSTOMER-[0-9]+`, nil)
	answer.Settings["excludePaths"] = reposettings.Setting{Entries: []reposettings.Entry{{Value: "secret", From: reposettings.FromProject}}}
	answer = answer.WithRevision()
	removed := func(t *testing.T, r *claudeRelay) {
		if err := os.Remove(filepath.Join(r.configDir, "repositories.seq")); err != nil {
			t.Error(err)
		}
	}
	logout := func(t *testing.T, r *claudeRelay) {
		if err := appFor(r.configPath).proc.Copies().Logout(t.Context()); err != nil {
			t.Error(err)
		}
	}
	for name, tc := range map[string]struct {
		gone  func(t *testing.T, r *claudeRelay)
		stale bool // there is a copy, which the server confirms
	}{
		"the number is removed by hand":             {removed, false},
		"a logout that leaves the machine linked":   {logout, false},
		"the number is removed, and a 304":          {removed, true},
		"a logout, and a 304 to the copy it forgot": {logout, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newClaudeRelay(t, nil)
			if tc.stale {
				keep(t, appFor(r.configPath), shopSlug, answer, time.Now().Add(-time.Hour))
			}
			asked := 0
			var after map[string]string
			r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
				if req.URL.Path != reposettings.Path(shopSlug) {
					return false
				}
				if asked++; asked == 1 {
					tc.gone(t, r)
					after = storeFiles(t, r.configPath)
				}
				if req.Header.Get("If-None-Match") != "" {
					w.WriteHeader(http.StatusNotModified)
					return true
				}
				raw, _ := json.Marshal(answer)
				_, _ = fmt.Fprintf(w, `{"ok":true,"result":%s}`, raw)
				return true
			}
			r.step(shop, customer)
			r.waiting(0)
			r.sentMasked("without its number", claudeSession, 1, customer)
			if got := r.lines(); got == "" || strings.Contains(got, customer) {
				t.Errorf("lines = %s, want them masked", got)
			}
			if got := storeFiles(t, r.configPath); asked != 1 || !maps.Equal(got, after) {
				t.Errorf("after %d requests there is %q, want what there was when the number went: %q", asked, got, after)
			}
			if lines := r.log(); len(lines) != 1 || !strings.Contains(lines[0], reposettings.ErrNotKept.Error()) || strings.Contains(lines[0], r.configDir) {
				t.Errorf("hook.log = %q, want one line on the answer", lines)
			}
			r.step(shop, customer)
			r.sentMasked("the next hook", claudeSession, 2, customer)
			if c, ok := appFor(r.configPath).proc.Copies().Read(shopSlug); asked != 2 || !ok || c.LastAnswered.Before(time.Now().Add(-time.Minute)) {
				t.Errorf("after %d requests the copy is %+v, want the next hook to ask and to keep it", asked, c)
			}
		})
	}
}

// A call ends with the login that it began with, or sends nothing more: what it knows is
// of a login that the machine does not have any more.
func TestALoginThatChangesDuringTheCallHoldsItsDataBack(t *testing.T) {
	const customer = "CUSTOMER-123"
	shop, blog, plain := checkout(t, shopOrigin), checkout(t, blogOrigin), checkout(t, "")
	strict := masking(blogSlug, `CUSTOMER-[0-9]+`, nil)
	// relay is a machine that is logged in as another one, until login is called, and a
	// server that takes both and has strict for the new one. during is called in a request
	// for the settings of slug.
	relay := func(t *testing.T, slug string, during func(r *claudeRelay)) (r *claudeRelay, login func()) {
		t.Helper()
		r = newClaudeRelay(t, nil)
		swap := func(from, to string) {
			raw, err := os.ReadFile(r.configPath)
			if err == nil {
				err = os.WriteFile(r.configPath, bytes.Replace(raw, []byte(from), []byte(to), 1), 0o600)
			}
			if err != nil {
				t.Error(err)
			}
		}
		swap(relayToken, "the-old-login")
		r.answers(blogSlug, strict, 0)
		answer := r.srv.answer
		r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
			if req.URL.Path == reposettings.Path(slug) && during != nil {
				during(r)
				during = nil
			}
			req.Header.Set("Authorization", "Bearer "+relayToken)
			return answer(w, req)
		}
		return r, func() { swap("the-old-login", relayToken) }
	}
	masked := func(t *testing.T, r *claudeRelay, id string) {
		t.Helper()
		if events, _ := r.eventsOf(id); events == "" || strings.Contains(events, customer) {
			t.Errorf("sent = %s, want it by the settings of the new login", events)
		}
	}
	t.Run("the hook's own event", func(t *testing.T) {
		var login func()
		r, login := relay(t, blogSlug, func(*claudeRelay) { login() })
		keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, nil), time.Now().Add(-time.Hour))
		r.step(blog, customer)
		r.waiting(1)
		if got := r.requests(); len(got) != 1 {
			t.Errorf("requests = %q, want that for the settings alone", got)
		}
		if lines := r.log(); len(lines) != 1 || !strings.Contains(lines[0], repocall.ErrLoginChanged.Error()) {
			t.Errorf("hook.log = %q, want one line", lines)
		}
		r.event("PostToolUse", blog, "ls")
		r.waiting(0)
		masked(t, r, claudeSession)
		if strings.Contains(r.lines(), customer) {
			t.Errorf("lines = %s", r.lines())
		}
	})
	t.Run("after the renewal", func(t *testing.T) {
		r, login := relay(t, blogSlug, nil)
		keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, nil), time.Now())
		app := appFor(r.configPath)
		app.sessionConfig()
		id, _ := reposettings.IdentityOf(app.sessionConfig())
		login()
		for _, dir := range []string{blog, filepath.Join(t.TempDir(), "gone")} {
			o := app.proc.LookUp(t.Context(), id, repoEvent(agenthook.KindToolPost, dir), true)
			if o.State != nil || len(o.Problems) != 1 || !errors.Is(o.Problems[0], repocall.ErrLoginChanged) {
				t.Errorf("%+v, %v; want no state", o.State, o.Problems)
			}
		}
	})
	t.Run("a waiting event of another repository", func(t *testing.T) {
		var login func()
		r, login := relay(t, blogSlug, func(r *claudeRelay) {
			// Another process of the old login had its answer first.
			keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, nil), time.Now())
			login()
		})
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
		r.wait("sid-b", blog, map[string]any{"prompt": customer})
		r.wait("sid-d", shop, map[string]any{"prompt": "of the hook's own repository"})
		r.wait(claudeSession, "", map[string]any{"prompt": "of the hook's own session"}) // as an older version leaves it
		r.event("PostToolUse", shop, "ls")
		r.waiting(3)
		if events, _ := r.eventsOf("sid-b"); events != "" {
			t.Errorf("sent = %s, want it to wait", events)
		}
		r.event("PostToolUse", shop, "ls")
		r.waiting(0)
		masked(t, r, "sid-b")
	})
	t.Run("another repository without its yes", func(t *testing.T) {
		app := repoApp(t, newSettingsServer(t).linked(nil))
		place, err := app.proc.Place(t.Context(), plain)
		if err != nil {
			t.Fatal(err)
		}
		if err := app.proc.AskFor(t.Context(), place, reposettings.Identity{Server: "x", Credential: "y"}); !errors.Is(err, repocall.ErrLoginChanged) {
			t.Errorf("err = %v, want the data to wait", err)
		}
	})
}

// decide records a yes or a no to the settings of answer in the checkout dir.
func decide(t *testing.T, app *App, dir, slug string, answer reposettings.Answer, allowed bool) {
	t.Helper()
	id, _ := reposettings.IdentityOf(app.ownSessionConfig())
	err := app.proc.Copies().Decide(t.Context(), reposettings.Decision{
		Identity: id, Root: reposettings.Root(t.Context(), dir), Slug: slug, Authority: answer.Authority(), Allowed: allowed, At: time.Now(),
	}, func() (reposettings.Identity, bool) { return id, true })
	if err != nil {
		t.Fatal(err)
	}
}

// sentMasked checks that the session id has n events on the server, and nothing the word.
func (r *claudeRelay) sentMasked(where, id string, n int, word string) {
	r.t.Helper()
	if events, _ := r.eventsOf(id); strings.Count(events, "\n") != n || strings.Contains(events, word) {
		r.t.Errorf("%s: sent of %s = %s, want %d events without %q", where, id, events, n, word)
	}
}

// The decisions say whether the copy applies in such a checkout.
func TestACallWhoseDecisionsCannotBeReadHoldsItsCaptureBack(t *testing.T) {
	const customer = "CUSTOMER-123"
	plain := checkout(t, "")
	slug := strings.ToLower(filepath.Base(plain))
	r := newClaudeRelay(t, nil)
	app, answer := appFor(r.configPath), masking(slug, `CUSTOMER-[0-9]+`, nil)
	keep(t, app, slug, answer, time.Now())
	decide(t, app, plain, slug, answer, true)
	r.event("PostToolUse", plain, customer)
	r.sentMasked("with its yes", claudeSession, 1, customer)

	file := filepath.Join(r.configDir, "repositories-allowed.json")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	r.file(file, "[")
	r.line(plain, "line "+customer)
	r.heldBack(1, "the decisions about checkouts are not all known", func() { r.event("PostToolUse", plain, "words "+customer) })
	r.file(file, string(before))
	r.event("PostToolUse", plain, "ls")
	r.waiting(0)
	r.sentMasked("repaired", claudeSession, 3, customer)
	if got := r.lines(); got == "" || strings.Contains(got, customer) {
		t.Errorf("lines = %s, want them masked", got)
	}
}

// The folders of the copy count in the call itself, so that they cannot be kept for the
// others is no reason to wait.
func TestFoldersThatCannotBeKeptHoldNothingBack(t *testing.T) {
	blog := checkout(t, blogOrigin)
	r := newClaudeRelay(t, nil)
	keep(t, appFor(r.configPath), blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
	defer holdCopies(t, r.configDir)()
	r.event("PostToolUse", blog, "ls")
	r.waiting(0)
	if lines := r.log(); len(lines) != 1 || strings.Contains(lines[0], "waits") {
		t.Errorf("hook.log = %q, want one line on the folders", lines)
	}
}

// The file can be read, and every write of it fails: it is immutable, a mount, or another
// user's in a sticky folder. What PROTOCOL.md says of that, in section 8, is this.
func TestAFoldersFileThatCanNeverBeReplaced(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	r := newClaudeRelay(t, nil)
	keep(t, appFor(r.configPath), shopSlug, excludingAnswer(shopSlug, "drafts"), time.Now())
	hookIn(t, r.configPath, shop) // the file is there
	keep(t, appFor(r.configPath), blogSlug, excludingAnswer(blogSlug, "secret"), time.Now())
	file := filepath.Join(r.configDir, foldersFile)
	was, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	tried := 0
	restore := statefile.ReplaceRename(func(from, to string) error {
		if to == file {
			tried++
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: syscall.EPERM}
		}
		return os.Rename(from, to)
	})
	t.Cleanup(restore)
	r.line(shop, "a")
	r.line(blog, "b")
	r.line(shop, "c")
	r.wait("sid-b", blog, map[string]any{"prompt": "of the blog"})
	r.wait("sid-d", shop, map[string]any{"prompt": "of the shop"})
	sent := func() (events int, lines string, blogs, shops string) {
		own, _ := r.eventsOf(claudeSession)
		blogs, _ = r.eventsOf("sid-b")
		shops, _ = r.eventsOf("sid-d")
		return strings.Count(own, "\n"), r.lines(), blogs, shops
	}
	for call := 1; call <= 3; call++ {
		r.event("PostToolUse", shop, fmt.Sprint("call ", call))
		events, lines, blogs, shops := sent()
		t.Logf("call %d: %d own events, lines %q, waiting %d, tried %d times", call, events, lines, len(fileLines(t, r.wal)), tried)
		if events != call || lines != "" || blogs != "" || shops != "" || tried != call {
			t.Errorf("call %d: %d own events, lines %q, the waiting ones %q and %q, %d writes tried", call, events, lines, blogs, shops, tried)
		}
		r.waiting(2)
	}
	if now, _ := os.ReadFile(file); string(now) != string(was) {
		t.Errorf("the file = %s, was %s", now, was)
	}
	if lines := r.log(); !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, foldersFile+" cannot be written") }) {
		t.Errorf("hook.log = %q, want the file named", lines)
	} else {
		t.Logf("hook.log = %q", lines)
	}
	// Nothing is lost: once the file can be replaced, a call writes it and the next sends all.
	restore()
	for call := 4; call <= 5; call++ {
		r.event("PostToolUse", shop, fmt.Sprint("call ", call))
	}
	r.waiting(0)
	if events, lines, blogs, shops := sent(); events != 5 || lines != "0:a 1:b 2:c" || blogs == "" || shops == "" {
		t.Errorf("afterwards: %d own events, lines %q, the waiting ones %q and %q", events, lines, blogs, shops)
	}
}

// Each hook would else wait for it, and ask it again.
func TestAServerThatIsAwayIsAskedOnceAMinute(t *testing.T) {
	blog, strict := checkout(t, blogOrigin), repoAnswer(blogSlug, nil)
	t.Run("the hook's own repository", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		asked := r.answers(blogSlug, strict, http.StatusInternalServerError)
		four := func() {
			for range 4 {
				hookIn(t, r.configPath, blog) // the agent waits for this one, and not for the next
				r.event("PostToolUse", blog, "ls")
			}
			r.waiting(0)
			if out := runSessionConfig(t, r.configPath, "repo-settings", "--refresh", "--cwd", blog).stdout; !strings.Contains(out, "less than a minute ago") {
				t.Errorf("repo-settings --refresh = %s", out)
			}
		}
		for n := 1; n <= 2; n++ {
			four()
			if asked() != n {
				t.Errorf("%d requests, want %d", asked(), n)
			}
			aMinuteLater(t, appFor(r.configPath), blogSlug)
		}
	})
	t.Run("another repository", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
		asked, shop := r.answers(blogSlug, strict, http.StatusInternalServerError), checkout(t, shopOrigin)
		for i := range 4 {
			r.wait(fmt.Sprint("sid-", i), blog, map[string]any{"prompt": "ls"})
			r.event("PostToolUse", shop, "ls")
			r.waiting(0)
		}
		if asked() != 1 {
			t.Errorf("%d requests, want one", asked())
		}
	})
}

// The next call asks again, and does not wait until the last request is ten minutes old.
func TestTheOwnRepositoryIsAskedForUntilThereIsAnAnswer(t *testing.T) {
	const customer = "CUSTOMER-123"
	blog := checkout(t, blogOrigin)
	strict := masking(blogSlug, `CUSTOMER-[0-9]+`, nil)
	t.Run("the server was away at the start", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		r.answers(blogSlug, strict, http.StatusServiceUnavailable)
		r.event("SessionStart", blog, "")
		asked := r.answers(blogSlug, strict, 0)
		aMinuteLater(t, appFor(r.configPath), blogSlug)
		for range 2 {
			r.event("PostToolUse", blog, customer)
		}
		r.sentMasked("once it is back", claudeSession, 3, customer)
		if n := asked(); n != 1 {
			t.Errorf("%d requests, want one: the answer is fresh", n)
		}
	})
	t.Run("a server without the route", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		asked := r.answers(blogSlug, strict, http.StatusNotFound)
		for range 2 {
			r.event("PostToolUse", blog, "ls")
		}
		if r.waiting(0); asked() != 1 {
			t.Errorf("%d requests, want none for an hour after the 404", asked())
		}
	})
	for name, status := range map[string]int{"away": http.StatusServiceUnavailable, "without the route": http.StatusNotFound} {
		t.Run("a damaged copy, and the server is "+name, func(t *testing.T) {
			r := newClaudeRelay(t, nil)
			keep(t, appFor(r.configPath), blogSlug, strict, time.Now())
			file := appFor(r.configPath).proc.Copies().Path(blogSlug)
			r.file(file, "{")
			asked := r.answers(blogSlug, strict, status)
			r.line(blog, "line "+customer)
			for i := range 2 {
				r.requests()
				r.event("PostToolUse", blog, "words "+customer)
				r.waiting(i + 1)
				if got := r.requests(); len(got) != 1-i || asked() != 1 {
					t.Errorf("requests = %q, want that for the settings alone, once in a minute", got)
				}
				if raw, _ := os.ReadFile(file); string(raw) != "{" {
					t.Errorf("the copy = %s, want it as it was", raw)
				}
				if lines := r.log(); len(lines) != 1 || !strings.Contains(lines[0], "repositories/"+blogSlug+".json cannot be read") || strings.Contains(lines[0], r.configDir) {
					t.Errorf("hook.log = %q, want one line for the session", lines)
				}
			}
			r.answers(blogSlug, strict, 0)
			aMinuteLater(t, appFor(r.configPath), blogSlug)
			r.event("PostToolUse", blog, "ls")
			r.waiting(0)
			r.sentMasked("once there is an answer", claudeSession, 3, customer)
			if got := r.lines(); got == "" || strings.Contains(got, customer) {
				t.Errorf("lines = %s, want them masked", got)
			}
		})
	}
}

// A file system can be late for the one and answer the next.
func TestAnExclusionThatCannotBeToldIsNoReasonNotToAsk(t *testing.T) {
	const customer = "CUSTOMER-123"
	blog := checkout(t, blogOrigin)
	r := newClaudeRelay(t, map[string]any{"excludePaths": []string{t.TempDir()}})
	r.answers(blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), 0)
	var asked atomic.Int32
	t.Cleanup(realpath.Replace(func(dir string) (string, error) {
		if dir == blog && asked.Add(1) == 1 {
			return "", syscall.EIO
		}
		return filepath.EvalSymlinks(dir)
	}))
	r.heldBack(1, "whether the machine excludes the folder cannot be told", func() { r.event("PostToolUse", blog, "words "+customer) })
	time.Sleep(realpath.KeptFor)
	r.event("PostToolUse", blog, customer)
	r.waiting(0)
	r.sentMasked("the next call", claudeSession, 2, customer)
}

// A git that names no top folder where there is a .git says nothing of the repository: it
// is not there, or refuses the owner of the folder. What goes out has the strictest
// settings then, and not those of a project with the folder's name.
func TestAGitThatFailsDoesNotMakeAFolderAProjectOfItsOwn(t *testing.T) {
	const customer = "CUSTOMER-123"
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	// said checks that the last of n lines says why, without the folder.
	said := func(t *testing.T, r *claudeRelay, n int, why string) {
		t.Helper()
		lines := slices.DeleteFunc(r.log(), func(line string) bool { return !strings.Contains(line, "repository settings") })
		if len(lines) != n || !strings.Contains(lines[n-1], why) || strings.Contains(lines[n-1], blog) {
			t.Errorf("hook.log = %q, want %d lines, the last with %q and without the folder", lines, n, why)
		}
	}
	strict := masking(blogSlug, `CUSTOMER-[0-9]+`, nil)
	broken := fmt.Sprintf(`case "$2" in '%s'*) echo 'fatal: detected dubious ownership; git config --global --add safe.directory x' >&2; exit 128;; esac; exec %%s "$@"`, blog)
	t.Run("the hook's own event", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, strict, time.Now())
		back := gitThat(t, broken)
		r.line(blog, "line "+customer)
		r.event("PostToolUse", blog, "words "+customer)
		said(t, r, 1, "git refuses the owner of the folder "+filepath.Base(blog))
		t.Setenv("PATH", t.TempDir())
		r.event("PostToolUse", filepath.Join(blog, "sub"), "words "+customer)
		said(t, r, 2, "git cannot be started")
		r.sentMasked("without git", claudeSession, 2, customer)
		back()
		r.event("PostToolUse", blog, "ls")
		r.waiting(0)
		r.sentMasked("with git", claudeSession, 3, customer)
	})
	t.Run("a waiting event of another repository", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, strict, time.Now())
		r.wait("sid-b", blog, map[string]any{"prompt": customer})
		back := gitThat(t, broken)
		r.event("PostToolUse", shop, "ls")
		r.waiting(0)
		said(t, r, 1, "git refuses the owner of the folder")
		back()
		r.sentMasked("without git", "sid-b", 1, customer)
	})
	// Git can go away between two questions, or be too old for the second one.
	const noOrigin = "git does not say whether the repository has an origin"
	half := fmt.Sprintf(`case "$2" in '%s'*) case "$3" in remote) echo 'usage: git remote' >&2; exit 129;; esac;; esac; exec %%s "$@"`, blog)
	t.Run("git names the top folder and then fails, for the hook's own event", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, strict, time.Now())
		back := gitThat(t, half)
		r.line(blog, "line "+customer)
		r.event("PostToolUse", blog, "words "+customer)
		said(t, r, 1, noOrigin)
		r.sentMasked("without its origin", claudeSession, 1, customer)
		back()
		r.event("PostToolUse", blog, "ls")
		r.waiting(0)
		r.sentMasked("with git", claudeSession, 2, customer)
	})
	t.Run("git names the top folder and then fails, for a waiting event of another repository", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, strict, time.Now())
		r.wait("sid-b", blog, map[string]any{"prompt": customer})
		back := gitThat(t, half)
		r.event("PostToolUse", shop, "ls")
		r.waiting(0)
		said(t, r, 1, noOrigin)
		back()
		r.sentMasked("without its origin", "sid-b", 1, customer)
	})
	t.Run("git works, and there is no remote", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		r.event("PostToolUse", checkout(t, ""), customer)
		if events, _ := r.eventsOf(claudeSession); !strings.Contains(events, customer) {
			t.Errorf("sent = %s, want it by the machine's own configuration", events)
		}
	})
	t.Run("in no repository", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		gitThat(t, "exit 128")
		r.event("PostToolUse", t.TempDir(), customer)
		if events, _ := r.eventsOf(claudeSession); !strings.Contains(events, customer) {
			t.Errorf("sent = %s, want it by the machine's own configuration", events)
		}
	})
	t.Run("git works, and there is no working tree", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, strict, time.Now())
		r.event("PostToolUse", filepath.Join(blog, ".git"), customer)
		r.sentMasked("its origin names the project", claudeSession, 1, customer)
	})
}

// With a git that fails only the repository's own configuration names its project, and a
// decision confirms the checkout. What was written down of it earlier does not: an origin
// can have been added or changed since.
func TestWhatIsKnownOfACheckoutWithoutGit(t *testing.T) {
	const customer, untold = "CUSTOMER-123", "git does not name the repository of the folder"
	shop := checkout(t, shopOrigin)
	strict := func(slug string) reposettings.Answer { return masking(slug, `CUSTOMER-[0-9]+`, nil) }
	dirSlug := func(dir string) string { return strings.ToLower(filepath.Base(dir)) }
	git := func(t *testing.T, dir string, args ...string) {
		t.Helper()
		if out, err := osexec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v: %s", err, out)
		}
	}
	configured := func(t *testing.T, dir string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "mind-palace.config.yaml"), []byte("remote:\n  project: inner\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// decided has the directory's project decided, with a copy that masks nothing, and then
	// an origin whose project masks.
	decided := func(yes bool) func(*testing.T, *claudeRelay, string) string {
		return func(t *testing.T, r *claudeRelay, dir string) string {
			app, slug := appFor(r.configPath), dirSlug(dir)
			keep(t, app, slug, repoAnswer(slug, nil), time.Now())
			decide(t, app, dir, slug, repoAnswer(slug, nil), yes)
			git(t, dir, "remote", "add", "origin", blogOrigin)
			keep(t, app, blogSlug, strict(blogSlug), time.Now())
			return dir
		}
	}
	// excludes has the folders of the checkout written down for the origin's project.
	excludes := func(t *testing.T, r *claudeRelay, dir, slug string) {
		t.Helper()
		keep(t, appFor(r.configPath), slug, excludingAnswer(slug, "secrets"), time.Now())
		hookIn(t, r.configPath, dir)
	}
	for name, tc := range map[string]struct {
		origin string
		// prepare has hooks with git in the checkout dir, and returns the folder of the event.
		prepare func(t *testing.T, r *claudeRelay, dir string) string
		sent    string // "masked" or "as it is" by the project's copy, and "" by the strictest settings
	}{
		"its configuration names the project, with a yes": {blogOrigin, func(t *testing.T, r *claudeRelay, dir string) string {
			sub := folderIn(t, dir, "sub")
			configured(t, sub)
			keep(t, appFor(r.configPath), "inner", strict("inner"), time.Now())
			decide(t, appFor(r.configPath), dir, "inner", strict("inner"), true) // for the top folder
			return sub
		}, "masked"},
		"its configuration names the project, with a no": {blogOrigin, func(t *testing.T, r *claudeRelay, dir string) string {
			configured(t, dir)
			keep(t, appFor(r.configPath), "inner", strict("inner"), time.Now())
			decide(t, appFor(r.configPath), dir, "inner", strict("inner"), false)
			return dir
		}, "as it is"},
		"its configuration names the project, and nothing is decided": {blogOrigin, func(t *testing.T, r *claudeRelay, dir string) string {
			configured(t, dir)
			keep(t, appFor(r.configPath), "inner", strict("inner"), time.Now())
			return dir
		}, ""},
		"a yes to the directory's project, then an origin": {"", decided(true), ""},
		"a no to the directory's project, then an origin":  {"", decided(false), ""},
		"a yes to the directory's project": {"", func(t *testing.T, r *claudeRelay, dir string) string {
			slug := dirSlug(dir)
			keep(t, appFor(r.configPath), slug, repoAnswer(slug, nil), time.Now())
			decide(t, appFor(r.configPath), dir, slug, repoAnswer(slug, nil), true)
			return dir
		}, ""},
		"folders of its origin's project": {blogOrigin, func(t *testing.T, r *claudeRelay, dir string) string {
			excludes(t, r, dir, blogSlug)
			return dir
		}, ""},
		"folders of an earlier origin's project": {shopOrigin, func(t *testing.T, r *claudeRelay, dir string) string {
			excludes(t, r, dir, shopSlug)
			git(t, dir, "remote", "set-url", "origin", blogOrigin)
			keep(t, appFor(r.configPath), blogSlug, strict(blogSlug), time.Now())
			return dir
		}, ""},
		"only folders that are excluded no more": {blogOrigin, func(t *testing.T, r *claudeRelay, dir string) string {
			excludes(t, r, dir, blogSlug)
			keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, nil), time.Now())
			hookIn(t, r.configPath, dir)
			return dir
		}, ""},
		"a project of a subfolder": {blogOrigin, func(t *testing.T, r *claudeRelay, dir string) string {
			configured(t, filepath.Join(dir, "in"))
			keep(t, appFor(r.configPath), "inner", repoAnswer("inner", nil), time.Now())
			decide(t, appFor(r.configPath), dir, "inner", repoAnswer("inner", nil), true)
			return dir
		}, ""},
		"a decision for another checkout": {blogOrigin, func(t *testing.T, r *claudeRelay, dir string) string {
			configured(t, dir)
			keep(t, appFor(r.configPath), "inner", repoAnswer("inner", nil), time.Now())
			decide(t, appFor(r.configPath), shop, "inner", repoAnswer("inner", nil), true)
			return dir
		}, ""},
		"a decision of another login": {blogOrigin, func(t *testing.T, r *claudeRelay, dir string) string {
			configured(t, dir)
			withConfig(t, r.configPath, map[string]any{"serverToken": "another-login"})
			decide(t, appFor(r.configPath), dir, "inner", repoAnswer("inner", nil), true)
			withConfig(t, r.configPath, map[string]any{"serverToken": relayToken})
			keep(t, appFor(r.configPath), "inner", repoAnswer("inner", nil), time.Now())
			return dir
		}, ""},
		"damaged decisions": {blogOrigin, func(t *testing.T, r *claudeRelay, dir string) string {
			configured(t, dir)
			keep(t, appFor(r.configPath), "inner", repoAnswer("inner", nil), time.Now())
			r.file(filepath.Join(r.configDir, "repositories-allowed.json"), "[")
			return dir
		}, ""},
	} {
		for _, own := range []bool{true, false} {
			t.Run(name+map[bool]string{true: "", false: ", as another one"}[own], func(t *testing.T) {
				r := newClaudeRelay(t, nil)
				dir := checkout(t, tc.origin)
				folder := tc.prepare(t, r, dir)
				// Of all copies only the strictest settings have what this one masks.
				keep(t, appFor(r.configPath), "elsewhere", masking("elsewhere", `ELSEWHERE`, nil), time.Now())
				r.wait("sid-b", folder, map[string]any{"prompt": customer + " ELSEWHERE"})
				from := shop
				if own {
					from = folder
				}
				r.requests()
				gitThat(t, fmt.Sprintf(`case "$2" in '%s'*) exit 128;; esac; exec %%s "$@"`, dir))
				r.event("PostToolUse", from, "ls")
				events, _ := r.eventsOf("sid-b")
				r.waiting(0)
				if tc.sent != "" {
					if strings.Count(events, "\n") != 1 || !strings.Contains(events, "ELSEWHERE") || strings.Contains(events, customer) != (tc.sent == "as it is") {
						t.Errorf("sent = %s, want one event, %s", events, tc.sent)
					}
					if lines := r.log(); len(lines) != 0 {
						t.Errorf("hook.log = %q", lines)
					}
					return
				}
				if strings.Count(events, "\n") != 1 || strings.Contains(events, "ELSEWHERE") {
					t.Errorf("sent = %s, want one event by the strictest settings", events)
				}
				got := r.requests()
				if slices.ContainsFunc(got, func(s string) bool {
					return slices.ContainsFunc([]string{dirSlug(dir), blogSlug, "inner"}, func(slug string) bool { return strings.HasSuffix(s, reposettings.Path(slug)) })
				}) {
					t.Errorf("requests = %q, want none for the folder", got)
				}
				lines := slices.DeleteFunc(r.log(), func(line string) bool { return !strings.Contains(line, "repository settings") })
				if len(lines) != 1 || !strings.Contains(lines[0], untold) || strings.Contains(lines[0], dir) || strings.Contains(lines[0], r.configDir) {
					t.Errorf("hook.log = %q, want one line without a folder", lines)
				}
			})
		}
	}
}
