package claudecode_test

import (
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agenthooktest"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/claudecode"
)

var update = flag.Bool("update", false, "rewrite the goldens")

func TestClaudeCodeConformance(t *testing.T) {
	agenthooktest.Check(t, agenthooktest.Suite{Adapter: claudecode.New(), Dir: "testdata", Update: *update})
}

func decode(t *testing.T, name string) *agenthook.Event {
	t.Helper()
	b, err := os.ReadFile("testdata/payloads/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	ev, err := claudecode.New().Decode(b, agenthooktest.Now)
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func TestFiles(t *testing.T) {
	cases := map[string][]agenthook.FileOp{
		"write_post":        {{Path: "/repo/a.txt", Op: agenthook.OpWrite, New: "hello\n"}},
		"edit_post":         {{Path: "/repo/a.txt", Op: agenthook.OpEdit, Old: "hello", New: "world"}},
		"multiedit_post":    {{Path: "/repo/a.txt", Op: agenthook.OpEdit, Old: "a", New: "b"}, {Path: "/repo/a.txt", Op: agenthook.OpEdit, Old: "c", New: "d"}},
		"notebookedit_post": {{Path: "/repo/n.ipynb", Op: agenthook.OpEdit, New: "print(1)"}},
		"read_post":         {{Path: "/repo/a.txt", Op: agenthook.OpRead}},
		"glob_post":         {{Path: "/repo/src", Op: agenthook.OpList}},
		"ls_post_no_id":     {{Path: "/repo/docs", Op: agenthook.OpList}},
	}
	for name, want := range cases {
		if got := decode(t, name).Tool.Files; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: files = %+v, want %+v", name, got, want)
		}
	}
}

func TestCommandAndCallID(t *testing.T) {
	if c := decode(t, "pre_tool_use").Tool.Command; c != "rm -rf build/" {
		t.Errorf("command = %q", c)
	}
	ev := decode(t, "ls_post_no_id")
	if !strings.HasPrefix(ev.Tool.CallID, "hook_synth_") || ev.Tool.CallID != claudecode.SynthesizeToolID("sess-claude-1", "", "LS", ev.Tool.Input) {
		t.Errorf("call id = %q", ev.Tool.CallID)
	}
}

func TestCwdChangedUsesNewDirectory(t *testing.T) {
	if got := decode(t, "cwd_changed").Session.CWD; got != "/repo/sub" {
		t.Errorf("cwd = %q", got)
	}
}

func TestKindsAndNativeEvents(t *testing.T) {
	a := claudecode.New()
	for native, want := range map[string]agenthook.Kind{
		"CwdChanged": agenthook.KindCwdChanged, "WorktreeCreate": agenthook.KindWorktreeCreate,
		"WorktreeRemove": agenthook.KindWorktreeRemove, "StopFailure": agenthook.KindAgentStopFailed,
		"PermissionDenied": agenthook.KindPermissionDeny, "FileChanged": agenthook.KindFileEdited,
		"Stop": agenthook.KindAgentStop, "Setup": agenthook.KindOther,
	} {
		if got := a.KindOf(native); got != want {
			t.Errorf("KindOf(%s) = %s, want %s", native, got, want)
		}
	}
	b, err := os.ReadFile("../../../hooks/hooks.json")
	if err != nil {
		t.Fatal(err)
	}
	// hooks.json's own key order, read token by token.
	dec := json.NewDecoder(strings.NewReader(string(b)))
	var order []string
	depth := 0
	inHooks := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch v := tok.(type) {
		case json.Delim:
			if v == '{' {
				depth++
			} else if v == '}' {
				depth--
				if inHooks && depth == 1 {
					inHooks = false
				}
			}
		case string:
			if depth == 1 && v == "hooks" {
				inHooks = true
			} else if inHooks && depth == 2 {
				order = append(order, v)
			}
		}
	}
	ne := claudecode.NativeEvents()
	if !reflect.DeepEqual(ne, order) {
		t.Fatalf("native events %v\nhooks.json order %v", ne, order)
	}
	if len(ne) != 29 {
		t.Fatalf("native events %d", len(ne))
	}
	if got := a.ToolNames(agenthook.ToolFileEdit); !reflect.DeepEqual(got, []string{"Edit", "MultiEdit", "NotebookEdit"}) {
		t.Errorf("ToolNames(file.edit) = %v", got)
	}
}

func TestMatcher(t *testing.T) {
	m := claudecode.ToolMatcher{Kinds: []agenthook.ToolKind{agenthook.ToolFileEdit}, MCP: []string{"clued/*"}, Names: []string{"Bash"}}
	got, ok := m.Compile()
	if !ok || got != "Bash|Edit|MultiEdit|NotebookEdit|mcp__clued__.*" {
		t.Errorf("Compile = %q, %v", got, ok)
	}
	if _, ok := (claudecode.ToolMatcher{}).Compile(); ok {
		t.Error("empty matcher compiled")
	}
}
