package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/backfill"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// patterns is an answer that has the redactPatterns alone: capture masks nothing, but
// notes, digests and what goes to an engine are masked.
func patterns(slug string) reposettings.Answer {
	a := repoAnswer(slug, nil)
	a.Settings["redactPatterns"] = reposettings.Setting{Entries: []reposettings.Entry{{Value: `CUSTOMER-[0-9]+`, From: reposettings.FromProject}}}
	return a.WithRevision()
}

// The stores of all lines are found before the first is stored, so the line of the first
// folder is written after the load has learned what the second one masks.
func TestALineIsWrittenUnderTheStrictestSettingsOfThen(t *testing.T) {
	for name, here := range map[string]string{"in a repository": checkout(t, shopOrigin), "in a folder that is gone": filepath.Join(t.TempDir(), "gone")} {
		t.Run(name, func(t *testing.T) {
			blog, gone := checkout(t, blogOrigin), filepath.Join(t.TempDir(), "worktree")
			startIn(t, here)
			r := newClaudeRelay(t, nil)
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			asked := r.answers(blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), 0)
			transcript(t, r.projects, "s-1", lineIn(gone, "one "+customer), lineIn(blog, "two "+customer), lineIn(gone, "three "+customer))
			if got := runSessionConfig(t, r.configPath, "backfill"); got.code != 0 || asked() != 1 {
				t.Fatalf("got %+v after %d requests, want one", got, asked())
			}
			if got := r.session("s-1"); !strings.Contains(got, "three ") || strings.Contains(got, customer) {
				t.Errorf("stored = %s, want all of it masked", got)
			}
		})
	}
}

// The settings can stop being known when a session's record is stored and its lines are not.
func TestALoadCountsASessionWhoseLinesAreRefused(t *testing.T) {
	here, shop := t.TempDir(), checkout(t, shopOrigin)
	startIn(t, here)
	r := newClaudeRelay(t, nil)
	keep(t, appFor(r.configPath), blogSlug, patterns(blogSlug), time.Now())
	keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
	app := commandApp(r.configPath)
	defer app.close()
	if err := app.settle(t.Context(), here); err != nil {
		t.Fatal(err)
	}
	store, err := app.sessionStore(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer app.closeSessionStore()
	stores, refused := app.storesByFolder()
	var once sync.Once
	r.srv.answer = func(_ http.ResponseWriter, req *http.Request) bool {
		if req.Method == http.MethodPut && strings.HasSuffix(req.URL.Path, "/sessions") {
			once.Do(func() {
				damage(t, r.configPath, "repositories/"+blogSlug+".json")
				if _, err := stores(t.Context(), shop); err != nil { // as another session of the load does
					t.Error(err)
				}
			})
		}
		return false
	}
	projects := t.TempDir()
	transcript(t, projects, "s-1", lineIn(filepath.Join(t.TempDir(), "gone"), "one "+customer))
	stats, err := backfill.RunByFolder(t.Context(), store, stores, projects, testAccount, nil, slog.New(slog.DiscardHandler))
	if err != nil || refused() == nil || stats != (backfill.Stats{Untold: 1}) {
		t.Errorf("got %+v, %v, refused %v, want the session in Untold", stats, err, refused())
	}
}

// One session has its stores already when another, loaded beside it, learns of a copy.
func TestASessionLearnsWhatAnotherOneHasFetched(t *testing.T) {
	blog, gone := checkout(t, blogOrigin), filepath.Join(t.TempDir(), "worktree")
	here := t.TempDir()
	startIn(t, here)
	r := newClaudeRelay(t, nil)
	r.answers(blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), 0)
	answer := r.srv.answer
	resolved, learned := make(chan struct{}), make(chan struct{})
	wait := func(c chan struct{}) {
		select {
		case <-c:
		case <-time.After(10 * time.Second):
			t.Error("the other session did not come so far")
		}
	}
	r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
		if req.Method == http.MethodPut && strings.HasSuffix(req.URL.Path, "/sessions") {
			wait(learned) // the record of the first session is on its way, its lines are not
		}
		return answer(w, req)
	}
	transcript(t, r.projects, "s-gone", lineIn(gone, "one "+customer))
	transcript(t, r.projects, "s-blog", lineIn(blog, "two "+customer))

	app := commandApp(r.configPath)
	defer app.close()
	if err := app.settle(t.Context(), here); err != nil {
		t.Fatal(err)
	}
	store, err := app.sessionStore(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer app.closeSessionStore()
	stores, refused := app.storesByFolder()
	var first, second sync.Once
	paced := func(ctx context.Context, cwd string) (session.Store, error) {
		if cwd == blog {
			wait(resolved)
			defer second.Do(func() { close(learned) })
		} else {
			defer first.Do(func() { close(resolved) })
		}
		return stores(ctx, cwd)
	}
	if _, err := backfill.RunByFolder(t.Context(), store, paced, r.projects, testAccount, nil, slog.New(slog.DiscardHandler)); err != nil || refused() != nil {
		t.Fatal(err, refused())
	}
	for _, id := range []string{"s-gone", "s-blog"} {
		if got := r.session(id); !strings.Contains(got, "REDACTED") || strings.Contains(got, customer) {
			t.Errorf("%s = %s, want it masked", id, got)
		}
	}
}

// Every method of a store that writes what a session holds looks up the settings of then,
// also one that is added later.
func TestEachWriteOfAStrictestStoreLooksUpTheSettings(t *testing.T) {
	untold := errors.New("untold")
	store := reflect.ValueOf(&strictestStore{now: func(context.Context) (session.Store, error) { return nil, untold }})
	methods, writes := reflect.TypeFor[session.Store](), 0
	for i := range methods.NumMethod() {
		m := methods.Method(i)
		if !slices.ContainsFunc([]string{"Upsert", "Insert", "Set", "Touch"}, func(verb string) bool { return strings.HasPrefix(m.Name, verb) }) {
			continue
		}
		writes++
		args := make([]reflect.Value, m.Type.NumIn())
		for i := range args {
			args[i] = reflect.Zero(m.Type.In(i))
		}
		func() {
			defer func() {
				if recover() != nil { // the store for reading, nil here, was asked
					t.Errorf("%s does not look them up", m.Name)
				}
			}()
			out := store.MethodByName(m.Name).Call(args)
			if err, _ := out[len(out)-1].Interface().(error); !errors.Is(err, untold) {
				t.Errorf("%s = %v, want the error of the look", m.Name, err)
			}
		}()
	}
	if writes < 10 {
		t.Errorf("%d writes, want those of the interface", writes)
	}
}

// A copy that cannot be read ends the writes, and the load says so.
func TestAStrictestStoreRefusesWhenACopyCannotBeRead(t *testing.T) {
	blog := checkout(t, blogOrigin)
	startIn(t, t.TempDir())
	r := newClaudeRelay(t, nil)
	app := commandApp(r.configPath)
	defer app.close()
	if err := app.settleHere(t.Context()); err != nil {
		t.Fatal(err)
	}
	stores, refused := app.storesByFolder()
	store, err := stores(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	s := session.Session{SessionID: "s-1", AccountID: testAccount, LastSeen: time.Now()}
	if err := store.UpsertSession(t.Context(), s); err != nil || refused() != nil {
		t.Fatal(err, refused())
	}
	keep(t, appFor(r.configPath), blogSlug, patterns(blogSlug), time.Now())
	if _, err := stores(t.Context(), blog); err != nil {
		t.Fatal(err)
	}
	damage(t, r.configPath, "repositories/"+blogSlug+".json")
	var stopped *codex.Stopped
	if err := store.UpsertSession(t.Context(), s); !errors.As(err, &stopped) || stopped.Reason != settingsUnknown || refused() == nil || strings.Contains(refused().Error(), r.configDir) {
		t.Errorf("got %v and %v, want a refusal", err, refused())
	}
}

// fakeClaude puts a claude on the PATH that answers with the customer's number. It keeps
// what it was asked and its environment in files of the folder that is returned.
func fakeClaude(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ncat >> '" + dir + "/prompt'\nprintenv > '" + dir + "/env'\n" +
		`printf '%s\n' '{"type":"result","result":"Fixed for ` + customer + `.","total_cost_usd":0}'` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

// worked is workedOn for a session of the project /work/alpha, which has no origin.
func (r *claudeRelay) worked(id, cwd, host string) {
	r.t.Helper()
	r.workedOn("", id, cwd, host)
}

// workedOn puts a session with prompts that name the customer on the server, later than
// those that are there. Its project is that of the origin, wherever cwd is.
func (r *claudeRelay) workedOn(origin, id, cwd, host string) {
	r.t.Helper()
	ctx, start := context.Background(), time.Now().Add(-2*time.Hour)
	must := func(err error) {
		r.t.Helper()
		if err != nil {
			r.t.Fatal(err)
		}
	}
	there, err := r.backing.FindSessions(ctx, session.SessionQuery{AccountID: testAccount})
	must(err)
	s := session.Session{SessionID: id, AccountID: testAccount, ProjectPath: "/work/alpha", GitOrigin: origin, Cwd: cwd, LastSeen: start.Add(time.Duration(len(there)+1) * time.Minute)}
	if host != "" {
		s.Host = &session.HostInfo{Hostname: host}
	}
	must(r.backing.UpsertSession(ctx, s))
	for seq := range 3 {
		line := map[string]any{"type": "user", "timestamp": start.Add(time.Duration(seq) * time.Second).Format(time.RFC3339Nano), "message": map[string]any{"role": "user", "content": "please fix " + customer}}
		must(r.backing.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: id, Seq: seq, AccountID: testAccount, Line: line}}))
		pending, err := r.backing.Unenriched(ctx, "transcript_lines", "activity-kind", 0)
		must(err)
		for _, d := range pending {
			must(r.backing.SetEnrichment(ctx, "transcript_lines", d["_id"], "activity-kind", session.Doc{"kind": "user", "label": "user", "detail": "please fix " + customer}))
		}
	}
}

func TestAMemoryRunGoesByTheSettingsOfTheSessions(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	today := time.Now().UTC()
	from, to := today.AddDate(0, 0, -1).Format("2006-01-02"), today.Format("2006-01-02")
	for name, tc := range map[string]struct {
		cwd, host string
		args      []string
	}{
		"the folder that a hook names":     {shop, "", []string{"memory", "run", "--session", "s-1", "--cwd", blog}},
		"the session's own folder":         {blog, "", []string{"memory", "run", "--session", "s-1"}},
		"its checkpoint":                   {blog, "", []string{"memory", "run", "--session", "s-1", "--checkpoint"}},
		"a session that names no folder":   {"", "", []string{"memory", "run", "--session", "s-1"}},
		"a session of another machine":     {shop, "another-machine", []string{"memory", "run", "--session", "s-1"}},
		"every project":                    {blog, "", []string{"memory", "run", "--all"}},
		"a project by its name":            {blog, "", []string{"memory", "run", "--project", "/work/alpha"}},
		"a digest":                         {blog, "", []string{"digest", "--from", from, "--to", to}},
		"a folder of the session, no more": {filepath.Join(t.TempDir(), "gone"), "", []string{"memory", "run", "--session", "s-1"}},
	} {
		t.Run(name, func(t *testing.T) {
			startIn(t, shop)
			claude := fakeClaude(t)
			r := newClaudeRelay(t, map[string]any{"memory": map[string]any{"engine": "claude"}})
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			keep(t, appFor(r.configPath), blogSlug, patterns(blogSlug), time.Now())
			r.worked("s-1", tc.cwd, tc.host)
			if got := runSessionConfig(t, r.configPath, tc.args...); got.code != 0 {
				t.Fatalf("got %+v", got)
			}
			prompt := string(mustRead(t, filepath.Join(claude, "prompt")))
			if !strings.Contains(prompt, "please fix") || strings.Contains(prompt, customer) {
				t.Errorf("the engine was sent %s, want it masked", prompt)
			}
			if notes := r.notes(); !strings.Contains(notes, "Fixed for") || strings.Contains(notes, customer) {
				t.Errorf("stored = %s, want it masked", notes)
			}
		})
	}
}

// The records of an export, and those of a project that is named, can be of any repository.
func TestMemoryOfNamedProjectsGoesByTheStrictestSettings(t *testing.T) {
	startIn(t, checkout(t, shopOrigin))
	editor := writeIn(t, filepath.Join(t.TempDir(), "editor"), "#!/bin/sh\nsed 's/kept/for "+customer+"/' \"$1\" > \"$1.new\" && mv \"$1.new\" \"$1\"\n")
	if err := os.Chmod(editor, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", editor)
	record := `{"hook_event_name":"MemorySaved","created_at":"2026-12-30T10:00:00Z","memory":{"id":"n1","kind":"memory-note","project":"/work/alpha","day":"2026-12-30","text":"fixed for ` + customer + `","hash":"h1"}}`
	for name, args := range map[string][]string{
		"import": {"memory", "import", writeIn(t, filepath.Join(t.TempDir(), "m.jsonl"), record+"\n")},
		"edit":   {"memory", "edit", "--project", "/work/alpha"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newClaudeRelay(t, nil)
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			keep(t, appFor(r.configPath), blogSlug, patterns(blogSlug), time.Now())
			if got := runSessionConfig(t, r.configPath, "memory", "remember", "--project", "/work/alpha", "a note that is kept"); got.code != 0 {
				t.Fatalf("got %+v", got)
			}
			if got := runSessionConfig(t, r.configPath, args...); got.code != 0 || !strings.Contains(r.notes(), "REDACTED") || strings.Contains(r.notes(), customer) {
				t.Errorf("got %+v and %s, want it masked", got, r.notes())
			}
		})
	}
}

// Without an answer for the folder of the session nothing of it goes to an engine.
func TestAMemoryRunAsksForTheSessionsRepository(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	startIn(t, shop)
	claude := fakeClaude(t)
	r := newClaudeRelay(t, map[string]any{"memory": map[string]any{"engine": "claude"}})
	keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
	r.worked("s-1", blog, "")
	release := holdCopies(t, r.configDir)
	got := runSessionConfig(t, r.configPath, "memory", "run", "--session", "s-1")
	if _, err := os.Stat(filepath.Join(claude, "prompt")); got.code != 10 || err == nil || !strings.Contains(got.stderr, "nothing was stored or sent") {
		t.Errorf("got %+v, want a refusal", got)
	}
	release()
	asked := r.answers(blogSlug, patterns(blogSlug), 0)
	if got := runSessionConfig(t, r.configPath, "memory", "run", "--session", "s-1"); got.code != 0 || asked() != 1 || strings.Contains(r.notes(), customer) {
		t.Errorf("got %+v after %d requests and %s", got, asked(), r.notes())
	}
}

func TestAHookNamesTheFolderOfItsMemoryRun(t *testing.T) {
	blog := checkout(t, blogOrigin)
	startIn(t, t.TempDir())
	r := newClaudeRelay(t, nil)
	keep(t, appFor(r.configPath), blogSlug, patterns(blogSlug), time.Now())
	runs := memoryRuns(t)
	r.event("SessionEnd", blog, "")
	r.event("PreCompact", blog, "")
	if len(*runs) != 2 {
		t.Fatalf("runs = %q, want two", *runs)
	}
	for _, args := range *runs {
		if !strings.Contains(strings.Join(args, " "), "--session "+claudeSession+" --cwd "+blog+" ") {
			t.Errorf("args = %q, want the folder of the event", args)
		}
	}
}

// envOf is the variable that the fake claude got, "" for none.
func envOf(t *testing.T, claude, name string) string {
	t.Helper()
	for _, line := range strings.Split(string(mustRead(t, filepath.Join(claude, "env"))), "\n") {
		if value, is := strings.CutPrefix(line, name+"="); is {
			return value
		}
	}
	return ""
}

// What the agent of an engine's run writes is masked as its parent's note is, wherever it
// runs, and the server is asked nothing.
func TestAnEnginesOwnRunGoesByTheSettingsOfItsParent(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	startIn(t, shop)
	claude := fakeClaude(t)
	r := newClaudeRelay(t, map[string]any{"memory": map[string]any{"engine": "claude"}})
	keep(t, appFor(r.configPath), blogSlug, patterns(blogSlug), time.Now())
	r.worked("s-1", blog, "")
	if got := runSessionConfig(t, r.configPath, "memory", "run", "--session", "s-1"); got.code != 0 {
		t.Fatalf("got %+v", got)
	}
	settings := envOf(t, claude, "CLUED_RUN_SETTINGS")
	if settings == "" || strings.Contains(settings, relayToken) {
		t.Fatalf("the run got the settings %q", settings)
	}
	t.Setenv(session.NoCaptureEnv, "1")
	asked := r.answers(shopSlug, repoAnswer(shopSlug, nil), 0)
	starts := repoRefreshes(t)
	t.Run("a command", func(t *testing.T) {
		t.Setenv("CLUED_RUN_SETTINGS", settings)
		before := strings.Count(r.notes(), "REDACTED")
		if got := r.remember(); got.code != 0 || strings.Contains(r.notes(), customer) || strings.Count(r.notes(), "REDACTED") <= before {
			t.Errorf("got %+v and %s, want it stored and masked", got, r.notes())
		}
	})
	t.Run("a tool", func(t *testing.T) {
		t.Setenv("CLUED_RUN_SETTINGS", settings)
		_, cs, ctx := startStdioCommand(t, "session", "--config", r.configPath, "mcp")
		if text, failed := callText(t, ctx, cs, "remember", nil, map[string]any{"text": "called " + customer}); failed || strings.Contains(text, customer) {
			t.Errorf("got %s, want it masked", text)
		}
	})
	t.Run("settings that cannot be read", func(t *testing.T) {
		for _, damaged := range []string{"", "{", "{}"} {
			t.Setenv("CLUED_RUN_SETTINGS", damaged)
			if got := r.remember(); got.code != 10 || !strings.Contains(got.stderr, "nothing was stored or sent") {
				t.Errorf("%q: got %+v, want a refusal", damaged, got)
			}
		}
	})
	if asked() != 0 || len(*starts) != 0 {
		t.Errorf("%d requests and the starts %q, want none", asked(), *starts)
	}
}

func TestNothingIsAskedInARunThatCapturesNothing(t *testing.T) {
	shop, plain := checkout(t, shopOrigin), checkout(t, "")
	t.Setenv(session.NoCaptureEnv, "1")
	for name, tc := range map[string]struct {
		dir  string
		copy bool
		code int
	}{"no copy": {shop, false, 10}, "a copy": {shop, true, 0}, "a checkout without a yes": {plain, false, 0}} {
		t.Run(name, func(t *testing.T) {
			startIn(t, tc.dir)
			r := newClaudeRelay(t, nil)
			if tc.copy {
				keep(t, appFor(r.configPath), shopSlug, maskingShop(), time.Now().Add(-time.Hour))
			}
			asked, starts := r.answers(shopSlug, maskingShop(), 0), repoRefreshes(t)
			got := r.remember()
			if got.code != tc.code || asked() != 0 || len(*starts) != 0 || tc.code != 0 && !strings.Contains(got.stderr, session.NoCaptureEnv) {
				t.Errorf("got %+v after %d requests and the starts %q", got, asked(), *starts)
			}
			if tc.copy && strings.Contains(r.notes(), customer) {
				t.Errorf("stored = %s, want it masked", r.notes())
			}
		})
	}
}

// The documents say of these that they contact nobody, ask the server nothing, send
// nothing or read what is on this machine.
func TestACommandThatContactsNobodyStartsNoRefresh(t *testing.T) {
	shop := checkout(t, shopOrigin)
	e := newReviewEnv(t)
	startIn(t, shop)
	r := newClaudeRelay(t, map[string]any{"codeSync": true, "otlpCertDir": filepath.Join(t.TempDir(), "certs")})
	e.writeConfig(t, string(mustRead(t, r.configPath)))
	asked, starts := r.answers(shopSlug, maskingShop(), 0), repoRefreshes(t)
	quiet := func(name string, got run) {
		t.Helper()
		if asked() != 0 || len(*starts) != 0 {
			t.Errorf("%s: %d requests and the starts %q, want none", name, asked(), *starts)
		}
		if strings.Contains(got.stderr, "unknown") {
			t.Errorf("%s = %+v", name, got)
		}
		*starts = nil
	}
	reviewer := []*fakeReviewer{{name: "codex"}}
	for name, args := range map[string][]string{
		"plan reviewers":        {"reviewers"},
		"plan review --dry-run": {"review", e.plan, "--dry-run", "--reviewer", "codex"},
		"plan review --results": {"review", e.plan, "--results", "sha256:" + strings.Repeat("0", 64)},
	} {
		quiet(name, e.run(t, "", reviewer, args...))
	}
	for name, args := range map[string][]string{
		"code-sync status": {"code-sync", "status"}, "code-sync --dry-run": {"code-sync", "--dry-run"}, "status": {"status"},
		"otlp-trust --check": {"otlp-trust", "--check"}, "otlp-trust --dry-run": {"otlp-trust", "--dry-run"},
	} {
		quiet(name, runSessionConfig(t, r.configPath, args...))
	}
	// The recorder works: a command that reads from the server starts one.
	if runSessionConfig(t, r.configPath, "find"); len(*starts) != 1 {
		t.Errorf("find: starts = %q, want one", *starts)
	}
}

// Calls of two folders at the same time through one server.
func TestToolCallsAtTheSameTimeGoByTheirOwnFolders(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	startIn(t, t.TempDir())
	r := newClaudeRelay(t, nil)
	keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
	r.answers(blogSlug, patterns(blogSlug), 0)
	r.event("PostToolUse", shop, "ls")
	_, cs, ctx := startStdioCommand(t, "session", "--config", r.configPath, "mcp")
	metas := map[string]map[string]any{shop: codexMeta(t, shop), blog: codexMeta(t, blog)}
	var calls sync.WaitGroup
	for n := range 8 {
		for dir, meta := range metas {
			calls.Go(func() {
				text, failed := callText(t, ctx, cs, "remember", maps.Clone(meta), map[string]any{"text": fmt.Sprintf("call %d in %s: %s", n, filepath.Base(filepath.Dir(dir))+filepath.Base(dir), customer)})
				if failed || strings.Contains(text, customer) != (dir == shop) {
					t.Errorf("remember in %s = %s", dir, text)
				}
			})
			calls.Go(func() {
				if text, failed := callText(t, ctx, cs, "find_sessions", maps.Clone(meta), map[string]any{}); failed || !strings.Contains(text, claudeSession) {
					t.Errorf("find_sessions in %s = %s", dir, text)
				}
			})
		}
	}
	// The copy of one changes meanwhile, to what it was.
	for range 4 {
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
	}
	calls.Wait()
	var notes []map[string]any
	if err := json.Unmarshal([]byte(r.notes()), &notes); err != nil || len(notes) != 16 {
		t.Errorf("%d notes, %v, want 16", len(notes), err)
	}
	if got := strings.Count(r.notes(), customer); got != 8 {
		t.Errorf("%d notes name the customer, want the 8 of the shop", got)
	}
}
