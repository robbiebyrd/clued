package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/server/sessionapi"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// codexRelayFixture is a recorded Codex PostToolUse payload: its
// transcript_path is the rollout under ~/.codex/sessions, outside the
// projects directory.
const codexRelayFixture = "../session/agents/codex/testdata/hooks/b-shell/06-PostToolUse.json"

func TestHookRelayStoresACodexSessionAsCodexAndLogsNothing(t *testing.T) {
	backing := memsession.New()
	srv := newRelayServer(t, backing)
	configPath, _ := relayConfig(t, srv.srv.URL, relayToken)
	raw, err := os.ReadFile(codexRelayFixture)
	if err != nil {
		t.Fatal(err)
	}
	const sid = "01a29e97-d3eb-7fe2-9e26-6f17e92bd2ae"
	if !strings.Contains(string(raw), "/.codex/sessions/") || !strings.Contains(string(raw), sid) {
		t.Fatalf("the fixture is not a Codex rollout event of %s", sid)
	}

	for range 2 { // a second event of the session is a first sight again in a new relay
		r := execStdin(t, string(raw), "hook", "run", "--agent", "codex", "--background", "--config", configPath)
		if r.code != 0 || r.stdout != "" {
			t.Fatalf("relay must exit 0 and print nothing: %+v", r)
		}
	}

	ctx := context.Background()
	sd, err := backing.GetSession(ctx, testAccount, sid)
	if err != nil {
		t.Fatalf("the Codex session is not stored: %v", err)
	}
	if sd["agent"] != "codex" || sd["project_path"] != "/tmp/scratch/codex/scratch" || sd["cwd"] != "/tmp/scratch/codex-scratch" {
		t.Errorf("session = agent %v, project_path %v, cwd %v", sd["agent"], sd["project_path"], sd["cwd"])
	}
	full, err := backing.FullSession(ctx, testAccount, sid)
	if err != nil {
		t.Fatal(err)
	}
	var stored int
	for _, ev := range full["hook_events"].([]session.Doc) {
		if ev["hook_event_name"] == "PostToolUse" && ev["clued_agent"] == "codex" {
			stored++
		}
	}
	if stored != 2 {
		t.Errorf("Codex PostToolUse events stored = %d, want 2", stored)
	}
	if n := srv.count("PUT", sessionapi.Prefix+"/transcript-lines"); n != 0 {
		t.Errorf("a rollout outside the projects directory was pushed (%d pushes)", n)
	}
	if lines := fileLines(t, filepath.Join(filepath.Dir(configPath), "hook.log")); lines != nil {
		t.Errorf("hook.log = %q, want nothing: the refusal of a Codex rollout is expected", lines)
	}
	if n := srv.count("GET", sessionapi.Prefix+"/capabilities"); n != 1 {
		t.Errorf("capabilities asked %d times over two hooks, want once (kept under the config dir)", n)
	}

	find := func(agent string) []string {
		return sessionIDs(t, sessionResult(t, runSessionConfig(t, configPath, "find", "--agent", agent)))
	}
	if got := find("codex"); !reflect.DeepEqual(got, []string{sid}) {
		t.Errorf("session find --agent codex = %v, want [%s]", got, sid)
	}
	if got := find("claude-code"); got != nil {
		t.Errorf("session find --agent claude-code = %v, want none", got)
	}
}

func TestHookRelayStillLogsAClaudeCodeTranscriptOutsideTheProjectsDirectory(t *testing.T) {
	backing := memsession.New()
	srv := newRelayServer(t, backing)
	configPath, _ := relayConfig(t, srv.srv.URL, relayToken)
	outside := filepath.Join(t.TempDir(), "elsewhere", "sid-out.jsonl")

	runRelay(t, configPath, hookEvent("PostToolUse", "sid-out", outside))

	if _, err := backing.GetSession(context.Background(), testAccount, "sid-out"); err != nil {
		t.Errorf("the event's session is not stored: %v", err)
	}
	lines := fileLines(t, filepath.Join(filepath.Dir(configPath), "hook.log"))
	if len(lines) != 1 || !strings.Contains(lines[0], "catch-up: transcript path is outside the projects directory") {
		t.Errorf("hook.log = %q, want the catch-up refusal", lines)
	}
	if sd, _ := backing.GetSession(context.Background(), testAccount, "sid-out"); sd["agent"] != nil {
		t.Errorf("a Claude Code session got agent %v", sd["agent"])
	}
	if n := srv.count("GET", sessionapi.Prefix+"/capabilities"); n != 0 {
		t.Errorf("a Claude Code hook asked the capabilities %d times", n)
	}
}

// droppingAgent is a store as a server from before the agent field keeps
// sessions: the agent is not decoded, the rest is stored.
type droppingAgent struct{ session.Store }

func (d droppingAgent) UpsertSession(ctx context.Context, in session.Session) error {
	in.Agent = ""
	return d.Store.UpsertSession(ctx, in)
}

// A server from before the agent field (no capabilities route) keeps a
// Codex session without its agent, as it always did; the relay still
// records it there and says so in hook.log once, not once per event.
func TestHookRelayNotesOnceThatAnOldServerDropsTheAgent(t *testing.T) {
	backing := memsession.New()
	srv := newRelayServer(t, droppingAgent{backing})
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == sessionapi.Prefix+"/capabilities" {
			srv.srv.Config.Handler.ServeHTTP(httptest.NewRecorder(), r) // counted
			http.NotFound(w, r)
			return
		}
		srv.srv.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(old.Close)
	configPath, _ := relayConfig(t, old.URL, relayToken)
	const sid = "01a29e97-d3eb-7fe2-9e26-6f17e92bd2ae"
	for _, name := range []string{"02-UserPromptSubmit", "06-PostToolUse", "10-PostToolUse", "17-Stop"} {
		raw, err := os.ReadFile("../session/agents/codex/testdata/hooks/b-shell/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		if r := execStdin(t, string(raw), "hook", "run", "--agent", "codex", "--background", "--config", configPath); r.code != 0 || r.stdout != "" {
			t.Fatalf("%s: relay must exit 0 and print nothing: %+v", name, r)
		}
	}

	sd, err := backing.GetSession(context.Background(), testAccount, sid)
	if err != nil {
		t.Fatalf("the Codex session is not recorded on the old server: %v", err)
	}
	if _, has := sd["agent"]; has || sd["cwd"] != "/tmp/scratch/codex-scratch" || sd["project_path"] != "/tmp/scratch/codex/scratch" {
		t.Errorf("session = %v, want the old server's record: no agent, the rest kept", sd)
	}
	if n := srv.count("GET", sessionapi.Prefix+"/capabilities"); n != 1 {
		t.Errorf("capabilities asked %d times over four hooks, want once", n)
	}
	lines := fileLines(t, filepath.Join(filepath.Dir(configPath), "hook.log"))
	if len(lines) != 1 || !strings.Contains(lines[0], "does not record a session's agent") || !strings.Contains(lines[0], "session migrate session-agents") {
		t.Errorf("hook.log = %q, want one note for the four events", lines)
	}
}
