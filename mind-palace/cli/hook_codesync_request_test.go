package cli

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/codesync"
)

func codexPayload(t *testing.T, name string) session.Doc {
	t.Helper()
	raw, err := os.ReadFile("../agenthook/codex/testdata/payloads/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var d session.Doc
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	d["clued_agent"] = "codex"
	return d
}

func TestCodeSyncRequestFromTheDecodedEvent(t *testing.T) {
	const cwd = "/work/a"
	claude := func(name string, extra session.Doc) session.Doc {
		d := session.Doc{"hook_event_name": name, "session_id": "s1", "cwd": cwd}
		for k, v := range extra {
			d[k] = v
		}
		return d
	}
	cases := []struct {
		name       string
		doc        session.Doc
		req        codesync.Request
		removeRoot string
		ok         bool
	}{
		{"SessionStart", claude("SessionStart", nil), codesync.Request{SessionID: "s1", Cwd: cwd, Touch: codesync.TouchStart}, "", true},
		{"SessionEnd", claude("SessionEnd", nil), codesync.Request{SessionID: "s1", Cwd: cwd, Touch: codesync.TouchEnd}, "", true},
		{"Write", claude("PostToolUse", session.Doc{"tool_name": "Write", "tool_input": map[string]any{"file_path": "/work/a/x.go"}}),
			codesync.Request{SessionID: "s1", Cwd: cwd, Paths: []string{"/work/a/x.go"}}, "", true},
		{"NotebookEdit", claude("PostToolUse", session.Doc{"tool_name": "NotebookEdit", "tool_input": map[string]any{"notebook_path": "/work/a/n.ipynb"}}),
			codesync.Request{SessionID: "s1", Cwd: cwd, Paths: []string{"/work/a/n.ipynb"}}, "", true},
		{"Write without a path", claude("PostToolUse", session.Doc{"tool_name": "Write", "tool_input": map[string]any{}}), codesync.Request{}, "", false},
		{"Bash", claude("PostToolUse", session.Doc{"tool_name": "Bash", "tool_input": map[string]any{"command": "git pull"}}),
			codesync.Request{SessionID: "s1", Cwd: cwd, Status: true}, "", true},
		{"Read", claude("PostToolUse", session.Doc{"tool_name": "Read", "tool_input": map[string]any{"file_path": "/work/a/x.go"}}), codesync.Request{}, "", false},
		{"PostToolUseFailure", claude("PostToolUseFailure", session.Doc{"tool_name": "Write", "tool_input": map[string]any{"file_path": "/work/a/x.go"}}), codesync.Request{}, "", false},
		{"FileChanged", claude("FileChanged", session.Doc{"file_path": "/work/a/y.go"}), codesync.Request{SessionID: "s1", Cwd: cwd, Paths: []string{"/work/a/y.go"}}, "", true},
		{"FileChanged without a path", claude("FileChanged", nil), codesync.Request{}, "", false},
		{"Stop", claude("Stop", nil), codesync.Request{SessionID: "s1", Cwd: cwd, Status: true}, "", true},
		{"SubagentStop", claude("SubagentStop", nil), codesync.Request{SessionID: "s1", Cwd: cwd, Status: true}, "", true},
		{"CwdChanged", claude("CwdChanged", session.Doc{"new_cwd": "/work/b"}), codesync.Request{SessionID: "s1", Cwd: "/work/b", Touch: codesync.TouchStart}, "", true},
		{"CwdChanged without new_cwd", claude("CwdChanged", nil), codesync.Request{}, "", false},
		{"WorktreeCreate", claude("WorktreeCreate", session.Doc{"worktree_path": "/work/wt"}), codesync.Request{SessionID: "s1", Cwd: "/work/wt", Full: true}, "", true},
		{"WorktreeCreate without a path", claude("WorktreeCreate", nil), codesync.Request{}, "", false},
		{"WorktreeRemove", claude("WorktreeRemove", session.Doc{"worktree_path": "/work/wt/../wt2/"}), codesync.Request{SessionID: "s1", Cwd: cwd}, "/work/wt2", true},
		{"WorktreeRemove relative", claude("WorktreeRemove", session.Doc{"worktree_path": "wt"}), codesync.Request{}, "", false},
		{"PreToolUse", claude("PreToolUse", session.Doc{"tool_name": "Write"}), codesync.Request{}, "", false},
		{"UserPromptSubmit", claude("UserPromptSubmit", nil), codesync.Request{}, "", false},
	}
	for _, c := range cases {
		ev, err := agentstore.Decode(c.doc)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		req, removeRoot, ok := codeSyncRequest(ev)
		if ok != c.ok || removeRoot != c.removeRoot || (ok && !reflect.DeepEqual(req, c.req)) {
			t.Errorf("%s: codeSyncRequest = %+v, %q, %v; want %+v, %q, %v", c.name, req, removeRoot, ok, c.req, c.removeRoot, c.ok)
		}
	}
}

func TestCodexApplyPatchPostTriggersCodeSyncOfEachFile(t *testing.T) {
	ev, err := agentstore.Decode(codexPayload(t, "rec_apply_patch_post"))
	if err != nil {
		t.Fatal(err)
	}
	req, _, ok := codeSyncRequest(ev)
	if !ok {
		t.Fatal("an apply_patch post triggers no code sync")
	}
	want := []string{"calc.py", "hello.txt", "notes.txt", "README.md", "docs/README.md"}
	if len(req.Paths) < 4 {
		t.Fatalf("paths = %v, want the patch's files (%v)", req.Paths, want)
	}
	have := map[string]bool{}
	for _, p := range req.Paths {
		have[p] = true
	}
	for _, p := range []string{"calc.py", "hello.txt", "notes.txt", "docs/README.md"} {
		if !have[p] {
			t.Errorf("paths = %v, missing %q", req.Paths, p)
		}
	}
	if req.SessionID == "" || req.Cwd != "/tmp/scratch/codex-scratch" {
		t.Errorf("request = %+v", req)
	}
}

func TestCodexStopAndSessionEndTriggerCodeSync(t *testing.T) {
	for name, touch := range map[string]codesync.Touch{"rec_session_end": codesync.TouchEnd, "rec_session_start": codesync.TouchStart} {
		ev, err := agentstore.Decode(codexPayload(t, name))
		if err != nil {
			t.Fatal(err)
		}
		if req, _, ok := codeSyncRequest(ev); !ok || req.Touch != touch {
			t.Errorf("%s: %+v %v, want touch %v", name, req, ok, touch)
		}
	}
	ev, _ := agentstore.Decode(codexPayload(t, "rec_stop"))
	if req, _, ok := codeSyncRequest(ev); !ok || !req.Status {
		t.Errorf("rec_stop: %+v %v", req, ok)
	}
}
