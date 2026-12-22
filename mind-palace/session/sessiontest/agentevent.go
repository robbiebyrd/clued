package sessiontest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

const ghToken = "ghp_0123456789abcdefghijklmnopqrstuvwxyzAB"

func agentAdapters() map[string]agenthook.Adapter {
	return map[string]agenthook.Adapter{"claude-code": claudecode.New(), "codex": codex.New()}
}

// agentEvents returns the stored hook events of a session as plain JSON
// objects, keyed by hook_event_name.
func agentEvents(t *testing.T, s session.Store, sid string) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, ev := range docList(t, ok(s.FullSession(ctx, "acc", sid)), "hook_events") {
		b, err := json.Marshal(ev)
		must(t, err)
		var m map[string]any
		must(t, json.Unmarshal(b, &m))
		name, _ := m["hook_event_name"].(string)
		out[name] = m
	}
	return out
}

func pathOf(m map[string]any, keys ...string) any {
	var cur any = m
	for _, k := range keys {
		mm, isMap := cur.(map[string]any)
		if !isMap {
			return nil
		}
		cur = mm[k]
	}
	return cur
}

func seedAgentSession(t *testing.T, s session.Store, sid string) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: "acc", LastSeen: t0}))
}

func agentEventDecorator(t *testing.T, s session.Store) {
	const sid = "ae1"
	seedAgentSession(t, s, sid)
	w := agentstore.Wrap(s, agentAdapters())
	must(t, w.InsertHookEvent(ctx, session.Doc{"session_id": sid, "account_id": "acc", "hook_event_name": "UserPromptSubmit", "prompt": "hi", "cwd": "/p", "created_at": t0}))
	must(t, w.InsertHookEvent(ctx, memoryEvent(sid, "acc", "entry", "text", t0)))
	must(t, w.InsertHookEvent(ctx, session.Doc{"session_id": sid, "account_id": "acc", "hook_event_name": "Stop", "clued_agent": "codex", "created_at": t0}))
	evs := agentEvents(t, s, sid)
	eq(t, "a Claude event's kind (no clued_agent)", pathOf(evs["UserPromptSubmit"], "agent_event", "kind"), "prompt.submitted")
	eq(t, "a Claude event's agent", pathOf(evs["UserPromptSubmit"], "agent_event", "agent"), "claude-code")
	eq(t, "a MemorySaved record's agent", pathOf(evs[session.MemoryEventName], "agent_event", "agent"), "clued")
	eq(t, "a MemorySaved record's kind", pathOf(evs[session.MemoryEventName], "agent_event", "kind"), "other")
	eq(t, "a MemorySaved record's native", pathOf(evs[session.MemoryEventName], "agent_event", "native"), session.MemoryEventName)
	eq(t, "a Codex event's agent", pathOf(evs["Stop"], "agent_event", "agent"), "codex")
}

func agentEventCodexPatchMetadataOnly(t *testing.T, s session.Store) {
	const sid = "ae2"
	seedAgentSession(t, s, sid)
	off := false
	st, err := redact.FromConfig(s, session.Config{CaptureContent: &off})
	must(t, err)
	w := agentstore.Wrap(st, agentAdapters())
	patch := "*** Begin Patch\n*** Add File: new.txt\n+hello\n*** Update File: a.go\n@@\n-old\n+new\n*** End Patch"
	must(t, w.InsertHookEvent(ctx, session.Doc{"session_id": sid, "account_id": "acc", "hook_event_name": "PreToolUse", "clued_agent": "codex",
		"tool_name": "apply_patch", "tool_input": session.Doc{"command": patch}, "tool_use_id": "c1", "created_at": t0}))
	ev := agentEvents(t, s, sid)["PreToolUse"]
	files, _ := pathOf(ev, "agent_event", "tool", "files").([]any)
	if len(files) != 2 || pathOf(files[0].(map[string]any), "path") != "new.txt" || pathOf(files[1].(map[string]any), "path") != "a.go" {
		t.Errorf("agent_event.tool.files = %v, want new.txt and a.go", files)
	}
	if pathOf(ev, "tool_input") != nil {
		t.Errorf("tool_input stored in metadata-only capture: %v", ev["tool_input"])
	}
}

// fileEventsCodexPatchMetadataOnly stores the recorded Codex apply_patch
// PostToolUse in metadata-only capture (tool_input removed, the projection's
// files kept), runs the v2 file enrichers over the stored document as the
// loop does (neither can measure it, so both skip it) and expects one row
// per patched file with zero lines and no span: an edit is listed whether or
// not edit-diff-stats-v2 measured it.
func fileEventsCodexPatchMetadataOnly(t *testing.T, s session.Store) {
	const sid = "ae-md"
	seedAgentSession(t, s, sid)
	_, self, _, _ := runtime.Caller(0)
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(self), "..", "..", "agenthook", "codex", "testdata", "payloads", "rec_apply_patch_post.json"))
	must(t, err)
	var payload session.Doc
	must(t, json.Unmarshal(raw, &payload))
	payload["session_id"], payload["account_id"], payload["clued_agent"], payload["created_at"] = sid, "acc", "codex", t0
	off := false
	st, err := redact.FromConfig(s, session.Config{CaptureContent: &off})
	must(t, err)
	must(t, agentstore.Wrap(st, agentAdapters()).InsertHookEvent(ctx, payload))

	for _, e := range []session.Enricher{enrichers.EditDiffStatsV2, enrichers.FileTrackerV2} {
		for _, d := range ok(s.Unenriched(ctx, "hook_events", e.Name, 0)) {
			if !e.Matches(d) {
				must(t, s.SetEnrichmentSkipped(ctx, "hook_events", d["_id"], e.Name))
				continue
			}
			result, err := e.Enrich(ctx, d, nil)
			must(t, err)
			must(t, s.SetEnrichment(ctx, "hook_events", d["_id"], e.Name, result))
		}
	}
	row := func(path, op, from string) session.FileRow {
		return session.FileRow{SessionID: sid, Agent: "codex", Kind: "tool.post", Tool: "apply_patch",
			CallID: "exec-73d5922f-e634-4f0f-8d1c-eb647f38027b", Path: path, Op: op, From: from, CreatedAt: t0}
	}
	eq(t, "one row per patched file, zero lines, no span", ok(s.FileEvents(ctx, session.FileQuery{AccountID: "acc", SessionIDs: []string{sid}, Limit: 10})),
		[]session.FileRow{row("calc.py", "edit", ""), row("hello.txt", "write", ""), row("notes.txt", "delete", ""), row("docs/README.md", "move", "README.md")})
}

func agentEventMetadataOnlyDropsCommand(t *testing.T, s session.Store) {
	const sid = "ae3"
	seedAgentSession(t, s, sid)
	off := false
	st, err := redact.FromConfig(s, session.Config{CaptureContent: &off})
	must(t, err)
	w := agentstore.Wrap(st, agentAdapters())
	must(t, w.InsertHookEvent(ctx, session.Doc{"session_id": sid, "account_id": "acc", "hook_event_name": "PreToolUse",
		"tool_name": "Bash", "tool_input": session.Doc{"command": "make secret-target"}, "tool_use_id": "c1", "created_at": t0}))
	ev := agentEvents(t, s, sid)["PreToolUse"]
	eq(t, "agent_event.tool.kind survives", pathOf(ev, "agent_event", "tool", "kind"), "shell")
	if pathOf(ev, "agent_event", "tool", "command") != nil {
		t.Errorf("agent_event.tool.command stored in metadata-only capture: %v", ev["agent_event"])
	}
	if b, _ := json.Marshal(ev); strings.Contains(string(b), "secret-target") {
		t.Errorf("the command leaked: %s", b)
	}
}

func agentEventPurgeDropsCommand(t *testing.T, s session.Store) {
	const sid = "ae4"
	seedAgentSession(t, s, sid)
	w := agentstore.Wrap(s, agentAdapters())
	must(t, w.InsertHookEvent(ctx, session.Doc{"session_id": sid, "account_id": "acc", "hook_event_name": "PreToolUse",
		"tool_name": "Bash", "tool_input": session.Doc{"command": "make kept?"}, "tool_use_id": "c1", "created_at": t0}))
	before := agentEvents(t, s, sid)["PreToolUse"]
	eq(t, "the command is stored with content capture", pathOf(before, "agent_event", "tool", "command"), "make kept?")
	got := ok(s.PurgeContent(ctx, "acc", []string{sid}))
	eq(t, "stripped", got.Stripped, int64(1))
	after := agentEvents(t, s, sid)["PreToolUse"]
	if pathOf(after, "agent_event", "tool", "command") != nil {
		t.Errorf("PurgeContent left agent_event.tool.command: %v", after["agent_event"])
	}
	eq(t, "agent_event.tool.name stays", pathOf(after, "agent_event", "tool", "name"), "Bash")
	eq(t, "a second purge changes nothing", ok(s.PurgeContent(ctx, "acc", []string{sid})), session.ContentPurged{})
}

func agentEventCommandIsRedacted(t *testing.T, s session.Store) {
	const sid = "ae5"
	seedAgentSession(t, s, sid)
	on := true
	st, err := redact.FromConfig(s, session.Config{RedactAtCapture: &on})
	must(t, err)
	w := agentstore.Wrap(st, agentAdapters())
	must(t, w.InsertHookEvent(ctx, session.Doc{"session_id": sid, "account_id": "acc", "hook_event_name": "PreToolUse",
		"tool_name": "Bash", "tool_input": session.Doc{"command": "curl -H 'Authorization: " + ghToken + "' x"}, "tool_use_id": "c1", "created_at": t0}))
	ev := agentEvents(t, s, sid)["PreToolUse"]
	cmd, _ := pathOf(ev, "agent_event", "tool", "command").(string)
	if cmd == "" || strings.Contains(cmd, ghToken) {
		t.Errorf("agent_event.tool.command = %q, want it stored with the token masked", cmd)
	}
}
