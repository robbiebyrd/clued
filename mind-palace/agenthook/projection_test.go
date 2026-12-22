package agenthook_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agenthooktest"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/claudecode"
)

func project(t *testing.T, name string) (map[string]any, string) {
	t.Helper()
	b, err := os.ReadFile("claudecode/testdata/payloads/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	ev, err := claudecode.New().Decode(b, agenthooktest.Now)
	if err != nil {
		t.Fatal(err)
	}
	p := agenthook.Projection(ev)
	j, _ := json.Marshal(p)
	return p, string(j)
}

func TestProjectionHoldsNoContent(t *testing.T) {
	for name, banned := range map[string][]string{
		"edit_post":          {"old_string", "new_string", "transcript_path"},
		"user_prompt_submit": {"transcript_path"},
		"notification":       {"transcript_path"},
	} {
		b, _ := os.ReadFile("claudecode/testdata/payloads/" + name + ".json")
		var raw map[string]any
		_ = json.Unmarshal(b, &raw)
		_, j := project(t, name)
		for _, k := range banned {
			if strings.Contains(j, k) {
				t.Errorf("%s: projection mentions %q: %s", name, k, j)
			}
		}
		for _, f := range []string{"prompt", "message", "transcript_path"} {
			if v, ok := raw[f].(string); ok && v != "" && strings.Contains(j, v) {
				t.Errorf("%s: projection holds %s %q: %s", name, f, v, j)
			}
		}
		if ti, ok := raw["tool_input"].(map[string]any); ok {
			for _, f := range []string{"old_string", "new_string"} {
				if v, ok := ti[f].(string); ok && v != "" && strings.Contains(j, v) {
					t.Errorf("%s: projection holds %s %q", name, f, v)
				}
			}
		}
	}
}

func TestProjectionShape(t *testing.T) {
	p, _ := project(t, "edit_post")
	if p["v"] != 1 || p["agent"] != "claude-code" || p["kind"] != "tool.post" || p["native"] != "PostToolUse" {
		t.Errorf("projection = %v", p)
	}
	tool := p["tool"].(map[string]any)
	files := tool["files"].([]any)
	if len(files) != 1 || files[0].(map[string]any)["path"] == "" {
		t.Errorf("files = %v", files)
	}
	if _, ok := p["subagent"]; ok {
		t.Errorf("empty subagent kept: %v", p)
	}
	sh, _ := project(t, "post_tool_use")
	if sh["tool"].(map[string]any)["command"] != "go test ./..." {
		t.Errorf("command missing: %v", sh)
	}
	if got := agenthook.Projection(nil); got["v"] != 1 || len(got) != 1 {
		t.Errorf("nil projection = %v", got)
	}
}

func TestProjectionTypesAreWalkable(t *testing.T) {
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch x := v.(type) {
		case map[string]any:
			if len(x) == 0 {
				t.Errorf("%s: empty object kept", path)
			}
			for k, e := range x {
				walk(path+"."+k, e)
			}
		case []any:
			for i, e := range x {
				walk(fmt.Sprintf("%s[%d]", path, i), e)
			}
		case string, int, float64, bool:
		default:
			t.Errorf("%s: type %T", path, v)
		}
	}
	for _, name := range []string{"edit_post", "multiedit_post", "pre_tool_use_mcp", "subagent_start", "user_prompt_submit", "notification", "file_changed", "glob_post"} {
		p, _ := project(t, name)
		walk(name, p)
	}
}

func TestProjectionCarriesFilesIncomplete(t *testing.T) {
	ev := &agenthook.Event{Tool: &agenthook.Tool{Name: "apply_patch", FilesIncomplete: true}}
	if got := agenthook.Projection(ev)["tool"].(map[string]any)["files_incomplete"]; got != true {
		t.Errorf("files_incomplete = %v, want true", got)
	}
	ev.Tool.FilesIncomplete = false
	if _, ok := agenthook.Projection(ev)["tool"].(map[string]any)["files_incomplete"]; ok {
		t.Error("files_incomplete present when false")
	}
}
