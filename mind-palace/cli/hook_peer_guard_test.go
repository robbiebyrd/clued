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

const peerGuardOrigin = "git@github.com:o/peer-guard.git"

// peerGuardEnv is a git repository with an origin, a session store where
// session "other" (working, same origin) edited pkg/a.go a minute ago, and
// a clean HOME whose config file holds config. It returns the repository.
func peerGuardEnv(t *testing.T, config string) string {
	t.Helper()
	ctx := context.Background()
	repo := t.TempDir()
	gitRepo(t, repo, peerGuardOrigin)
	st := memsession.New()
	now := time.Now()
	if err := st.UpsertSession(ctx, session.Session{SessionID: "other-session", AccountID: testAccount, ProjectPath: repo, Cwd: repo,
		GitOrigin: peerGuardOrigin, LastSeen: now}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.SetLiveState(ctx, testAccount, "other-session", "working", "test", now); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo, "pkg", "a.go")
	if err := st.InsertHookEvent(ctx, session.Doc{
		"session_id": "other-session", "account_id": testAccount, "hook_event_name": "PreToolUse", "tool_name": "Edit",
		"tool_input": session.Doc{"file_path": path}, "created_at": now.Add(-time.Minute),
		"enrichments": session.Doc{"file-tracker": session.Doc{"file_path": path, "operation": "edit"}},
	}); err != nil {
		t.Fatal(err)
	}
	sessionEnv(t, st)
	t.Setenv("CLUED_PEER_GUARD", "")
	t.Setenv("CLUED_NO_CAPTURE", "")
	t.Setenv("CLUED_SERVER_URL", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgDir := filepath.Join(home, ".claude", "plugins", "data", "clued")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return repo
}

func peerGuardInput(repo, session, agent, file string) string {
	b, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse", "session_id": session, "agent_id": agent, "cwd": repo,
		"tool_name": "Edit", "tool_input": map[string]string{"file_path": file, "old_string": "a", "new_string": "b"},
	})
	return string(b)
}

func TestHookPeerGuardWarnsWithBareHookJSON(t *testing.T) {
	repo := peerGuardEnv(t, `{}`)
	r := execStdin(t, peerGuardInput(repo, "mine", "", filepath.Join(repo, "pkg", "a.go")), "hook", "peer-guard")
	if r.code != 0 {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var out map[string]map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout %q is not hook JSON: %v", r.stdout, err)
	}
	hso := out["hookSpecificOutput"]
	if _, envelope := out["ok"]; envelope || hso["hookEventName"] != "PreToolUse" || hso["permissionDecision"] != nil {
		t.Fatalf("output = %s, want bare PreToolUse context without a decision", r.stdout)
	}
	ctx, _ := hso["additionalContext"].(string)
	if !strings.HasPrefix(ctx, "clued peer-guard: pkg/a.go was edited in the last 30 minutes") || !strings.Contains(ctx, "session other-se") {
		t.Errorf("additionalContext = %q", ctx)
	}
	home := os.Getenv("HOME")
	snap := filepath.Join(home, ".claude", "plugins", "data", "clued", "peers", "github.com__o__peer-guard.json")
	if info, err := os.Stat(snap); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("snapshot %s: %v (err %v), want a 0600 file", snap, info, err)
	}

	// Warned once: the same agent and file are not warned again.
	if r := execStdin(t, peerGuardInput(repo, "mine", "", filepath.Join(repo, "pkg", "a.go")), "hook", "peer-guard"); r.code != 0 || r.stdout != "" {
		t.Errorf("second edit: exit %d, stdout %q; want silence", r.code, r.stdout)
	}
	// The session that made the edit is not warned about it.
	if r := execStdin(t, peerGuardInput(repo, "other-session", "", filepath.Join(repo, "pkg", "a.go")), "hook", "peer-guard"); r.code != 0 || r.stdout != "" {
		t.Errorf("the editing session: exit %d, stdout %q; want silence", r.code, r.stdout)
	}
	// Another file is none of the guard's business.
	if r := execStdin(t, peerGuardInput(repo, "mine", "", filepath.Join(repo, "pkg", "b.go")), "hook", "peer-guard"); r.code != 0 || r.stdout != "" {
		t.Errorf("another file: exit %d, stdout %q; want silence", r.code, r.stdout)
	}
}

func TestHookPeerGuardOffInTheConfigOrTheEnvironment(t *testing.T) {
	repo := peerGuardEnv(t, `{"peerGuard":false}`)
	in := peerGuardInput(repo, "mine", "", filepath.Join(repo, "pkg", "a.go"))
	if r := execStdin(t, in, "hook", "peer-guard"); r.code != 0 || r.stdout != "" {
		t.Errorf("peerGuard false: exit %d, stdout %q", r.code, r.stdout)
	}
	t.Setenv("CLUED_PEER_GUARD", "on")
	if r := execStdin(t, in, "hook", "peer-guard"); r.code != 0 || r.stdout == "" {
		t.Errorf("CLUED_PEER_GUARD=on over peerGuard false: exit %d, stdout %q; want the warning", r.code, r.stdout)
	}
	t.Setenv("CLUED_PEER_GUARD", "off")
	if r := execStdin(t, peerGuardInput(repo, "mine", "agent-2", filepath.Join(repo, "pkg", "a.go")), "hook", "peer-guard"); r.code != 0 || r.stdout != "" {
		t.Errorf("CLUED_PEER_GUARD=off: exit %d, stdout %q", r.code, r.stdout)
	}
}

func TestHookPeerGuardAlwaysExitsZero(t *testing.T) {
	repo := peerGuardEnv(t, `{}`)
	for _, in := range []string{"", "not json", `{"tool_name":"Edit","tool_input":{"file_path":"/nowhere/a.go"}}`, `{"tool_name":"Bash","cwd":"` + repo + `"}`} {
		if r := execStdin(t, in, "hook", "peer-guard"); r.code != 0 || r.stdout != "" {
			t.Errorf("input %q: exit %d, stdout %q, stderr %q", in, r.code, r.stdout, r.stderr)
		}
	}
	t.Setenv("CLUED_NO_CAPTURE", "1")
	if r := execStdin(t, peerGuardInput(repo, "mine", "", filepath.Join(repo, "pkg", "a.go")), "hook", "peer-guard"); r.code != 0 || r.stdout != "" {
		t.Errorf("CLUED_NO_CAPTURE=1: exit %d, stdout %q", r.code, r.stdout)
	}
}

func TestHookPeerGuardBudgetIsLongerInRemoteMode(t *testing.T) {
	local := session.Config{}
	remoteCfg := session.Config{ServerURL: "https://clued.example.test", ServerToken: "t"}
	if got := peerGuardBudget(local, 0); got != 400*time.Millisecond {
		t.Errorf("local mode budget = %v, want 400ms", got)
	}
	if got := peerGuardBudget(remoteCfg, 0); got != 800*time.Millisecond {
		t.Errorf("remote mode budget = %v, want 800ms", got)
	}
	if got := peerGuardBudget(remoteCfg, time.Second); got != time.Second {
		t.Errorf("--budget 1s = %v", got)
	}
}
