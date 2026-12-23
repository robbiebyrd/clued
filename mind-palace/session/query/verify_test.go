package query_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

func TestCheckCommand(t *testing.T) {
	long := "go test " + strings.Repeat("./some/rather/long/package/path ", 10)
	cases := []struct {
		cmd, label string
		masked, ok bool
	}{
		{"go test -race ./...", "go test -race ./...", false, true},
		{"cd mind-palace && go vet ./... && go test ./...", "go vet ./... && go test ./...", false, true},
		{"go test ./... | tail -5", "go test ./...", true, true},
		{"go test ./... 2>&1 | tail -5", "go test ./... 2>&1", true, true},
		{"npm test || true", "npm test", true, true},
		{"npm test; true", "npm test", true, true},
		{"npm test || :", "npm test", true, true},
		{"npm test && true", "npm test", false, true},
		{"mise x go@1.26.10 -- go build ./...", "go build ./...", false, true},
		{"mise exec -- go vet ./...", "go vet ./...", false, true},
		{"CGO_ENABLED=0 go build .", "go build .", false, true},
		{"env GOFLAGS=-mod=mod time go vet ./...", "go vet ./...", false, true},
		{"nice -n 10 go test ./...", "go test ./...", false, true},
		{"npm run typecheck", "npm run typecheck", false, true},
		{"npm run -s lint", "npm run -s lint", false, true},
		{"pnpm --filter web run build", "pnpm --filter web run build", false, true},
		{"npm run dev", "", false, false},
		{"npm install", "", false, false},
		{"bun test", "bun test", false, true},
		{"npx -y tsc --noEmit", "npx -y tsc --noEmit", false, true},
		{"npx prettier --check .", "", false, false},
		{"vitest run", "vitest run", false, true},
		{"./node_modules/.bin/eslint src", "./node_modules/.bin/eslint src", false, true},
		{"git status", "", false, false},
		{`git commit -m "go test"`, "", false, false},
		{"make", "make", false, true},
		{"make -C mind-palace test", "make -C mind-palace test", false, true},
		{"make deploy", "", false, false},
		{"echo 'go test'", "", false, false},
		{`echo "a && go test ./..."`, "", false, false},
		{"./gradlew check", "./gradlew check", false, true},
		{"gradle :app:test", "gradle :app:test", false, true},
		{"mvn -q clean verify", "mvn -q clean verify", false, true},
		{"mvn dependency:tree", "", false, false},
		{"python -m pytest -q", "python -m pytest -q", false, true},
		{"python3 -m http.server", "", false, false},
		{"pytest tests/", "pytest tests/", false, true},
		{"tox -e py312", "tox -e py312", false, true},
		{"ruff check .", "ruff check .", false, true},
		{"ruff format .", "", false, false},
		{"mypy src", "mypy src", false, true},
		{"cargo +nightly clippy", "cargo +nightly clippy", false, true},
		{"cargo run", "", false, false},
		{"rspec spec/a_spec.rb", "rspec spec/a_spec.rb", false, true},
		{"bundle exec rake", "bundle exec rake", false, true},
		{"bundle install", "", false, false},
		{"gofmt -l .", "gofmt -l .", false, true},
		{"gofmt -w .", "", false, false},
		{"golangci-lint run ./...", "golangci-lint run ./...", false, true},
		{"go run ./cmd/x", "", false, false},
		{"go test ./...   # all of them", "go test ./...", false, true},
		{"go   vet\t./...", "go vet ./...", false, true},
		{"cd mind-palace\ngo test ./...", "go test ./...", false, true},
		// The activity timeline stores a command collapsed to one line, so a
		// newline after a cd reads as more words for cd.
		{"cd mind-palace go test ./...", "go test ./...", false, true},
		{`go test -run 'A|B' ./...`, "go test -run 'A|B' ./...", false, true},
		{`go test -run A\|B ./...`, `go test -run A\|B ./...`, false, true},
		{"", "", false, false},
	}
	for _, c := range cases {
		label, masked, ok := query.CheckCommand(c.cmd)
		if label != c.label || masked != c.masked || ok != c.ok {
			t.Errorf("CheckCommand(%q) = (%q, %v, %v), want (%q, %v, %v)", c.cmd, label, masked, ok, c.label, c.masked, c.ok)
		}
	}
	label, _, ok := query.CheckCommand(long)
	if !ok || utf8.RuneCountInString(label) > 120 || !strings.HasPrefix(label, "go test ./some") {
		t.Errorf("long command label = %q (%d runes, ok %v), want at most 120 runes", label, utf8.RuneCountInString(label), ok)
	}
}

// verifyLine is one transcript line to seed: its activity-kind enrichment
// and, for a tool result, its tool-result-detail.
type verifyLine struct {
	session  string
	at       time.Time
	cwd      string
	activity session.Doc
	result   session.Doc
	// agent and agentCwd are those of a line of another agent than Claude Code.
	agent    string
	agentCwd string
}

// codexIn makes l a line of Codex, whose record names the folder dir.
func codexIn(l verifyLine, dir string) verifyLine {
	l.agent, l.agentCwd = session.AgentCodex, dir
	return l
}

// withResult makes a call hold its own result.
func withResult(l verifyLine, isError bool, detail session.Doc) verifyLine {
	l.activity["is_error"], l.result = isError, detail
	return l
}

// inDir sets the line's own cwd, the shell's directory when Claude Code
// wrote it.
func inDir(l verifyLine, dir string) verifyLine {
	l.cwd = dir
	return l
}

func bashCall(id, at string, toolUseID, command string) verifyLine {
	return verifyLine{session: id, at: mustTime(at), activity: session.Doc{"kind": "bash", "label": "Bash", "detail": command, "tool_name": "Bash", "tool_use_id": toolUseID}}
}

func editCall(id, at string, toolUseID, file string) verifyLine {
	return verifyLine{session: id, at: mustTime(at), activity: session.Doc{"kind": "edit", "label": "Edit", "detail": file, "tool_name": "Edit", "tool_use_id": toolUseID}}
}

func toolResult(id, at string, toolUseID string, isError bool, detail session.Doc) verifyLine {
	return verifyLine{session: id, at: mustTime(at), activity: session.Doc{"kind": "result", "label": "result", "detail": "out", "tool_use_id": toolUseID, "is_error": isError}, result: detail}
}

func mustTime(s string) time.Time {
	at, err := time.Parse(time.RFC3339, "2026-12-18T"+s+":00Z")
	if err != nil {
		panic(err)
	}
	return at
}

// seedVerify stores the lines in order, each with its enrichments.
func seedVerify(t *testing.T, st session.Store, acc string, lines []verifyLine) {
	t.Helper()
	seqs := map[string]int{}
	for _, l := range lines {
		seq := seqs[l.session]
		seqs[l.session]++
		raw := map[string]any{"type": "assistant", "timestamp": l.at.Format(time.RFC3339Nano)}
		if l.cwd != "" {
			raw["cwd"] = l.cwd
		}
		line := session.TranscriptLine{SessionID: l.session, Seq: seq, AccountID: acc, Line: raw, Agent: l.agent}
		if l.agentCwd != "" {
			line.AgentLine = &record.Record{Agent: l.agent, Cwd: l.agentCwd}
		}
		must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{line}))
		enrich := func(name string, value session.Doc) {
			pending, err := st.Unenriched(ctx, "transcript_lines", name, 0)
			must(t, err)
			for _, d := range pending {
				if d["session_id"] == l.session && seqOf(d["seq"]) == seq {
					must(t, st.SetEnrichment(ctx, "transcript_lines", d["_id"], name, value))
				}
			}
		}
		enrich("activity-kind", l.activity)
		if l.result != nil {
			enrich("tool-result-detail", l.result)
		}
	}
}

// seedSessionIn stores a session whose cwd is dir and whose project path is
// project.
func seedSessionIn(t *testing.T, st session.Store, acc, id, project, dir string) {
	t.Helper()
	must(t, st.UpsertSession(ctx, session.Session{SessionID: id, AccountID: acc, ProjectPath: project, Cwd: dir, LastSeen: time.Now()}))
}

// verifyStore seeds the scenario of the Verification tests: two sessions in
// /r, one in a worktree of it and one of another account.
func verifyStore(t *testing.T) session.Store {
	t.Helper()
	st := memsession.New()
	seedSessionIn(t, st, account, "s1", "/r", "/r")
	seedSessionIn(t, st, account, "s2", "/r", "/r")
	seedSessionIn(t, st, account, "wt", "/r/.claude/worktrees/x", "/r/.claude/worktrees/x")
	seedSessionIn(t, st, foreign, "f1", "/r", "/r")
	seedVerify(t, st, account, []verifyLine{
		editCall("s1", "09:00", "e-early", "early.go"),
		// An older passing run of go test ./..., superseded below.
		bashCall("s1", "09:10", "t-old", "go test ./..."),
		toolResult("s1", "09:11", "t-old", false, session.Doc{"tool": "bash", "exit_code": 0}),
		editCall("s1", "09:20", "e-mid", "mid.go"),
		bashCall("s1", "10:00", "t-vet", "cd mind-palace && go vet ./..."),
		toolResult("s1", "10:01", "t-vet", true, session.Doc{"tool": "bash"}),
		bashCall("s1", "10:10", "t-build", "go build ./..."),
		toolResult("s1", "10:11", "t-build", false, session.Doc{"tool": "bash", "exit_code": 2}),
		bashCall("s2", "10:20", "t-lint", "golangci-lint run"),
		bashCall("s2", "10:30", "t-pipe", "go test -race ./... | tail -5"),
		toolResult("s2", "10:31", "t-pipe", false, session.Doc{"tool": "bash", "exit_code": 0}),
		bashCall("s2", "10:40", "t-int", "npm test"),
		toolResult("s2", "10:41", "t-int", false, session.Doc{"tool": "bash", "interrupted": true}),
		bashCall("s1", "10:50", "t-new", "go test ./..."),
		toolResult("s1", "10:51", "t-new", false, session.Doc{"tool": "bash", "exit_code": 0}),
		bashCall("s1", "11:00", "t-away", "cd /elsewhere && make test"),
		toolResult("s1", "11:01", "t-away", false, session.Doc{"tool": "bash", "exit_code": 0}),
		bashCall("s1", "11:05", "t-up", "cd ../.. && cargo test"),
		toolResult("s1", "11:06", "t-up", false, session.Doc{"tool": "bash", "exit_code": 0}),
		bashCall("s1", "11:10", "t-rej", "pytest"),
		toolResult("s1", "11:11", "t-rej", true, nil),
		bashCall("s1", "11:15", "t-git", "git status"),
		toolResult("s1", "11:16", "t-git", false, session.Doc{"tool": "bash", "exit_code": 0}),
		editCall("s2", "11:20", "e-late", "late.go"),
		editCall("s1", "11:25", "e-rej", "rejected.go"),
		bashCall("wt", "11:30", "t-wt", "go test ./..."),
		toolResult("wt", "11:31", "t-wt", true, nil),
		editCall("wt", "11:32", "e-wt", "worktree.go"),
	})
	rejectLine(t, st, account, "s1", 100, "t-rej")
	rejectLine(t, st, account, "s1", 101, "e-rej")
	seedVerify(t, st, foreign, []verifyLine{
		bashCall("f1", "11:40", "t-foreign", "go test ./foreign/..."),
	})
	return st
}

func verification(t *testing.T, st session.Store, dirs ...string) query.Verification {
	t.Helper()
	svc := &query.Service{Store: st, AccountID: account}
	got, err := svc.Verification(ctx, query.VerificationArgs{Dirs: dirs, Since: 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// runByLabel indexes the runs by their command.
func runByLabel(v query.Verification) map[string]query.CheckRun {
	out := map[string]query.CheckRun{}
	for _, r := range v.Runs {
		out[r.Command] = r
	}
	return out
}

func TestVerificationScopesToDirs(t *testing.T) {
	st := verifyStore(t)
	v := verification(t, st, "/r")
	for _, r := range v.Runs {
		if r.SessionID != "s1" && r.SessionID != "s2" {
			t.Errorf("run %+v is not of a session in /r", r)
		}
	}
	byLabel := runByLabel(v)
	if _, ok := byLabel["make test"]; ok {
		t.Error("a run after cd /elsewhere must be skipped")
	}
	if _, ok := byLabel["cargo test"]; ok {
		t.Error("a run after a cd that climbs out of /r must be skipped")
	}
	if _, ok := byLabel["pytest"]; ok {
		t.Error("a rejected call must be dropped")
	}
	if _, ok := byLabel["go test ./foreign/..."]; ok {
		t.Error("another account's run must not be read")
	}
	if vet := byLabel["go vet ./..."]; vet.Cd != "mind-palace" {
		t.Errorf("cd of go vet = %q, want mind-palace", vet.Cd)
	}

	wt := verification(t, st, "/r/.claude/worktrees/x")
	if len(wt.Runs) != 1 || wt.Runs[0].SessionID != "wt" || wt.Runs[0].Status != "failed" {
		t.Errorf("worktree runs = %+v", wt.Runs)
	}
	if len(wt.Edits) != 1 || wt.Edits[0].File != "worktree.go" {
		t.Errorf("worktree edits = %+v", wt.Edits)
	}

	if none := verification(t, st, "/nowhere"); len(none.Runs) != 0 || len(none.Edits) != 0 || none.Runs == nil || none.Edits == nil {
		t.Errorf("no session in scope = %+v, want empty, non-nil lists", none)
	}
	// The match is exact: a prefix of a session's directory selects nothing.
	if prefix := verification(t, st, "/"); len(prefix.Runs) != 0 {
		t.Errorf("prefix dir runs = %+v", prefix.Runs)
	}
	// A regex character in a dir is matched literally.
	if dot := verification(t, st, "/."); len(dot.Runs) != 0 {
		t.Errorf("regex dir runs = %+v", dot.Runs)
	}
}

func TestVerificationStatuses(t *testing.T) {
	byLabel := runByLabel(verification(t, verifyStore(t), "/r"))
	two := 2
	zero := 0
	for _, c := range []struct {
		label, status string
		exit          *int
	}{
		{"go vet ./...", "failed", nil},
		{"go build ./...", "failed", &two},
		{"golangci-lint run", "unknown", nil},
		{"go test -race ./...", "masked", &zero},
		{"npm test", "interrupted", nil},
		{"go test ./...", "passed", &zero},
	} {
		r, ok := byLabel[c.label]
		if !ok {
			t.Errorf("no run %q in %+v", c.label, byLabel)
			continue
		}
		if r.Status != c.status {
			t.Errorf("%q status = %q, want %q", c.label, r.Status, c.status)
		}
		if (r.ExitCode == nil) != (c.exit == nil) || r.ExitCode != nil && *r.ExitCode != *c.exit {
			t.Errorf("%q exit code = %v, want %v", c.label, r.ExitCode, c.exit)
		}
		if r.ToolUseID == "" || r.At.IsZero() {
			t.Errorf("%q run lacks its tool use id or time: %+v", c.label, r)
		}
	}
	if len(byLabel) != 6 {
		t.Errorf("runs = %+v, want the six above", byLabel)
	}
}

func TestVerificationNewestPerLabel(t *testing.T) {
	v := verification(t, verifyStore(t), "/r")
	var labels []string
	for i, r := range v.Runs {
		labels = append(labels, r.Command)
		if i > 0 && r.At.After(v.Runs[i-1].At) {
			t.Errorf("runs are not newest first: %+v", v.Runs)
		}
	}
	want := []string{"go test ./...", "npm test", "go test -race ./...", "golangci-lint run", "go build ./...", "go vet ./..."}
	if strings.Join(labels, "|") != strings.Join(want, "|") {
		t.Errorf("labels = %q, want %q", labels, want)
	}
	if r := runByLabel(v)["go test ./..."]; r.ToolUseID != "t-new" || !r.At.Equal(mustTime("10:50")) {
		t.Errorf("go test ./... = %+v, want the newer run t-new at 10:50", r)
	}

	// At most ten runs, the newest.
	st := memsession.New()
	seedSessionIn(t, st, account, "s1", "/r", "/r")
	var lines []verifyLine
	for i := range 12 {
		at := time.Date(2026, 12, 18, 9, i, 0, 0, time.UTC).Format("15:04")
		lines = append(lines, bashCall("s1", at, "t"+at, "go test ./pkg"+at[3:]))
	}
	seedVerify(t, st, account, lines)
	capped := verification(t, st, "/r")
	if len(capped.Runs) != 10 || capped.Runs[0].Command != "go test ./pkg11" || capped.Runs[9].Command != "go test ./pkg02" {
		t.Errorf("capped runs = %+v", capped.Runs)
	}
}

func TestVerificationEditsAfterOldestRun(t *testing.T) {
	v := verification(t, verifyStore(t), "/r")
	var files []string
	for _, e := range v.Edits {
		files = append(files, e.File)
	}
	// The oldest run kept is go vet at 10:00: early.go and mid.go are older,
	// rejected.go was never written.
	if strings.Join(files, ",") != "late.go" || v.Edits[0].SessionID != "s2" || !v.Edits[0].At.Equal(mustTime("11:20")) {
		t.Errorf("edits = %+v, want late.go of s2 at 11:20", v.Edits)
	}

	st := memsession.New()
	seedSessionIn(t, st, account, "s1", "/r", "/r")
	if none := verification(t, st, "/r"); len(none.Edits) != 0 {
		t.Errorf("no runs, edits = %+v", none.Edits)
	}
}

// countingStore counts the calls the Verification read path can make.
type countingStore struct {
	session.Store
	mu    sync.Mutex
	calls []string
}

func (c *countingStore) count(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, name)
}

func (c *countingStore) FindSessions(ctx context.Context, q session.SessionQuery) ([]session.Doc, error) {
	c.count("FindSessions")
	return c.Store.FindSessions(ctx, q)
}

func (c *countingStore) GetSession(ctx context.Context, acc, id string) (session.Doc, error) {
	c.count("GetSession")
	return c.Store.GetSession(ctx, acc, id)
}

func (c *countingStore) Activities(ctx context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	c.count("Activities")
	return c.Store.Activities(ctx, q)
}

func (c *countingStore) StateChanges(ctx context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	c.count("StateChanges")
	return c.Store.StateChanges(ctx, q)
}

func (c *countingStore) RejectedToolUses(ctx context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	c.count("RejectedToolUses")
	return c.Store.RejectedToolUses(ctx, q)
}

func (c *countingStore) BashEvents(ctx context.Context, q session.CommandQuery) ([]session.CommandRow, error) {
	c.count("BashEvents")
	return c.Store.BashEvents(ctx, q)
}

func (c *countingStore) TranscriptLines(ctx context.Context, q session.LineQuery) ([]session.Doc, error) {
	c.count("TranscriptLines")
	return c.Store.TranscriptLines(ctx, q)
}

func (c *countingStore) CountTranscriptLines(ctx context.Context, acc, id string) (int, error) {
	c.count("CountTranscriptLines")
	return c.Store.CountTranscriptLines(ctx, acc, id)
}

func TestVerificationRoundTrips(t *testing.T) {
	st := &countingStore{Store: verifyStore(t)}
	v := verification(t, st, "/r", "/r/.claude/worktrees/x")
	if len(v.Runs) == 0 {
		t.Fatal("no runs")
	}
	if len(st.calls) > 4 {
		t.Errorf("store calls = %q, want at most four", st.calls)
	}

	// No session in scope stops after the lookup.
	st.calls = nil
	verification(t, st, "/nowhere")
	if len(st.calls) != 1 || st.calls[0] != "FindSessions" {
		t.Errorf("store calls with no session = %q", st.calls)
	}
}

// Claude Code's Bash result carries no exit code: a failed command is a
// tool_result with is_error whose text starts "Exit code N", which the
// tool-result-detail summary keeps as "Error: Exit code N" and the result
// activity's own detail as "Exit code N …". A failure takes N from there.
func TestVerificationExitCodeFromTheResultText(t *testing.T) {
	st := memsession.New()
	seedSessionIn(t, st, account, "s1", "/r", "/r")
	failed := func(at, id, detail string, result session.Doc) verifyLine {
		l := toolResult("s1", at, id, true, result)
		l.activity["detail"] = detail
		return l
	}
	seedVerify(t, st, account, []verifyLine{
		bashCall("s1", "10:00", "t-sum", "go vet ./..."),
		failed("10:01", "t-sum", "Exit code 1 vet: x.go:3: bad", session.Doc{"tool": "text", "summary": "Error: Exit code 1"}),
		bashCall("s1", "10:02", "t-act", "go build ./..."),
		failed("10:03", "t-act", "Exit code 2 x.go:1: syntax error", nil),
		bashCall("s1", "10:04", "t-rec", "go test ./..."),
		failed("10:05", "t-rec", "Exit code 9", session.Doc{"tool": "bash", "exit_code": 3}),
		bashCall("s1", "10:06", "t-none", "npm test"),
		failed("10:07", "t-none", "Error: something else", session.Doc{"tool": "text", "summary": "Error: something else"}),
		bashCall("s1", "10:08", "t-ok", "cargo test"),
		toolResult("s1", "10:09", "t-ok", false, session.Doc{"tool": "text", "summary": "Exit code 4"}),
	})
	byLabel := runByLabel(verification(t, st, "/r"))
	for label, want := range map[string]int{"go vet ./...": 1, "go build ./...": 2, "go test ./...": 3, "npm test": -1, "cargo test": -1} {
		r := byLabel[label]
		switch {
		case want < 0 && r.ExitCode != nil:
			t.Errorf("%q exit code = %d, want none", label, *r.ExitCode)
		case want >= 0 && (r.ExitCode == nil || *r.ExitCode != want):
			t.Errorf("%q exit code = %v, want %d", label, r.ExitCode, want)
		}
	}
	if s := byLabel["cargo test"].Status; s != "passed" {
		t.Errorf("a passing result's text does not fail it: status %q", s)
	}
	if s := byLabel["npm test"].Status; s != "failed" {
		t.Errorf("npm test status = %q, want failed", s)
	}
}

// A Bash call runs in the shell's directory when Claude Code wrote the
// line, which a cd in an earlier call moves; the session's cwd is only where
// it started. The line's own cwd decides where a run was, and a run whose
// shell was outside the repository is not one of its checks.
func TestVerificationReadsTheLinesCwd(t *testing.T) {
	st := memsession.New()
	seedSessionIn(t, st, account, "s1", "/r", "/r/mind-palace")
	seedVerify(t, st, account, []verifyLine{
		inDir(bashCall("s1", "10:00", "t-vet", "git merge -q x && cd mind-palace && go vet ./..."), "/r"),
		inDir(bashCall("s1", "10:10", "t-test", "go test ./..."), "/r/mind-palace"),
		inDir(bashCall("s1", "10:20", "t-root", "make test"), "/r"),
		inDir(bashCall("s1", "10:30", "t-away", "cargo test"), "/elsewhere"),
		bashCall("s1", "10:40", "t-old", "npm test"),
	})
	byLabel := runByLabel(verification(t, st, "/r"))
	for label, want := range map[string]string{"go vet ./...": "mind-palace", "go test ./...": "mind-palace", "make test": "", "npm test": "mind-palace"} {
		if r, ok := byLabel[label]; !ok || r.Cd != want {
			t.Errorf("%q: cd %q (found %v), want %q", label, r.Cd, ok, want)
		}
	}
	if _, ok := byLabel["cargo test"]; ok {
		t.Error("a run whose shell was outside the repository must be skipped")
	}
}

// codexRuns are the runs of the lines, which are of a Codex session in /r.
func codexRuns(t *testing.T, lines ...verifyLine) map[string]query.CheckRun {
	t.Helper()
	st := memsession.New()
	seedSessionIn(t, st, account, "cx", "/r", "/r")
	for i := range lines {
		lines[i].agent = session.AgentCodex
	}
	seedVerify(t, st, account, lines)
	return runByLabel(verification(t, st, "/r"))
}

func requireRun(t *testing.T, runs map[string]query.CheckRun, label, status string, exit any) {
	t.Helper()
	r, ok := runs[label]
	var got any
	if r.ExitCode != nil {
		got = *r.ExitCode
	}
	if !ok || r.Status != status || got != exit {
		t.Errorf("%s = %q with exit code %v (found: %v), want %q with %v", label, r.Status, got, ok, status, exit)
	}
}

// TestCheckWithItsResultOnOneLine: Codex writes one line for a command a
// script ran, with the call and its result.
func TestCheckWithItsResultOnOneLine(t *testing.T) {
	runs := codexRuns(t,
		withResult(bashCall("cx", "10:00", "exec-1", "go test ./..."), true, session.Doc{"tool": "bash", "summary": "exit 1, 3 lines", "exit_code": 1}),
		withResult(bashCall("cx", "10:01", "exec-2", "go vet ./..."), false, session.Doc{"tool": "bash", "summary": "exit 0, 0 lines", "exit_code": 0}),
		withResult(bashCall("cx", "10:02", "exec-3", "go test ./x | tail -5"), false, session.Doc{"tool": "bash", "summary": "exit 0, 5 lines", "exit_code": 0}),
		bashCall("cx", "10:03", "exec-4", "go build ./..."),
	)
	requireRun(t, runs, "go test ./...", query.CheckFailed, 1)
	requireRun(t, runs, "go vet ./...", query.CheckPassed, 0)
	requireRun(t, runs, "go test ./x", query.CheckMasked, 0)
	requireRun(t, runs, "go build ./...", query.CheckUnknown, nil)
}

// TestCheckThatStillRan: Codex answers a long command before it ends, and
// writes how it ended on a later line of the same call.
func TestCheckThatStillRan(t *testing.T) {
	running := session.Doc{"tool": "bash", "summary": "1 lines, [running]", "status": record.StatusRunning}
	exit := func(code int) session.Doc { return session.Doc{"tool": "bash", "summary": "exit", "exit_code": code} }
	runs := codexRuns(t,
		bashCall("cx", "10:00", "c-ends", "go test ./ends"),
		toolResult("cx", "10:01", "c-ends", false, running),
		toolResult("cx", "10:05", "c-ends", true, exit(1)),
		bashCall("cx", "10:10", "c-runs", "go test ./runs"),
		toolResult("cx", "10:11", "c-runs", false, running),
		// The line with the exit code can also come first, and the output,
		// on the other line, does not say how the command ended.
		bashCall("cx", "10:20", "c-first", "go test ./first"),
		toolResult("cx", "10:21", "c-first", true, exit(2)),
		toolResult("cx", "10:22", "c-first", false, running),
		bashCall("cx", "10:30", "c-output", "go test ./output"),
		toolResult("cx", "10:31", "c-output", false, exit(0)),
		toolResult("cx", "10:32", "c-output", false, session.Doc{"tool": "text", "summary": "ok"}),
		withResult(bashCall("cx", "10:40", "c-piped", "go test ./piped | tail -5"), false, running),
		// Nothing says how this one ended.
		bashCall("cx", "10:50", "c-silent", "go test ./silent"),
		toolResult("cx", "10:51", "c-silent", false, session.Doc{"tool": "text", "summary": "started"}),
	)
	requireRun(t, runs, "go test ./ends", query.CheckFailed, 1)
	requireRun(t, runs, "go test ./runs", query.CheckUnknown, nil)
	requireRun(t, runs, "go test ./first", query.CheckFailed, 2)
	requireRun(t, runs, "go test ./output", query.CheckPassed, 0)
	requireRun(t, runs, "go test ./piped", query.CheckUnknown, nil)
	requireRun(t, runs, "go test ./silent", query.CheckUnknown, nil)
}

// TestCheckThatWasStopped: Codex gives a command it ended itself, because the
// user or the session stopped it, the exit code -1. The check has no verdict.
func TestCheckThatWasStopped(t *testing.T) {
	exit := session.Doc{"tool": "bash", "summary": "exit -1, 0 lines", "exit_code": -1}
	aborted := session.Doc{"tool": "text", "summary": "aborted by user after 7.6s", "interrupted": true}
	runs := codexRuns(t,
		withResult(bashCall("cx", "10:00", "exec-1", "go test ./script"), true, exit),
		bashCall("cx", "10:10", "c-1", "go test ./direct"),
		toolResult("cx", "10:11", "c-1", true, exit),
		toolResult("cx", "10:12", "c-1", true, aborted),
		bashCall("cx", "10:20", "c-2", "go test ./aborted"),
		toolResult("cx", "10:21", "c-2", true, aborted),
		withResult(bashCall("cx", "10:30", "exec-2", "go test ./piped | tail -5"), true, exit),
	)
	requireRun(t, runs, "go test ./script", query.CheckInterrupted, nil)
	requireRun(t, runs, "go test ./direct", query.CheckInterrupted, nil)
	requireRun(t, runs, "go test ./aborted", query.CheckInterrupted, nil)
	requireRun(t, runs, "go test ./piped", query.CheckMasked, nil)

	// Of Claude Code such a code is the command's own, as it always was.
	st := memsession.New()
	seedSessionIn(t, st, account, "cc", "/r", "/r")
	seedVerify(t, st, account, []verifyLine{
		bashCall("cc", "10:00", "t-1", "go test ./script"), toolResult("cc", "10:01", "t-1", true, exit),
		bashCall("cc", "10:10", "t-2", "go test ./aborted"), toolResult("cc", "10:11", "t-2", true, aborted),
	})
	runs = runByLabel(verification(t, st, "/r"))
	requireRun(t, runs, "go test ./script", query.CheckFailed, -1)
	requireRun(t, runs, "go test ./aborted", query.CheckFailed, nil)
}

// TestCheckInAnotherFolder: a command of Codex names its folder in the
// line's record, or, called directly, in that of its result.
func TestCheckInAnotherFolder(t *testing.T) {
	exit := session.Doc{"tool": "bash", "summary": "exit 0", "exit_code": 0}
	runs := codexRuns(t,
		codexIn(withResult(bashCall("cx", "10:00", "exec-1", "go test ./own"), false, exit), "/r/mind-palace"),
		codexIn(inDir(bashCall("cx", "10:10", "exec-2", "go test ./both"), "/elsewhere"), "/r/web"),
		codexIn(bashCall("cx", "10:20", "exec-3", "go test ./away"), "/elsewhere"),
		bashCall("cx", "10:30", "call-4", "go test ./direct"),
		codexIn(toolResult("cx", "10:31", "call-4", false, exit), "/r/docs"),
		toolResult("cx", "10:32", "call-4", false, exit),
		bashCall("cx", "10:40", "call-5", "go test ./session"),
	)
	for label, want := range map[string]string{"go test ./own": "mind-palace", "go test ./both": "web", "go test ./direct": "docs", "go test ./session": ""} {
		if r, ok := runs[label]; !ok || r.Cd != want {
			t.Errorf("%s ran in %q (found: %v), want %q", label, r.Cd, ok, want)
		}
	}
	if r, ok := runs["go test ./away"]; ok {
		t.Errorf("a run outside the folder is found: %+v", r)
	}
}
