package plugin_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWriteGuardRoutesNewSpecsToDesignPlans runs the write guard the way
// Claude Code does, through the plugin's shim: a new file under
// docs/superpowers/specs/ is denied with the way to create a dsgn plan, and
// an edit of a design already there is let through.
func TestWriteGuardRoutesNewSpecsToDesignPlans(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	specs := filepath.Join(repo, "docs", "superpowers", "specs")
	if err := os.MkdirAll(specs, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(specs, "2026-10-01-old-design.md")
	if err := os.WriteFile(old, []byte("# Old design\n\nBody.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(repoRoot(t), "scripts", "clued")
	env := remoteEnv(t, home, closedPort(t))
	run := func(tool string, params map[string]any) result {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool, "cwd": repo, "tool_input": params})
		r := runScriptIn(t, repo, shim, string(body), env, "hook", "run", "--agent", "claude-code")
		if r.code != 0 {
			t.Fatalf("write-guard exited %d: %s", r.code, r.stderr)
		}
		return r
	}

	r := run("Write", map[string]any{"file_path": "docs/superpowers/specs/2026-12-21-new-design.md", "content": "# New\n"})
	var out struct {
		HookSpecificOutput struct {
			PermissionDecision       string `json:"permissionDecision"`
			PermissionDecisionReason string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout %q: %v", r.stdout, err)
	}
	if out.HookSpecificOutput.PermissionDecision != "deny" {
		t.Fatalf("new spec: decision %q, want deny (stdout %s)", out.HookSpecificOutput.PermissionDecision, r.stdout)
	}
	for _, want := range []string{"plan_create", `"dsgn"`, "links.plans"} {
		if !strings.Contains(out.HookSpecificOutput.PermissionDecisionReason, want) {
			t.Errorf("reason %q lacks %q", out.HookSpecificOutput.PermissionDecisionReason, want)
		}
	}

	if r := run("Edit", map[string]any{"file_path": old, "old_string": "Body.", "new_string": "Better body."}); strings.TrimSpace(r.stdout) != "" {
		t.Errorf("edit of an existing spec: stdout %q, want nothing (allowed)", r.stdout)
	}
}
