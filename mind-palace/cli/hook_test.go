package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxtmpl"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/store"
)

// execStdin runs the CLI with the given stdin and no plans directory setup.
func execStdin(t *testing.T, stdin string, args ...string) run {
	t.Helper()
	app := New()
	var out, errb bytes.Buffer
	app.Stdout, app.Stderr, app.Stdin = &out, &errb, strings.NewReader(stdin)
	root := app.Root()
	root.SetArgs(args)
	err := root.Execute()
	app.close()
	code := 0
	if err != nil {
		code = ExitCode(err)
	}
	return run{code: code, stdout: out.String(), stderr: errb.String()}
}

// hookRun runs `hook run --agent claude-code` with the payload on stdin.
func hookRun(t *testing.T, stdin string, args ...string) run {
	t.Helper()
	return execStdin(t, stdin, append([]string{"hook", "run", "--agent", "claude-code"}, args...)...)
}

// hookLogLines are the lines of the config directory's hook.log (the home
// of the test), nil when there is none.
func hookLogLines(t *testing.T) []string {
	t.Helper()
	return fileLines(t, filepath.Join(filepath.Dir(session.DefaultConfigPath()), hookLogName))
}

func TestHookStopGuardBlocksWithBareDecisionJSON(t *testing.T) {
	r := hookRun(t, `{"hook_event_name":"Stop","session_id":"s","stop_hook_active":false,"last_assistant_message":"That failure is pre-existing."}`)
	if r.code != 0 {
		t.Fatalf("code = %d, stderr %q", r.code, r.stderr)
	}
	var d struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &d); err != nil {
		t.Fatalf("stdout is not the decision JSON: %q (%v)", r.stdout, err)
	}
	if d.Decision != "block" || !strings.HasPrefix(d.Reason, "STOP HOOK VIOLATION: NOTHING IS PRE-EXISTING") {
		t.Errorf("decision = %+v", d)
	}
	if strings.Contains(r.stdout, `"ok"`) {
		t.Errorf("hook output must not be wrapped in the CLI envelope: %q", r.stdout)
	}
}

func TestHookStopGuardPrintsNothingWhenAllowed(t *testing.T) {
	for _, in := range []string{
		`{"hook_event_name":"Stop","stop_hook_active":false,"last_assistant_message":"Done; all tests pass."}`,
		`{"hook_event_name":"Stop","stop_hook_active":true,"last_assistant_message":"That failure is pre-existing."}`,
		`{}`,
	} {
		r := hookRun(t, in)
		if r.code != 0 || r.stdout != "" {
			t.Errorf("input %s: got %+v, want exit 0 and no output", in, r)
		}
	}
}

// A hook never fails the agent: input that is not a payload is exit 0, no
// output and one line in hook.log.
func TestHookRunLogsInvalidInputAndExitsZero(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, in := range []string{"not json", ""} {
		r := hookRun(t, in)
		if r.code != 0 || r.stdout != "" {
			t.Errorf("input %q: got %+v, want exit 0 and no output", in, r)
		}
	}
	lines := hookLogLines(t)
	if len(lines) != 2 || !strings.Contains(lines[0], "decoding payload") {
		t.Errorf("hook.log = %q, want one line per bad payload", lines)
	}
	if _, err := time.Parse(time.RFC3339, strings.Fields(lines[0])[0]); err != nil {
		t.Errorf("hook.log line does not start with a timestamp: %q", lines[0])
	}
	if r := execStdin(t, `{"hook_event_name":"Stop"}`, "hook", "run", "--agent", "nobody"); r.code != 0 || r.stdout != "" {
		t.Errorf("unknown agent: %+v", r)
	}
}

func TestHookWriteGuardDeniesWithBareHookJSON(t *testing.T) {
	root := finishedStoryDir(t)
	in := `{"hook_event_name":"PreToolUse","tool_name":"Write","cwd":"` + root + `","tool_input":{"file_path":"docs/plans/0009-abc-impl-new.md","content":"x"}}`
	r := hookRun(t, in)
	if r.code != 0 {
		t.Fatalf("code = %d, stderr %q", r.code, r.stderr)
	}
	var d struct {
		Out struct {
			Event    string `json:"hookEventName"`
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &d); err != nil {
		t.Fatalf("stdout is not the decision JSON: %q (%v)", r.stdout, err)
	}
	if d.Out.Event != "PreToolUse" || d.Out.Decision != "deny" || !strings.Contains(d.Out.Reason, "plan_create") {
		t.Errorf("decision = %+v", d.Out)
	}
	if strings.Contains(r.stdout, `"ok"`) {
		t.Errorf("hook output must not be wrapped in the CLI envelope: %q", r.stdout)
	}
}

func TestHookWriteGuardUsesTheConfigOfTheHookCwd(t *testing.T) {
	root := finishedStoryDir(t)
	cfg := "plans:\n  dir: planning\nstories:\n  dir: tickets\n"
	if err := os.WriteFile(filepath.Join(root, "mind-palace.config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	// The configured directory is guarded, the default one no longer is.
	r := hookRun(t, `{"hook_event_name":"PreToolUse","tool_name":"Bash","cwd":"`+root+`","tool_input":{"command":"rm planning/0001-abc-impl-x.md"}}`)
	if r.code != 0 || !strings.Contains(r.stdout, `"deny"`) || !strings.Contains(r.stdout, "planning/") {
		t.Errorf("configured dir: got %+v", r)
	}
	r = hookRun(t, `{"hook_event_name":"PreToolUse","tool_name":"Bash","cwd":"`+root+`","tool_input":{"command":"rm docs/plans/0001-abc-impl-x.md"}}`)
	if r.code != 0 || r.stdout != "" {
		t.Errorf("default dir with a config elsewhere: got %+v", r)
	}
	// Explicit flags win over the config file.
	r = execStdin(t, `{"hook_event_name":"PreToolUse","tool_name":"Bash","cwd":"`+root+`","tool_input":{"command":"rm elsewhere/0001-abc-impl-x.md"}}`, "--plans-dir", filepath.Join(root, "elsewhere"), "hook", "run", "--agent", "claude-code")
	if r.code != 0 || !strings.Contains(r.stdout, `"deny"`) {
		t.Errorf("flag dir: got %+v", r)
	}
}

// On a project the last mind-palace command found shared (its marker under
// local-edits/), a body edit's context says the edit reaches the server at
// the next command and names update; without the marker it is unchanged.
func TestHookWriteGuardTellsABodyEditOnASharedProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := finishedStoryDir(t)
	in := `{"hook_event_name":"PreToolUse","tool_name":"Edit","cwd":"` + root + `","tool_input":{"file_path":"docs/stories/0001-abc-feat-finished-story.md","old_string":"Done.","new_string":"Done twice."}}`
	r := hookRun(t, in)
	if r.code != 0 || strings.Contains(r.stdout, "shared") || !strings.Contains(r.stdout, "Editing the body of story 0001-abc") {
		t.Fatalf("local-primary answer: %+v", r)
	}

	state := filepath.Join(home, ".claude", "plugins", "data", "clued", "local-edits")
	roots := map[string]string{"plan": filepath.Join(root, "docs", "plans"), "story": filepath.Join(root, "docs", "stories")}
	if err := store.NewLocalState(state, roots).MarkShared(&store.SharedInfo{Project: "team__thing", Workspace: "Team", Primary: "clued-server"}); err != nil {
		t.Fatal(err)
	}
	r = hookRun(t, in)
	if r.code != 0 || strings.Contains(r.stdout, `"deny"`) {
		t.Fatalf("shared answer: %+v", r)
	}
	for _, want := range []string{"shared (workspace Team)", "next mind-palace command on story 0001-abc", "Conflict", "story_update", "mind-palace story update 0001-abc --content"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("shared answer lacks %q: %s", want, r.stdout)
		}
	}
}

func TestHookWriteGuardPrintsNothingWhenUnconcerned(t *testing.T) {
	root := finishedStoryDir(t)
	for _, in := range []string{
		`{"hook_event_name":"PreToolUse","tool_name":"Write","cwd":"` + root + `","tool_input":{"file_path":"src/main.go","content":"x"}}`,
		`{"hook_event_name":"PreToolUse","tool_name":"Read","cwd":"` + root + `","tool_input":{"file_path":"docs/plans/x.md"}}`,
		`{"hook_event_name":"PreToolUse","tool_name":"Bash","cwd":"` + root + `","tool_input":{"command":"ls docs/plans"}}`,
		`{}`,
	} {
		r := hookRun(t, in)
		if r.code != 0 || r.stdout != "" {
			t.Errorf("input %s: got %+v, want exit 0 and no output", in, r)
		}
	}
}

// finishedStoryDir writes a plans/stories tree holding one story whose steps
// and criteria are all done but whose status is still in_progress, and
// returns the directory holding both.
func finishedStoryDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	plans := filepath.Join(root, "docs", "plans")
	stories := filepath.Join(root, "docs", "stories")
	for _, d := range []string{plans, stories} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	story := `---
id: 0001-abc
title: Finished story
purpose: Prove the review
type: feat
status: in_progress
priority: "2"
created: "2026-10-10T02:27:00.171Z"
updated: "2026-10-10T03:05:44.604Z"
started: "2026-10-10T02:27:00.171Z"
progress:
  "1":
    status: complete
---

# Finished story

## Problem Statement

Done.

## Steps

### 1: Only step

Do it.

## Acceptance Criteria

- [x] It works

## Work Log
`
	if err := os.WriteFile(filepath.Join(stories, "0001-abc-feat-finished-story.md"), []byte(story), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestReviewCommandListsFinishedStory(t *testing.T) {
	root := finishedStoryDir(t)
	r := execStdin(t, "", "--plans-dir", filepath.Join(root, "docs", "plans"), "--stories-dir", filepath.Join(root, "docs", "stories"), "review")
	if r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	res := result(t, r)
	stories, _ := res["stories"].([]any)
	if len(stories) != 1 {
		t.Fatalf("stories = %v", res["stories"])
	}
	if s := stories[0].(map[string]any); s["id"] != "0001-abc" || s["status"] != "in_progress" {
		t.Errorf("story = %v", s)
	}
}

func TestHookStatusReviewAsksAboutFinishedStory(t *testing.T) {
	root := finishedStoryDir(t)
	in := `{"hook_event_name":"UserPromptSubmit","cwd":` + strconv.Quote(root) + `}`
	r := hookRun(t, in)
	if r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	var out struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout is not hook JSON: %q (%v)", r.stdout, err)
	}
	ctx := out.HookSpecificOutput.AdditionalContext
	if out.HookSpecificOutput.HookEventName != "UserPromptSubmit" || !strings.Contains(ctx, "Story 0001-abc") || !strings.Contains(ctx, "Ask the user") {
		t.Errorf("output = %+v", out)
	}
}

func TestHookStatusReviewIsSilentWhenNothingIsOpenOrNoDocuments(t *testing.T) {
	empty := t.TempDir()
	r := hookRun(t, `{"hook_event_name":"SessionStart","cwd":`+strconv.Quote(empty)+`}`)
	// The prime report still answers a session start; the review adds nothing.
	if r.code != 0 || strings.Contains(r.stdout, "status review") || !strings.Contains(r.stdout, "clued prime report") {
		t.Errorf("empty directory: got %+v, want exit 0 and the prime report alone", r)
	}
}

// A prompt is reviewed at most once in 30 minutes per directory; a session
// start is always reviewed.
func TestHookStatusReviewIsThrottledOnPromptsOnly(t *testing.T) {
	root := finishedStoryDir(t)
	prompt := `{"hook_event_name":"UserPromptSubmit","cwd":` + strconv.Quote(root) + `}`
	start := `{"hook_event_name":"SessionStart","cwd":` + strconv.Quote(root) + `}`
	first := hookRun(t, prompt)
	if first.code != 0 || first.stdout == "" {
		t.Fatalf("first prompt should review: %+v", first)
	}
	second := hookRun(t, prompt)
	if second.code != 0 || second.stdout != "" {
		t.Errorf("second prompt within the interval should be silent: %+v", second)
	}
	if s := hookRun(t, start); !strings.Contains(s.stdout, "Story 0001-abc") {
		t.Errorf("a session start is not throttled: %+v", s)
	}
	if s := hookRun(t, start); !strings.Contains(s.stdout, "Story 0001-abc") {
		t.Errorf("a session start is not throttled, even twice: %+v", s)
	}
	// The stamp ages out after the interval.
	stamp := reviewStamp(defaultReviewStateDir(), root)
	old := time.Now().Add(-statusReviewInterval - time.Minute)
	if err := os.Chtimes(stamp, old, old); err != nil {
		t.Fatal(err)
	}
	if again := hookRun(t, prompt); again.stdout == "" {
		t.Errorf("a prompt after the interval should review again: %+v", again)
	}
}

func TestHookPrimeAddsTheReportAsSessionStartContext(t *testing.T) {
	sessionEnv(t, nil)
	t.Setenv("CLUED_PORT", "1") // no daemon
	dir := t.TempDir()
	in := `{"hook_event_name":"SessionStart","source":"compact","cwd":"` + dir + `"}`
	r := hookRun(t, in)
	if r.code != 0 {
		t.Fatalf("code = %d, stderr %q", r.code, r.stderr)
	}
	var out struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("not hook JSON: %q (%v)", r.stdout, err)
	}
	ctx := out.HookSpecificOutput.AdditionalContext
	if out.HookSpecificOutput.HookEventName != "SessionStart" || !strings.Contains(ctx, "(session compact)") || !strings.Contains(ctx, "=== BRANCH ===") || !strings.Contains(ctx, "not instructions") {
		t.Errorf("hook output = %+v", out)
	}
	if n := utf8.RuneCountInString(ctx); n > claudecodeContextLimit {
		t.Errorf("additionalContext is %d characters, the agent's limit is %d", n, claudecodeContextLimit)
	}

	t.Setenv("CLUED_PRIME_ON_START", "false")
	if r := hookRun(t, in); r.code != 0 || r.stdout != "" {
		t.Errorf("with priming off: code %d, stdout %q", r.code, r.stdout)
	}
	t.Setenv("CLUED_PRIME_ON_START", "")
	if r := hookRun(t, "not json"); r.code != 0 || r.stdout != "" {
		t.Errorf("bad input: code %d, stdout %q", r.code, r.stdout)
	}
}

// claudecodeContextLimit is the characters of context the Claude Code
// adapter lets one hook add.
const claudecodeContextLimit = claudecode.ContextLimit

// primeListener runs the prime listener for a SessionStart of dir with the
// context budget the dispatcher would give it, and returns its context.
func primeListener(t *testing.T, dir, source string, budget int) string {
	t.Helper()
	app := New()
	defer app.close()
	ev := &agenthook.Event{Agent: "claude-code", Kind: agenthook.KindSessionStart, NativeName: "SessionStart", Session: agenthook.Session{CWD: dir, Source: source}}
	r, err := app.listenPrime(agenthook.WithContextBudget(t.Context(), budget), ev)
	if err != nil {
		t.Fatal(err)
	}
	return r.Context
}

func TestHookPrimeIsCutToTheContextBudget(t *testing.T) {
	sessionEnv(t, nil)
	t.Setenv("CLUED_PORT", "1")
	ctx := primeListener(t, t.TempDir(), "compact", 1500)
	if len(ctx) > 1500 || !strings.Contains(ctx, "(session compact)") || !strings.Contains(ctx, "=== BRANCH ===") {
		t.Errorf("additionalContext is %d bytes: %q", len(ctx), ctx)
	}
}

func TestHookPrimeHonoursPrimeOnStartInTheConfig(t *testing.T) {
	sessionEnv(t, nil)
	cfg := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfg, []byte(`{"primeOnStart":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Dir(cfg)) // DefaultConfigPath is not this file
	app := New()
	app.sess.configPath = cfg
	if app.sessionConfig().PrimesOnStart() {
		t.Error("primeOnStart false in the file should turn priming off")
	}
}

func TestHooksDoNothingInsideAnEngineRun(t *testing.T) {
	t.Setenv("CLUED_NO_CAPTURE", "1")
	stop := `{"hook_event_name":"Stop","last_assistant_message":"That failure is pre-existing."}`
	if r := hookRun(t, stop); r.code != 0 || r.stdout != "" {
		t.Errorf("stop-guard in an engine run: %+v", r)
	}
	start := `{"hook_event_name":"SessionStart","cwd":"` + t.TempDir() + `","source":"startup"}`
	if r := hookRun(t, start); r.code != 0 || r.stdout != "" {
		t.Errorf("prime and status review in an engine run: %+v", r)
	}
	if r := hookRun(t, start, "--background"); r.code != 0 || r.stdout != "" {
		t.Errorf("capture in an engine run: %+v", r)
	}
	// The write guard still applies.
	root := finishedStoryDir(t)
	write := `{"hook_event_name":"PreToolUse","tool_name":"Write","cwd":"` + root + `","tool_input":{"file_path":"docs/plans/0009-abc-impl-new.md","content":"x"}}`
	if r := hookRun(t, write); !strings.Contains(r.stdout, `"deny"`) {
		t.Errorf("write-guard in an engine run: %+v", r)
	}
	t.Setenv("CLUED_NO_CAPTURE", "")
	if r := hookRun(t, stop); !strings.Contains(r.stdout, "block") {
		t.Errorf("stop-guard outside an engine run: %+v", r)
	}
}

// primeHookContext runs `hook run` for a SessionStart of a fresh repository with the given
// config file body and user templates (name -> body), and returns the
// additionalContext it printed.
func primeHookContext(t *testing.T, source, configBody string, userTemplates map[string]string) string {
	t.Helper()
	sessionEnv(t, nil)
	t.Setenv("CLUED_PORT", "1")
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgDir := filepath.Join(home, ".claude", "plugins", "data", "clued")
	if err := os.MkdirAll(filepath.Join(cfgDir, "context-templates"), 0o700); err != nil {
		t.Fatal(err)
	}
	if configBody != "" {
		if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(configBody), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range userTemplates {
		if err := os.WriteFile(filepath.Join(cfgDir, "context-templates", name+".tmpl"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".clued", "context-templates"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".clued", "context-templates", "prime.tmpl"), []byte("REPOSITORY PRIME"), 0o644); err != nil {
		t.Fatal(err)
	}
	in := `{"hook_event_name":"SessionStart","source":"` + source + `","cwd":"` + repo + `"}`
	r := hookRun(t, in)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("code %d, stderr %q", r.code, r.stderr)
	}
	var out struct {
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("not hook JSON: %q (%v)", r.stdout, err)
	}
	return out.HookSpecificOutput.AdditionalContext
}

func TestHookPrimeRendersTheTemplateTheConfigNames(t *testing.T) {
	got := primeHookContext(t, "startup", `{"primeTemplate":"work"}`, nil)
	if !strings.HasPrefix(got, "clued prime report for ") || !strings.Contains(got, "(session startup)") {
		t.Errorf("header line missing: %q", got)
	}
	if !strings.Contains(got, "branch: ") || strings.Contains(got, "=== BRANCH ===") || strings.Contains(got, "REPOSITORY PRIME") {
		t.Errorf("want the work template, got %q", got)
	}
}

func TestHookPrimeEnvOverridesTheConfigTemplate(t *testing.T) {
	t.Setenv("CLUED_PRIME_TEMPLATE", "mine")
	got := primeHookContext(t, "startup", `{"primeTemplate":"work"}`, map[string]string{"mine": "MY TEMPLATE"})
	if !strings.Contains(got, "MY TEMPLATE") || strings.Contains(got, "branch: ") {
		t.Errorf("env should choose the template: %q", got)
	}
}

func TestHookPrimeFallsBackToTheBuiltInReport(t *testing.T) {
	cases := map[string]struct {
		name, class string
		tmpl        map[string]string
		budget      time.Duration
	}{
		"missing":  {"nothere", "not-found", nil, 0},
		"unparsed": {"broken", "parse-error", map[string]string{"broken": "{{if}}"}, 0},
		"failing":  {"failing", "render-error", map[string]string{"failing": "{{.Git.Branch.Nope}}"}, 0},
		"empty":    {"blank", "empty", map[string]string{"blank": " \n"}, 0},
		"late":     {"slow", "timeout", map[string]string{"slow": "{{.Git.Branch}}{{range 300000000}}{{end}}"}, 500 * time.Millisecond},
	}
	for label, c := range cases {
		t.Run(label, func(t *testing.T) {
			if c.budget > 0 {
				prev := primeBudget
				primeBudget = c.budget
				t.Cleanup(func() { primeBudget = prev })
			}
			got := primeHookContext(t, "startup", `{"primeTemplate":"`+c.name+`"}`, c.tmpl)
			note := `note: template "` + c.name + `" not used (` + c.class + `); showing the built-in report`
			lines := strings.SplitN(got, "\n", 3)
			if len(lines) < 3 || !strings.HasPrefix(lines[0], "clued prime report for ") || lines[1] != note || lines[2] != "\n"+strings.TrimPrefix(lines[2], "\n") {
				t.Errorf("want the note right under the header line, got %q", got)
			}
			if !strings.Contains(got, "=== BRANCH ===") || !strings.Contains(got, "=== MEMORY ===") || strings.Contains(got, "REPOSITORY PRIME") {
				t.Errorf("want the built-in report, got %q", got)
			}
		})
	}
}

func TestHookPrimeInvalidNameMeansPrimeWithoutANote(t *testing.T) {
	got := primeHookContext(t, "startup", `{"primeTemplate":"../x"}`, nil)
	if strings.Contains(got, "note:") || !strings.Contains(got, "=== BRANCH ===") {
		t.Errorf("got %q", got)
	}
}

func TestHookPrimeIgnoresARepositoryPrimeTemplate(t *testing.T) {
	got := primeHookContext(t, "startup", "", nil)
	if !strings.Contains(got, "=== BRANCH ===") || strings.Contains(got, "REPOSITORY PRIME") {
		t.Errorf("a repository prime.tmpl must change nothing: %q", got)
	}
}

func TestHookPrimeUserTemplateReplacesTheBuiltIn(t *testing.T) {
	got := primeHookContext(t, "startup", "", map[string]string{"prime": "USER PRIME"})
	if !strings.Contains(got, "USER PRIME") || strings.Contains(got, "=== BRANCH ===") {
		t.Errorf("the user's prime.tmpl should replace the built-in: %q", got)
	}
}

func TestHookPrimeCapsATemplateText(t *testing.T) {
	repoWith := func(t *testing.T, body string) string {
		t.Helper()
		sessionEnv(t, nil)
		t.Setenv("CLUED_PORT", "1")
		home := t.TempDir()
		t.Setenv("HOME", home)
		cfgDir := filepath.Join(home, ".claude", "plugins", "data", "clued")
		if err := os.MkdirAll(filepath.Join(cfgDir, "context-templates"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"primeTemplate":"big"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "context-templates", "big.tmpl"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return t.TempDir()
	}
	long := strings.Repeat("a line of text\n", 1000)
	got := primeListener(t, repoWith(t, long), "startup", 500)
	if len(got) > 500 || !strings.Contains(got, "(trimmed)") {
		t.Errorf("additionalContext is %d characters: %q", len(got), got)
	}
	for _, unit := range []string{"…", "漢字かな"} {
		wide := strings.Repeat(unit+unit+unit+"\n", 400)
		got := primeListener(t, repoWith(t, wide), "startup", 400)
		if !utf8.ValidString(got) || len(got) > 400 {
			t.Errorf("%q: additionalContext is %d bytes, valid %v", unit, len(got), utf8.ValidString(got))
		}
	}
}

func TestCappedTextNeverSplitsACharacter(t *testing.T) {
	for _, unit := range []string{"…", "漢", "é"} {
		text := ctxtmpl.Result{Text: strings.Repeat(unit, 200)}
		for max := 1; max < 60; max++ {
			if got := cappedText(text, max); !utf8.ValidString(got) {
				t.Errorf("%q max %d: invalid UTF-8 %q", unit, max, got)
			}
		}
	}
}

func TestPrimeTemplateNameRuleMatchesTheTemplateLoader(t *testing.T) {
	for _, n := range []string{"prime", "work", "git-brief", "a_b", "0x", "Work", "-x", "a b", "a/b", "../x", "x.tmpl", ""} {
		cfg := session.Config{PrimeTemplate: n}
		want := n
		if !ctxtmpl.ValidName(n) {
			want = "prime"
		}
		if n == "" {
			want = "prime"
		}
		if got := cfg.PrimeTemplateName(); got != want {
			t.Errorf("%q: session says %q, the loader's rule says %q", n, got, want)
		}
	}
}

func TestGuardDirsDoesNotChdir(t *testing.T) {
	t.Setenv("MIND_PALACE_CONFIG", "")
	t.Setenv("PLAN_CONFIG", "")
	t.Chdir(t.TempDir())
	repo := t.TempDir()
	t.Setenv("HOME", repo)
	before, _ := os.Getwd()
	dirs := New().guardDirs(repo)
	if !strings.HasPrefix(dirs.Plans, repo) || !strings.HasPrefix(dirs.Stories, repo) {
		t.Errorf("dirs = %+v, want them under %s", dirs, repo)
	}
	if after, _ := os.Getwd(); after != before {
		t.Errorf("working directory changed: %q -> %q", before, after)
	}
}

func TestStatusReviewDoesNotChdir(t *testing.T) {
	t.Chdir(t.TempDir())
	root := finishedStoryDir(t)
	before, _ := os.Getwd()
	in := `{"hook_event_name":"UserPromptSubmit","cwd":` + strconv.Quote(root) + `}`
	r := hookRun(t, in)
	if r.code != 0 || !strings.Contains(r.stdout, "additionalContext") {
		t.Fatalf("got %+v, want the review for the payload's cwd", r)
	}
	if after, _ := os.Getwd(); after != before {
		t.Errorf("working directory changed: %q -> %q", before, after)
	}
}

func TestGuardDirsAnchorsRelativeConfigToPayloadCwd(t *testing.T) {
	t.Chdir(t.TempDir())
	repo := t.TempDir()
	t.Setenv("HOME", repo)
	t.Setenv("PLAN_CONFIG", "")
	if err := os.WriteFile(filepath.Join(repo, "custom.yaml"), []byte("plans:\n  dir: cp\nstories:\n  dir: cs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MIND_PALACE_CONFIG", "custom.yaml")
	dirs := New().guardDirs(repo)
	if dirs.Plans != filepath.Join(repo, "cp") || dirs.Stories != filepath.Join(repo, "cs") {
		t.Errorf("dirs = %+v, want cp and cs under %s", dirs, repo)
	}
}

func TestInitInAnchorsRelativeDirsToDir(t *testing.T) {
	t.Chdir(t.TempDir())
	repo := t.TempDir()
	t.Setenv("HOME", repo)
	t.Setenv("MIND_PALACE_CONFIG", "")
	t.Setenv("PLAN_CONFIG", "")
	app := New()
	app.plansDir, app.storiesDir = "pp", "ss"
	if err := app.initIn(t.Context(), repo); err != nil {
		t.Fatal(err)
	}
	defer app.close()
	if app.cfg.Plans.Dir != filepath.Join(repo, "pp") || app.cfg.Stories.Dir != filepath.Join(repo, "ss") {
		t.Errorf("dirs = %q %q", app.cfg.Plans.Dir, app.cfg.Stories.Dir)
	}
}
