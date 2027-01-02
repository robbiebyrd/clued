package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	osexec "os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/repocall"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

const (
	customer    = "CUSTOMER-123"
	foldersFile = "repositories-folders.json"
)

// commandApp is the App of a command with the configuration at path.
func commandApp(path string) *App {
	app := New()
	app.sess.configPath = path
	return app
}

// repoRefreshes replaces the detached `session repo-settings --refresh` with a recorder.
func repoRefreshes(t *testing.T) *[][]string {
	t.Helper()
	var starts [][]string
	prev := startRepoRefresh
	startRepoRefresh = func(args []string) error { starts = append(starts, args); return nil }
	t.Cleanup(func() { startRepoRefresh = prev })
	return &starts
}

// maskingShop is an answer for the shop that masks the customer's number.
func maskingShop() reposettings.Answer { return masking(shopSlug, `CUSTOMER-[0-9]+`, nil) }

// damage writes a file of the config folder that cannot be read.
func damage(t *testing.T, path, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), name), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// stored is all that the relay's server holds of the account, as JSON.
func (r *claudeRelay) stored() string {
	r.t.Helper()
	docs, err := r.backing.FindSessions(context.Background(), session.SessionQuery{AccountID: testAccount, Limit: 100})
	if err != nil {
		r.t.Fatal(err)
	}
	var out []string
	for _, d := range docs {
		id, _ := d.String("session_id")
		out = append(out, r.session(id))
	}
	return strings.Join(out, "\n")
}

// session is all that the server holds of the session id, as JSON; "" for nothing.
func (r *claudeRelay) session(id string) string {
	full, err := r.backing.FullSession(context.Background(), testAccount, id)
	if err != nil {
		return ""
	}
	raw, _ := json.Marshal(session.JSONTimes(full))
	return string(raw)
}

// remember runs `session memory remember` with a text that names the customer, and
// notes is the notes on the server.
func (r *claudeRelay) remember(args ...string) run {
	r.t.Helper()
	return runSessionConfig(r.t, r.configPath, append([]string{"memory", "remember", "called " + customer}, args...)...)
}

func (r *claudeRelay) notes() string {
	r.t.Helper()
	docs, err := r.backing.MemoryEvents(context.Background(), session.MemoryQuery{AccountID: testAccount, Limit: 100})
	if err != nil {
		r.t.Fatal(err)
	}
	raw, _ := json.Marshal(session.JSONTimes(docs))
	return string(raw)
}

func TestACommandAppliesTheCopyOfItsWorkingDirectory(t *testing.T) {
	srv := newSettingsServer(t)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	inner := filepath.Join(shop, "inner")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	path := repoApp(t, srv.linked(nil)).sess.configPath
	keep(t, appFor(path), shopSlug, repoAnswer(shopSlug, map[string]string{"peerGuard": "false"}), time.Now())
	for dir, want := range map[string]bool{shop: false, inner: false, blog: true, t.TempDir(): true} {
		startIn(t, dir)
		if got := commandApp(path).sessionConfig().PeerGuardEnabled(); got != want {
			t.Errorf("%s: peerGuard = %v, want %v", dir, got, want)
		}
	}
	if asked := srv.asked(); len(asked) != 0 {
		t.Errorf("a command that reads asked the server: %q", asked)
	}
}

func TestAStaleCopyStartsOneRefresh(t *testing.T) {
	srv := newSettingsServer(t)
	dir := checkout(t, shopOrigin)
	startIn(t, dir)
	for name, tc := range map[string]struct {
		age  time.Duration // 0 is no copy
		want int
	}{"missing": {0, 1}, "stale": {reposettings.RenewEvery + time.Minute, 1}, "fresh": {time.Minute, 0}} {
		t.Run(name, func(t *testing.T) {
			starts := repoRefreshes(t)
			path := repoApp(t, srv.linked(nil)).sess.configPath
			if tc.age > 0 {
				keep(t, appFor(path), shopSlug, repoAnswer(shopSlug, nil), time.Now().Add(-tc.age))
			}
			app := commandApp(path)
			app.sessionConfig()
			app.sessionConfig()
			if len(*starts) != tc.want {
				t.Fatalf("starts = %q, want %d", *starts, tc.want)
			}
			want := []string{"session", "repo-settings", "--refresh", "--cwd", dir, "--config", path}
			if tc.want == 1 && !slices.Equal((*starts)[0], want) {
				t.Errorf("args = %q, want %q", (*starts)[0], want)
			}
			if strings.Contains(fmt.Sprint(*starts), repoToken) {
				t.Error("the arguments hold the token")
			}
		})
	}
	if asked := srv.asked(); len(asked) != 0 {
		t.Errorf("the process asked itself: %q", asked)
	}
}

func TestTheRefreshChildAndAHookStartNone(t *testing.T) {
	sessionEnv(t, memsession.New())
	srv := newSettingsServer(t)
	srv.set(shopSlug, nil)
	dir := checkout(t, shopOrigin)
	startIn(t, dir)
	starts := repoRefreshes(t)
	path := repoApp(t, srv.linked(nil)).sess.configPath
	if r := runSessionConfig(t, path, "repo-settings", "--refresh", "--cwd", dir); r.code != 0 || len(srv.asked()) != 1 {
		t.Errorf("the child = %+v, want one request", r)
	}
	if err := os.RemoveAll(filepath.Join(filepath.Dir(path), "repositories")); err != nil {
		t.Fatal(err)
	}
	child := commandApp(path)
	child.proc.NoRefresh = true
	child.sessionConfig()
	payload, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "cwd": dir, "session_id": "sid-1", "tool_name": "Bash"})
	if r := hookRun(t, string(payload), "--config", path); r.code != 0 {
		t.Errorf("the hook = %+v", r)
	}
	t.Setenv(session.NoCaptureEnv, "1") // a memory engine's own run
	commandApp(path).sessionConfig()
	if len(*starts) != 0 {
		t.Errorf("starts = %q, want none", *starts)
	}
}

// Where nothing is asked nothing is started either.
func TestLocalModeStartsNone(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	for name, tc := range map[string]struct {
		keys map[string]any
		dir  string
	}{
		"local mode":                         {nil, shop},
		"an address without host":            {map[string]any{"serverUrl": "https://", "serverToken": repoToken}, shop},
		"a folder of the machine's own list": {srv.linked(map[string]any{"excludePaths": []string{shop}}), shop},
		"a folder in no repository":          {srv.linked(nil), t.TempDir()},
	} {
		t.Run(name, func(t *testing.T) {
			starts := repoRefreshes(t)
			startIn(t, tc.dir)
			path := repoApp(t, tc.keys).sess.configPath
			if !commandApp(path).sessionConfig().PeerGuardEnabled() || len(*starts) != 0 || len(srv.asked()) != 0 {
				t.Errorf("starts = %q", *starts)
			}
		})
	}
}

func TestAChangedCopyIsReadAgain(t *testing.T) {
	srv := newSettingsServer(t)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	startIn(t, shop)
	path := repoApp(t, srv.linked(nil)).sess.configPath
	keep(t, appFor(path), shopSlug, repoAnswer(shopSlug, nil), time.Now())
	app := commandApp(path)
	if !app.sessionConfig().PeerGuardEnabled() {
		t.Fatal("peerGuard is off")
	}
	calls := gitCalls(t)
	for range 3 {
		app.sessionConfig()
	}
	if n := calls(); n != 0 {
		t.Errorf("%d git calls although nothing changed", n)
	}
	keep(t, appFor(path), shopSlug, repoAnswer(shopSlug, map[string]string{"peerGuard": "false"}), time.Now())
	if app.sessionConfig().PeerGuardEnabled() {
		t.Error("the changed copy does not apply")
	}
	// So are the folders that another repository excludes.
	keep(t, appFor(path), blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
	hookIn(t, path, blog)
	wantExcluded(t, app, folderIn(t, blog, "secrets"))
}

func TestTheFoldersAreInWhateverACommandReads(t *testing.T) {
	srv := newSettingsServer(t)
	shop, blog, broken := checkout(t, shopOrigin), checkout(t, blogOrigin), checkout(t, "git@github.com:acme/broken.git")
	if err := os.WriteFile(filepath.Join(broken, "mind-palace.config.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := repoApp(t, srv.linked(nil)).sess.configPath
	keep(t, appFor(path), blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
	hookIn(t, path, blog)
	secrets := folderIn(t, blog, "secrets")
	for name, dir := range map[string]string{"with a copy": blog, "without one": shop, "in no repository": t.TempDir(), "a configuration that does not load": broken} {
		t.Run(name, func(t *testing.T) {
			startIn(t, dir)
			wantExcluded(t, commandApp(path), secrets)
		})
	}
	t.Run("git hangs", func(t *testing.T) {
		startIn(t, shop)
		gitThat(t, gitHangs)
		began := time.Now()
		wantExcluded(t, commandApp(path), secrets)
		if took := time.Since(began); took > repocall.LookTimeout+2*time.Second {
			t.Errorf("took %v, want %v at most", took, repocall.LookTimeout)
		}
	})
}

// A folder that only Clued Cloud excludes is asked for, or it would never be freed.
func TestACommandStillAsksForAFolderThatCluedCloudExcludes(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	path := repoApp(t, srv.linked(nil)).sess.configPath
	keep(t, appFor(path), shopSlug, excludingAnswer(shopSlug, "inner"), time.Now().Add(-time.Hour))
	hookIn(t, path, shop)
	inner := filepath.Join(shop, "inner")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	starts := repoRefreshes(t)
	startIn(t, inner)
	commandApp(path).sessionConfig()
	if len(*starts) != 1 {
		t.Errorf("starts = %q, want one", *starts)
	}
	srv.set(shopSlug, nil)
	if r := runSessionConfig(t, path, "repo-settings", "--refresh", "--cwd", inner); r.code != 0 || len(srv.asked()) != 1 {
		t.Errorf("got %+v, want one request", r)
	}
}

func TestARelativeConfigStillReadsTheFolders(t *testing.T) {
	srv := newSettingsServer(t)
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	path := repoApp(t, srv.linked(nil)).sess.configPath
	keep(t, appFor(path), blogSlug, excludingAnswer(blogSlug, "secrets"), time.Now())
	hookIn(t, path, blog)
	startIn(t, shop)
	t.Chdir(filepath.Dir(path))
	var read []string
	prev := openSessionStore
	openSessionStore = func(_ context.Context, cfg session.Config) (session.Store, error) {
		read = cfg.ExcludePaths
		return memsession.New(), nil
	}
	t.Cleanup(func() { openSessionStore = prev })
	starts := repoRefreshes(t)
	if r := runSessionConfig(t, filepath.Base(path), "find"); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	if want := []string{folderIn(t, blog, "secrets")}; !slices.Equal(read, want) {
		t.Errorf("excludePaths = %q, want %q", read, want)
	}
	if len(*starts) != 1 || !filepath.IsAbs((*starts)[0][6]) {
		t.Errorf("starts = %q, want one with the absolute path", *starts)
	}
}

// storing is the commands that store or send what sessions hold, each with what it needs.
func storing(t *testing.T, r *claudeRelay, dir string) map[string][]string {
	t.Helper()
	// One that does not refuse must open no editor and call no model.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("VISUAL", "false")
	file := filepath.Join(t.TempDir(), "s-import.jsonl")
	writeIn(t, file, lineIn(dir, "line "+customer)+"\n")
	memories := writeIn(t, filepath.Join(t.TempDir(), "m.jsonl"), "")
	withConfig(t, r.configPath, map[string]any{"otelEndpoint": "http://127.0.0.1:1", "codeSync": true, "codexSessionsDir": filepath.Join(r.configDir, "codex")})
	return map[string][]string{
		"import": {"import", file}, "backfill": {"backfill"}, "backfill of Codex": {"backfill", "--codex"},
		"code-sync": {"code-sync", "--path", dir}, "remember": {"memory", "remember", "called " + customer},
		"memory run": {"memory", "run"}, "memory edit": {"memory", "edit"}, "memory import": {"memory", "import", memories},
		"digest": {"digest"}, "links": {"links", claudeSession, "--add", "ACME-9"}, "otel-export": {"otel-export"},
		"plan review": {"plan", "review", "0001", "--reviewer", "claude"}, // whose text goes to another company
	}
}

// runStoring runs one of storing.
func runStoring(t *testing.T, config string, args ...string) run {
	t.Helper()
	if args[0] != "plan" {
		return runSessionConfig(t, config, args...)
	}
	app := New()
	var out, errb bytes.Buffer
	app.Stdout, app.Stderr, app.Stdin = &out, &errb, strings.NewReader("")
	root := app.Root()
	app.sess.configPath = config // which plan has no flag for
	root.SetArgs(args)
	code := 0
	if err := root.Execute(); err != nil {
		code = ExitCode(err)
	}
	app.close()
	return run{code: code, stdout: out.String(), stderr: errb.String()}
}

func TestACommandThatStoresRefusesWhenTheFoldersAreNotKnown(t *testing.T) {
	shop := checkout(t, shopOrigin)
	for _, dir := range []string{shop, t.TempDir()} {
		startIn(t, dir)
		r := newClaudeRelay(t, nil)
		r.line(dir, "line "+customer)
		commands := storing(t, r, dir)
		damage(t, r.configPath, foldersFile)
		for name, args := range commands {
			r.requests()
			got := runStoring(t, r.configPath, args...)
			if got.code != 10 || got.stdout != "" || strings.Count(got.stderr, foldersFile) < 1 || !strings.Contains(got.stderr, "remove") || strings.Contains(got.stderr, r.configDir) {
				t.Errorf("%s = %+v, want an error that names the file and not its folder", name, got)
			}
			if sent := r.requests(); len(sent) != 0 {
				t.Errorf("%s sent %q", name, sent)
			}
		}
		for _, args := range [][]string{{"find"}, {"usage"}, {"memory", "show"}, {"digest", "--engine", "none"}, {"code-sync", "status"}, {"status"}} {
			if got := runSessionConfig(t, r.configPath, args...); got.code != 0 {
				t.Errorf("%q = %+v, want it to go on", args, got)
			}
		}
		if got := runSessionConfig(t, r.configPath, "repo-settings"); got.code != 0 || !strings.Contains(got.stdout, foldersFile) {
			t.Errorf("repo-settings = %+v, want the problem", got)
		}
	}
}

// Each of these has a hook keep its capture back.
func TestACommandThatStoresRefusesWhenItsRepositoryCannotBeTold(t *testing.T) {
	type machine struct {
		r              *claudeRelay
		top, dir, path string // dir is a folder of the checkout top
	}
	for name, tc := range map[string]struct {
		origin string
		set    func(t *testing.T, m machine)
		why    string
	}{
		"git does not answer": {shopOrigin, func(t *testing.T, m machine) { gitThat(t, gitHangs) }, "no answer within"},
		"the repository's configuration": {shopOrigin, func(t *testing.T, m machine) {
			writeIn(t, filepath.Join(m.top, "mind-palace.config.json"), "{")
		}, repocall.ErrConfig.Error()},
		"the decisions": {"", func(t *testing.T, m machine) {
			slug := strings.ToLower(filepath.Base(m.top))
			keep(t, appFor(m.path), slug, masking(slug, `CUSTOMER-[0-9]+`, nil), time.Now())
			damage(t, m.path, "repositories-allowed.json")
		}, "remove the file to end this, and the decisions must be made again"},
		"a damaged copy": {shopOrigin, func(t *testing.T, m machine) {
			keep(t, appFor(m.path), shopSlug, maskingShop(), time.Now())
			damage(t, m.path, filepath.Join("repositories", shopSlug+".json"))
		}, "remove the file to end this, and the copy is fetched again"},
		"another process has the lock": {shopOrigin, func(t *testing.T, m machine) {
			t.Cleanup(holdCopies(t, m.r.configDir))
		}, reposettings.ErrAskLater.Error()},
		"whether the machine excludes the folder": {shopOrigin, func(t *testing.T, m machine) {
			withConfig(t, m.path, map[string]any{"excludePaths": []string{t.TempDir()}})
			// Only the exclusion asks the file system for the top folder; the rest asks for dir.
			t.Cleanup(realpath.Replace(func(dir string) (string, error) {
				if dir == m.top {
					return "", syscall.EIO
				}
				return filepath.EvalSymlinks(dir)
			}))
		}, "whether the machine excludes the folder cannot be told"},
		"the login changed": {shopOrigin, func(t *testing.T, m machine) {
			m.r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
				req.Header.Set("Authorization", "Bearer "+relayToken) // both logins are good
				if req.URL.Path != reposettings.Path(shopSlug) {
					return false
				}
				raw, err := os.ReadFile(m.path)
				from, to := relayToken, "another-login"
				if !bytes.Contains(raw, []byte(from)) {
					from, to = to, from
				}
				if err == nil {
					err = os.WriteFile(m.path, bytes.Replace(raw, []byte(from), []byte(to), 1), 0o600)
				}
				if err != nil {
					t.Error(err)
				}
				w.WriteHeader(http.StatusServiceUnavailable)
				return true
			}
		}, repocall.ErrLoginChanged.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			top := checkout(t, tc.origin)
			dir := top
			if name == "whether the machine excludes the folder" {
				if dir = filepath.Join(top, "web"); os.Mkdir(dir, 0o700) != nil {
					t.Fatal("no folder")
				}
			}
			startIn(t, dir)
			r := newClaudeRelay(t, nil)
			r.line(dir, "line "+customer)
			commands := storing(t, r, dir)
			r.worked("s-worked", dir, "") // whose folder the digest goes by
			commands["digest"] = []string{"digest", "--day", time.Now().UTC().Add(-2 * time.Hour).Format(time.DateOnly)}
			tc.set(t, machine{r, top, dir, r.configPath})
			for command, args := range commands {
				r.requests()
				got := runStoring(t, r.configPath, args...)
				if slices.Contains([]string{"otel-export", "memory import"}, command) {
					// Of every repository: the strictest settings, which need all copies.
					if refused := strings.Contains(got.stderr, "nothing was stored or sent: the settings of a repository are not known"); refused != (name == "a damaged copy") {
						t.Errorf("%s = %+v", command, got)
					}
					continue
				}
				if got.code != 10 || got.stdout != "" || !strings.Contains(got.stderr, tc.why) || !strings.Contains(got.stderr, "nothing was stored or sent") || strings.Contains(got.stderr, r.configDir) {
					t.Errorf("%s = %+v, want the reason %q", command, got, tc.why)
				}
				sent := r.requests()
				if command == "digest" { // it reads which sessions there are
					sent = slices.DeleteFunc(sent, func(s string) bool { return strings.HasSuffix(s, "/sessions/find") })
				}
				if name == "the login changed" { // while the command asked
					sent = slices.DeleteFunc(sent, func(s string) bool { return s == "GET "+reposettings.Path(shopSlug) })
				}
				if len(sent) != 0 {
					t.Errorf("%s sent %q", command, sent)
				}
			}
			if got := runSessionConfig(t, r.configPath, "find"); got.code != 0 {
				t.Errorf("find = %+v, want it to go on", got)
			}
		})
	}
}

func TestACommandAsksBeforeItStores(t *testing.T) {
	shop := checkout(t, shopOrigin)
	startIn(t, shop)
	t.Run("no copy", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		asked := r.answers(shopSlug, maskingShop(), 0)
		if got := runSessionConfig(t, r.configPath, "find"); got.code != 0 || asked() != 0 {
			t.Errorf("find = %+v after %d requests, want none", got, asked())
		}
		for range 2 {
			if got := r.remember(); got.code != 0 {
				t.Fatalf("got %+v", got)
			}
		}
		if notes := r.notes(); asked() != 1 || strings.Contains(notes, customer) || !strings.Contains(notes, "called") {
			t.Errorf("notes = %s after %d requests, want them masked after one", notes, asked())
		}
	})
	t.Run("an answer that is old", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), shopSlug, maskingShop(), time.Now().Add(-time.Hour))
		asked, starts := r.answers(shopSlug, repoAnswer(shopSlug, nil), 0), repoRefreshes(t)
		if got := r.remember(); got.code != 0 || asked() != 0 || strings.Contains(r.notes(), customer) || len(*starts) != 1 {
			t.Errorf("got %+v after %d requests and the starts %q, want the copy and a refresh", got, asked(), *starts)
		}
	})
	t.Run("a checkout without a yes waits for nothing", func(t *testing.T) {
		startIn(t, checkout(t, ""))
		r := newClaudeRelay(t, nil)
		defer holdCopies(t, r.configDir)()
		if got := r.remember(); got.code != 0 || !strings.Contains(r.notes(), customer) {
			t.Errorf("got %+v, want the note under the machine's own configuration", got)
		}
	})
	t.Run("a server without the route", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		asked := r.answers(shopSlug, reposettings.Answer{}, http.StatusNotFound)
		for range 2 {
			if got := r.remember(); got.code != 0 || got.stderr != "" {
				t.Fatalf("got %+v", got)
			}
		}
		if asked() != 1 || !strings.Contains(r.notes(), customer) {
			t.Errorf("%d requests, want one", asked())
		}
	})
}

func TestLocalModeAndAFolderInNoRepositoryAreAsBefore(t *testing.T) {
	shop, plain := checkout(t, shopOrigin), t.TempDir()
	t.Run("local mode", func(t *testing.T) {
		store := memsession.New()
		sessionEnv(t, store)
		startIn(t, shop)
		starts := repoRefreshes(t)
		path := repoApp(t, nil).sess.configPath
		keep(t, appFor(path), shopSlug, maskingShop(), time.Now())
		for _, name := range []string{foldersFile, "repositories-allowed.json"} {
			damage(t, path, name)
		}
		gitThat(t, gitHangsIn("/nowhere"))
		if got := runSessionConfig(t, path, "memory", "remember", "called "+customer); got.code != 0 || !strings.Contains(got.stdout, customer) || len(*starts) != 0 {
			t.Errorf("got %+v, want the machine's own configuration", got)
		}
	})
	t.Run("an address that is none", func(t *testing.T) {
		sessionEnv(t, memsession.New())
		startIn(t, shop)
		path := repoApp(t, map[string]any{"serverUrl": "https://", "serverToken": repoToken}).sess.configPath
		damage(t, path, foldersFile)
		if got := runSessionConfig(t, path, "memory", "remember", "called "+customer); got.code != 0 || !strings.Contains(got.stdout, customer) {
			t.Errorf("got %+v, want no refusal", got)
		}
	})
	t.Run("no repository", func(t *testing.T) {
		startIn(t, plain)
		r := newClaudeRelay(t, nil)
		starts := repoRefreshes(t)
		slug := strings.ToLower(filepath.Base(plain))
		asked := r.answers(slug, masking(slug, `CUSTOMER-[0-9]+`, nil), 0)
		release := holdCopies(t, r.configDir)
		defer release()
		gitThat(t, gitHangsIn("/nowhere"))
		if got := r.remember(); got.code != 0 || asked() != 0 || !strings.Contains(r.notes(), customer) || len(*starts) != 0 {
			t.Errorf("got %+v after %d requests, want the machine's own configuration", got, asked())
		}
	})
}

// Whose settings apply is told as in a hook, also where there is no .git: by git, by the
// configuration in the folder, and by what was decided for it.
func TestAFolderWithoutAGitFolderGoesByTheHooksRule(t *testing.T) {
	named := func(t *testing.T) string {
		dir := t.TempDir()
		writeIn(t, filepath.Join(dir, "mind-palace.config.json"), `{"remote":{"project":"github.com/acme/shop"}}`)
		return dir
	}
	for name, tc := range map[string]struct {
		dir     func(t *testing.T) string
		decided *bool
		applies bool
	}{
		"a bare repository": {func(t *testing.T) string {
			dir := t.TempDir()
			for _, args := range [][]string{{"init", "-q", "--bare"}, {"remote", "add", "origin", shopOrigin}} {
				if out, err := osexec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v: %s", args, err, out)
				}
			}
			return dir
		}, nil, true},
		"a project of the configuration, with a yes": {named, new(true), true},
		"a project of the configuration, with a no":  {named, new(false), false},
		"a project of the configuration, undecided":  {named, nil, false},
		"the name of the folder, with a yes":         {func(t *testing.T) string { return t.TempDir() }, new(true), true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := tc.dir(t)
			startIn(t, dir)
			slug := shopSlug
			if strings.HasPrefix(name, "the name") {
				slug = strings.ToLower(filepath.Base(dir))
			}
			for what, settings := range map[string]map[string]string{"masks": {"peerGuard": "false"}, "no content": {"peerGuard": "false", "captureContent": "false"}} {
				r := newClaudeRelay(t, nil)
				answer := masking(slug, `CUSTOMER-[0-9]+`, settings)
				keep(t, appFor(r.configPath), slug, answer, time.Now())
				if tc.decided != nil {
					decide(t, appFor(r.configPath), dir, slug, answer, *tc.decided)
				}
				cfg := commandApp(r.configPath).sessionConfig()
				if cfg.PeerGuardEnabled() == tc.applies || len(cfg.RedactPatterns) > 0 != tc.applies {
					t.Errorf("%s: peerGuard %v, redactPatterns %q, want those of the copy: %v", what, cfg.PeerGuardEnabled(), cfg.RedactPatterns, tc.applies)
				}
				if got := r.remember(); got.code != 0 || strings.Contains(r.notes(), customer) == tc.applies {
					t.Errorf("%s: %+v, and stored %s, want the copy to apply: %v", what, got, r.notes(), tc.applies)
				}
			}
			if tc.applies {
				return
			}
			// Nothing of an answer could apply, so nothing waits for one.
			r := newClaudeRelay(t, nil)
			defer holdCopies(t, r.configDir)()
			if got := r.remember(); got.code != 0 || !strings.Contains(r.notes(), customer) {
				t.Errorf("without a copy: %+v, want no refusal", got)
			}
		})
	}
	t.Run("git hangs", func(t *testing.T) {
		startIn(t, t.TempDir())
		r := newClaudeRelay(t, nil)
		gitThat(t, gitHangs)
		r.requests()
		if got := r.remember(); got.code != 10 || !strings.Contains(got.stderr, "nothing was stored or sent") || len(r.requests()) != 0 {
			t.Errorf("remember = %+v, want a refusal", got)
		}
		if got := runSessionConfig(t, r.configPath, "find"); got.code != 0 {
			t.Errorf("find = %+v, want it to go on", got)
		}
	})
}

// A server that does not answer holds nobody up where its answer could not apply.
func TestACommandDoesNotWaitForAnAnswerThatCannotApply(t *testing.T) {
	for name, dir := range map[string]string{"no repository": t.TempDir(), "a checkout without a yes": checkout(t, "")} {
		startIn(t, dir)
		r := newClaudeRelay(t, nil)
		r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
			if strings.HasSuffix(req.URL.Path, "/client-settings") {
				t.Errorf("%s: the command itself asked", name)
			}
			return false
		}
		if got := r.remember(); got.code != 0 {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// The strictest settings are those of every copy that the load has learned of by then.
func TestTheStrictestSettingsFollowWhatALoadLearns(t *testing.T) {
	blog, gone := checkout(t, blogOrigin), filepath.Join(t.TempDir(), "worktree")
	startIn(t, t.TempDir())
	r := newClaudeRelay(t, nil)
	r.answers(blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), 0)
	path := zipOf(t, map[string][]string{
		"s-1": {lineIn(gone, "one "+customer)}, "s-2": {lineIn(blog, "two "+customer)}, "s-3": {lineIn(gone, "three "+customer)},
	})
	if got := runSessionConfig(t, r.configPath, "import", path); got.code != 0 {
		t.Fatalf("got %+v", got)
	}
	for id, want := range map[string]bool{"s-1": true, "s-2": false, "s-3": false} {
		if got := r.session(id); got == "" || strings.Contains(got, customer) != want {
			t.Errorf("%s = %s, want the number in it: %v", id, got, want)
		}
	}
}

// What is loaded of other repositories goes by their own settings, as in a hook.
func TestALoadGoesByTheSettingsOfEachFolder(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	strict := masking(blogSlug, `CUSTOMER-[0-9]+`, nil)
	sessions := map[string][]string{
		// It is the first of an import, and goes by the strictest settings known until then.
		"a-none": {lineIn("", "zero")},
		"s-shop": {lineIn(shop, "one "+customer)},
		"s-blog": {lineIn(blog, "two "+customer)},
		"s-both": {lineIn(shop, "three "+customer), lineIn(blog, "four "+customer)},
	}
	check := func(t *testing.T, r *claudeRelay, both bool) {
		t.Helper()
		if got := r.session("s-shop"); !strings.Contains(got, "one "+customer) {
			t.Errorf("of the command's repository = %s, want it as it is", got)
		}
		if got := r.session("s-blog"); !strings.Contains(got, "two ") || strings.Contains(got, customer) {
			t.Errorf("of the other = %s, want it masked", got)
		}
		if got := r.session("s-both"); !strings.Contains(got, "four ") || strings.Contains(got, "four "+customer) || strings.Contains(got, "three "+customer) != both {
			t.Errorf("of both = %s", got)
		}
	}

	for name, tc := range map[string]struct {
		args func(t *testing.T, r *claudeRelay) []string
		both bool // each line of a session goes by its own folder
	}{
		"backfill": {func(t *testing.T, r *claudeRelay) []string {
			for id, lines := range sessions {
				transcript(t, r.projects, id, lines...)
			}
			return []string{"backfill"}
		}, true},
		"import": {func(t *testing.T, r *claudeRelay) []string { return []string{"import", zipOf(t, sessions)} }, false},
	} {
		t.Run(name, func(t *testing.T) {
			startIn(t, shop)
			r := newClaudeRelay(t, nil)
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			asked := r.answers(blogSlug, strict, 0)
			if got := runSessionConfig(t, r.configPath, tc.args(t, r)...); got.code != 0 || asked() != 1 {
				t.Fatalf("got %+v after %d requests, want one", got, asked())
			}
			check(t, r, tc.both)
		})
		t.Run(name+", git hangs in one", func(t *testing.T) {
			startIn(t, shop)
			r := newClaudeRelay(t, nil)
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			keep(t, appFor(r.configPath), blogSlug, strict, time.Now())
			args := tc.args(t, r)
			back := gitThat(t, gitHangsIn(blog))
			got := runSessionConfig(t, r.configPath, args...)
			if got.code != 10 || !strings.Contains(got.stdout, `"ok": false`) || !strings.Contains(got.stderr, "no answer within") || strings.Contains(got.stderr, blog) {
				t.Errorf("got %+v, want the counts and an error", got)
			}
			if r.session("s-shop") == "" || r.session("s-blog")+r.session("s-both") != "" {
				t.Errorf("stored = %s, want nothing that names the other repository", r.stored())
			}
			back()
			if got := runSessionConfig(t, r.configPath, args...); got.code != 0 {
				t.Errorf("later = %+v", got)
			}
			check(t, r, tc.both)
		})
	}
}

func TestABackfillOfCodexGoesByTheSettingsOfEachFolder(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	in := func(id, dir string) string { return strings.ReplaceAll(rolloutMeta(id), "/work", dir) }
	c := newCodexRelay(t, nil)
	keep(t, appFor(c.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
	keep(t, appFor(c.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), time.Now())
	c.write(codexFile, in(codexSession, shop)+codexSays(customer))
	c.write("rollout-2026-12-22T10-00-00-"+codexSubagent+".jsonl", in(codexSubagent, blog)+codexSays(customer))
	startIn(t, shop)
	back := gitThat(t, gitHangsIn(blog))
	got := runSessionConfig(t, c.configPath, "backfill", "--codex")
	if got.code != 10 || !strings.Contains(got.stdout, `"ok": false`) || !strings.Contains(got.stdout, `"reason": "`+repocall.SettingsUnknown+`"`) || c.stored(codexSubagent, "") != "" {
		t.Errorf("got %+v, want the file in stopped", got)
	}
	if doc, err := c.backing.GetSession(context.Background(), testAccount, codexSubagent); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("its record is stored: %v, %v", doc, err)
	}
	if own := c.stored(codexSession, ""); !strings.Contains(own, customer) {
		t.Errorf("of this repository = %q", own)
	}
	back()
	if got := runSessionConfig(t, c.configPath, "backfill", "--codex"); got.code != 0 {
		t.Errorf("later = %+v", got)
	}
	if other := c.stored(codexSubagent, ""); other == "" || strings.Contains(other, customer) {
		t.Errorf("of the other = %q, want it masked", other)
	}
}

func TestRepoSettingsSaysWhatItDid(t *testing.T) {
	srv := newSettingsServer(t)
	shop, plain := checkout(t, shopOrigin), t.TempDir()
	for name, tc := range map[string]struct {
		keys    map[string]any
		dir     string
		answer  bool
		refresh string
		state   string
		asked   int
	}{
		"local mode":                         {nil, shop, false, "local mode", "local", 0},
		"not linked":                         {map[string]any{"serverUrl": "https://", "serverToken": repoToken}, shop, false, "not linked", "none", 0},
		"a folder of the machine's own list": {srv.linked(map[string]any{"excludePaths": []string{shop}}), shop, false, "excludePaths", "none", 0},
		"no repository":                      {srv.linked(nil), plain, false, "no git repository", "none", 0},
		"an answer":                          {srv.linked(nil), shop, true, "the server answered", "fresh", 1},
		"a server without the route":         {srv.linked(nil), shop, false, "no settings for repositories", "none", 1},
	} {
		t.Run(name, func(t *testing.T) {
			srv.mu.Lock()
			srv.answers = map[string]reposettings.Answer{}
			srv.mu.Unlock()
			if tc.answer {
				srv.set(shopSlug, map[string]string{"peerGuard": "false"})
			}
			path := repoApp(t, tc.keys).sess.configPath
			r := runSessionConfig(t, path, "repo-settings", "--refresh", "--cwd", tc.dir)
			res, _ := sessionResult(t, r).(map[string]any)
			if refresh, _ := res["refresh"].(string); !strings.Contains(refresh, tc.refresh) || res["state"] != tc.state || len(srv.asked()) != tc.asked {
				t.Errorf("got %v, want %q, the state %s and %d requests", res, tc.refresh, tc.state, tc.asked)
			}
			if at, _ := res["last_answered"].(string); (at != "") != tc.answer {
				t.Errorf("last_answered = %q", at)
			}
			if tc.asked == 1 && res["project"] != shopSlug {
				t.Errorf("project = %v", res["project"])
			}
			if strings.Contains(r.stdout, repoText) != tc.answer {
				t.Errorf("the note is in the output: %v, want %v", !tc.answer, tc.answer)
			}
			for _, secret := range []string{repoToken, filepath.Dir(path)} {
				if strings.Contains(r.stdout+r.stderr, secret) {
					t.Errorf("printed %q: %+v", secret, r)
				}
			}
		})
	}
	if r := runSessionConfig(t, repoApp(t, srv.linked(nil)).sess.configPath, "repo-settings", "--cwd", shop); r.code != 0 || strings.Contains(r.stdout, `"refresh"`) || len(srv.asked()) != 0 {
		t.Errorf("without --refresh = %+v", r)
	}
}

// In a checkout without an origin that nobody has allowed the server is asked as in any
// other, since a yes is for what the answer names. Nothing of the answer applies there.
func TestACheckoutWithoutAYesFetchesAndAppliesNothing(t *testing.T) {
	srv := newSettingsServer(t)
	bare := checkout(t, "")
	slug := strings.ToLower(filepath.Base(bare))
	startIn(t, bare)
	const none = "no yes is recorded"
	path := repoApp(t, srv.linked(nil)).sess.configPath

	starts := repoRefreshes(t)
	app := commandApp(path)
	app.sessionConfig()
	app.sessionConfig()
	if len(*starts) != 1 || (*starts)[0][4] != bare || len(srv.asked()) != 0 {
		t.Errorf("without a copy: starts = %q, want one", *starts)
	}

	refresh := func() map[string]any {
		t.Helper()
		r := runSessionConfig(t, path, "repo-settings", "--refresh", "--cwd", bare)
		res, _ := sessionResult(t, r).(map[string]any)
		return res
	}
	if res := refresh(); len(srv.asked()) != 1 || res["state"] != "none" || strings.Contains(fmt.Sprint(res["refresh"]), none) {
		t.Errorf("without an answer: %v, want its outcome alone", res)
	}
	if err := os.RemoveAll(filepath.Join(filepath.Dir(path), "repositories")); err != nil {
		t.Fatal(err)
	}
	srv.set(slug, map[string]string{"peerGuard": "false", "redactAtCapture": "true"})
	res := refresh()
	if text := fmt.Sprint(res["refresh"]); len(srv.asked()) != 1 || res["state"] != "undecided" || !strings.Contains(text, "the server answered") || !strings.Contains(text, none) || res["problem"] != nil {
		t.Errorf("got %v, want one request and that nothing of the answer applies", res)
	}
	if c, has := appFor(path).proc.Copies().Read(slug); !has || c.LastAnswered.IsZero() {
		t.Errorf("the copy = %+v, %v, want the answer", c, has)
	}
	fresh := repoRefreshes(t)
	if cfg := commandApp(path).sessionConfig(); !cfg.PeerGuardEnabled() || cfg.RedactsAtCapture() || len(*fresh) != 0 {
		t.Errorf("a command has something of the copy, or started %q", *fresh)
	}
	keep(t, appFor(path), slug, repoAnswer(slug, map[string]string{"peerGuard": "false"}), time.Now().Add(-time.Hour))
	if cfg := commandApp(path).sessionConfig(); !cfg.PeerGuardEnabled() || len(*fresh) != 1 {
		t.Errorf("with a stale copy: starts = %q, want one", *fresh)
	}
}

// config-pull compares with the file, not with what a repository sets.
func TestConfigPullGoesByTheMachinesOwnConfiguration(t *testing.T) {
	shop := checkout(t, shopOrigin)
	startIn(t, shop)
	r := newClaudeRelay(t, nil)
	r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
		if req.URL.Path == meConfigPath {
			_, _ = w.Write([]byte(`{"ok":true,"result":{"client_config":{}}}`))
			return true
		}
		return false
	}
	keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, map[string]string{"captureContent": "false"}), time.Now())
	before := mustRead(t, r.configPath)
	if got := runSessionConfig(t, r.configPath, "config-pull"); got.code != 0 || strings.Contains(got.stdout, "captureContent") {
		t.Errorf("got %+v", got)
	}
	if after := mustRead(t, r.configPath); string(after) != string(before) {
		t.Errorf("the config file changed: %s", after)
	}
}

func TestTheDaemonDoesNotRunOnALinkedMachine(t *testing.T) {
	r := newClaudeRelay(t, nil)
	r.line("/work", "line "+customer)
	rc := startCommand(t, "session", "--config", r.configPath, "daemon", "--addr", freeAddr(t))
	if code := rc.wait(t); code != 2 || !strings.Contains(rc.stderr.String(), "hooks") || len(r.requests()) != 0 {
		t.Errorf("exit %d, %q, want a refusal", code, rc.stderr)
	}
}

// hook status prints its line whatever becomes of the sample.
func TestAStatusLineSampleGoesByTheSettingsOfItsFolder(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	startIn(t, shop)
	input := func(dir string) string {
		raw, _ := json.Marshal(map[string]any{"session_id": claudeSession, "cwd": dir, "version": customer, "context_window": map[string]any{"used_percentage": 12}})
		return string(raw)
	}
	status := func(t *testing.T, r *claudeRelay, dir string) run {
		t.Helper()
		return execStdin(t, input(dir), "hook", "status", "--state-dir", t.TempDir())
	}
	// atHome puts the configuration in the default folder, the one that hook status reads.
	atHome := func(t *testing.T, r *claudeRelay) {
		t.Helper()
		t.Setenv("HOME", t.TempDir())
		config := mustRead(t, r.configPath)
		r.configPath = session.DefaultConfigPath()
		r.configDir = filepath.Dir(r.configPath)
		if err := os.MkdirAll(r.configDir, 0o700); err != nil {
			t.Fatal(err)
		}
		writeIn(t, r.configPath, string(config))
	}
	t.Run("masked", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		atHome(t, r)
		r.answers(blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), 0)
		got := status(t, r, blog)
		events, _ := r.eventsOf(claudeSession)
		if got.code != 0 || got.stdout == "" || got.stderr != "" || events == "" || strings.Contains(events, customer) {
			t.Errorf("got %+v and %s, want the sample masked", got, events)
		}
	})
	t.Run("refused", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		atHome(t, r)
		damage(t, r.configPath, foldersFile)
		got := status(t, r, blog)
		if got.code != 0 || got.stdout == "" || !strings.Contains(got.stderr, foldersFile) || len(r.writes()) != 0 {
			t.Errorf("got %+v, want the line and a note", got)
		}
	})
}

// The report is printed also when its snapshot is not stored.
func TestASnapshotGoesByTheSettingsOfItsFolder(t *testing.T) {
	shop := checkout(t, shopOrigin)
	writeIn(t, filepath.Join(shop, "README.md"), "# "+customer+"\n")
	prime := func(t *testing.T, r *claudeRelay) run {
		t.Helper()
		r.event("PostToolUse", shop, "ls")
		r.requests()
		t.Setenv("CLAUDE_SESSION_ID", claudeSession)
		return exec(t, t.TempDir(), "context", "prime", "--no-docs", "--root", shop, "--config", r.configPath)
	}
	t.Run("masked", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		r.answers(shopSlug, maskingShop(), 0)
		got := prime(t, r)
		events, _ := r.eventsOf(claudeSession)
		if got.code != 0 || !strings.Contains(events, "ContextCollected") || strings.Contains(events, customer) {
			t.Errorf("got %+v and %s, want the snapshot masked", got, events)
		}
	})
	t.Run("refused", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		r.event("PostToolUse", shop, "ls")
		damage(t, r.configPath, foldersFile)
		t.Setenv("CLAUDE_SESSION_ID", claudeSession)
		got := exec(t, t.TempDir(), "context", "prime", "--no-docs", "--root", shop, "--config", r.configPath)
		events, _ := r.eventsOf(claudeSession)
		if got.code != 0 || !strings.Contains(got.stdout, "=== ENV ===") || !strings.Contains(got.stderr, foldersFile) || strings.Contains(events, "ContextCollected") {
			t.Errorf("got %+v and %s, want the report and a note", got, events)
		}
	})
}

func TestTheSessionToolsGoByTheSettingsOfTheCallsFolder(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	startIn(t, shop)
	r := newClaudeRelay(t, nil)
	asked := r.answers(blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), 0)
	keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
	r.event("PostToolUse", shop, "ls")
	_, cs, ctx := startStdioCommand(t, "session", "--config", r.configPath, "mcp")
	note := map[string]any{"text": "called " + customer}
	if text, failed := callText(t, ctx, cs, "remember", nil, note); failed || !strings.Contains(r.notes(), customer) {
		t.Errorf("in the server's folder = %s", text)
	}
	// A copy that changed applies to the next call.
	keep(t, appFor(r.configPath), shopSlug, maskingShop(), time.Now())
	if text, failed := callText(t, ctx, cs, "remember", nil, note); failed || strings.Contains(text, customer) {
		t.Errorf("after the copy changed = %s, want it masked", text)
	}
	if text, failed := callText(t, ctx, cs, "remember", codexMeta(t, blog), note); failed || strings.Contains(text, customer) || asked() != 1 {
		t.Errorf("in another repository = %s after %d requests, want it masked", text, asked())
	}
	damage(t, r.configPath, foldersFile)
	before := r.stored() + r.notes()
	for name, args := range map[string]map[string]any{
		"remember": note, "session_links": {"session_id": claudeSession, "add": []any{map[string]any{"ref": "ACME-9"}}},
	} {
		if text, failed := callText(t, ctx, cs, name, nil, args); !failed || !strings.Contains(text, foldersFile) || strings.Contains(text, r.configDir) {
			t.Errorf("%s = %s, want a refusal that names the file", name, text)
		}
	}
	t.Setenv("CLAUDE_SESSION_ID", claudeSession)
	if text, failed := callText(t, ctx, cs, "prime_context", nil, map[string]any{"no_docs": true}); failed || !strings.Contains(text, "=== ENV ===") {
		t.Errorf("prime_context = %s, want the report", text)
	}
	if after := r.stored() + r.notes(); after != before {
		t.Errorf("stored %s, and before %s", after, before)
	}
	for name, args := range map[string]map[string]any{"find_sessions": {}, "session_links": {"session_id": claudeSession}} {
		if text, failed := callText(t, ctx, cs, name, nil, args); failed {
			t.Errorf("%s = %s, want it to go on", name, text)
		}
	}
	if err := os.Remove(filepath.Join(r.configDir, foldersFile)); err != nil {
		t.Fatal(err)
	}
	withConfig(t, r.configPath, map[string]any{"serverToken": "another"})
	if text, failed := callText(t, ctx, cs, "remember", nil, note); !failed || !strings.Contains(text, "login") {
		t.Errorf("after another login = %s, want a refusal", text)
	}
}

// BenchmarkAnUnchangedConfiguration is the cost of a call of a server that runs on.
func BenchmarkAnUnchangedConfiguration(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"serverUrl":"https://clued.example","serverToken":"t"}`), 0o600); err != nil {
		b.Fatal(err)
	}
	app := commandApp(path)
	app.sessionConfig()
	for b.Loop() {
		app.sessionConfig()
	}
}

// zipOf is a zip export of the sessions, with their transcript lines.
func zipOf(t *testing.T, sessions map[string][]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sessions.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for _, id := range slices.Sorted(maps.Keys(sessions)) {
		b := export.Bundle{Format: export.Format, Session: session.Doc{"session_id": id}}
		for i, line := range sessions[id] {
			var v any
			_ = json.Unmarshal([]byte(line), &v)
			b.TranscriptLines = append(b.TranscriptLines, session.Doc{"seq": i, "line": v})
		}
		raw, _ := json.Marshal(b)
		part, err := w.Create(id + "/session.json")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(raw)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}
