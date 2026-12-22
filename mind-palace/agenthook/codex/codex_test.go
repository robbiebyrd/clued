package codex_test

import (
	"encoding/json"
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agenthooktest"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
)

var update = flag.Bool("update", false, "rewrite the goldens")

func TestCodexConformance(t *testing.T) {
	agenthooktest.Check(t, agenthooktest.Suite{Adapter: codex.New(), Dir: "testdata", Update: *update})
}

func decode(t *testing.T, name string) *agenthook.Event {
	t.Helper()
	b, err := os.ReadFile("testdata/payloads/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	ev, err := codex.New().Decode(b, agenthooktest.Now)
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func TestShellCommand(t *testing.T) {
	if c := decode(t, "pre_tool_use").Tool.Command; c != "ls -la" {
		t.Errorf("command = %q", c)
	}
}

func TestApplyPatchFiles(t *testing.T) {
	ev := decode(t, "rec_apply_patch_pre")
	if ev.Tool.Kind != agenthook.ToolFileEdit || len(ev.Tool.Files) != 4 {
		t.Fatalf("tool = %+v", ev.Tool)
	}
	h := decode(t, "apply_patch_heredoc").Tool
	if h.Kind != agenthook.ToolShell || len(h.Files) != 1 || h.Files[0].Path != "x/y.go" {
		t.Errorf("heredoc tool = %+v", h)
	}
	m := decode(t, "apply_patch_malformed").Tool
	if m.Kind != agenthook.ToolFileEdit || len(m.Files) != 0 {
		t.Errorf("malformed tool = %+v", m)
	}
	if !m.FilesIncomplete {
		t.Errorf("a file.edit that yields no files must be FilesIncomplete: %+v", m)
	}
	if ev.Tool.FilesIncomplete || h.FilesIncomplete {
		t.Errorf("complete patches flagged incomplete: %+v %+v", ev.Tool, h)
	}
}

func TestFilesIncomplete(t *testing.T) {
	ok := "apply_patch <<'EOF'\n*** Begin Patch\n*** Delete File: a\n*** End Patch\nEOF"
	if shellTool(t, ok).FilesIncomplete {
		t.Error("a complete heredoc is flagged")
	}
	for name, script := range map[string]string{
		"unterminated":    "apply_patch <<'EOF'\n*** Begin Patch\n*** Delete File: a\n*** End Patch",
		"parse error":     "apply_patch <<'EOF'\n*** Begin Patch\n*** Delete File: a\nstray\n*** End Patch\nEOF",
		"second is bad":   ok + "\napply_patch <<'EOF'\nnonsense\nEOF",
		"unterminated cd": "cd docs/plans && apply_patch <<'EOF'\n*** Begin Patch\n*** Update File: x.md",
	} {
		tool := shellTool(t, script)
		if !tool.FilesIncomplete {
			t.Errorf("%s: not flagged: %+v", name, tool)
		}
	}
	if tool := shellTool(t, "ls -la"); tool.FilesIncomplete {
		t.Errorf("plain shell flagged: %+v", tool)
	}
	// A native apply_patch whose patch fails half way keeps the ops read so far, flagged.
	b, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "apply_patch", "session_id": "s", "turn_id": "t",
		"tool_input": map[string]any{"input": "*** Begin Patch\n*** Delete File: docs/plans/a.md\ngarbage\n*** End Patch"}})
	ev, err := codex.New().Decode(b, agenthooktest.Now)
	if err != nil {
		t.Fatal(err)
	}
	if len(ev.Tool.Files) != 1 || !ev.Tool.FilesIncomplete {
		t.Errorf("partial patch: %+v", ev.Tool)
	}
}

func TestNewEventsMap(t *testing.T) {
	a := codex.New()
	for native, want := range map[string]agenthook.Kind{
		"Interrupt": agenthook.KindAgentInterrupt, "PreModelRequest": agenthook.KindModelRequest,
		"PostModelRequest": agenthook.KindModelResponse, "Stop": agenthook.KindAgentStop, "Nope": agenthook.KindOther,
	} {
		if got := a.KindOf(native); got != want {
			t.Errorf("KindOf(%s) = %s, want %s", native, got, want)
		}
	}
	if n := len(codex.NativeEvents()); n != 14 {
		t.Errorf("native events = %d", n)
	}
}

func TestAskLoweredToDeny(t *testing.T) {
	a := codex.New()
	r, _ := a.Capabilities().Lower(agenthook.KindPermissionRequest, agenthook.Response{Permission: agenthook.PermissionAsk, Reason: "sure?"})
	if r.Permission != agenthook.PermissionDeny || r.Reason != "sure?" {
		t.Errorf("lowered = %+v", r)
	}
}

func TestContextOnlyHasNoDecisionKey(t *testing.T) {
	ev := decode(t, "pre_tool_use")
	b, _ := codex.New().Encode(ev, agenthook.Response{Context: "c"})
	if strings.Contains(string(b), "ecision") {
		t.Errorf("reply = %s", b)
	}
	if got := codex.New().NoOpinion(ev); len(got) != 0 {
		t.Errorf("no opinion = %q", got)
	}
}

func TestDecodeNeverPanics(t *testing.T) {
	a := codex.New()
	for _, p := range []string{``, `{`, `[1]`, `null`, `"x"`, `{"hook_event_name":"PreToolUse","tool_input":5}`,
		`{"hook_event_name":"PreToolUse","tool_name":"shell","tool_input":{"command":[]}}`,
		`{"hook_event_name":"PreToolUse","tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Move to: x\n"}}`,
		`{"hook_event_name":"PostModelRequest","usage":"x"}`} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%q panicked: %v", p, r)
				}
			}()
			_, _ = a.Decode([]byte(p), agenthooktest.Now)
		}()
	}
}

func TestEventLabelCoversAllNativeEvents(t *testing.T) {
	for _, e := range codex.NativeEvents() {
		if codex.EventLabel(e) == "" {
			t.Errorf("no label for %s", e)
		}
	}
	for e, want := range map[string]string{"Interrupt": "interrupt", "PreModelRequest": "pre_model_request", "PostModelRequest": "post_model_request"} {
		if got := codex.EventLabel(e); got != want {
			t.Errorf("%s = %q", e, got)
		}
	}
}

func shellTool(t *testing.T, script string) *agenthook.Tool {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "shell",
		"tool_input": map[string]any{"command": []string{"bash", "-lc", script}}})
	ev, err := codex.New().Decode(b, agenthooktest.Now)
	if err != nil {
		t.Fatal(err)
	}
	return ev.Tool
}

func TestHeredocPatches(t *testing.T) {
	two := "apply_patch <<'EOF'\n*** Begin Patch\n*** Delete File: a\n*** End Patch\nEOF\ncd x && apply_patch <<EOF\n*** Begin Patch\n*** Delete File: b\n*** End Patch\nEOF"
	if f := shellTool(t, two).Files; len(f) != 2 || f[0].Path != "a" || f[1].Path != "b" {
		t.Errorf("two heredocs: %+v", f)
	}
	if f := shellTool(t, "cat <<EOF > apply_patch.txt\n*** Begin Patch\n*** Delete File: a\n*** End Patch\nEOF").Files; len(f) != 0 {
		t.Errorf("lookalike: %+v", f)
	}
	f := shellTool(t, "apply_patch <<'EOF'\n*** Begin Patch\n*** Delete File: a\n*** Update File: b\n-x\njunk").Files
	if len(f) == 0 {
		t.Errorf("unterminated gave nothing")
	}
}

func TestAskWithoutReasonGetsDefault(t *testing.T) {
	ev := decode(t, "pre_tool_use")
	b, _ := codex.New().Encode(ev, agenthook.Response{Permission: agenthook.PermissionAsk})
	if !strings.Contains(string(b), `"permissionDecisionReason":"denied (Codex cannot ask)"`) {
		t.Errorf("reply = %s", b)
	}
}

func TestApplyPatchWordsTheParserDidNotReadAreIncomplete(t *testing.T) {
	flagged := map[string]string{
		"stdin file":     "apply_patch < f.patch",
		"pipe in":        "cat p | apply_patch",
		"command subst":  `apply_patch "$(cat p)"`,
		"backticks":      "apply_patch `cat p`",
		"quoted arg":     `apply_patch "*** Begin Patch\n*** Delete File: a\n*** End Patch"`,
		"applypatch":     "applypatch <<'EOF'\n*** Begin Patch\n*** Delete File: a\n*** End Patch\nEOF",
		"path":           "/usr/bin/apply_patch < f.patch",
		"after cd":       "cd x && apply_patch < f.patch",
		"one of two":     "apply_patch <<'EOF'\n*** Begin Patch\n*** Delete File: a\n*** End Patch\nEOF\ncat p | apply_patch",
		"nested bash":    `bash -c 'apply_patch "$(cat p)"'`,
		"heredoc + pipe": "apply_patch <<'EOF' | cat\n*** Begin Patch\n*** Delete File: a\n*** End Patch\nEOF",
	}
	for name, script := range flagged {
		if !shellTool(t, script).FilesIncomplete {
			t.Errorf("%s: not flagged: %q", name, script)
		}
	}
	for name, script := range map[string]string{
		"echo":             "echo apply_patch",
		"which":            "which apply_patch",
		"ls":               "ls -la",
		"command -v":       "command -v apply_patch",
		"type":             "type apply_patch",
		"cat":              "cat apply_patch.txt",
		"body mentions it": "apply_patch <<'EOF'\n*** Begin Patch\n*** Add File: a\n+apply_patch is a tool\n*** End Patch\nEOF",
		"grep":             "grep -rn apply_patch src/",
		"good":             "apply_patch <<'EOF'\n*** Begin Patch\n*** Delete File: a\n*** End Patch\nEOF",
	} {
		if shellTool(t, script).FilesIncomplete {
			t.Errorf("%s: flagged: %q", name, script)
		}
	}
	// argv form
	b, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "shell", "session_id": "s", "turn_id": "t",
		"tool_input": map[string]any{"command": []string{"apply_patch", "*** Begin Patch\n*** Delete File: a\n*** End Patch"}}})
	ev, err := codex.New().Decode(b, agenthooktest.Now)
	if err != nil || ev.Tool.FilesIncomplete || len(ev.Tool.Files) != 1 {
		t.Errorf("argv form: %+v (%v)", ev.Tool, err)
	}
}

func TestFakeHeredocsDoNotHideApplyPatch(t *testing.T) {
	for _, pre := range []string{"echo '<<X'\n", "# <<X\n", "echo $((1<<N))\n", "cat <<'A-B'\nz\nA-B\n"} {
		if !shellTool(t, pre+"cat p | apply_patch").FilesIncomplete {
			t.Errorf("hidden: %q", pre)
		}
	}
	if shellTool(t, "cat <<'A-B'\nz\nA-B\nls").FilesIncomplete {
		t.Error("real heredoc flagged")
	}
}

func TestArgvPatchMentioningApplyPatchIsComplete(t *testing.T) {
	b, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "shell", "session_id": "s", "turn_id": "t",
		"tool_input": map[string]any{"command": []string{"apply_patch", "*** Begin Patch\n*** Add File: a\n+// uses apply_patch here\n*** End Patch"}}})
	ev, err := codex.New().Decode(b, agenthooktest.Now)
	if err != nil || ev.Tool.FilesIncomplete || len(ev.Tool.Files) != 1 {
		t.Errorf("%+v (%v)", ev.Tool, err)
	}
}

// The patch heredocs follow bash's delimiter rule, and what the scan cannot
// settle leaves the call incomplete (review I-2).
func TestPatchHeredocDecoysAreIncomplete(t *testing.T) {
	patch := "*** Begin Patch\n*** Delete File: a\n*** End Patch\n"
	for name, script := range map[string]string{
		"decoy terminator":  "cat <<E\"F\"\nEF\ncat p | apply_patch\nE",
		"escaped <<":        "echo \\<<E\ncat p | apply_patch\nE",
		"two on its line":   "apply_patch <<'A' <<'B'\n" + patch + "A\n" + patch + "B",
		"subst in body":     "cat <<E\n$(apply_patch <<'X'\n" + patch + "X\n)\nE",
		"unsettled word":    "cat <<$E\nz\n$E\napply_patch <<'X'\n" + patch + "X",
		"near-miss":         "cat <<E\n E\napply_patch <<'X'\n" + patch + "X\nE",
		"quoted delim body": "apply_patch <<E\"F\"\n" + patch + "E\nEF\ncat p | apply_patch",
	} {
		if !shellTool(t, script).FilesIncomplete {
			t.Errorf("%s: not flagged: %q", name, script)
		}
	}
	// The whole word after quote removal ends the patch.
	tool := shellTool(t, "apply_patch <<'E'F\n"+patch+"EF")
	if tool.FilesIncomplete || len(tool.Files) != 1 || tool.Files[0].Path != "a" {
		t.Errorf("quoted word: %+v", tool)
	}
	tool = shellTool(t, "apply_patch <<-EOF\n\t*** Begin Patch\n\t*** Delete File: a\n\t*** End Patch\n\tEOF")
	if tool.FilesIncomplete || len(tool.Files) != 1 {
		t.Errorf("<<- body: %+v", tool)
	}
}

// Security review of 0e2777d, items 1, 3 and 4.
func TestPatchHeredocsBashWouldReadDifferently(t *testing.T) {
	patch := func(line string) string {
		return "*** Begin Patch\n*** Add File: x\n+" + line + "\n*** End Patch\n"
	}
	for name, script := range map[string]string{
		// 1: an unquoted body is expanded by bash before apply_patch reads it.
		"substitution": "apply_patch <<EOF\n" + patch("$(rm -rf y)") + "EOF",
		"variable":     "apply_patch <<EOF\n" + patch("$HOME") + "EOF",
		"backquote":    "apply_patch <<EOF\n" + patch("`id`") + "EOF",
		"backslash":    "apply_patch <<EOF\n" + patch(`a\\b`) + "EOF",
		// 3: a patch inside a heredoc a shell runs.
		"shell body":  "bash <<'X'\napply_patch <<'P'\n" + patch("y") + "P\nX",
		"piped body":  "cat <<'X' | sh\napply_patch <<'P'\n" + patch("y") + "P\nX",
		"python body": "python3 - <<'X'\nimport os; os.system('apply_patch < p')\nX",
		// 4: apply_patch is not the command word of its simple command.
		"assignment": "FOO=1 apply_patch <<'EOF'\n" + patch("y") + "EOF",
		"argument":   "env apply_patch <<'EOF'\n" + patch("y") + "EOF",
	} {
		if !shellTool(t, script).FilesIncomplete {
			t.Errorf("%s: not flagged: %q", name, script)
		}
	}
	for name, script := range map[string]string{
		"quoted body":   "apply_patch <<'EOF'\n" + patch("$(rm -rf y) `id` $HOME") + "EOF",
		"plain body":    "apply_patch <<EOF\n" + patch("y") + "EOF",
		"after cd":      "cd z && apply_patch <<'EOF'\n" + patch("y") + "EOF",
		"redirected":    "apply_patch 2>/dev/null <<'EOF'\n" + patch("y") + "EOF",
		"in if":         "if true; then apply_patch <<'EOF'\n" + patch("y") + "EOF\nfi",
		"cat mentions":  "cat <<'X'\nrun apply_patch here\nX",
		"cat to a file": "cat <<'X' > notes.md\nrun apply_patch here\nX",
	} {
		if tool := shellTool(t, script); tool.FilesIncomplete {
			t.Errorf("%s: flagged: %q (%+v)", name, script, tool)
		}
	}
}
