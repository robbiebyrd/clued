package cli

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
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

// A ticket named in one session's prompt is in the report that the next one
// starts with, by way of a clued server.
func TestAPromptsTicketReachesTheNextSessionsReport(t *testing.T) {
	sessionEnv(t, nil)
	openSessionStore = openSessionStoreReal // put back by sessionEnv's cleanup
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_SESSION_ID", "")
	root := t.TempDir()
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

	event := func(fields map[string]any) string {
		fields["cwd"] = root
		raw, _ := json.Marshal(fields)
		return string(raw)
	}
	prompt := event(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "first", "prompt": "Fix ACME-42 as https://acme.atlassian.net/wiki/spaces/ENG/pages/7/Login says"})
	if r := hookRun(t, prompt, "--background"); r.code != 0 {
		t.Fatalf("capture: %+v", r)
	}
	report := strings.ReplaceAll(hookRun(t, event(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "session_id": "second"})).stdout, `\n`, "\n")
	_, links, _ := strings.Cut(report, "=== LINKS ===\n")
	links, _, _ = strings.Cut(links, "\n\n")
	if !strings.Contains(links, "ticket: ACME-42") || !strings.Contains(links, "/wiki/spaces/ENG/pages/7") {
		t.Errorf("LINKS = %q in\n%s", links, report)
	}
}
