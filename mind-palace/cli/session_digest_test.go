package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxcache"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

var digestDay = time.Date(2026, 10, 13, 9, 0, 0, 0, time.UTC)

// seedDigestSessions stores one session on 13 October 2026 with a labelled
// timeline: a prompt, a command run twice, a task with its result.
func seedDigestSessions(t *testing.T) session.Store {
	t.Helper()
	ctx := context.Background()
	st := memsession.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.UpsertSession(ctx, session.Session{SessionID: "d1", AccountID: testAccount, ProjectPath: "/work/alpha", LastSeen: digestDay.Add(time.Hour)}))
	for seq, a := range []session.Doc{
		{"kind": "user", "label": "user", "detail": "Fix the daemon restart"},
		{"kind": "bash", "label": "Bash", "detail": "go test ./...", "tool_name": "Bash", "tool_use_id": "t1"},
		{"kind": "bash", "label": "Bash", "detail": "go test ./...", "tool_name": "Bash", "tool_use_id": "t2"},
		{"kind": "task", "label": "Task", "detail": "Review the diff", "tool_name": "Task", "tool_use_id": "t3"},
		{"kind": "result", "label": "result", "detail": "Looks fine.", "tool_use_id": "t3"},
		{"kind": "read", "label": "Read", "detail": "daemon.go", "tool_name": "Read", "tool_use_id": "t4"},
	} {
		at := digestDay.Add(time.Duration(seq) * time.Minute)
		must(st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "d1", Seq: seq, AccountID: testAccount, Line: map[string]any{"type": "x", "timestamp": at.Format(time.RFC3339Nano)}}}))
		pending, err := st.Unenriched(ctx, "transcript_lines", "activity-kind", 0)
		must(err)
		for _, d := range pending {
			if d["session_id"] == "d1" && d["seq"] == seq {
				must(st.SetEnrichment(ctx, "transcript_lines", d["_id"], "activity-kind", a))
			}
		}
	}
	return st
}

func TestSessionReportRendersTheDay(t *testing.T) {
	st := seedDigestSessions(t)
	sessionEnv(t, st)
	r := exec(t, t.TempDir(), "session", "report", "--day", "2026-10-13")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("report: %+v", r)
	}
	for _, want := range []string{"# Activity report 2026-10-13", "## Session d1", "project: /work/alpha", "[09:00] 👤 user: Fix the daemon restart", "[09:02] $ Bash: go test ./... ×2", "[09:03] 🧵 Task: Review the diff\n    ↳ returned: Looks fine."} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("report lacks %q:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "daemon.go") {
		t.Error("reads are not shown by default")
	}
	r = exec(t, t.TempDir(), "session", "report", "--day", "2026-10-13", "--include", "read,user", "--format", "json")
	if r.code != 0 {
		t.Fatalf("json report: %+v", r)
	}
	res := result(t, r)
	sessions := res["sessions"].([]any)
	if res["period"] != "2026-10-13" || len(sessions) != 1 || res["tokens"].(float64) <= 0 {
		t.Errorf("json report = %v", res)
	}
	rows := sessions[0].(map[string]any)["rows"].([]any)
	if len(rows) != 2 || rows[0].(map[string]any)["kind"] != "user" || rows[1].(map[string]any)["kind"] != "read" {
		t.Errorf("rows = %v", rows)
	}
	if r := exec(t, t.TempDir(), "session", "report", "--day", "13/10/2026"); r.code == 0 {
		t.Error("a bad day must fail")
	}
	if r := exec(t, t.TempDir(), "session", "report", "--day", "2026-10-13", "--from", "2026-10-01"); r.code == 0 {
		t.Error("day and range together must fail")
	}
}

func TestSessionDigestRunsTheEngineOnceAndShowsTheCache(t *testing.T) {
	st := seedDigestSessions(t)
	sessionEnv(t, st)
	// A stubbed claude on PATH answers with a fixed retro and counts its runs.
	bin := t.TempDir()
	counter := filepath.Join(bin, "runs")
	script := "#!/bin/sh\ncat >/dev/null\necho run >> \"" + counter + "\"\nprintf '%s\\n' '{\"type\":\"result\",\"result\":\"## Context\\nA fine day.\",\"total_cost_usd\":0.02}'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	// --engine none prints the report and the prompt and stores nothing.
	r := exec(t, t.TempDir(), "session", "digest", "--day", "2026-10-13", "--engine", "none")
	if r.code != 0 || !strings.Contains(r.stdout, "# Activity report 2026-10-13") || !strings.Contains(r.stdout, "## Open Questions / Next Steps") || !strings.Contains(r.stdout, "Day: 2026-10-13") {
		t.Fatalf("engine none: %+v", r)
	}
	if r := exec(t, t.TempDir(), "session", "digest", "--day", "2026-10-13", "--show"); r.code == 0 {
		t.Error("nothing stored yet: --show must fail")
	}

	r = exec(t, t.TempDir(), "session", "digest", "--day", "2026-10-13", "--model", "claude-x")
	if r.code != 0 {
		t.Fatalf("digest: %+v", r)
	}
	d := result(t, r)
	if d["scope"] != "day" || d["from"] != "2026-10-13" || d["text"] != "## Context\nA fine day." || d["engine"] != "claude" || d["model"] != "claude-x" || d["cost_usd"] != 0.02 || d["cached"] != false {
		t.Errorf("digest = %v", d)
	}
	// Stored once: the second run answers from the store; --show reads it.
	r = exec(t, t.TempDir(), "session", "digest", "--day", "2026-10-13")
	if r.code != 0 || result(t, r)["cached"] != true {
		t.Errorf("second run: %+v", r)
	}
	r = exec(t, t.TempDir(), "session", "digest", "--day", "2026-10-13", "--show")
	if r.code != 0 || result(t, r)["text"] != "## Context\nA fine day." {
		t.Errorf("--show: %+v", r)
	}
	runs, _ := os.ReadFile(counter)
	if strings.Count(string(runs), "run") != 1 {
		t.Errorf("claude ran %d times, want 1", strings.Count(string(runs), "run"))
	}
	// A range digest wraps the stored daily; its empty days are skipped.
	r = exec(t, t.TempDir(), "session", "digest", "--from", "2026-10-12", "--to", "2026-10-13", "--engine", "none")
	if r.code != 0 || !strings.Contains(r.stdout, `<day date="2026-10-13">`) || strings.Contains(r.stdout, `<day date="2026-10-12">`) || !strings.Contains(r.stdout, "## Range Overview") {
		t.Errorf("range prompt: %+v", r)
	}
	r = exec(t, t.TempDir(), "session", "digest", "--from", "2026-10-12", "--to", "2026-10-13")
	if r.code != 0 || result(t, r)["scope"] != "range" {
		t.Errorf("range digest: %+v", r)
	}
	// An empty day is not found.
	if r := exec(t, t.TempDir(), "session", "digest", "--day", "2026-10-20"); r.code != 4 {
		t.Errorf("empty day: %+v", r)
	}
	// The digests are memory records of kind digest.
	r = exec(t, t.TempDir(), "session", "search-memory", "--kind", "digest")
	if r.code != 0 || !strings.Contains(r.stdout, `"kind": "digest"`) {
		t.Errorf("search-memory: %+v", r)
	}
}

// TestSessionDigestMasksWithTheConfiguredPatterns: the digest takes the
// config's redactPatterns, as the notes do, with capture masking off.
func TestSessionDigestMasksWithTheConfiguredPatterns(t *testing.T) {
	st := seedDigestSessions(t)
	key := "sk-" + "TESTFAKE" + strings.Repeat("0a", 10) // made up
	if err := st.SetSessionMeta(context.Background(), testAccount, "d1", session.Doc{"title": "Use " + key + " in project-heron"}); err != nil {
		t.Fatal(err)
	}
	sessionEnv(t, st)
	t.Setenv("CLUED_REDACT_AT_CAPTURE", "")
	cfg := memoryConfig(t, `{}, "redactAtCapture": false, "redactPatterns": ["project-heron"]`)
	bin := t.TempDir()
	prompt := filepath.Join(bin, "prompt")
	script := "#!/bin/sh\ncat > \"" + prompt + "\"\nprintf '%s\\n' '{\"type\":\"result\",\"result\":\"Used " + key + " in project-heron.\",\"total_cost_usd\":0}'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	r := exec(t, t.TempDir(), "session", "--config", cfg, "digest", "--day", "2026-10-13")
	if r.code != 0 {
		t.Fatalf("digest: %+v", r)
	}
	if seen := string(mustRead(t, prompt)); !strings.Contains(seen, "title: Use [REDACTED:api-key] in [REDACTED:pattern-1]") {
		t.Errorf("the prompt: %s", seen)
	}
	r = exec(t, t.TempDir(), "session", "--config", cfg, "digest", "--day", "2026-10-13", "--show")
	if r.code != 0 || result(t, r)["text"] != "Used [REDACTED:api-key] in [REDACTED:pattern-1]." {
		t.Errorf("the stored digest: %+v", r)
	}
}

func TestForcedDigestWithoutContentNamesTheDayItKeeps(t *testing.T) {
	sessionEnv(t, seedDigestSessions(t))
	bin := t.TempDir()
	script := "#!/bin/sh\ncat >/dev/null\nprintf '%s\\n' '{\"type\":\"result\",\"result\":\"The telling.\",\"total_cost_usd\":0}'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if r := exec(t, t.TempDir(), "session", "digest", "--day", "2026-10-13"); r.code != 0 || result(t, r)["skipped"] != nil {
		t.Fatalf("digest: %+v", r)
	}
	t.Setenv("CLUED_CAPTURE_CONTENT", "false")
	r := exec(t, t.TempDir(), "session", "digest", "--day", "2026-10-13", "--force")
	if r.code != 0 {
		t.Fatalf("forced digest: %+v", r)
	}
	if d := result(t, r); d["text"] != "The telling." || d["cached"] != true || !strings.Contains(fmt.Sprint(d["skipped"]), "digest/2026-10-13 has text and stays") {
		t.Errorf("forced digest without content = %v, want the stored one and its name", d)
	}
}

func TestForcedDigestReplacesAndMemoryForgetRemovesOne(t *testing.T) {
	st := seedDigestSessions(t)
	sessionEnv(t, st)
	cfg := memoryConfig(t, `{"engine": "extract"}`)
	root := t.TempDir()
	memoryReport(t, cfg, root)
	cached := func() bool {
		_, ok := ctxcache.Load(ctxcache.PathFor(filepath.Dir(cfg), root)).Entries["memory"]
		return ok
	}
	bin := t.TempDir()
	answer := func(text string) {
		t.Helper()
		script := "#!/bin/sh\ncat >/dev/null\nprintf '%s\\n' '{\"type\":\"result\",\"result\":\"" + text + "\",\"total_cost_usd\":0}'\n"
		if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	digests := func() []session.Doc {
		t.Helper()
		events, err := st.MemoryEvents(context.Background(), session.MemoryQuery{AccountID: testAccount, Kinds: []string{"digest"}})
		if err != nil {
			t.Fatal(err)
		}
		return events
	}
	answer("The first telling.")
	if r := exec(t, t.TempDir(), "session", "digest", "--day", "2026-10-13"); r.code != 0 {
		t.Fatalf("digest: %+v", r)
	}
	answer("The second telling.")
	if !cached() {
		t.Fatal("prime cached no memory")
	}
	if r := exec(t, t.TempDir(), "session", "--config", cfg, "digest", "--day", "2026-10-13", "--force"); r.code != 0 {
		t.Fatalf("forced digest: %+v", r)
	}
	if cached() {
		t.Error("the cached memory can still hold the replaced digest")
	}
	if left := digests(); len(left) != 1 || left[0].Map("memory")["text"] != "The second telling." {
		t.Errorf("after --force: %v", left)
	}
	for _, by := range [][]string{{"--id", "digest/2026-10-13"}, {"--pattern", "second TELLING"}} {
		args := append([]string{"session", "memory", "forget", "--project", "p"}, by...)
		r := exec(t, t.TempDir(), args...)
		if r.code != 0 {
			t.Fatalf("%v: %+v", by, r)
		}
		records := result(t, r)["records"].([]any)
		if len(records) != 1 || len(digests()) != 1 {
			t.Fatalf("%v: dry run = %v, %d stored", by, records, len(digests()))
		}
		if rec := records[0].(map[string]any); rec["id"] != "digest/2026-10-13" || rec["kind"] != "digest" || rec["day"] != "2026-10-13" || rec["text"] != "The second telling." {
			t.Errorf("%v: dry run record = %v", by, rec)
		}
	}
	if r := exec(t, t.TempDir(), "session", "memory", "forget", "--project", "p", "--id", "digest/2026-10-13", "--yes"); r.code != 0 || len(digests()) != 0 {
		t.Errorf("forget: %+v, left %v", r, digests())
	}
	if r := exec(t, t.TempDir(), "session", "digest", "--day", "2026-10-13", "--show"); r.code != 4 {
		t.Errorf("--show after the forget: %+v", r)
	}
}
