package hookguard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
)

const codexPlan = `---
id: 0001-abc
title: X
type: impl
status: ready
priority: "2"
created: "2026-10-10T02:27:00.171Z"
updated: "2026-10-10T03:05:44.604Z"
progress:
  "1":
    status: pending
---

# X

## Summary

Build the thing.

Second paragraph.
`

const codexPlanPath = "docs/plans/0001-abc-impl-x.md"

func codexRepo(t *testing.T) (string, Dirs) {
	t.Helper()
	root, dirs := guardDir(t)
	if err := os.WriteFile(filepath.Join(root, codexPlanPath), []byte(codexPlan), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("hello\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, dirs
}

// codexCall decodes a Codex PreToolUse payload and maps it for the guard.
func codexCall(t *testing.T, cwd, tool string, toolInput map[string]any) WriteCall {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool, "session_id": "s", "turn_id": "t", "cwd": cwd, "tool_input": toolInput})
	ev, err := codex.New().Decode(payload, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return WriteCallFor(ev)
}

func patchCall(t *testing.T, cwd string, body string) WriteCall {
	t.Helper()
	return codexCall(t, cwd, "apply_patch", map[string]any{"input": "*** Begin Patch\n" + body + "*** End Patch\n"})
}

func shellCall(t *testing.T, cwd string, argv ...string) WriteCall {
	t.Helper()
	return codexCall(t, cwd, "shell", map[string]any{"command": argv})
}

func TestCodexPatchesAgainstAPlan(t *testing.T) {
	root, dirs := codexRepo(t)
	deny := map[string]string{
		"add a new plan":                "*** Add File: docs/plans/0009-zzz-impl-new.md\n+---\n+id: 0009-zzz\n+---\n",
		"remove the H1":                 "*** Update File: " + codexPlanPath + "\n@@\n ---\n \n-# X\n+# Y\n \n ## Summary\n",
		"insert after the front matter": "*** Update File: " + codexPlanPath + "\n@@\n     status: pending\n ---\n+inserted\n \n # X\n",
		"change a front matter line":    "*** Update File: " + codexPlanPath + "\n@@\n-status: ready\n+status: complete\n priority: \"2\"\n",
		"delete the plan":               "*** Delete File: " + codexPlanPath + "\n",
		"move the plan":                 "*** Update File: " + codexPlanPath + "\n*** Move to: docs/plans/archive/0001-abc-impl-x.md\n@@\n-Build the thing.\n+Build it.\n",
		"move into the plans":           "*** Update File: README.md\n*** Move to: docs/plans/0001-abc-impl-y.md\n@@\n-hello\n+hello!\n",
		"a hunk that matches nothing":   "*** Update File: " + codexPlanPath + "\n@@\n-no such line\n+x\n",
		"an absolute path":              "*** Delete File: " + filepath.Join(root, codexPlanPath) + "\n",
		"a path through ..":             "*** Update File: docs/stories/../plans/0001-abc-impl-x.md\n@@\n-status: ready\n+status: complete\n",
		"a superpowers plan":            "*** Add File: docs/superpowers/plans/2026-12-22-x.md\n+# plan\n",
		"a new superpowers design":      "*** Add File: docs/superpowers/specs/2026-12-22-x.md\n+# d\n",
		"a template":                    "*** Update File: docs/plans/templates/default.md\n@@\n-# {{title}}\n+# T\n",
	}
	for name, body := range deny {
		t.Run("deny "+name, func(t *testing.T) {
			d := CheckWrite(patchCall(t, root, body), dirs)
			if !d.Denied() {
				t.Fatalf("got %+v, want a denial", d)
			}
		})
	}
	wantDeny(t, CheckWrite(patchCall(t, root, deny["a hunk that matches nothing"]), dirs), "patch does not match "+codexPlanPath, "plan_update")
	wantDeny(t, CheckWrite(patchCall(t, root, deny["remove the H1"]), dirs), "H1", "plan_setTitle")
	wantDeny(t, CheckWrite(patchCall(t, root, deny["insert after the front matter"]), dirs), "front matter")
	wantDeny(t, CheckWrite(patchCall(t, root, deny["add a new plan"]), dirs), "plan_create")
	wantDeny(t, CheckWrite(patchCall(t, root, deny["delete the plan"]), dirs), "plan_update", "plan_setStatus")

	allow := map[string]string{
		"body lines with the H1 as context": "*** Update File: " + codexPlanPath + "\n@@\n # X\n \n ## Summary\n \n-Build the thing.\n+Build it.\n \n Second paragraph.\n",
		"an insertion in the body":          "*** Update File: " + codexPlanPath + "\n@@\n Build the thing.\n+\n+Inserted paragraph.\n \n Second paragraph.\n",
		"an insertion after the H1 line":    "*** Update File: " + codexPlanPath + "\n@@\n # X\n+tagline\n \n ## Summary\n",
		"README and the plan's body":        "*** Update File: README.md\n@@\n-hello\n+hello!\n*** Update File: " + codexPlanPath + "\n@@\n-Second paragraph.\n+Third.\n",
		"a new file elsewhere":              "*** Add File: src/new.go\n+package x\n",
		"a plan-like path elsewhere":        "*** Delete File: other/docs/plans/x.md\n",
	}
	for name, body := range allow {
		t.Run("allow "+name, func(t *testing.T) {
			d := CheckWrite(patchCall(t, root, body), dirs)
			if d.Denied() {
				t.Fatalf("denied: %+v", d)
			}
		})
	}
	// A body edit proceeds with the usual context.
	d := CheckWrite(patchCall(t, root, allow["body lines with the H1 as context"]), dirs)
	if d == nil || !strings.Contains(d.Context, "plan_update") {
		t.Errorf("context = %+v", d)
	}
}

func TestCodexShellRules(t *testing.T) {
	root, dirs := codexRepo(t)
	wantDeny(t, CheckWrite(shellCall(t, root, "bash", "-lc", "rm "+codexPlanPath), dirs), "plan_update", "plan_setStatus")
	wantAllow(t, CheckWrite(shellCall(t, root, "bash", "-lc", "ls docs/plans"), dirs))
	wantAllow(t, CheckWrite(shellCall(t, root, "bash", "-lc", "go test ./..."), dirs))
}

func TestCodexHeredocPatches(t *testing.T) {
	root, dirs := codexRepo(t)
	heredoc := func(prefix, body string) string {
		return prefix + "apply_patch <<'EOF'\n*** Begin Patch\n" + body + "*** End Patch\nEOF"
	}
	bodyEdit := "*** Update File: " + codexPlanPath + "\n@@\n-Build the thing.\n+Build it.\n"
	h1Edit := "*** Update File: " + codexPlanPath + "\n@@\n-# X\n+# Y\n"
	wantDeny(t, CheckWrite(shellCall(t, root, "bash", "-lc", heredoc("", h1Edit)), dirs), "H1")
	if d := CheckWrite(shellCall(t, root, "bash", "-lc", heredoc("", bodyEdit)), dirs); d.Denied() {
		t.Errorf("body edit denied: %+v", d)
	}
	// The heredoc's paths are relative to a directory the script moved to;
	// the adapter does not apply the cd, the guard checks both ways.
	cd := "*** Update File: 0001-abc-impl-x.md\n@@\n-# X\n+# Y\n"
	wantDeny(t, CheckWrite(shellCall(t, root, "bash", "-lc", heredoc("cd docs/plans && ", cd)), dirs), "H1")
	wantDeny(t, CheckWrite(shellCall(t, root, "bash", "-lc", heredoc("cd docs/plans && ", "*** Delete File: 0001-abc-impl-x.md\n")), dirs), "plan_update")
	// A cd out of the repository does not hide an absolute or .. path.
	wantDeny(t, CheckWrite(shellCall(t, root, "bash", "-lc", heredoc("cd /tmp && ", "*** Delete File: "+filepath.Join(root, codexPlanPath)+"\n")), dirs), "plan_update")
	wantDeny(t, CheckWrite(shellCall(t, filepath.Join(root, "src"), "bash", "-lc", heredoc("", "*** Delete File: ../"+codexPlanPath+"\n")), dirs), "plan_update")
	// argv form
	wantDeny(t, CheckWrite(shellCall(t, root, "apply_patch", "*** Begin Patch\n"+h1Edit+"*** End Patch\n"), dirs), "H1")
}

func TestCodexUnparseablePatchIsDenied(t *testing.T) {
	root, dirs := codexRepo(t)
	cases := map[string]WriteCall{
		"no begin marker":      codexCall(t, root, "apply_patch", map[string]any{"input": "not a patch"}),
		"garbage mid-way":      codexCall(t, root, "apply_patch", map[string]any{"input": "*** Begin Patch\n*** Update File: README.md\n@@\n-hello\n+hi\n*** Move to: x\n*** Move to: y\n*** End Patch\n"}),
		"unterminated heredoc": shellCall(t, root, "bash", "-lc", "apply_patch <<'EOF'\n*** Begin Patch\n*** Update File: README.md\n@@\n-hello\n+hi\n"),
		"bad heredoc":          shellCall(t, root, "bash", "-lc", "apply_patch <<'EOF'\nstray\nEOF"),
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if !c.FilesIncomplete {
				t.Fatalf("mapping lost FilesIncomplete: %+v", c)
			}
			d := CheckWrite(c, dirs)
			wantDeny(t, d, "docs/plans/", "docs/stories/", SuperpowersPlansDir, "plan_*")
		})
	}
	// The parsed part is still checked first, with its own reason.
	c := codexCall(t, root, "apply_patch", map[string]any{"input": "*** Begin Patch\n*** Delete File: " + codexPlanPath + "\ngarbage\n*** End Patch\n"})
	wantDeny(t, CheckWrite(c, dirs), "plan_update", "plan_setStatus")
	// The flag alone is enough.
	wantDeny(t, CheckWrite(WriteCall{Cwd: root, Tool: "apply_patch", FilesIncomplete: true}, dirs), "mind-palace manages")
}

func TestCdChainsAreResolvedCumulatively(t *testing.T) {
	root, dirs := codexRepo(t)
	h1 := "*** Update File: 0001-abc-impl-x.md\n@@\n-# X\n+# Y\n"
	patch := func(prefix, body string) WriteCall {
		return shellCall(t, root, "bash", "-lc", prefix+"apply_patch <<'EOF'\n*** Begin Patch\n"+body+"*** End Patch\nEOF")
	}
	for _, prefix := range []string{"cd docs && cd plans && ", "cd docs; cd plans; ", "pushd docs && pushd plans && ", "cd docs/plans && ", "cd 'docs/plans' && ", `cd "docs" && cd plans && `} {
		wantDeny(t, CheckWrite(patch(prefix, h1), dirs), "H1")
	}
	// Unresolvable moves: a relative path cannot be placed, so the call is denied.
	for _, prefix := range []string{"cd $D && ", "cd - && ", "cd && ", "popd && ", "(cd docs && cd plans) && ", "cd ~/x && ", "cd docs/* && ", "cd 'my dir' && ", "cd docs && cd $(echo plans) && ", "env -C docs/plans ", "cd docs/pl{ans,x} && ", "cd `pwd` && ", "cd docs && popd && "} {
		wantDeny(t, CheckWrite(patch(prefix, "*** Update File: README.md\n@@\n-hello\n+hi\n"), dirs), "mind-palace manages")
	}
	// A cd count the parser did not resolve (one inside a variable assignment word).
	wantDeny(t, CheckWrite(patch("true; x=1 cd docs && ", "*** Update File: README.md\n@@\n-hello\n+hi\n"), dirs), "mind-palace manages")
	// Absolute paths are placed whatever the script does.
	abs := filepath.Join(root, "README.md")
	if d := CheckWrite(patch("cd $D && ", "*** Update File: "+abs+"\n@@\n-hello\n+hi\n"), dirs); d.Denied() {
		t.Errorf("absolute path outside the managed dirs denied: %+v", d)
	}
	wantDeny(t, CheckWrite(patch("cd $D && ", "*** Delete File: "+filepath.Join(root, codexPlanPath)+"\n"), dirs), "plan_update")
	// Plain cd that stays resolved and outside is allowed.
	if d := CheckWrite(patch("cd src && ", "*** Update File: README.md\n@@\n-hello\n+hi\n"), dirs); d.Denied() {
		t.Errorf("resolved cd denied: %+v", d)
	}
}

func TestWriteCallFor(t *testing.T) {
	decode := func(tool string, input map[string]any) WriteCall { return decodeInput(tool, "/r", mustJSON(input)) }
	// Claude file tools that name no file fail closed.
	for tool, in := range map[string]map[string]any{
		"Write": nil, "Edit": {"old_string": "a"}, "MultiEdit": {"file_path": "x", "edits": []any{}}, "NotebookEdit": {"cell": 1},
	} {
		if c := decode(tool, in); !c.FilesIncomplete {
			t.Errorf("%s with no files: %+v", tool, c)
		}
	}
	if c := decode("Write", map[string]any{"file_path": "x", "content": "y"}); c.FilesIncomplete {
		t.Errorf("Write with a file: %+v", c)
	}
	// Only a shell tool's command is shell-checked.
	if c := decode("Bash", map[string]any{"command": "ls"}); c.Command != "ls" {
		t.Errorf("Bash: %+v", c)
	}
	for _, tool := range []string{"Task", "WebFetch", "mcp__x__y", "Read"} {
		if c := decode(tool, map[string]any{"command": "rm -rf docs/plans"}); c.Command != "" {
			t.Errorf("%s: command kept: %+v", tool, c)
		}
	}
	c := codexCall(t, "/r", "shell", map[string]any{"command": []string{"bash", "-lc", "ls"}})
	if c.Command != "ls" {
		t.Errorf("codex shell: %+v", c)
	}
	wantAllow(t, CheckWrite(decode("Task", map[string]any{"command": "rm -rf docs/plans"}), Dirs{Plans: "/r/docs/plans"}))
}

func mustJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

func TestCdWordsHiddenByQuotesAreStillSeen(t *testing.T) {
	root, dirs := codexRepo(t)
	h1 := "*** Update File: 0001-abc-impl-x.md\n@@\n-# X\n+# Y\n"
	patch := func(prefix, body string) WriteCall {
		return shellCall(t, root, "bash", "-lc", prefix+"apply_patch <<'EOF'\n*** Begin Patch\n"+body+"*** End Patch\nEOF")
	}
	for _, prefix := range []string{`"cd" docs && "cd" plans && `, `'cd' docs/plans && `, `c\d docs/plans && `, `cd "docs/plans" && `, `cd docs/pl\ans && `} {
		wantDeny(t, CheckWrite(patch(prefix, h1), dirs), "H1")
	}
}

func TestCdInAHeredocBodyIsNotACd(t *testing.T) {
	root, dirs := codexRepo(t)
	patch := func(body string) WriteCall {
		return shellCall(t, root, "bash", "-lc", "apply_patch <<'EOF'\n*** Begin Patch\n"+body+"*** End Patch\nEOF")
	}
	readme := "*** Update File: README.md\n@@\n hello\n+cd mind-palace\n+run cd mind-palace\n world\n"
	if d := CheckWrite(patch(readme), dirs); d.Denied() {
		t.Errorf("README patch mentioning cd denied: %+v", d)
	}
	wantDeny(t, CheckWrite(patch("*** Update File: "+codexPlanPath+"\n@@\n-# X\n+cd mind-palace\n"), dirs), "H1")
	// A real cd before a heredoc whose body also says cd is still followed.
	wantDeny(t, CheckWrite(shellCall(t, root, "bash", "-lc", "cd docs/plans && apply_patch <<'EOF'\n*** Begin Patch\n*** Update File: 0001-abc-impl-x.md\n@@\n-# X\n+cd y\n*** End Patch\nEOF"), dirs), "H1")
	// An unterminated heredoc's remainder is body.
	if d := CheckWrite(shellCall(t, root, "bash", "-lc", "apply_patch <<EOF\n*** Begin Patch\n*** Update File: README.md\n@@\n-hello\n+cd x\n*** End Patch"), dirs); d.Denied() && !strings.Contains(d.Reason, "mind-palace manages") {
		t.Errorf("unexpected: %+v", d)
	}
}

func TestFakeHeredocsDoNotHideACd(t *testing.T) {
	root, dirs := codexRepo(t)
	patch := "apply_patch <<'EOF'\n*** Begin Patch\n*** Update File: 0001-abc-impl-x.md\n@@\n-# X\n+# Y\n*** End Patch\nEOF"
	for name, pre := range map[string]string{
		"quoted":     "echo '<<X'\ncd docs/plans\n",
		"comment":    "# <<X\ncd docs/plans\n",
		"arithmetic": "echo $((1<<N))\ncd docs/plans\n",
		"hyphen":     "cat <<'A-B'\nz\nA-B\ncd docs/plans\n",
		"dash":       "cat <<-EOF\n\tz\n\tEOF\ncd docs/plans\n",
		"dquote":     "cat <<\"EOF\"\nz\nEOF\ncd docs/plans\n",
		"plain":      "cat <<EOF\nz\nEOF\ncd docs/plans\n",
	} {
		wantDeny(t, CheckWrite(shellCall(t, root, "bash", "-lc", pre+patch), dirs), "H1")
		_ = name
	}
	body := "*** Update File: README.md\n@@\n hello\n+x cd y; cd /\n world\n"
	if d := CheckWrite(shellCall(t, root, "bash", "-lc", "apply_patch <<'EOF'\n*** Begin Patch\n"+body+"*** End Patch\nEOF"), dirs); d.Denied() {
		t.Errorf("cd in body denied: %+v", d)
	}
}
