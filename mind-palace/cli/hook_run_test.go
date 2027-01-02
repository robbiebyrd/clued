package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
	"github.com/robbiebyrd/clued/mind-palace/hookguard"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/repocall"
)

// codexRun runs `hook run --agent codex` with the payload on stdin.
func codexRun(t *testing.T, stdin string, args ...string) run {
	t.Helper()
	return execStdin(t, stdin, append([]string{"hook", "run", "--agent", "codex"}, args...)...)
}

func TestHookRunCodex(t *testing.T) {
	sessionEnv(t, nil)
	root := finishedStoryDir(t)

	// An apply_patch that creates a plan is denied, in Codex's shape.
	patch := "*** Begin Patch\n*** Add File: docs/plans/0009-abc-impl-new.md\n+# New\n*** End Patch"
	payload, _ := json.Marshal(map[string]any{
		"session_id": "sess-codex-1", "turn_id": "t1", "cwd": root, "hook_event_name": "PreToolUse",
		"tool_name": "apply_patch", "tool_input": map[string]any{"command": patch}, "tool_use_id": "call_1",
	})
	r := codexRun(t, string(payload))
	if r.code != 0 {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var deny struct {
		HookSpecificOutput struct {
			HookEventName            string `json:"hookEventName"`
			PermissionDecision       string `json:"permissionDecision"`
			PermissionDecisionReason string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &deny); err != nil {
		t.Fatalf("stdout %q: %v", r.stdout, err)
	}
	h := deny.HookSpecificOutput
	if h.HookEventName != "PreToolUse" || h.PermissionDecision != "deny" || !strings.Contains(h.PermissionDecisionReason, "plan_create") {
		t.Errorf("reply = %s", r.stdout)
	}

	// A patch that touches nothing managed gets no opinion.
	other, _ := json.Marshal(map[string]any{
		"session_id": "sess-codex-1", "cwd": root, "hook_event_name": "PreToolUse", "tool_name": "apply_patch",
		"tool_input": map[string]any{"command": "*** Begin Patch\n*** Add File: src/x.go\n+package x\n*** End Patch"},
	})
	if r := codexRun(t, string(other)); r.code != 0 || r.stdout != "" {
		t.Errorf("unmanaged patch: %+v", r)
	}

	// A SessionStart prints the prime report as context.
	t.Setenv("CLUED_PORT", "1")
	start, _ := json.Marshal(map[string]any{"session_id": "sess-codex-1", "cwd": t.TempDir(), "hook_event_name": "SessionStart", "source": "startup"})
	r = codexRun(t, string(start))
	var out struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout %q: %v", r.stdout, err)
	}
	if out.HookSpecificOutput.HookEventName != "SessionStart" || !strings.Contains(out.HookSpecificOutput.AdditionalContext, "clued prime report") {
		t.Errorf("reply = %s", r.stdout)
	}
}

// The listeners, their modes, kinds, priorities and timeouts are the
// design's table (0036-how); this pins it.
func TestHookRegistryHoldsTheDesignedListeners(t *testing.T) {
	type row struct {
		mode     agenthook.Mode
		kinds    []agenthook.Kind
		tools    []agenthook.ToolKind
		priority int
		timeout  time.Duration
		skip     bool
	}
	want := map[string]row{
		"write-guard":    {agenthook.Sync, []agenthook.Kind{"tool.pre"}, []agenthook.ToolKind{"file.write", "file.edit", "shell"}, 10, 2 * time.Second, false},
		"peer-guard":     {agenthook.Sync, []agenthook.Kind{"tool.pre"}, []agenthook.ToolKind{"file.write", "file.edit"}, 20, time.Second, true},
		"stop-guard":     {agenthook.Sync, []agenthook.Kind{"agent.stop"}, nil, 10, 2 * time.Second, true},
		"status-review":  {agenthook.Sync, []agenthook.Kind{"session.start", "prompt.submitted"}, nil, 10, 3 * time.Second, true},
		"cloud-settings": {agenthook.Sync, []agenthook.Kind{"session.start", "prompt.submitted"}, nil, 15, 500 * time.Millisecond, true},
		"prime":          {agenthook.Sync, []agenthook.Kind{"session.start"}, nil, 20, 4 * time.Second, true},
		"capture":        {agenthook.Background, nil, nil, 0, 10 * time.Second, true},
		"daemon-start":   {agenthook.Background, []agenthook.Kind{"session.start"}, nil, -10, 15 * time.Second, true},
		"context-warm": {agenthook.Background, []agenthook.Kind{"session.start", "prompt.submitted", "tool.post", "file.edited", "agent.stop", "cwd.changed"},
			nil, 10, 3 * time.Second, true},
		"old-markers":    {agenthook.Background, []agenthook.Kind{"session.start"}, nil, 15, 10 * time.Second, true},
		"codex-long-try": {agenthook.Background, nil, nil, 20, 80 * time.Second, true},
	}
	got := New().hookRegistry().All()
	if len(got) != len(want) {
		t.Fatalf("%d listeners, want %d", len(got), len(want))
	}
	for _, l := range got {
		w, ok := want[l.Name]
		if !ok {
			t.Errorf("unexpected listener %q", l.Name)
			continue
		}
		if l.Mode != w.mode || !slices.Equal(l.Kinds, w.kinds) || !slices.Equal(l.ToolKinds, w.tools) || l.Priority != w.priority || l.Timeout != w.timeout || l.SkipNoCapture != w.skip {
			t.Errorf("%s = %+v, want %+v", l.Name, l, w)
		}
	}
	for _, l := range got {
		if l.Name == "write-guard" && !slices.Equal(l.NativeTools["claude-code"], []string{"EnterPlanMode", "ExitPlanMode"}) {
			t.Errorf("write-guard native tools = %v", l.NativeTools)
		}
		// Claude Code's session start has its own script that starts the daemon.
		var agents []string
		if l.Name == "daemon-start" || l.Name == "codex-long-try" {
			agents = []string{"codex"}
		}
		if !slices.Equal(l.Agents, agents) {
			t.Errorf("%s agents = %v, want %v", l.Name, l.Agents, agents)
		}
	}
}

var everyKind = []agenthook.Kind{
	agenthook.KindSessionStart, agenthook.KindSessionEnd, agenthook.KindPromptSubmitted, agenthook.KindToolPre,
	agenthook.KindToolPost, agenthook.KindToolError, agenthook.KindPermissionRequest, agenthook.KindAgentStop,
	agenthook.KindSubagentStart, agenthook.KindSubagentStop, agenthook.KindCompactPre, agenthook.KindCompactPost,
	agenthook.KindNotification, agenthook.KindFileEdited, agenthook.KindModelRequest, agenthook.KindModelResponse,
	agenthook.KindOther, agenthook.KindCwdChanged, agenthook.KindWorktreeCreate, agenthook.KindWorktreeRemove,
	agenthook.KindAgentStopFailed, agenthook.KindAgentInterrupt, agenthook.KindPermissionDeny,
}

var everyToolKind = []agenthook.ToolKind{
	agenthook.ToolShell, agenthook.ToolFileRead, agenthook.ToolFileWrite, agenthook.ToolFileEdit, agenthook.ToolSearch,
	agenthook.ToolFetch, agenthook.ToolTask, agenthook.ToolMCP, agenthook.ToolOther,
}

// worstSyncDeadline is the longest total of the synchronous listeners'
// timeouts the registry selects for one event of agent, with the step before
// them that every event has (beforeListeners): the dispatcher runs them one
// after the other, so that is the longest the hook can take. It returns the
// event it found it for.
func worstSyncDeadline(reg *agenthook.Registry, agent string) (time.Duration, string) {
	var worst time.Duration
	var at string
	check := func(ev *agenthook.Event, label string) {
		sum := repocall.RenewTimeout
		for _, l := range reg.Select(ev, agenthook.Sync, false) {
			sum += l.Timeout
		}
		if sum > worst {
			worst, at = sum, label
		}
	}
	for _, k := range everyKind {
		check(&agenthook.Event{Agent: agent, Kind: k}, string(k))
		for _, tk := range everyToolKind {
			check(&agenthook.Event{Agent: agent, Kind: k, Tool: &agenthook.Tool{Kind: tk}}, string(k)+" with a "+string(tk)+" tool")
		}
		// A native tool name a listener names for the agent.
		for _, l := range reg.All() {
			for _, name := range l.NativeTools[agent] {
				check(&agenthook.Event{Agent: agent, Kind: k, Tool: &agenthook.Tool{Kind: agenthook.ToolOther, Name: name}}, string(k)+" with "+name)
			}
		}
	}
	return worst, at
}

// Codex kills a hook past its entry timeout (a fixed 10 s), so what a Codex
// event runs synchronously must fit it; a listener added later that pushes
// an event over fails here, not in a user's session. A session start takes
// 9.5 s (the step before the listeners 2 s, the status review 3 s, the listener that tells of
// the settings 0.5 s, prime 4 s). What the entry timeout leaves over the sum must also hold the
// launcher, the shim, the binary's start, decoding and the detach of the
// background run, so nothing more fits into a session start.
func TestCodexSyncDeadlinesFitTheEntryTimeout(t *testing.T) {
	worst, at := worstSyncDeadline(New().hookRegistry(), "codex")
	if worst > codex.EntryTimeout {
		t.Errorf("the synchronous listeners of %s add up to %v, over Codex's %v entry timeout", at, worst, codex.EntryTimeout)
	}
	if worst <= repocall.RenewTimeout {
		t.Error("no synchronous listener found: the check looks at nothing")
	}
	t.Logf("longest synchronous total for a Codex event: %v (%s)", worst, at)
}

func TestTheDeadlineCheckSeesAListenerThatPushesAnEventOver(t *testing.T) {
	reg := &agenthook.Registry{}
	for _, l := range New().hookRegistry().All() {
		if err := reg.Add(l); err != nil {
			t.Fatal(err)
		}
	}
	// The step before the listeners (2 s), status-review (3 s), cloud-settings (0.5 s) and prime (4 s) already fill a session start.
	err := reg.Add(agenthook.Listener{
		Name: "slow", Mode: agenthook.Sync, Priority: 30, Timeout: 4 * time.Second,
		Kinds:  []agenthook.Kind{agenthook.KindSessionStart},
		Handle: func(context.Context, *agenthook.Event) (agenthook.Response, error) { return agenthook.Response{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	worst, at := worstSyncDeadline(reg, "codex")
	if worst <= codex.EntryTimeout || at != "session.start" {
		t.Errorf("worst = %v at %q, want 13.5s at session.start", worst, at)
	}
}

// Claude Code has no such limit on a hook, but the same sums are worth a
// look: nothing selects more than a few seconds of synchronous work.
func TestClaudeCodeSyncDeadlinesAreReported(t *testing.T) {
	worst, at := worstSyncDeadline(New().hookRegistry(), "claude-code")
	t.Logf("longest synchronous total for a Claude Code event: %v (%s)", worst, at)
}

// The Codex hook starts the background run itself, detached, with the same
// payload; Claude Code's own async hook does not need it.
func TestHookRunCodexDetachesTheBackgroundRun(t *testing.T) {
	sessionEnv(t, nil)
	var mu sync.Mutex
	var gotArgs []string
	var gotPayload []byte
	calls := 0
	prev := detachSelf
	detachSelf = func(args []string, payload []byte) error {
		mu.Lock()
		defer mu.Unlock()
		calls++
		gotArgs, gotPayload = args, payload
		return nil
	}
	t.Cleanup(func() { detachSelf = prev })

	payload := `{"session_id":"s1","cwd":"` + t.TempDir() + `","hook_event_name":"Stop","last_assistant_message":"Done."}`
	if r := codexRun(t, payload); r.code != 0 || r.stdout != "" {
		t.Fatalf("got %+v", r)
	}
	if calls != 1 || !slices.Equal(gotArgs, []string{"hook", "run", "--agent", "codex", "--background"}) || string(gotPayload) != payload {
		t.Errorf("detached %d times with %v and %q", calls, gotArgs, gotPayload)
	}

	cfg := filepath.Join(t.TempDir(), "config.json")
	if r := codexRun(t, payload, "--config", cfg); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	if !slices.Equal(gotArgs, []string{"hook", "run", "--agent", "codex", "--background", "--config", cfg}) {
		t.Errorf("the config file is not handed on: %v", gotArgs)
	}

	// Claude Code runs its async hook itself; a run inside an engine's own
	// session captures nothing, so there is nothing to detach.
	calls = 0
	if r := hookRun(t, payload); r.code != 0 || calls != 0 {
		t.Errorf("claude-code detached: %+v, %d calls", r, calls)
	}
	t.Setenv("CLUED_NO_CAPTURE", "1")
	if r := codexRun(t, payload); r.code != 0 || calls != 0 {
		t.Errorf("an engine run detached: %+v, %d calls", r, calls)
	}
}

func TestHookRunReadsAtMostTheDaemonsBodyLimit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	big := `{"hook_event_name":"Stop","last_assistant_message":"` + strings.Repeat("x", agenthook.MaxPayload) + `"}`
	r := hookRun(t, big)
	if r.code != 0 || r.stdout != "" {
		t.Fatalf("got %+v", r.code)
	}
	if lines := hookLogLines(t); len(lines) != 1 || !strings.Contains(lines[0], "payload over") {
		t.Errorf("hook.log = %q", lines)
	}
	// Just under the limit is read whole (a notification: no listener
	// scans its message).
	ok := `{"hook_event_name":"Notification","message":"` + strings.Repeat("x", agenthook.MaxPayload-200) + `"}`
	if r := hookRun(t, ok); r.code != 0 || r.stdout != "" || len(hookLogLines(t)) != 1 {
		t.Errorf("a payload under the limit: code %d, stdout %d bytes, log %q", r.code, len(r.stdout), hookLogLines(t))
	}
}

// capturedEvents serves a daemon socket that keeps the events posted to it.
type capturedEvents struct {
	mu   sync.Mutex
	docs []map[string]any
}

func (c *capturedEvents) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var doc map[string]any
	if json.Unmarshal(body, &doc) == nil && r.URL.Path == "/event" {
		c.mu.Lock()
		c.docs = append(c.docs, doc)
		c.mu.Unlock()
	}
	w.WriteHeader(http.StatusOK)
}

func (c *capturedEvents) got() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.docs)
}

// memoryRuns replaces the detached `session memory run` with a recorder.
func memoryRuns(t *testing.T) *[][]string {
	t.Helper()
	var runs [][]string
	prev := startMemoryRun
	startMemoryRun = func(args []string) error { runs = append(runs, args); return nil }
	t.Cleanup(func() { startMemoryRun = prev })
	return &runs
}

func TestHookRunBackgroundCapturesToTheDaemonInLocalMode(t *testing.T) {
	configPath, _ := relayConfig(t, "", "")
	srv := &capturedEvents{}
	withConfig(t, configPath, map[string]any{"socketPath": fakeSocket(t, srv)})
	runs := memoryRuns(t)

	runRelay(t, configPath, hookEvent("PostToolUse", "sid-l1", ""))

	docs := srv.got()
	if len(docs) != 1 || docs[0]["session_id"] != "sid-l1" || docs[0]["hook_event_name"] != "PostToolUse" || docs[0]["clued_agent"] != "claude-code" || docs[0]["tool_name"] != "Bash" {
		t.Fatalf("daemon received %v, want the event with clued_agent", docs)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(configPath), "events.wal")); err == nil {
		t.Error("the WAL was written although the daemon took the event")
	}
	if len(*runs) != 0 {
		t.Errorf("memory runs = %v after a PostToolUse", *runs)
	}

	// A session's end and a compaction start the memory run; the checkpoint
	// differs from the note.
	runRelay(t, configPath, hookEvent("SessionEnd", "sid-l1", ""))
	runRelay(t, configPath, hookEvent("PreCompact", "sid-l1", ""))
	want := [][]string{
		{"session", "memory", "run", "--session", "sid-l1", "--cwd", "/work/alpha", "--quiet", "--delay", "10s"},
		{"session", "memory", "run", "--session", "sid-l1", "--cwd", "/work/alpha", "--quiet", "--checkpoint"},
	}
	if len(*runs) != 2 || !slices.Equal((*runs)[0], want[0]) || !slices.Equal((*runs)[1], want[1]) {
		t.Errorf("memory runs = %v, want %v", *runs, want)
	}
	if len(srv.got()) != 3 {
		t.Errorf("daemon received %d events, want 3", len(srv.got()))
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(configPath), "catchup")); err == nil {
		t.Error("a catch-up ran in local mode")
	}
}

func TestHookRunBackgroundMemoryRunHonoursTheOffSwitches(t *testing.T) {
	configPath, _ := relayConfig(t, "", "")
	srv := &capturedEvents{}
	withConfig(t, configPath, map[string]any{"socketPath": fakeSocket(t, srv)})
	runs := memoryRuns(t)

	t.Setenv("CLUED_MEMORY_ENGINE", "off")
	runRelay(t, configPath, hookEvent("SessionEnd", "sid-l2", ""))
	t.Setenv("CLUED_MEMORY_ENGINE", "")
	t.Setenv("CLUED_MEMORY", "off")
	runRelay(t, configPath, hookEvent("SessionEnd", "sid-l2", ""))
	if len(*runs) != 0 {
		t.Errorf("memory runs = %v with the engine or the session off", *runs)
	}
	docs := srv.got()
	if len(docs) != 2 || docs[1]["clued_memory"] != "off" || docs[0]["clued_memory"] != nil {
		t.Errorf("events = %v, want clued_memory off only on the second", docs)
	}
}

// Without a daemon the event waits in the write-ahead log the daemon replays.
func TestHookRunBackgroundBuffersInTheWALWhenNoDaemonListens(t *testing.T) {
	configPath, _ := relayConfig(t, "", "")
	memoryRuns(t)

	r := runRelay(t, configPath, hookEvent("PostToolUse", "sid-l3", ""))
	if r.stderr != "" {
		t.Errorf("stderr = %q", r.stderr)
	}
	wal := fileLines(t, filepath.Join(filepath.Dir(configPath), "events.wal"))
	if len(wal) != 1 || !strings.Contains(wal[0], `"session_id":"sid-l3"`) || !strings.Contains(wal[0], `"clued_agent":"claude-code"`) {
		t.Errorf("events.wal = %q", wal)
	}
	// The replay may be much later, so the line has the time of the event.
	var doc struct {
		At time.Time `json:"created_at"`
	}
	if err := json.Unmarshal([]byte(wal[0]), &doc); err != nil || time.Since(doc.At) > time.Minute || time.Since(doc.At) < 0 {
		t.Errorf("created_at = %v, %v; want the time of the event", doc.At, err)
	}
	if lines := fileLines(t, filepath.Join(filepath.Dir(configPath), hookLogName)); lines != nil {
		t.Errorf("hook.log = %q, want nothing: the WAL took the event", lines)
	}
}

func TestHookRunBackgroundCapturesCodexEventsWithTheirAgent(t *testing.T) {
	configPath, _ := relayConfig(t, "", "")
	srv := &capturedEvents{}
	withConfig(t, configPath, map[string]any{"socketPath": fakeSocket(t, srv)})
	memoryRuns(t)

	r := execStdin(t, `{"session_id":"cx1","cwd":"/work/alpha","hook_event_name":"Stop"}`, "hook", "run", "--agent", "codex", "--background", "--config", configPath)
	if r.code != 0 || r.stdout != "" {
		t.Fatalf("got %+v", r)
	}
	if docs := srv.got(); len(docs) != 1 || docs[0]["clued_agent"] != "codex" || docs[0]["session_id"] != "cx1" {
		t.Errorf("daemon received %v", docs)
	}
}

// The cache warms after file-changing tools only, not after every tool.
func TestHookRunBackgroundWarmsAfterFileChangingToolsOnly(t *testing.T) {
	srv := newRelayServer(t, memsession.New())
	configPath, _ := relayConfig(t, srv.srv.URL, relayToken)
	root, cachePath := warmProject(t, configPath)
	post := func(tool string) string {
		raw, _ := json.Marshal(map[string]any{"hook_event_name": "PostToolUse", "session_id": "sid-t", "cwd": root, "tool_name": tool,
			"tool_input": map[string]any{"file_path": filepath.Join(root, "a.go"), "command": "true"}})
		return string(raw)
	}
	runRelay(t, configPath, post("Read"))
	if _, err := os.Stat(cachePath); err == nil {
		t.Error("the cache was warmed after a Read")
	}
	runRelay(t, configPath, post("Edit"))
	if _, err := os.Stat(cachePath); err != nil {
		t.Errorf("the cache was not warmed after an Edit: %v", err)
	}
}

// Nothing a hook prints may be anything but the reply: the background run
// prints nothing and the sync run prints one JSON document.
func TestHookRunPrintsNothingButTheReply(t *testing.T) {
	sessionEnv(t, nil)
	root := finishedStoryDir(t)
	in := `{"hook_event_name":"PreToolUse","tool_name":"Write","cwd":"` + root + `","tool_input":{"file_path":"docs/plans/0009-abc-impl-new.md","content":"x"}}`
	r := hookRun(t, in)
	var v any
	if err := json.NewDecoder(bytes.NewReader([]byte(r.stdout))).Decode(&v); err != nil {
		t.Fatalf("stdout %q: %v", r.stdout, err)
	}
	if r := hookRun(t, in, "--background"); r.stdout != "" {
		t.Errorf("--background printed %q", r.stdout)
	}
}

// A hook never fails the agent: an exit 2 is a blocking error to Claude Code.
// The old subcommands (still in a user's settings mirror for a session after
// an upgrade) and a bad flag exit 0 and print nothing, with one log line.
func TestOldHookSubcommandsAndBadFlagsExitZeroSilently(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cases := [][]string{
		{"hook", "status-review", "--every", "30m"},
		{"hook", "prime"},
		{"hook", "write-guard"},
		{"hook", "relay"},
		{"hook", "run", "--bogus"},
		{"hook", "run", "--agent"},
		{"hook", "run", "--agent", "claude-code", "--bogus", "x"},
	}
	for _, args := range cases {
		r := execStdin(t, `{"hook_event_name":"Stop"}`, args...)
		if r.code != 0 || r.stdout != "" || r.stderr != "" {
			t.Errorf("%v: %+v, want exit 0 and no output", args, r)
		}
	}
	lines := hookLogLines(t)
	// One line per call, but for the last: a payload that decodes and
	// needs no listener leaves nothing to report (the unknown flag is ignored).
	if len(lines) != len(cases)-1 {
		t.Fatalf("hook.log = %q, want one line per call", lines)
	}
	if !strings.Contains(lines[0], "unknown hook subcommand status-review") || strings.Contains(lines[0], "30m") {
		t.Errorf("first line = %q", lines[0])
	}
}

// A panic before the dispatcher runs is a content-free log line and exit 0.
func TestHookRunSurvivesAPanicBeforeTheDispatcher(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	prev := hookRegistryHook
	hookRegistryHook = func() { panic("PLAN BODY sk-secret") }
	t.Cleanup(func() { hookRegistryHook = prev })
	r := hookRun(t, `{"hook_event_name":"Stop"}`)
	if r.code != 0 || r.stdout != "" || r.stderr != "" {
		t.Fatalf("got %+v", r)
	}
	lines := hookLogLines(t)
	if len(lines) != 1 || !strings.HasSuffix(lines[0], " hook run: panic") || strings.Contains(lines[0], "PLAN BODY") {
		t.Errorf("hook.log = %q", lines)
	}
}

// Status review and prime together never exceed the agent's limit, the
// separator included, and keep their order.
func TestSessionStartContextIsReviewThenPrimeWithinTheLimit(t *testing.T) {
	sessionEnv(t, nil)
	t.Setenv("CLUED_PORT", "1")
	root := finishedStoryDir(t)
	prev := primeFill
	// Fill the prime report to the budget it is given, so the pair overflows.
	primeFill = func(budget int) string { return strings.Repeat("p", budget) }
	t.Cleanup(func() { primeFill = prev })
	r := hookRun(t, `{"hook_event_name":"SessionStart","cwd":`+strconv.Quote(root)+`}`)
	var out struct {
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("%q: %v", r.stdout, err)
	}
	got := out.HookSpecificOutput.AdditionalContext
	i := strings.LastIndex(got, "\n\n")
	review, prime, ok := got[:max(i, 0)], got[i+2:], i >= 0
	if !ok || !strings.HasPrefix(review, "mind-palace status review") || !strings.Contains(review, "Story 0001-abc") {
		t.Fatalf("not review first: %q", got[:min(len(got), 200)])
	}
	if n := utf8.RuneCountInString(got); n > claudecodeContextLimit {
		t.Errorf("%d runes, limit %d", n, claudecodeContextLimit)
	}
	if strings.Contains(got, "[clued: cut]") || !strings.HasSuffix(prime, "p") || strings.Trim(prime, "p") != "" {
		t.Errorf("prime was cut by the final pass instead of fitted: tail %q", got[max(0, len(got)-60):])
	}
}

// In remote mode, as in local, a session's end and a compaction start the
// memory run (the old event-relay did), for both agents; the off switches hold.
func TestHookRunBackgroundStartsTheMemoryRunInRemoteMode(t *testing.T) {
	srv := newRelayServer(t, memsession.New())
	configPath, _ := relayConfig(t, srv.srv.URL, relayToken)
	runs := memoryRuns(t)
	run := func(agent, event string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"session_id": "sid-r1", "cwd": "/work/alpha", "hook_event_name": event})
		r := execStdin(t, string(raw), "hook", "run", "--agent", agent, "--background", "--config", configPath)
		if r.code != 0 || r.stdout != "" {
			t.Fatalf("got %+v", r)
		}
	}
	note := []string{"session", "memory", "run", "--session", "sid-r1", "--cwd", "/work/alpha", "--quiet", "--delay", "10s"}
	checkpoint := []string{"session", "memory", "run", "--session", "sid-r1", "--cwd", "/work/alpha", "--quiet", "--checkpoint"}

	run("claude-code", "PostToolUse")
	if len(*runs) != 0 {
		t.Fatalf("memory runs = %v after a PostToolUse", *runs)
	}
	run("claude-code", "SessionEnd")
	run("claude-code", "PreCompact")
	if len(*runs) != 2 || !slices.Equal((*runs)[0], note) || !slices.Equal((*runs)[1], checkpoint) {
		t.Errorf("claude-code memory runs = %v, want %v then %v", *runs, note, checkpoint)
	}
	*runs = nil
	run("codex", "PreCompact")
	run("codex", "SessionEnd")
	if len(*runs) == 0 {
		t.Errorf("codex started no memory run at PreCompact or SessionEnd")
	}

	*runs = nil
	t.Setenv("CLUED_MEMORY_ENGINE", "off")
	run("claude-code", "SessionEnd")
	t.Setenv("CLUED_MEMORY_ENGINE", "")
	t.Setenv("CLUED_MEMORY", "off")
	run("claude-code", "PreCompact")
	run("codex", "SessionEnd")
	if len(*runs) != 0 {
		t.Errorf("memory runs = %v with the engine or the session off", *runs)
	}
}

// A panicking write guard denies the call (review M-8): its only failure
// mode is a bug, and the old `hook write-guard` blocked on a panic too. The
// log line holds no content.
func TestAPanickingWriteGuardDenies(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	prev := checkWrite
	checkWrite = func(hookguard.WriteCall, hookguard.Dirs) *hookguard.Verdict { panic("PLAN BODY sk-secret") }
	t.Cleanup(func() { checkWrite = prev })
	payload := `{"hook_event_name":"PreToolUse","session_id":"s","cwd":"/tmp","tool_name":"Write","tool_input":{"file_path":"/tmp/x.txt","content":"y"}}`
	r := hookRun(t, payload)
	if r.code != 0 || !strings.Contains(r.stdout, `"permissionDecision":"deny"`) || strings.Contains(r.stdout, "PLAN BODY") {
		t.Fatalf("got %+v", r)
	}
	r = codexRun(t, `{"hook_event_name":"PreToolUse","session_id":"s","turn_id":"t","cwd":"/tmp","tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Add File: x\n+y\n*** End Patch"}}`)
	if r.code != 0 || !strings.Contains(r.stdout, `"permissionDecision":"deny"`) {
		t.Fatalf("codex: %+v", r)
	}
	lines := strings.Join(hookLogLines(t), "\n")
	if !strings.Contains(lines, "write-guard: panic") || strings.Contains(lines, "PLAN BODY") {
		t.Errorf("hook.log = %q", lines)
	}
}
