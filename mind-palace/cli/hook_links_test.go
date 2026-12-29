package cli

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/server"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

// linkedRepo is a repository whose sessions a clued server stores, and what
// makes the JSON of a hook event there.
func linkedRepo(t *testing.T) (root string, event func(map[string]any) string) {
	t.Helper()
	sessionEnv(t, nil)
	openSessionStore = openSessionStoreReal // put back by sessionEnv's cleanup
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_SESSION_ID", "")
	root = t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:o/linked.git"}} {
		if out, err := osexec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	tokens := auth.OpenTokenFile(filepath.Join(t.TempDir(), "tokens.json"))
	key, err := tokens.CreateEnvironmentKey("cloud-env", "acct", []string{"*"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	c := server.NewClued(server.CluedOptions{
		Version: "test", Tokens: tokens, Exchange: tokens, Sessions: memsession.New(),
		Open:   func(_ context.Context, p string) (store.Store, error) { return memstore.New(p), nil },
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	t.Cleanup(c.Close)
	ts := httptest.NewServer(c.Handler)
	t.Cleanup(ts.Close)
	t.Setenv("CLUED_SERVER_URL", ts.URL)
	t.Setenv("CLUED_SERVER_KEY", key)
	return root, func(fields map[string]any) string {
		fields["cwd"] = root
		raw, _ := json.Marshal(fields)
		return string(raw)
	}
}

// linksSection is the LINKS section of the report that a new session gets.
func linksSection(t *testing.T, event func(map[string]any) string) string {
	t.Helper()
	report := strings.ReplaceAll(hookRun(t, event(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "session_id": "second"})).stdout, `\n`, "\n")
	_, links, ok := strings.Cut(report, "=== LINKS ===\n")
	if !ok {
		t.Fatalf("no LINKS in\n%s", report)
	}
	links, _, _ = strings.Cut(links, "\n\n")
	return links
}

// A ticket named in one session's prompt is in the report that the next one
// starts with, by way of a clued server.
func TestAPromptsTicketReachesTheNextSessionsReport(t *testing.T) {
	_, event := linkedRepo(t)
	prompt := event(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "first", "prompt": "Fix ACME-42 as https://acme.atlassian.net/wiki/spaces/ENG/pages/7/Login says"})
	if r := hookRun(t, prompt, "--background"); r.code != 0 {
		t.Fatalf("capture: %+v", r)
	}
	if links := linksSection(t, event); !strings.Contains(links, "ticket: ACME-42") || !strings.Contains(links, "/wiki/spaces/ENG/pages/7") {
		t.Errorf("LINKS = %q", links)
	}
}

// A story that one session finished is active no more, but the next session's
// report still has it, with what the story says now.
func TestAStoryWorkedOnReachesTheNextSessionsReport(t *testing.T) {
	root, event := linkedRepo(t)
	const story = `---
id: 0007-abc
title: Log in with a passkey
type: feat
status: complete
priority: "2"
created: "2026-12-27T20:10:15.768Z"
updated: "2026-12-27T20:10:15.768Z"
---

# Log in with a passkey
`
	for _, dir := range []string{"plans", "stories"} {
		if err := os.MkdirAll(filepath.Join(root, "docs", dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "stories", "0007-abc-feat-log-in-with-a-passkey.md"), []byte(story), 0o644); err != nil {
		t.Fatal(err)
	}
	done := event(map[string]any{"hook_event_name": "PostToolUse", "session_id": "first", "tool_name": "mcp__plugin_clued_mind-palace__story_setStatus",
		"tool_input": map[string]any{"story": "0007-abc", "status": "complete"}, "tool_response": []any{map[string]any{"type": "text", "text": "{}"}}})
	if r := hookRun(t, done, "--background"); r.code != 0 {
		t.Fatalf("capture: %+v", r)
	}
	if links := linksSection(t, event); links != "story: 0007-abc [feat/complete] Log in with a passkey" {
		t.Errorf("LINKS = %q", links)
	}
}
