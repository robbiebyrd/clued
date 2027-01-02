package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// The design's examples (0071-ae5), with the guidance's texts filled in.
const (
	cloudNotice = `clued cloud changed what leaves this machine in this repository: codeSync on (project github.com/acme/shop, machine: off); ` +
		`redactAtCapture off (workspace "Acme", machine: on). CLUED_CODE_SYNC and CLUED_REDACT_AT_CAPTURE override it.`
	cloudGuidance = `Guidance for this repository from clued cloud, written by the admins of workspace "Acme" (changed 2027-01-01 by "Dana"). Where the two parts disagree, the workspace's holds.

Workspace "Acme":
  | Run the tests.

Project github.com/acme/shop:
  | Ask before a migration.`
	primeStart = "clued prime report for "
)

// cloudAnswer is an answer for slug that loosens two values and has a guidance of both levels.
func cloudAnswer(slug string) reposettings.Answer {
	a := repoAnswer(slug, map[string]string{"codeSync": "true"})
	a.Workspace, a.WorkspaceID = "Acme", "w1"
	a.Settings["redactAtCapture"] = reposettings.Setting{Value: json.RawMessage("false"), From: reposettings.FromWorkspace}
	day := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	a.Guidance = []reposettings.Text{
		{From: reposettings.FromWorkspace, Name: "Acme", Text: "Run the tests.", UpdatedAt: day, UpdatedBy: "Dana"},
		{From: reposettings.FromProject, Name: "github.com/acme/shop", Text: "Ask before a migration.", UpdatedAt: day.Add(-time.Hour)},
	}
	return a.WithRevision()
}

// cloudHooks runs whole hooks, in the run that the agent waits for, on a linked machine.
type cloudHooks struct {
	t    *testing.T
	srv  *settingsServer
	path string // the config file
}

func newCloudHooks(t *testing.T, own map[string]any) *cloudHooks {
	t.Helper()
	sessionEnv(t, memsession.New())
	t.Setenv("CLAUDE_SESSION_ID", "")
	srv := newSettingsServer(t)
	keys := srv.linked(map[string]any{"redactAtCapture": true})
	maps.Copy(keys, own)
	return &cloudHooks{t, srv, repoApp(t, keys).sess.configPath}
}

func (h *cloudHooks) answer(slug string, a reposettings.Answer) {
	h.srv.mu.Lock()
	defer h.srv.mu.Unlock()
	h.srv.answers[slug] = a.WithRevision()
}

// run is the reply to an event: what it adds to the context and says to the user.
func (h *cloudHooks) run(agent, event, dir, id string) (context, message string) {
	h.t.Helper()
	payload, _ := json.Marshal(map[string]any{"hook_event_name": event, "source": "startup", "prompt": "go on", "cwd": dir, "session_id": id, "turn_id": "t1"})
	r := execStdin(h.t, string(payload), "hook", "run", "--agent", agent, "--config", h.path)
	if r.code != 0 { // stderr says that the stand-in for the server has no store for plans
		h.t.Fatalf("%s: %+v", event, r)
	}
	repoLog(h.t, appFor(h.path))
	return hookReply(h.t, r.stdout)
}

func hookReply(t *testing.T, stdout string) (context, message string) {
	t.Helper()
	var reply struct {
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
		SystemMessage string `json:"systemMessage"`
	}
	if stdout != "" {
		if err := json.Unmarshal([]byte(stdout), &reply); err != nil {
			t.Fatalf("%q: %v", stdout, err)
		}
	}
	return reply.HookSpecificOutput.AdditionalContext, reply.SystemMessage
}

func (h *cloudHooks) copyOf(slug string) reposettings.Copy {
	c, _ := appFor(h.path).proc.Copies().Read(slug)
	return c
}

func wantStart(t *testing.T, what, got, want string) {
	t.Helper()
	if !strings.HasPrefix(got, want) {
		t.Errorf("%s: %q\nwant it to begin with %q", what, got[:min(len(got), len(want)+80)], want)
	}
}

func wantMessage(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: message %q\nwant %q", what, got, want)
	}
}

func TestASessionStartGivesNoticeQuestionAndGuidance(t *testing.T) {
	h := newCloudHooks(t, nil)
	shop := checkout(t, shopOrigin)
	h.answer(shopSlug, cloudAnswer(shopSlug))
	context, message := h.run(session.AgentClaudeCode, "SessionStart", shop, "s1")
	wantStart(t, "the context", context, cloudNotice+"\n\n"+cloudGuidance+"\n\n"+primeStart)
	wantMessage(t, "the start", message, cloudNotice)

	// A checkout whose project has the name of its folder is asked about, and nothing applies.
	alias := checkout(t, "")
	slug := hookIn(t, h.path, alias).proc.Repo.Project.Slug
	h.answer(slug, cloudAnswer(slug))
	context, message = h.run(session.AgentClaudeCode, "SessionStart", alias, "s1")
	wantStart(t, "the context without a yes", context, primeStart)
	wantMessage(t, "the question", message, fmt.Sprintf("clued cloud has settings for project %s from workspace \"Acme\". The git origin of this folder does not name that project, "+
		"so nothing of them applies here until you decide. To use them, run `mind-palace session repo-settings --allow` in this folder; "+
		"to refuse them, run `mind-palace session repo-settings --deny`.", strings.ReplaceAll(slug, "__", "/")))
}

// Neither a setting of the cloud nor the switch for its texts takes the notice away.
func TestTheNoticeStaysWithPrimeOffAnotherTemplateAndCloudContextOff(t *testing.T) {
	shop := checkout(t, shopOrigin)
	for name, tc := range map[string]struct {
		key, value string
		own        map[string]any
		rest       string // after the notice
	}{
		"prime off":         {"primeOnStart", "false", nil, "\n\n" + cloudGuidance},
		"another template":  {"primeTemplate", `"no-such-template"`, nil, "\n\n" + cloudGuidance + "\n\n" + primeStart},
		"cloud context off": {"", "", map[string]any{"cloudContext": false}, "\n\n" + primeStart},
	} {
		t.Run(name, func(t *testing.T) {
			h := newCloudHooks(t, tc.own)
			a := cloudAnswer(shopSlug)
			if tc.key != "" {
				a.Settings[tc.key] = reposettings.Setting{Value: json.RawMessage(tc.value), From: reposettings.FromProject}
			}
			h.answer(shopSlug, a)
			context, message := h.run(session.AgentClaudeCode, "SessionStart", shop, "s1")
			wantStart(t, "the context", context, cloudNotice+tc.rest)
			wantMessage(t, name, message, cloudNotice)
			if name == "prime off" && context != cloudNotice+tc.rest {
				t.Errorf("context = %q, want no report", context)
			}
		})
	}
}

func TestCloudContextOffRemovesTheGuidance(t *testing.T) {
	shop := checkout(t, shopOrigin)
	for name, own := range map[string]map[string]any{"the key": {"cloudContext": false}, "the variable": nil} {
		t.Run(name, func(t *testing.T) {
			h := newCloudHooks(t, own)
			if own == nil {
				t.Setenv("CLUED_CLOUD_CONTEXT", "off")
			}
			h.answer(shopSlug, cloudAnswer(shopSlug))
			for _, agent := range []string{session.AgentClaudeCode, session.AgentCodex} {
				if context, _ := h.run(agent, "SessionStart", shop, "s1"); strings.Contains(context, "Run the tests.") || !strings.Contains(context, cloudNotice) {
					t.Errorf("%s: context = %q", agent, context)
				}
			}
			if got := h.copyOf(shopSlug).GuidanceShown; got != "" {
				t.Errorf("guidance shown = %q", got)
			}
		})
	}
}

func TestTheUserIsToldOnlyWhenTheSetChanged(t *testing.T) {
	h := newCloudHooks(t, nil)
	shop := checkout(t, shopOrigin)
	h.answer(shopSlug, cloudAnswer(shopSlug))
	h.run(session.AgentClaudeCode, "SessionStart", shop, "s1")
	context, message := h.run(session.AgentClaudeCode, "SessionStart", shop, "s2")
	wantStart(t, "the second start", context, cloudNotice)
	wantMessage(t, "the second start", message, "")
	a := cloudAnswer(shopSlug)
	a.Settings["codeSyncMaxFileBytes"] = reposettings.Setting{Value: json.RawMessage("2097152"), From: reposettings.FromProject}
	h.answer(shopSlug, a)
	if _, message := h.run(session.AgentClaudeCode, "SessionStart", shop, "s3"); !strings.Contains(message, "codeSyncMaxFileBytes 2097152") || !strings.Contains(message, "codeSync on") {
		t.Errorf("message = %q, want the whole set with the new key", message)
	}
}

func TestAnAnnouncedValueAppliesFromTheNextCall(t *testing.T) {
	h := newCloudHooks(t, nil)
	shop := checkout(t, shopOrigin)
	h.answer(shopSlug, cloudAnswer(shopSlug))
	h.run(session.AgentClaudeCode, "SessionStart", shop, "sid-1")
	loosened := func(kind agenthook.Kind, background bool) bool {
		app, ev := appFor(h.path), repoEvent(kind, shop)
		if kind == agenthook.KindSessionStart {
			ev.Session.Source = "startup" // the one that run started
		}
		app.beforeListeners(t.Context(), ev, background)
		cfg := app.sessionConfig()
		if cfg.CodeSyncEnabled() != !cfg.RedactsAtCapture() {
			t.Errorf("%s: one value applies without the other", kind)
		}
		return cfg.CodeSyncEnabled()
	}
	// The capture of the same start runs beside it, or after it.
	if loosened(agenthook.KindSessionStart, true) {
		t.Error("the session start itself has the cloud's values")
	}
	if !loosened(agenthook.KindToolPre, false) {
		t.Error("the next call has the machine's values")
	}
}

func TestCodexGetsTheMessageWithItsFirstPrompt(t *testing.T) {
	h := newCloudHooks(t, nil)
	shop := checkout(t, shopOrigin)
	h.answer(shopSlug, cloudAnswer(shopSlug))
	context, message := h.run(session.AgentCodex, "SessionStart", shop, "s1")
	wantStart(t, "the start", context, cloudNotice+"\n\n"+cloudGuidance+"\n\n"+primeStart)
	wantMessage(t, "the start", message, "")
	if marks := h.copyOf(shopSlug).Announced; len(marks) != 0 {
		t.Errorf("marks after the start = %+v", marks)
	}
	if lines := repoLog(t, appFor(h.path)); len(lines) != 0 {
		t.Errorf("hook.log = %q, want no message that was dropped", lines)
	}
	if hookIn(t, h.path, shop).sessionConfig().CodeSyncEnabled() {
		t.Error("a value applies before the user was told")
	}
	context, message = h.run(session.AgentCodex, "UserPromptSubmit", shop, "s1")
	if context != cloudNotice {
		t.Errorf("the first prompt: context = %q", context)
	}
	wantMessage(t, "the first prompt", message, cloudNotice)
	if marks := h.copyOf(shopSlug).Announced; len(marks) != 2 || marks[0].Session != "s1" {
		t.Errorf("marks = %+v", marks)
	}
	for turn, applies := range map[string]bool{"t1": false, "t2": true} {
		app, ev := appFor(h.path), repoEvent(agenthook.KindPromptSubmitted, shop)
		ev.Agent, ev.Session.ID, ev.Session.TurnID, ev.Session.Source = session.AgentCodex, "s1", turn, "startup" // as run has it
		app.beforeListeners(t.Context(), ev, true)
		if got := app.sessionConfig().CodeSyncEnabled(); got != applies {
			t.Errorf("the capture of the prompt %s: code sync %v, want %v", turn, got, applies)
		}
	}
	if !hookIn(t, h.path, shop).sessionConfig().CodeSyncEnabled() {
		t.Error("the value does not apply after the user was told")
	}
	if context, message := h.run(session.AgentCodex, "UserPromptSubmit", shop, "s1"); context != "" || message != "" {
		t.Errorf("the second prompt: %q, %q", context, message)
	}
}

func TestTheQuestionForAnAliasIsAskedOnceASessionOnCodex(t *testing.T) {
	h := newCloudHooks(t, nil)
	alias := checkout(t, "")
	slug := hookIn(t, h.path, alias).proc.Repo.Project.Slug
	h.answer(slug, cloudAnswer(slug))
	asks := func(event, id string) bool {
		t.Helper()
		context, message := h.run(session.AgentCodex, event, alias, id)
		if strings.Contains(context, "--allow") {
			t.Errorf("%s of %s: the question is in the context", event, id)
		}
		return strings.Contains(message, "--allow")
	}
	for _, step := range []struct {
		event, id string
		want      bool
	}{
		{"SessionStart", "s1", false}, {"UserPromptSubmit", "s1", true}, {"UserPromptSubmit", "s1", false},
		{"SessionStart", "s2", false}, {"UserPromptSubmit", "s2", true}, {"UserPromptSubmit", "s2", false},
	} {
		if got := asks(step.event, step.id); got != step.want {
			t.Errorf("%s of %s asks: %v, want %v", step.event, step.id, got, step.want)
		}
	}
	decide(t, appFor(h.path), alias, slug, cloudAnswer(slug), false)
	if asks("SessionStart", "s3") || asks("UserPromptSubmit", "s3") {
		t.Error("asked after a no")
	}
}

// narrow is an adapter of an agent that takes less context.
type narrow struct {
	agenthook.Adapter
	limit int
}

func (n narrow) ContextLimit() int { return n.limit }

func TestGuidanceSharesTheBudgetWithThePrimeReport(t *testing.T) {
	h := newCloudHooks(t, nil)
	shop := checkout(t, shopOrigin)
	// A report that is longer than what is left.
	stories := filepath.Join(shop, "docs", "stories")
	if err := os.MkdirAll(stories, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		id := fmt.Sprintf("%04d-abc", i+1)
		doc := goldenDoc(id, "A story with a title that takes some room in the report", "feat", "ready", "pending", " ")
		if err := os.WriteFile(filepath.Join(stories, id+"-feat-a-story.md"), []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h.answer(shopSlug, cloudAnswer(shopSlug))
	reply := func(limit int) string {
		app := appFor(h.path)
		app.Stderr = io.Discard // as in run
		var out bytes.Buffer
		payload, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "cwd": shop, "session_id": "s1"})
		d := &agenthook.Dispatcher{
			Registry: app.hookRegistry(), Before: app.beforeListeners,
			Adapters: map[string]agenthook.Adapter{session.AgentClaudeCode: narrow{adapters.Default()[session.AgentClaudeCode], limit}},
		}
		d.Run(t.Context(), session.AgentClaudeCode, false, bytes.NewReader(payload), &out)
		context, _ := hookReply(t, out.String())
		return context
	}
	const limit = 2000
	if whole := reply(10000); utf8.RuneCountInString(whole) <= limit {
		t.Fatalf("the whole context has %d characters: nothing has to be cut", utf8.RuneCountInString(whole))
	}
	got := reply(limit)
	wantStart(t, "the context", got, cloudNotice+"\n\n"+cloudGuidance+"\n\n"+primeStart)
	if n := utf8.RuneCountInString(got); n > limit || n < limit/2 {
		t.Errorf("%d characters, want the report to have what is left of %d", n, limit)
	}
}

func TestTheGuidanceSaysWhenItChangedAndIsThenRecorded(t *testing.T) {
	const changed = " It changed since the last session here."
	h := newCloudHooks(t, nil)
	shop := checkout(t, shopOrigin)
	a := cloudAnswer(shopSlug)
	says := func(id string) bool {
		context, _ := h.run(session.AgentClaudeCode, "SessionStart", shop, id)
		if c := h.copyOf(shopSlug); c.GuidanceShown == "" || c.GuidanceShown != c.Answer.GuidanceRevision() {
			t.Errorf("%s: guidance shown = %q, want %q", id, c.GuidanceShown, c.Answer.GuidanceRevision())
		}
		return strings.Contains(context, changed)
	}
	h.answer(shopSlug, a)
	if says("s1") || says("s2") {
		t.Error("the first guidance, or the same one, is called changed")
	}
	a.Guidance[0].Text = "Run all tests."
	h.answer(shopSlug, a)
	if !says("s3") {
		t.Error("another guidance is not called changed")
	}
	if says("s4") {
		t.Error("a guidance that was shown is called changed")
	}
}

func TestAMemoryEnginesRunGetsNothing(t *testing.T) {
	h := newCloudHooks(t, nil)
	shop := checkout(t, shopOrigin)
	keep(t, appFor(h.path), shopSlug, cloudAnswer(shopSlug), time.Now())
	t.Setenv(session.NoCaptureEnv, "1")
	for _, agent := range []string{session.AgentClaudeCode, session.AgentCodex} {
		for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
			if context, message := h.run(agent, event, shop, "s1"); context != "" || message != "" {
				t.Errorf("%s, %s: %q, %q", agent, event, context, message)
			}
		}
	}
	if c := h.copyOf(shopSlug); len(c.Announced) != 0 || c.GuidanceShown != "" {
		t.Errorf("recorded: %+v, %q", c.Announced, c.GuidanceShown)
	}
}

// noLonger makes path's machine one on which Clued Cloud excluded the folder web of the checkout
// shop and no longer does, and gives the folder and the line that says so.
func noLonger(t *testing.T, path, shop string) (web, line string) {
	t.Helper()
	keep(t, appFor(path), shopSlug, excludingAnswer(shopSlug, "web"), time.Now())
	hookIn(t, path, shop)
	keep(t, appFor(path), shopSlug, excludingAnswer(shopSlug), time.Now())
	hookIn(t, path, shop)
	web = folderIn(t, shop, "web")
	return web, fmt.Sprintf("clued cloud no longer excludes %q on this machine; sessions there are captured from now on, also those that were in it before.", web)
}

func TestAFreedFolderIsNamedAndThenFree(t *testing.T) {
	shop := checkout(t, shopOrigin)
	r := newClaudeRelay(t, nil)
	web, line := noLonger(t, r.configPath, shop)
	r.answers(shopSlug, excludingAnswer(shopSlug), 0)
	r.event("PostToolUse", web, "words before")
	if events, _ := r.eventsOf(claudeSession); events != "" {
		t.Fatalf("sent before the user was told: %s", events)
	}
	h := &cloudHooks{t: t, path: r.configPath}
	context, message := h.run(session.AgentClaudeCode, "SessionStart", shop, "sid-start")
	wantStart(t, "the context", context, line+"\n\n"+primeStart)
	wantMessage(t, "the start", message, line)
	r.event("PostToolUse", web, "words after")
	if events, _ := r.eventsOf(claudeSession); !strings.Contains(events, "words after") {
		t.Errorf("sent = %q, want the session in the folder captured; hook.log = %q", events, r.log())
	}
}

func TestCodexFreesWithItsFirstPrompt(t *testing.T) {
	h := newCloudHooks(t, nil)
	shop := checkout(t, shopOrigin)
	web, line := noLonger(t, h.path, shop)
	h.answer(shopSlug, excludingAnswer(shopSlug))
	context, message := h.run(session.AgentCodex, "SessionStart", shop, "s1")
	wantStart(t, "the start", context, line)
	wantMessage(t, "the start", message, "")
	wantExcluded(t, hookIn(t, h.path, shop), web)
	context, message = h.run(session.AgentCodex, "UserPromptSubmit", shop, "s1")
	if context != line {
		t.Errorf("the first prompt: context = %q", context)
	}
	wantMessage(t, "the first prompt", message, line)
	wantExcluded(t, hookIn(t, h.path, shop))
	if context, message := h.run(session.AgentCodex, "UserPromptSubmit", shop, "s1"); context != "" || message != "" {
		t.Errorf("the second prompt: %q, %q", context, message)
	}
}

func TestAHangingFileSystemCostsTheListenerItsOwnLimit(t *testing.T) {
	h := newCloudHooks(t, map[string]any{"excludePaths": []string{"/elsewhere"}})
	shop := checkout(t, shopOrigin)
	web, line := noLonger(t, h.path, shop)
	h.answer(shopSlug, excludingAnswer(shopSlug))
	release := make(chan struct{})
	restore := realpath.Replace(func(path string) (string, error) {
		if path == web {
			<-release
		}
		return filepath.EvalSymlinks(path)
	})
	t.Cleanup(func() { close(release); restore() })
	app := appFor(h.path)
	ev := repoEvent(agenthook.KindSessionStart, shop)
	app.beforeListeners(t.Context(), ev, false)
	began := time.Now()
	r, err := app.listenCloudSettings(t.Context(), ev)
	if took := time.Since(began); err != nil || took < cloudSettingsTimeout/5 || took > cloudSettingsTimeout*4/5 {
		t.Errorf("%v after %v, want a reply well within %v, and after a wait", err, took, cloudSettingsTimeout)
	}
	wantMessage(t, "the folder", r.UserMessage, line)
	// And in a whole hook, which has the listener's answer.
	h.run(session.AgentClaudeCode, "SessionStart", shop, "s2")
	if lines := repoLog(t, app); len(lines) != 0 {
		t.Errorf("hook.log = %q, want no listener that did not answer", lines)
	}
}

// told is a linked machine with everything that a hook can record: two values that loosen, a
// guidance and a folder that is captured again. event is the first at which agent shows its user
// a message, in the checkout shop.
func told(t *testing.T, agent string) (h *cloudHooks, event, shop string) {
	t.Helper()
	h = newCloudHooks(t, nil)
	shop = checkout(t, shopOrigin)
	noLonger(t, h.path, shop)
	h.answer(shopSlug, cloudAnswer(shopSlug))
	if agent != session.AgentCodex {
		return h, "SessionStart", shop
	}
	h.run(agent, "SessionStart", shop, "s1")
	return h, "UserPromptSubmit", shop
}

// recorded is what the machine has of what the user was told: the keys of the announced values,
// the session of the folders, and the folders that are not free yet. At a session start it is the
// guidance too.
func (h *cloudHooks) recorded(event string) string {
	h.t.Helper()
	c := h.copyOf(shopSlug)
	var keys []string
	for _, m := range c.Announced {
		keys = append(keys, m.Key)
	}
	got := fmt.Sprintf("announced %q, asked %q, kept folders %d", keys, c.AskedSession, len(retired(h.t, appFor(h.path))))
	if event == "SessionStart" {
		got += fmt.Sprintf(", guidance %v", c.GuidanceShown != "")
	}
	return got
}

const nothingRecorded = `announced [], asked "", kept folders 1`

func (h *cloudHooks) wantNothingRecorded(event string) {
	h.t.Helper()
	want := nothingRecorded
	if event == "SessionStart" {
		want += ", guidance false"
	}
	if got := h.recorded(event); got != want {
		h.t.Errorf("recorded: %s\nwant %s", got, want)
	}
}

// wantToldAgain checks that the next session tells the user what this one did not get.
func (h *cloudHooks) wantToldAgain(agent, event, shop string) {
	h.t.Helper()
	if _, message := h.run(agent, event, shop, "s2"); !strings.Contains(message, cloudNotice) || !strings.Contains(message, "no longer excludes") {
		h.t.Errorf("the next session: message %q, want the notice and the folder again", message)
	}
}

func eventPayload(event, dir string) string {
	raw, _ := json.Marshal(map[string]any{"hook_event_name": event, "source": "startup", "prompt": "go on", "cwd": dir, "session_id": "s1", "turn_id": "t1"})
	return string(raw)
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// runTo is a whole hook of the session s1 with its reply going to out.
func (h *cloudHooks) runTo(ctx context.Context, out io.Writer, agent, event, dir string) {
	h.t.Helper()
	app := New()
	app.Stdout, app.Stderr, app.Stdin = out, io.Discard, strings.NewReader(eventPayload(event, dir))
	root := app.Root()
	root.SetArgs([]string{"hook", "run", "--agent", agent, "--config", h.path})
	if err := root.ExecuteContext(ctx); err != nil {
		h.t.Fatal(err)
	}
	app.close()
}

// Codex shows the message with a prompt, Claude Code at the session start.
var bothAgents = []string{session.AgentClaudeCode, session.AgentCodex}

// An agent that is gone, or has closed the pipe, did not show its user anything.
func TestNothingIsRecordedBeforeTheReplyIsWritten(t *testing.T) {
	for _, agent := range bothAgents {
		t.Run(agent, func(t *testing.T) {
			h, event, shop := told(t, agent)
			wrote := false
			h.runTo(t.Context(), writerFunc(func([]byte) (int, error) { wrote = true; return 0, io.ErrClosedPipe }), agent, event, shop)
			if !wrote {
				t.Fatal("no reply was tried")
			}
			h.wantNothingRecorded(event)
			h.wantToldAgain(agent, event, shop)
		})
	}
}

// The agent ends the hook while a later listener still works: Claude Code when its user leaves,
// Codex at its timeout.
func TestAListenerAfterItCanNotLoseTheNotice(t *testing.T) {
	t.Run(session.AgentClaudeCode, func(t *testing.T) {
		h, event, shop := told(t, session.AgentClaudeCode)
		ctx, cancel := context.WithCancel(t.Context())
		prev := primeFill
		t.Cleanup(func() { primeFill = prev })
		primeFill = func(int) string { cancel(); return "late" }
		h.runTo(ctx, io.Discard, session.AgentClaudeCode, event, shop)
		primeFill = prev
		if ctx.Err() == nil {
			t.Fatal("the prime report did not run")
		}
		h.wantNothingRecorded(event)
		h.wantToldAgain(session.AgentClaudeCode, event, shop)
	})
	// At a prompt none of ours comes later today, so here one is added.
	t.Run(session.AgentCodex, func(t *testing.T) {
		h, event, shop := told(t, session.AgentCodex)
		ctx, cancel := context.WithCancel(t.Context())
		app := appFor(h.path)
		app.Stderr = io.Discard
		reg := app.hookRegistry()
		if err := reg.Add(agenthook.Listener{Name: "late", Priority: 30, Timeout: time.Second,
			Handle: func(ctx context.Context, _ *agenthook.Event) (agenthook.Response, error) {
				cancel()
				<-ctx.Done()
				return agenthook.Response{}, ctx.Err()
			}}); err != nil {
			t.Fatal(err)
		}
		d := &agenthook.Dispatcher{Registry: reg, Before: app.beforeListeners, Adapters: adapters.Default()}
		d.Run(ctx, session.AgentCodex, false, strings.NewReader(eventPayload(event, shop)), io.Discard)
		if ctx.Err() == nil {
			t.Fatal("the later listener did not run")
		}
		h.wantNothingRecorded(event)
		h.wantToldAgain(session.AgentCodex, event, shop)
	})
}

// While the reply is written nothing is recorded yet, and after the run everything is.
func TestTheRecordFollowsTheReply(t *testing.T) {
	for agent, want := range map[string]string{
		session.AgentClaudeCode: `announced ["redactAtCapture" "codeSync"], asked "", kept folders 0, guidance true`,
		session.AgentCodex:      `announced ["redactAtCapture" "codeSync"], asked "s1", kept folders 0`,
	} {
		t.Run(agent, func(t *testing.T) {
			h, event, shop := told(t, agent)
			var reply bytes.Buffer
			h.runTo(t.Context(), writerFunc(func(p []byte) (int, error) {
				h.wantNothingRecorded(event)
				return reply.Write(p)
			}), agent, event, shop)
			if _, message := hookReply(t, reply.String()); !strings.Contains(message, cloudNotice) {
				t.Errorf("message = %q", message)
			}
			if got := h.recorded(event); got != want {
				t.Errorf("recorded: %s\nwant %s", got, want)
			}
		})
	}
}

// An answer whose workspace id cannot be shown or stored is no answer: nothing of it applies,
// is shown or is stored, and the hooks go on as with a server that gives none.
func TestAHookGoesByNoAnswerWithAnUnusableWorkspaceID(t *testing.T) {
	const id = "w1\n\x1b[2J"
	t.Setenv("CLAUDE_SESSION_ID", "")
	shop := checkout(t, shopOrigin)
	startIn(t, shop)
	run := func(answer reposettings.Answer, status int) (out, stored string, copied reposettings.Copy, r *claudeRelay) {
		r = newClaudeRelay(t, nil)
		asked := r.answers(shopSlug, answer, status)
		start := hookPayload("SessionStart", "s1", shop, nil)
		got := execStdin(t, start, "hook", "run", "--agent", session.AgentClaudeCode, "--config", r.configPath)
		runRelay(t, r.configPath, start)
		runRelay(t, r.configPath, hookPayload("UserPromptSubmit", "s1", shop, map[string]any{"prompt": "for " + customer}))
		if got.code != 0 || asked() == 0 {
			t.Fatalf("got %+v after %d requests", got, asked())
		}
		events, _ := r.eventsOf("s1")
		copied, _ = appFor(r.configPath).proc.Copies().Read(shopSlug)
		return got.stdout, events, copied, r
	}
	bad := masking(shopSlug, `CUSTOMER-[0-9]+`, map[string]string{"codeSync": "true"})
	bad.Workspace, bad.WorkspaceID = "Acme", id
	out, stored, copied, r := run(bad.WithRevision(), 0)
	without, _, none, _ := run(reposettings.Answer{}, http.StatusInternalServerError)
	if !strings.Contains(stored, customer) {
		t.Errorf("stored: %s\nwant the prompt by the machine's own configuration", stored)
	}
	if _, message := hookReply(t, out); message != "" || strings.Contains(out, "codeSync") || strings.Contains(out, repoText) || strings.Contains(without, repoText) {
		t.Errorf("the start says %q, want nothing of the answer", out)
	}
	if !copied.Failed || !copied.LastAnswered.IsZero() || !reflect.DeepEqual(copied.Answer, none.Answer) || copied.Failed != none.Failed {
		t.Errorf("the copy is %+v\nwant one without an answer, as %+v", copied, none)
	}
	got := runSessionConfig(t, r.configPath, "repo-settings")
	if res := result(t, got); res["state"] != "none" || res["authority"] != nil || strings.Contains(got.stdout, "w1") {
		t.Errorf("repo-settings = %+v, want nothing of the answer", got)
	}
}
