package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxcache"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// seedMemorySessions stores, for testAccount, a session of two prompts in
// /work/alpha at each of the times.
func seedMemorySessions(t *testing.T, starts ...time.Time) session.Store {
	t.Helper()
	return seedMemorySessionsIn(t, "/work/alpha", starts...)
}

// seedMemorySessionsIn is seedMemorySessions for the project at dir.
func seedMemorySessionsIn(t *testing.T, dir string, starts ...time.Time) session.Store {
	t.Helper()
	ctx := context.Background()
	st := memsession.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, start := range starts {
		sid := "m" + string(rune('a'+i))
		must(st.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: testAccount, ProjectPath: dir, LastSeen: start.Add(3 * time.Minute)}))
		for seq, a := range []session.Doc{
			{"kind": "user", "label": "user", "detail": "Fix the daemon in " + sid},
			{"kind": "edit", "label": "Edit", "detail": "daemon.go", "tool_name": "Edit", "tool_use_id": sid + "-e"},
			{"kind": "user", "label": "user", "detail": "Now the docs"},
			{"kind": "response", "label": "response", "detail": "Done in " + sid},
		} {
			at := start.Add(time.Duration(seq) * time.Minute)
			must(st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: sid, Seq: seq, AccountID: testAccount, Line: map[string]any{"type": "x", "timestamp": at.Format(time.RFC3339Nano)}}}))
			pending, err := st.Unenriched(ctx, "transcript_lines", "activity-kind", 0)
			must(err)
			for _, d := range pending {
				if d["session_id"] == sid && d["seq"] == seq {
					must(st.SetEnrichment(ctx, "transcript_lines", d["_id"], "activity-kind", a))
				}
			}
		}
	}
	return st
}

// memoryConfig writes a config file with the memory block and returns its
// path.
func memoryConfig(t *testing.T, memory string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"memory": `+memory+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"CLUED_MEMORY_ENGINE", "CLUED_MEMORY_BUDGET", "CLUED_SERVER_URL", "CLUED_SERVER_TOKEN", "CLUED_SERVER_KEY"} {
		t.Setenv(k, "")
	}
	return path
}

func TestMemoryRunThenStatus(t *testing.T) {
	now := time.Now().UTC()
	st := seedMemorySessions(t, now.Add(-50*time.Hour), now.Add(-2*time.Hour))
	sessionEnv(t, st)
	cfg := memoryConfig(t, `{"engine": "extract"}`)
	dir := t.TempDir()
	r := exec(t, dir, "session", "--config", cfg, "memory", "run", "--project", "/work/alpha")
	if r.code != 0 {
		t.Fatalf("run: %+v", r)
	}
	rep := result(t, r)
	if rep["notes"].(float64) != 2 || rep["days"].(float64) < 1 || rep["engine"] != "extract" || rep["engine_runs"].(float64) != 0 {
		t.Errorf("run = %v", rep)
	}
	r = exec(t, dir, "session", "--config", cfg, "memory", "status", "--project", "/work/alpha")
	if r.code != 0 {
		t.Fatalf("status: %+v", r)
	}
	status := result(t, r)
	records := status["records"].(map[string]any)
	if records["session-summary"].(float64) != 2 || records["memory-day"].(float64) < 1 || status["engine"] != "extract" || status["runs_today"].(float64) != 0 || status["cost_month_usd"].(float64) != 0 || status["max_runs_per_day"].(float64) != 20 {
		t.Errorf("status = %v", status)
	}
	// A second run writes nothing.
	r = exec(t, dir, "session", "--config", cfg, "memory", "run", "--project", "/work/alpha")
	if rep := result(t, r); rep["notes"].(float64)+rep["days"].(float64)+rep["recent"].(float64) != 0 {
		t.Errorf("second run = %v", rep)
	}
	// Engine off: nothing runs.
	off := memoryConfig(t, `{"engine": "off"}`)
	if r := exec(t, dir, "session", "--config", off, "memory", "run", "--quiet"); r.code != 0 || r.stdout != "" {
		t.Errorf("off: %+v", r)
	}
	if r := exec(t, dir, "session", "--config", cfg, "memory", "run", "--engine", "gpt"); r.code == 0 {
		t.Error("an unknown engine must fail")
	}
}

func TestMemoryRunClaudeEngineWithAFakeClaudeOnPath(t *testing.T) {
	now := time.Now().UTC()
	st := seedMemorySessions(t, now.Add(-2*time.Hour))
	sessionEnv(t, st)
	bin := t.TempDir()
	envFile := filepath.Join(t.TempDir(), "env")
	fake := "#!/bin/sh\ncat >/dev/null\necho \"CLUED_NO_CAPTURE=$CLUED_NO_CAPTURE model=$*\" >> \"" + envFile + "\"\nprintf '%s\\n' '{\"type\":\"result\",\"result\":\"## Outcome\\nThe daemon is fixed.\",\"total_cost_usd\":0.004}'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cfg := memoryConfig(t, `{"engine": "claude", "maxRunsPerDay": 1}`)
	r := exec(t, t.TempDir(), "session", "--config", cfg, "memory", "run", "--session", "ma")
	if r.code != 0 {
		t.Fatalf("run: %+v", r)
	}
	rep := result(t, r)
	if rep["engine"] != "claude" || rep["engine_runs"].(float64) != 1 || rep["notes"].(float64) != 1 || rep["cost_usd"].(float64) != 0.004 {
		t.Errorf("run = %v", rep)
	}
	seen, _ := os.ReadFile(envFile)
	if !strings.Contains(string(seen), "CLUED_NO_CAPTURE=1") || !strings.Contains(string(seen), "--model haiku") {
		t.Errorf("the fake claude saw %q", seen)
	}
	events, _ := st.MemoryEvents(context.Background(), session.MemoryQuery{AccountID: testAccount, Kinds: []string{"session-summary"}})
	if len(events) != 1 || events[0].Map("memory")["engine"] != "claude" || events[0].Map("memory")["text"] != "## Outcome\nThe daemon is fixed." {
		t.Errorf("note = %v", events)
	}
	r = exec(t, t.TempDir(), "session", "--config", cfg, "memory", "status", "--project", "/work/alpha")
	if status := result(t, r); status["runs_today"].(float64) != 1 || status["cost_month_usd"].(float64) != 0.004 {
		t.Errorf("status = %v", status)
	}
	// A checkpoint past the day's cap of 1 falls back to the free engine.
	r = exec(t, t.TempDir(), "session", "--config", cfg, "memory", "run", "--session", "ma", "--checkpoint")
	if r.code != 0 {
		t.Fatalf("checkpoint: %+v", r)
	}
	if lines := strings.Count(string(mustRead(t, envFile)), "\n"); lines != 1 {
		t.Errorf("the capped checkpoint called claude: %d calls", lines)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMemoryRememberEditForget(t *testing.T) {
	st := memsession.New()
	sessionEnv(t, st)
	cfg := memoryConfig(t, `{}`)
	dir := t.TempDir()
	for _, args := range [][]string{
		{"remember", "--project", "p", "--kind", "pinned", "Always", "run", "make", "check."},
		{"remember", "--project", "p", "The daemon listens on 8085."},
	} {
		if r := exec(t, dir, append([]string{"session", "--config", cfg, "memory"}, args...)...); r.code != 0 {
			t.Fatalf("%v: %+v", args, r)
		}
	}
	editor := filepath.Join(t.TempDir(), "editor.sh")
	if err := os.WriteFile(editor, []byte("#!/bin/sh\nsed -i.bak 's/8085/9090/' \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", editor)
	r := exec(t, dir, "session", "--config", cfg, "memory", "edit", "--project", "p")
	if r.code != 0 {
		t.Fatalf("edit: %+v", r)
	}
	if rep := result(t, r); len(rep["changed"].([]any)) != 1 || rep["unchanged"].(float64) != 1 {
		t.Errorf("edit = %v", rep)
	}
	r = exec(t, dir, "session", "--config", cfg, "memory", "show", "--project", "p", "--kind", "memory-note")
	if !strings.Contains(r.stdout, "9090") || !strings.Contains(r.stdout, `"edited": true`) {
		t.Errorf("show after edit: %s", r.stdout)
	}
	r = exec(t, dir, "session", "--config", cfg, "memory", "forget", "--project", "p", "--pattern", "9090")
	if rep := result(t, r); rep["dry_run"] != true || len(rep["records"].([]any)) != 1 {
		t.Errorf("forget dry run = %v", rep)
	}
	r = exec(t, dir, "session", "--config", cfg, "memory", "forget", "--project", "p", "--pattern", "9090", "--yes")
	if rep := result(t, r); rep["dry_run"] != false {
		t.Errorf("forget = %v", rep)
	}
	r = exec(t, dir, "session", "--config", cfg, "memory", "show", "--project", "p", "--bundle")
	if !strings.Contains(r.stdout, "Always run make check.") || strings.Contains(r.stdout, "9090") {
		t.Errorf("bundle = %s", r.stdout)
	}
}

func TestMemoryExportImportRoundTrip(t *testing.T) {
	now := time.Now().UTC()
	st := seedMemorySessions(t, now.Add(-50*time.Hour))
	sessionEnv(t, st)
	cfg := memoryConfig(t, `{}`)
	dir := t.TempDir()
	if r := exec(t, dir, "session", "--config", cfg, "memory", "run", "--all"); r.code != 0 {
		t.Fatalf("run: %+v", r)
	}
	exec(t, dir, "session", "--config", cfg, "memory", "remember", "--project", "/work/alpha", "--private", "PRIVATE-NOTE")
	out := filepath.Join(t.TempDir(), "memory.jsonl")
	r := exec(t, dir, "session", "--config", cfg, "memory", "export", "--all", "--out", out)
	if r.code != 0 {
		t.Fatalf("export: %+v", r)
	}
	data := mustRead(t, out)
	if strings.Contains(string(data), "PRIVATE-NOTE") {
		t.Error("a private note was exported")
	}
	if info, _ := os.Stat(out); info.Mode().Perm() != 0o600 {
		t.Errorf("export mode = %o", info.Mode().Perm())
	}
	exported := int(result(t, r)["records"].(float64))
	if exported < 2 {
		t.Fatalf("exported %d records", exported)
	}
	if r := exec(t, dir, "session", "--config", cfg, "memory", "export", "--all", "--out", out); r.code == 0 {
		t.Error("an existing export must not be replaced")
	}

	fresh := memsession.New()
	sessionEnv(t, fresh)
	r = exec(t, dir, "session", "--config", cfg, "memory", "import", out)
	if r.code != 0 || int(result(t, r)["imported"].(float64)) != exported {
		t.Fatalf("import: %+v", r)
	}
	if r := exec(t, dir, "session", "--config", cfg, "memory", "import", out); int(result(t, r)["imported"].(float64)) != 0 {
		t.Errorf("a second import stored again: %s", r.stdout)
	}
	events, _ := fresh.MemoryEvents(context.Background(), session.MemoryQuery{AccountID: testAccount, IncludePrivate: true})
	if len(events) != exported {
		t.Errorf("%d records after the imports, want %d", len(events), exported)
	}
}

// memoryReport is the MEMORY section onwards of the prime report of root,
// collected through the context cache of cfg's directory.
func memoryReport(t *testing.T, cfg, root string) string {
	t.Helper()
	r := exec(t, t.TempDir(), "context", "--config", cfg, "--root", root, "prime", "--no-docs", "--no-snapshot")
	_, section, ok := strings.Cut(r.stdout, "=== MEMORY ===\n")
	if r.code != 0 || !ok {
		t.Fatalf("prime: %+v", r)
	}
	section, _, _ = strings.Cut(section, "=== BUILD ===")
	return section
}

func TestMemoryRememberAndForgetMakeTheCachedBundleStale(t *testing.T) {
	st := memsession.New()
	sessionEnv(t, st)
	cfg := memoryConfig(t, `{"engine": "extract"}`)
	stamp := func() string { return ctxcache.StampSum(filepath.Dir(cfg), "memory") }
	root := t.TempDir()
	memoryCmd := func(args ...string) run {
		t.Helper()
		return exec(t, t.TempDir(), append([]string{"session", "--config", cfg, "memory"}, args...)...)
	}
	if got := memoryReport(t, cfg, root); strings.Contains(got, "release") {
		t.Fatalf("empty store: %s", got)
	}
	if r := memoryCmd("remember", "--cwd", root, "deploy with make release"); r.code != 0 {
		t.Fatalf("remember: %+v", r)
	}
	if got := memoryReport(t, cfg, root); !strings.Contains(got, "deploy with make release") {
		t.Fatalf("after remember: %s", got)
	}

	before := stamp()
	if r := memoryCmd("remember", "--cwd", root, "--kind", "identity", "x"); r.code == 0 {
		t.Fatalf("an unknown kind must fail: %+v", r)
	}
	if r := memoryCmd("forget", "--cwd", root, "--pattern", "release"); r.code != 0 {
		t.Fatalf("dry run: %+v", r)
	}
	if r := memoryCmd("forget", "--cwd", root, "--yes"); r.code == 0 {
		t.Fatalf("forget without ids or pattern must fail: %+v", r)
	}
	if stamp() != before {
		t.Error("a failed write or a dry run touched the stamp")
	}

	if r := memoryCmd("forget", "--cwd", root, "--pattern", "release", "--yes"); r.code != 0 {
		t.Fatalf("forget: %+v", r)
	}
	if got := memoryReport(t, cfg, root); strings.Contains(got, "release") {
		t.Errorf("after forget: %s", got)
	}
}

func TestMemoryRunMakesTheCachedBundleStale(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC()
	st := seedMemorySessionsIn(t, filepath.ToSlash(root), now.Add(-2*time.Hour))
	sessionEnv(t, st)
	cfg := memoryConfig(t, `{"engine": "extract"}`)
	stamp := func() string { return ctxcache.StampSum(filepath.Dir(cfg), "memory") }
	memoryRun := func(config string, args ...string) run {
		t.Helper()
		return exec(t, t.TempDir(), append([]string{"session", "--config", config, "memory", "run"}, args...)...)
	}

	off := memoryConfig(t, `{"engine": "off"}`)
	if r := memoryRun(off, "--project", root); r.code != 0 || ctxcache.StampSum(filepath.Dir(off), "memory") != "" {
		t.Errorf("engine off wrote nothing but touched the stamp: %+v", r)
	}
	if r := memoryRun(cfg, "--session", "nope"); r.code == 0 || stamp() != "" {
		t.Errorf("a failed run touched the stamp: %+v", r)
	}

	if got := memoryReport(t, cfg, root); strings.Contains(got, "Fix the daemon") {
		t.Fatalf("before the run: %s", got)
	}
	if r := memoryRun(cfg, "--project", root); r.code != 0 {
		t.Fatalf("run: %+v", r)
	}
	if got := memoryReport(t, cfg, root); !strings.Contains(got, "Fix the daemon") {
		t.Errorf("after the run: %s", got)
	}

	// Another project's cache file: a run's own replacements (the
	// checkpoint the session's note supersedes) leave it alone.
	other := t.TempDir()
	memoryReport(t, cfg, other)
	otherCache := ctxcache.PathFor(filepath.Dir(cfg), other)
	if _, ok := ctxcache.Load(otherCache).Entries["memory"]; !ok {
		t.Fatal("the other project's memory is not cached")
	}

	// The SessionEnd and PreCompact hooks run the session forms.
	for _, args := range [][]string{{"--session", "ma", "--checkpoint"}, {"--session", "ma"}} {
		before := stamp()
		time.Sleep(20 * time.Millisecond)
		if r := memoryRun(cfg, args...); r.code != 0 {
			t.Fatalf("run %v: %+v", args, r)
		}
		if stamp() == before {
			t.Errorf("run %v did not touch the stamp", args)
		}
	}
	if _, ok := ctxcache.Load(otherCache).Entries["memory"]; !ok {
		t.Error("a memory run dropped another project's cached memory")
	}
}

func TestMemoryWriteSucceedsWhenTheStampCannotBeWritten(t *testing.T) {
	st := memsession.New()
	sessionEnv(t, st)
	cfg := memoryConfig(t, `{"engine": "extract"}`)
	if err := os.WriteFile(filepath.Join(filepath.Dir(cfg), "context"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := exec(t, t.TempDir(), "session", "--config", cfg, "memory", "remember", "--cwd", t.TempDir(), "a note")
	if r.code != 0 || result(t, r)["text"] != "a note" {
		t.Errorf("remember: %+v", r)
	}
	events, err := st.MemoryEvents(context.Background(), session.MemoryQuery{AccountID: testAccount, Kinds: []string{"memory-note"}})
	if err != nil || len(events) != 1 || events[0].Map("memory")["text"] != "a note" {
		t.Errorf("stored: %v, %v", events, err)
	}
}

func TestMemoryEditAndImportMakeTheCachedBundleStale(t *testing.T) {
	sessionEnv(t, memsession.New())
	cfg := memoryConfig(t, `{"engine": "extract"}`)
	stamp := func() string { return ctxcache.StampSum(filepath.Dir(cfg), "memory") }
	root := t.TempDir()
	memoryCmd := func(args ...string) run {
		t.Helper()
		return exec(t, t.TempDir(), append([]string{"session", "--config", cfg, "memory"}, args...)...)
	}
	if r := memoryCmd("remember", "--cwd", root, "deploy with make release"); r.code != 0 {
		t.Fatalf("remember: %+v", r)
	}
	if got := memoryReport(t, cfg, root); !strings.Contains(got, "make release") {
		t.Fatalf("after remember: %s", got)
	}

	before := stamp()
	t.Setenv("VISUAL", "true")
	if r := memoryCmd("edit", "--cwd", root); r.code != 0 {
		t.Fatalf("edit without a change: %+v", r)
	}
	if stamp() != before {
		t.Error("an edit that changed nothing touched the stamp")
	}
	t.Setenv("VISUAL", "sed -i s/release/publish/")
	if r := memoryCmd("edit", "--cwd", root); r.code != 0 {
		t.Fatalf("edit: %+v", r)
	}
	if got := memoryReport(t, cfg, root); !strings.Contains(got, "make publish") || strings.Contains(got, "make release") {
		t.Errorf("after edit: %s", got)
	}

	line := func(text string) string {
		return `{"hook_event_name":"MemorySaved","created_at":"` + time.Now().UTC().Format(time.RFC3339) +
			`","memory":{"id":"memory-note/` + text + `","kind":"memory-note","project":"` + filepath.ToSlash(root) +
			`","text":"` + text + `","hash":"h-` + text + `"}}` + "\n"
	}
	file := filepath.Join(t.TempDir(), "memory.jsonl")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before = stamp()
	write("not json\n")
	if r := memoryCmd("import", file); r.code == 0 || stamp() != before {
		t.Errorf("an import that stored nothing: %+v, touched %v", r, stamp() != before)
	}
	// The first record is stored before the second line fails.
	write(line("imported") + "not json\n")
	if r := memoryCmd("import", file); r.code == 0 {
		t.Fatalf("a broken import must fail: %+v", r)
	}
	if got := memoryReport(t, cfg, root); !strings.Contains(got, "imported") {
		t.Errorf("after a partial import: %s", got)
	}
}

// failingKind refuses to store memory records of one kind.
type failingKind struct {
	session.Store
	kind string
}

func (f failingKind) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	if kind, _ := ev.Map("memory").String("kind"); kind == f.kind {
		return errors.New("disk full")
	}
	return f.Store.InsertHookEvent(ctx, ev)
}

func TestMemoryRunThatFailsPartWayMakesTheCachedBundleStale(t *testing.T) {
	root := t.TempDir()
	st := seedMemorySessionsIn(t, filepath.ToSlash(root), time.Now().UTC().Add(-50*time.Hour))
	sessionEnv(t, failingKind{st, "memory-day"})
	cfg := memoryConfig(t, `{"engine": "extract"}`)
	if got := memoryReport(t, cfg, root); strings.Contains(got, "Fix the daemon") {
		t.Fatalf("before the run: %s", got)
	}
	r := exec(t, t.TempDir(), "session", "--config", cfg, "memory", "run", "--project", root)
	if r.code == 0 {
		t.Fatalf("the run must fail: %+v", r)
	}
	if got := memoryReport(t, cfg, root); !strings.Contains(got, "Fix the daemon") {
		t.Errorf("after the failed run: %s", got)
	}
}

func TestSessionForgetMakesTheCachedBundleStale(t *testing.T) {
	// The seeded session has to be today's (a past day's session goes into
	// the memory-recent roll-up, which session forget does not rewrite) and
	// idle for the memory run, so the test needs two hours since UTC midnight.
	now := time.Now().UTC()
	start := now.Add(-2 * time.Hour)
	if start.YearDay() != now.YearDay() {
		t.Skip("within two hours of UTC midnight the seeded session falls on the previous day")
	}
	root := t.TempDir()
	st := seedMemorySessionsIn(t, filepath.ToSlash(root), start)
	sessionEnv(t, st)
	cfg := memoryConfig(t, `{"engine": "extract"}`)
	stamp := func() string { return ctxcache.StampSum(filepath.Dir(cfg), "memory") }
	if r := exec(t, t.TempDir(), "session", "--config", cfg, "memory", "run", "--project", root); r.code != 0 {
		t.Fatalf("run: %+v", r)
	}
	if got := memoryReport(t, cfg, root); !strings.Contains(got, "Fix the daemon") {
		t.Fatalf("after the run: %s", got)
	}
	before := stamp()
	if r := exec(t, t.TempDir(), "session", "--config", cfg, "forget", "--session", "nope"); r.code != 0 || stamp() != before {
		t.Errorf("forgetting nothing: %+v, touched %v", r, stamp() != before)
	}
	if r := exec(t, t.TempDir(), "session", "--config", cfg, "forget", "--session", "ma"); r.code != 0 {
		t.Fatalf("forget: %+v", r)
	}
	if got := memoryReport(t, cfg, root); strings.Contains(got, "Fix the daemon") {
		t.Errorf("after session forget: %s", got)
	}
}

func TestSessionImportMakesTheCachedBundleStale(t *testing.T) {
	sessionEnv(t, memsession.New())
	cfg := memoryConfig(t, `{"engine": "extract"}`)
	root := t.TempDir()
	if got := memoryReport(t, cfg, root); strings.Contains(got, "brought in") {
		t.Fatalf("empty store: %s", got)
	}
	bundle := export.Bundle{
		Format:  export.Format,
		Session: session.Doc{"session_id": "imp1", "project_path": filepath.ToSlash(root), "cwd": root},
		HookEvents: []session.Doc{{
			"hook_event_name": "MemorySaved", "created_at": time.Now().UTC().Format(time.RFC3339),
			"memory": map[string]any{"id": "memory-note/x", "kind": "memory-note", "project": filepath.ToSlash(root), "text": "brought in", "hash": "h-x"},
		}},
	}
	file := filepath.Join(t.TempDir(), "export.zip")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("imp1/session.json")
	if err := json.NewEncoder(w).Encode(bundle); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(zw.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	if r := exec(t, t.TempDir(), "session", "--config", cfg, "import", file); r.code != 0 {
		t.Fatalf("import: %+v", r)
	}
	if got := memoryReport(t, cfg, root); !strings.Contains(got, "brought in") {
		t.Errorf("after the import: %s", got)
	}
}

// TestSessionImportMarksTheMemoryStaleOnce pins one stamp write per import,
// not one per imported event, also when the import fails part way: the
// stamp cannot be written here, so each attempt logs one line.
func TestSessionImportMarksTheMemoryStaleOnce(t *testing.T) {
	st := memsession.New()
	sessionEnv(t, st)
	cfg := memoryConfig(t, `{"engine": "extract"}`)
	if err := os.WriteFile(filepath.Join(filepath.Dir(cfg), "context"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	root := t.TempDir()
	bundle := export.Bundle{
		Format:  export.Format,
		Session: session.Doc{"session_id": "imp1", "project_path": filepath.ToSlash(root), "cwd": root},
	}
	for _, id := range []string{"x", "y", "z"} {
		bundle.HookEvents = append(bundle.HookEvents, session.Doc{
			"hook_event_name": "MemorySaved", "created_at": time.Now().UTC().Format(time.RFC3339),
			"memory": map[string]any{"id": "memory-note/" + id, "kind": "memory-note", "project": filepath.ToSlash(root), "text": "note " + id, "hash": "h-" + id},
		})
	}
	file := filepath.Join(t.TempDir(), "export.zip")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("a/session.json")
	if err := json.NewEncoder(w).Encode(bundle); err != nil {
		t.Fatal(err)
	}
	w, _ = zw.Create("b/session.json") // the second session fails
	if _, err := w.Write([]byte("{not json")); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(zw.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	if r := exec(t, t.TempDir(), "session", "--config", cfg, "import", file); r.code == 0 {
		t.Fatalf("an import with a broken session succeeded: %+v", r)
	}
	events, err := st.MemoryEvents(context.Background(), session.MemoryQuery{AccountID: testAccount, Kinds: []string{"memory-note"}})
	if err != nil || len(events) != 3 {
		t.Fatalf("stored %d notes, %v", len(events), err)
	}
	if n := strings.Count(logged.String(), "clued: context cache:"); n != 1 {
		t.Errorf("%d stamp writes for one import:\n%s", n, logged.String())
	}
}

// TestForgetDropsTheTextFromTheContextCache pins that forgotten memory and
// sessions leave no text in the context cache files, and that a cache that
// cannot be rewritten does not fail the delete.
func TestForgetDropsTheTextFromTheContextCache(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st := memsession.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.UpsertSession(ctx, session.Session{SessionID: "f1", AccountID: testAccount, ProjectPath: filepath.ToSlash(root), Cwd: root, LastSeen: time.Now()}))
	must(st.InsertHookEvent(ctx, session.Doc{
		"session_id": "f1", "account_id": testAccount, "tool_name": "Bash", "cwd": root,
		"tool_input": map[string]any{"command": "deploy --token sekrit"}, "agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.pre", "tool": map[string]any{"name": "Bash", "kind": "shell", "command": "deploy --token sekrit"}}, "created_at": time.Now(),
	}))
	sessionEnv(t, st)
	cfg := memoryConfig(t, `{"engine": "extract"}`)
	cache := ctxcache.PathFor(filepath.Dir(cfg), root)
	sessionCmd := func(args ...string) run {
		t.Helper()
		return exec(t, t.TempDir(), append([]string{"session", "--config", cfg}, args...)...)
	}
	cached := func() (memory, sess string) {
		f := ctxcache.Load(cache)
		return string(f.Entries["memory"].Data), string(f.Entries["session"].Data)
	}
	if r := sessionCmd("memory", "remember", "--cwd", root, "the vault code is 1234"); r.code != 0 {
		t.Fatalf("remember: %+v", r)
	}

	memoryReport(t, cfg, root)
	if m, s := cached(); !strings.Contains(m, "vault code") || !strings.Contains(s, "sekrit") {
		t.Fatalf("not cached: memory %q, session %q", m, s)
	}
	if r := sessionCmd("memory", "forget", "--cwd", root, "--pattern", "vault", "--yes"); r.code != 0 {
		t.Fatalf("memory forget: %+v", r)
	}
	if m, s := cached(); m != "" || s != "" {
		t.Errorf("after memory forget: memory %q, session %q", m, s)
	}

	memoryReport(t, cfg, root)
	if _, s := cached(); !strings.Contains(s, "sekrit") {
		t.Fatalf("session not cached again: %q", s)
	}
	// A live writer holds the file: the forget still succeeds.
	if err := os.WriteFile(cache+".lock", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := sessionCmd("forget", "--session", "f1"); r.code != 0 {
		t.Fatalf("forget with the cache locked: %+v", r)
	}
	if err := os.Remove(cache + ".lock"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetSession(ctx, testAccount, "f1"); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("the session was not forgotten: %v", err)
	}
	// The stamp was still touched, so the entry left behind is not served.
	if got := memoryReport(t, cfg, root); strings.Contains(got, "vault") {
		t.Errorf("forgotten memory served: %s", got)
	}

	must(st.UpsertSession(ctx, session.Session{SessionID: "f2", AccountID: testAccount, ProjectPath: filepath.ToSlash(root), Cwd: root, LastSeen: time.Now()}))
	must(st.InsertHookEvent(ctx, session.Doc{
		"session_id": "f2", "account_id": testAccount, "tool_name": "Bash", "cwd": root,
		"tool_input": map[string]any{"command": "deploy --token other"}, "agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.pre", "tool": map[string]any{"name": "Bash", "kind": "shell", "command": "deploy --token other"}}, "created_at": time.Now(),
	}))
	must(os.Remove(cache)) // f2 was stored behind clued's back
	memoryReport(t, cfg, root)
	if _, s := cached(); !strings.Contains(s, "other") {
		t.Fatalf("session f2 not cached: %q", s)
	}
	if r := sessionCmd("forget", "--session", "f2"); r.code != 0 {
		t.Fatalf("forget: %+v", r)
	}
	if m, s := cached(); m != "" || s != "" {
		t.Errorf("after session forget: memory %q, session %q", m, s)
	}
}
