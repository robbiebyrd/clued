package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// TestHookPrimeSourcesSeeTheInputSessionID runs `hook prime` with a user
// prime template that prints the budget's context fill. Two sessions were
// captured in the repository: "picked", which the hook input names, and a
// newer one. The collector must read the session of the hook input, then
// CLAUDE_SESSION_ID over it, and the newest session of the directory
// without either.
func TestHookPrimeSourcesSeeTheInputSessionID(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	st := memsession.New()
	now := time.Now()
	for _, s := range []struct {
		id   string
		pct  float64
		seen time.Time
	}{{"picked", 11, now.Add(-time.Hour)}, {"newer", 77, now}, {"env", 55, now.Add(-2 * time.Hour)}} {
		if err := st.UpsertSession(ctx, session.Session{SessionID: s.id, AccountID: testAccount, ProjectPath: repo, Cwd: repo, LastSeen: s.seen}); err != nil {
			t.Fatal(err)
		}
		if err := st.InsertHookEvent(ctx, session.Doc{
			"session_id": s.id, "account_id": testAccount, "hook_event_name": session.LimitsEventName, "cwd": repo,
			"created_at": s.seen, "context_window": session.Doc{"used_percentage": s.pct, "context_window_size": 200000},
		}); err != nil {
			t.Fatal(err)
		}
	}
	sessionEnv(t, st)
	t.Setenv("CLUED_PORT", "1")
	t.Setenv("CLAUDE_SESSION_ID", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgDir := filepath.Join(home, ".claude", "plugins", "data", "clued")
	if err := os.MkdirAll(filepath.Join(cfgDir, "context-templates"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"primeTemplate":"probe"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "context-templates", "probe.tmpl"), []byte("fill={{.Budget.ContextPct}}"), 0o600); err != nil {
		t.Fatal(err)
	}
	fill := func(sessionID string) string {
		t.Helper()
		in := `{"hook_event_name":"SessionStart","source":"startup","cwd":"` + repo + `","session_id":"` + sessionID + `"}`
		r := execStdin(t, in, "hook", "prime")
		var out struct {
			HookSpecificOutput struct {
				AdditionalContext string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		if r.code != 0 || json.Unmarshal([]byte(r.stdout), &out) != nil {
			t.Fatalf("code %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
		}
		_, after, _ := strings.Cut(out.HookSpecificOutput.AdditionalContext, "fill=")
		return after
	}
	if got := fill("picked"); got != "11" {
		t.Errorf("hook input session: fill %q, want 11 (the picked session's)", got)
	}
	if got := fill(""); got != "77" {
		t.Errorf("no session id: fill %q, want 77 (the newest session of the directory)", got)
	}
	t.Setenv("CLAUDE_SESSION_ID", "env")
	if got := fill("picked"); got != "55" {
		t.Errorf("CLAUDE_SESSION_ID set: fill %q, want 55", got)
	}
}
