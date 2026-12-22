package codex_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agenthooktest"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
)

const recordedDir = "../../session/agents/codex/testdata/hooks"

// Every payload recorded from codex-cli 0.179.0 (all scenarios) decodes to
// the neutral event its name promises.
func TestEveryRecordedPayloadDecodes(t *testing.T) {
	paths, _ := filepath.Glob(filepath.Join(recordedDir, "*", "*.json"))
	if len(paths) < 100 {
		t.Fatalf("only %d recordings under %s", len(paths), recordedDir)
	}
	a := codex.New()
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var f struct {
			SessionID, TranscriptPath, HookEventName string         `json:"-"`
			A                                        string         `json:"session_id"`
			B                                        string         `json:"transcript_path"`
			C                                        string         `json:"hook_event_name"`
			Usage                                    map[string]any `json:"token_usage"`
			AgentTranscript                          string         `json:"agent_transcript_path"`
		}
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		ev, err := a.Decode(raw, agenthooktest.Now)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		if ev.Kind == agenthook.KindOther || ev.NativeName != f.C {
			t.Errorf("%s: kind %s native %q", p, ev.Kind, ev.NativeName)
		}
		if ev.Session.ID != f.A || ev.Session.TranscriptPath != f.B || ev.Session.CWD == "" {
			t.Errorf("%s: session %+v", p, ev.Session)
		}
		switch ev.Kind {
		case agenthook.KindToolPre, agenthook.KindToolPost:
			if ev.Tool == nil || ev.Tool.CallID == "" {
				t.Errorf("%s: tool %+v", p, ev.Tool)
				continue
			}
			if ev.Tool.Name == "Bash" && (ev.Tool.Kind != agenthook.ToolShell || ev.Tool.Command == "" || ev.Tool.FilesIncomplete) {
				t.Errorf("%s: bash tool %+v", p, ev.Tool)
			}
		case agenthook.KindModelResponse:
			if ev.Usage["input_tokens"] == nil || ev.Usage["total_tokens"] == nil {
				t.Errorf("%s: usage %v", p, ev.Usage)
			}
		case agenthook.KindPermissionRequest:
			if ev.Tool == nil || ev.Tool.Name == "" || ev.Tool.CallID == "" {
				t.Errorf("%s: permission tool %+v", p, ev.Tool)
			}
		}
	}
}

func TestRecordedShapes(t *testing.T) {
	ev := decode(t, "rec_apply_patch_pre")
	if ev.Tool.Kind != agenthook.ToolFileEdit || ev.Tool.FilesIncomplete || len(ev.Tool.Files) != 4 {
		t.Fatalf("apply_patch: %+v", ev.Tool)
	}
	if ev.Session.TranscriptPath == "" || ev.Session.PermissionMode != "bypassPermissions" {
		t.Errorf("session: %+v", ev.Session)
	}
	if u := decode(t, "rec_post_model_request").Usage; u["input_tokens"] != float64(12389) || u["output_tokens"] != float64(5) {
		t.Errorf("usage = %v", u)
	}
	for name, src := range map[string]string{"rec_session_start": "startup", "rec_session_start_resume": "resume", "rec_session_start_fork": "fork", "rec_session_start_compact": "compact"} {
		if got := decode(t, name).Session.Source; got != src {
			t.Errorf("%s source = %q", name, got)
		}
	}
	if s := decode(t, "rec_subagent_start").Subagent; s == nil || s.Type != "default" || s.ID == "" {
		t.Errorf("subagent start: %+v", s)
	}
	if c := decode(t, "rec_pre_compact").CompactTrigger; c != "manual" {
		t.Errorf("trigger = %q", c)
	}
	if e := decode(t, "rec_stop"); e.LastMessage != "pong" {
		t.Errorf("stop: %+v", e)
	}
	if e := decode(t, "rec_permission_request"); e.Tool.Kind != agenthook.ToolMCP || e.Tool.MCP.Server != "envdump" || e.Tool.CallID == "" {
		t.Errorf("permission: %+v", e.Tool)
	}
	if e := decode(t, "rec_pre_tool_use_collab"); e.Tool.Kind != agenthook.ToolOther || e.Tool.FilesIncomplete {
		t.Errorf("collab tool: %+v", e.Tool)
	}
}

// Real Codex sends a shell call as tool_name "Bash" with tool_input.command a
// string (not an argv); every fail-closed rule must hold for that shape.
func bashStringTool(t *testing.T, script string) *agenthook.Tool {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "session_id": "s", "turn_id": "t",
		"tool_input": map[string]any{"command": script}})
	ev, err := codex.New().Decode(b, agenthooktest.Now)
	if err != nil {
		t.Fatal(err)
	}
	return ev.Tool
}

func TestBashStringCommandKeepsFailClosedRules(t *testing.T) {
	good := "apply_patch <<'EOF'\n*** Begin Patch\n*** Delete File: a\n*** End Patch\nEOF"
	if tl := bashStringTool(t, good); tl.Kind != agenthook.ToolShell || tl.Command != good || len(tl.Files) != 1 || tl.FilesIncomplete {
		t.Errorf("good heredoc: %+v", tl)
	}
	for name, s := range map[string]string{
		"unterminated": "apply_patch <<'EOF'\n*** Begin Patch\n*** Delete File: a\n*** End Patch",
		"parse error":  "apply_patch <<'EOF'\n*** Begin Patch\n*** Delete File: a\nstray\n*** End Patch\nEOF",
		"pipe":         "cat p | apply_patch",
		"redirect":     "cd x && apply_patch < f.patch",
	} {
		if !bashStringTool(t, s).FilesIncomplete {
			t.Errorf("%s: not flagged", name)
		}
	}
	if tl := bashStringTool(t, "pwd&&rg --files -g 'calc.py'"); tl.FilesIncomplete || tl.Command == "" {
		t.Errorf("plain: %+v", tl)
	}
}

func TestRecordedPostToolUseResponseIsAString(t *testing.T) {
	ev := decode(t, "rec_apply_patch_post")
	var s string
	if err := json.Unmarshal(ev.Tool.Output, &s); err != nil || s == "" || len(ev.Tool.Files) != 4 {
		t.Errorf("output %s files %d (%v)", ev.Tool.Output, len(ev.Tool.Files), err)
	}
}
