package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/robbiebyrd/clued/mind-palace/markdown"
)

func TestCLISetCheckbox(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plans")
	wd, _ := os.Getwd()
	r := exec(t, dir, "plan", "create", "--input", filepath.Join(wd, "..", "testdata", "create-impl.json"))
	if r.code != 0 {
		t.Fatalf("create: %+v", r)
	}
	id := result(t, r)["frontMatter"].(map[string]any)["id"].(string)
	first := markdown.Checkboxes(planFile(t, dir))[0]

	if r := exec(t, dir, "plan", "set-checkbox", id, "1", "--text="+first.Text); r.code != 0 {
		t.Fatalf("set-checkbox: %+v", r)
	}
	if got := markdown.Checkboxes(planFile(t, dir))[0]; got.State != markdown.StateDone {
		t.Errorf("not ticked: %+v", got)
	}
	if r := exec(t, dir, "plan", "set-checkbox", id, "1", "open"); r.code != 0 {
		t.Fatalf("untick: %+v", r)
	}
	if got := markdown.Checkboxes(planFile(t, dir))[0]; got.State != markdown.StateOpen {
		t.Errorf("not unticked: %+v", got)
	}
	r = exec(t, dir, "plan", "set-checkbox", id, "1", "--text=something else")
	if r.code != 9 || !strings.Contains(r.stdout+r.stderr, "Conflict") {
		t.Errorf("a changed text: %+v", r)
	}
	n := len(markdown.Checkboxes(planFile(t, dir)))
	if r := exec(t, dir, "plan", "set-checkbox", id, "1", fmt.Sprintf("--count=%d", n+1)); r.code != 9 {
		t.Errorf("another count: %+v", r)
	}
	if r := exec(t, dir, "plan", "set-checkbox", id, "1", fmt.Sprintf("--count=%d", n)); r.code != 0 {
		t.Errorf("the same count: %+v", r)
	}
	// --text= is a guard on an empty text, not no guard.
	if r := exec(t, dir, "plan", "set-checkbox", id, "1", "--text="); r.code != 9 {
		t.Errorf("an empty --text: %+v", r)
	}
	r = exec(t, dir, "plan", "set-checkbox", id, "99")
	if r.code != 16 || !strings.Contains(r.stdout+r.stderr, "UnknownCheckbox") {
		t.Errorf("an unknown index: %+v", r)
	}
	if r := exec(t, dir, "plan", "set-checkbox", id, "zero"); r.code != 2 {
		t.Errorf("a bad index: %+v", r)
	}
}

func TestMCPSetCheckbox(t *testing.T) {
	sessionEnv(t, nil)
	dir := t.TempDir()
	rc, cs, ctx := startStdioCommand(t, "--plans-dir", filepath.Join(dir, "plans"), "--stories-dir", filepath.Join(dir, "stories"), "mcp", "--no-session-tools")
	wd, _ := os.Getwd()
	in, err := os.ReadFile(filepath.Join(wd, "..", "testdata", "create-story.json"))
	if err != nil {
		t.Fatal(err)
	}
	var input map[string]any
	if err := json.Unmarshal(in, &input); err != nil {
		t.Fatal(err)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "story_create", Arguments: map[string]any{"input": input}})
	if err != nil || res.IsError {
		t.Fatalf("story_create: %v %+v", err, res)
	}
	doc := planFile(t, filepath.Join(dir, "stories"))
	boxes := markdown.Checkboxes(doc)
	var criterion markdown.Checkbox
	for _, b := range boxes {
		if b.Line > strings.Count(doc[:strings.Index(doc, "## Acceptance Criteria")], "\n") {
			criterion = b
			break
		}
	}
	if criterion.Index == 0 {
		t.Fatalf("no criterion among %+v", boxes)
	}
	id := strings.TrimSuffix(filepath.Base(storyPath(t, filepath.Join(dir, "stories"))), ".md")
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "story_setCheckbox", Arguments: map[string]any{"document": id[:8], "index": criterion.Index, "state": "done", "text": criterion.Text}})
	if err != nil || res.IsError {
		t.Fatalf("story_setCheckbox: %v %+v", err, res)
	}
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
	if got := markdown.Checkboxes(planFile(t, filepath.Join(dir, "stories")))[criterion.Index-1]; got.State != markdown.StateDone {
		t.Errorf("criterion not ticked: %+v", got)
	}
}

func storyPath(t *testing.T, dir string) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "*.md"))
	if len(files) != 1 {
		t.Fatalf("story files: %v", files)
	}
	return files[0]
}
