package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

const wiringToken = "ghp_0123456789abcdefghijklmnopqrstuvwxyzAB"

// storedHookEvents returns the hook events the store holds for the session
// as JSON text, keyed by hook_event_name plus the agent.
func storedHookEvents(t *testing.T, st session.Store, sid string) map[string]string {
	t.Helper()
	full, err := st.FullSession(context.Background(), "acc", sid)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(full["hook_events"])
	var evs []map[string]any
	if err := json.Unmarshal(b, &evs); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range evs {
		raw, _ := json.Marshal(e)
		name, _ := e["hook_event_name"].(string)
		agent, _ := e["clued_agent"].(string)
		out[name+"/"+agent] = string(raw)
	}
	return out
}

func decodeAgentEvent(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	ae, ok := m["agent_event"].(map[string]any)
	if !ok {
		t.Fatalf("no agent_event in %s", raw)
	}
	return ae
}

func insertWiringEvents(t *testing.T, st session.Store, command string) {
	t.Helper()
	ctx := context.Background()
	if err := st.UpsertSession(ctx, session.Session{SessionID: "w1", AccountID: "acc", LastSeen: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range []session.Doc{
		{"session_id": "w1", "account_id": "acc", "hook_event_name": "PostToolUse", "tool_name": "Bash", "tool_use_id": "t1",
			"tool_input": map[string]any{"command": command}, "created_at": time.Now()},
		{"session_id": "w1", "account_id": "acc", "hook_event_name": "PreToolUse", "clued_agent": "codex", "tool_name": "apply_patch", "tool_use_id": "t2",
			"tool_input": map[string]any{"command": "*** Begin Patch\n*** Add File: new.txt\n+hello\n*** Update File: a.go\n@@\n-old\n+new\n*** End Patch"},
			"cwd":        "/work/repo", "created_at": time.Now()},
	} {
		if err := st.InsertHookEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
}

// capturing's chain is agentstore.Wrap(redact(...)): the projection must see
// tool_input before metadata-only capture strips it, and the redactor then
// drops or masks the projection's tool.command. Swapping the order would
// either lose the files or leak the command.
func TestCapturingMetadataOnlyKeepsCommandsOut(t *testing.T) {
	off := false
	st := capturing(memsession.New(), session.Config{CaptureContent: &off}, nil)
	insertWiringEvents(t, st, "echo TOPSECRETCMD")
	evs := storedHookEvents(t, st, "w1")
	bash, patch := evs["PostToolUse/"], evs["PreToolUse/codex"]
	if bash == "" || patch == "" {
		t.Fatalf("events missing: %v", evs)
	}
	if strings.Contains(bash, "TOPSECRETCMD") {
		t.Errorf("metadata-only capture stored the command: %s", bash)
	}
	ae := decodeAgentEvent(t, bash)
	if ae["kind"] != "tool.post" {
		t.Errorf("agent_event = %v", ae)
	}
	if tool, _ := ae["tool"].(map[string]any); tool != nil {
		if _, has := tool["command"]; has {
			t.Errorf("agent_event.tool.command kept: %v", tool)
		}
	}
	tool, _ := decodeAgentEvent(t, patch)["tool"].(map[string]any)
	files, _ := tool["files"].([]any)
	if len(files) != 2 {
		t.Fatalf("apply_patch files lost under metadata-only capture: %s", patch)
	}
	if strings.Contains(patch, "hello") {
		t.Errorf("patch body stored: %s", patch)
	}
}

func TestCapturingMasksSecretsInProjectedCommand(t *testing.T) {
	on := true
	st := capturing(memsession.New(), session.Config{RedactAtCapture: &on}, nil)
	insertWiringEvents(t, st, "curl -H 'Authorization: token "+wiringToken+"' https://api.github.com")
	bash := storedHookEvents(t, st, "w1")["PostToolUse/"]
	if strings.Contains(bash, wiringToken) {
		t.Fatalf("token stored unmasked: %s", bash)
	}
	tool, _ := decodeAgentEvent(t, bash)["tool"].(map[string]any)
	cmd, _ := tool["command"].(string)
	if !strings.Contains(cmd, "curl") || strings.Contains(cmd, wiringToken) {
		t.Errorf("agent_event.tool.command = %q, want the command with the token masked", cmd)
	}
}

func TestCapturingProjects(t *testing.T) {
	st := capturing(memsession.New(), session.Config{}, nil)
	insertWiringEvents(t, st, "ls")
	for key, raw := range storedHookEvents(t, st, "w1") {
		if ae := decodeAgentEvent(t, raw); ae["v"] != float64(1) {
			t.Errorf("%s: agent_event = %v", key, ae)
		}
	}
}
