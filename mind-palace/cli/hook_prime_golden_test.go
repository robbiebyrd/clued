package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/hostinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// goldenDoc is a plan or story of the golden fixture.
func goldenDoc(id, title, typ, status, progress, criterion string) string {
	return fmt.Sprintf(`---
id: %s
title: %s
purpose: Prove the report
type: %s
status: %s
priority: "2"
created: "2026-03-04T05:06:07.000Z"
updated: "2026-03-04T05:06:07.000Z"
progress:
  "1":
    status: %s
---

# %s

## Steps

### 1: Only step

Do it.

## Acceptance Criteria

- [%s] It works
`, id, title, typ, status, progress, title, criterion)
}

// goldenRepo is a repository with every part of the report filled, the same
// on every run: a feature branch ahead of origin/main with a dirty file,
// plans, stories (one of which the status review asks about), projects of two
// toolchains and a mise.toml.
func goldenRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		if out, err := osexec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write("README.md", "# Golden\n\nA fixture.\n")
	write("AGENTS.md", strings.Repeat("rule\n", 70))
	write("mise.toml", "[tools]\ngo = \"1.26\"\n")
	write("api/go.mod", "module example.com/api\n")
	write("web/package.json", "{}\n")
	write("docs/stories/0001-abc-feat-finished.md", goldenDoc("0001-abc", "Finished", "feat", "in_progress", "complete", "x"))
	write("docs/stories/0002-bcd-bug-open.md", goldenDoc("0002-bcd", "Open", "bug", "ready", "pending", " "))
	write("docs/stories/0003-cde-task-done.md", goldenDoc("0003-cde", "Done", "task", "complete", "complete", "x"))
	write("docs/plans/0001-def-impl-first.md", goldenDoc("0001-def", "First", "impl", "ready", "pending", " "))
	write("docs/plans/0002-efg-impl-second.md", goldenDoc("0002-efg", "Second", "impl", "in_progress", "pending", " "))
	git("init", "-q", "-b", "main")
	git("add", ".")
	git("commit", "-q", "-m", "first")
	git("remote", "add", "origin", "git@github.com:o/golden.git")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	git("checkout", "-q", "-b", "feature/x")
	write("new.txt", "new\n")
	git("add", ".")
	git("commit", "-q", "-m", "second")
	write("dirty.txt", "dirty\n")
	return root
}

// TestSessionStartReportGolden holds the whole context a session starts with,
// the status review and then the prime report, byte for byte: collected with
// no cache and again from the cache. The golden file was written before the
// collection was made faster (story 0264-a8r).
func TestSessionStartReportGolden(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in commands are shell scripts")
	}
	gitPath, err := osexec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "t")
		t.Setenv("GIT_"+who+"_EMAIL", "t@example.com")
		t.Setenv("GIT_"+who+"_DATE", "2026-03-04T05:06:07Z")
	}
	root := goldenRepo(t)

	bin := t.TempDir()
	for name, out := range map[string]string{
		"gh":   `[{"number":12,"title":"Add new","url":"https://example.com/pr/12","state":"OPEN","isDraft":false}]`,
		"go":   "go version go1.0 test/test",
		"node": "v1.0.0",
		"npm":  "2.0.0",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho '"+out+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", strings.Join([]string{bin, filepath.Dir(gitPath), "/usr/bin", "/bin"}, string(os.PathListSeparator)))

	ctx := context.Background()
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	st := memsession.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: testAccount, ProjectPath: filepath.ToSlash(root), Cwd: root, GitOrigin: "git@github.com:o/golden.git", LastSeen: at}))
	for i, c := range []string{"go test ./...", "ls -la"} {
		must(st.InsertHookEvent(ctx, session.Doc{
			"session_id": "s1", "account_id": testAccount, "tool_name": "Bash", "tool_input": map[string]any{"command": c},
			"agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.pre", "tool": map[string]any{"name": "Bash", "kind": "shell", "command": c}},
			"created_at":  at.Add(time.Duration(i) * time.Minute),
		}))
	}
	for i, m := range []struct{ id, kind, text string }{
		{"memory-pinned/github.com/o/golden", "memory-pinned", "Always run the checks."},
		{"memory-handoff/github.com/o/golden/1", "memory-handoff", "Next: wire the listener."},
	} {
		must(st.InsertHookEvent(ctx, session.Doc{
			"account_id": testAccount, "hook_event_name": session.MemoryEventName, "cwd": root, "created_at": at.Add(time.Duration(i) * time.Minute),
			"memory": map[string]any{"id": m.id, "kind": m.kind, "project": "github.com/o/golden", "text": m.text, "hash": "h-" + m.kind},
		}))
	}
	sessionEnv(t, st)
	t.Setenv("CLUED_PORT", "1") // no daemon
	t.Setenv("CLAUDE_SESSION_ID", "")
	home := t.TempDir()
	t.Setenv("HOME", home)

	start := func() string {
		t.Helper()
		in, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "cwd": root, "session_id": "now"})
		r := hookRun(t, string(in))
		var out struct {
			HookSpecificOutput struct {
				AdditionalContext string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		if r.code != 0 || json.Unmarshal([]byte(r.stdout), &out) != nil {
			t.Fatalf("code %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
		}
		return strings.NewReplacer(
			session.EncodeProjectPath(filepath.ToSlash(root)), "<project_path>",
			root, "<root>",
			home, "<home>",
			prime.HostLine(hostinfo.Read()), "<host>",
		).Replace(out.HookSpecificOutput.AdditionalContext) + "\n"
	}
	cold := start()
	golden := filepath.Join("..", "testdata", "session-start.golden")
	if *updateGolden {
		must(os.WriteFile(golden, []byte(cold), 0o644))
	}
	want, err := os.ReadFile(golden)
	must(err)
	if cold != string(want) {
		t.Errorf("collected with no cache, the context differs from %s:\n--- got ---\n%s\n--- want ---\n%s", golden, cold, want)
	}
	if warm := start(); warm != string(want) {
		t.Errorf("collected from the cache, the context differs from %s:\n--- got ---\n%s\n--- want ---\n%s", golden, warm, want)
	}
}
