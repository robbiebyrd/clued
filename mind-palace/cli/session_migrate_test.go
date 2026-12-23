package cli

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/enrich"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

func TestMigrateAgentEventsRefusesRemote(t *testing.T) {
	sessionEnv(t, memsession.New())
	t.Setenv("CLUED_SERVER_URL", "https://clued.example.com")
	r := runSession(t, "migrate", "agent-events")
	if r.code == 0 || !strings.Contains(r.stdout+r.stderr, "the server fills its own store") {
		t.Errorf("code %d, out %q, err %q", r.code, r.stdout, r.stderr)
	}
}

func TestMigrateAgentEventsReportsCount(t *testing.T) {
	st := memsession.New()
	sessionEnv(t, st)
	ctx := context.Background()
	if err := st.UpsertSession(ctx, session.Session{SessionID: "m1", AccountID: testAccount, LastSeen: sessionT0}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Stop", "UserPromptSubmit", "Stop"} {
		if err := st.InsertHookEvent(ctx, session.Doc{"session_id": "m1", "account_id": testAccount, "hook_event_name": name}); err != nil {
			t.Fatal(err)
		}
	}
	r := runSessionConfig(t, filepath.Join(t.TempDir(), "none.json"), "migrate", "agent-events", "--requeue-skipped")
	if r.code != 0 || !strings.Contains(r.stdout, `"filled": 3`) || !strings.Contains(r.stdout, `"requeued"`) {
		t.Fatalf("code %d, out %q, err %q", r.code, r.stdout, r.stderr)
	}
	if left, _ := st.HookEventsWithout(ctx, "agent_event", nil, 10); len(left) != 0 {
		t.Errorf("%d events left without agent_event", len(left))
	}
	r = runSession(t, "migrate", "agent-events")
	if !strings.Contains(r.stdout, `"filled": 0`) {
		t.Errorf("second run: %q", r.stdout)
	}
}

// A Codex event stored between the plan 1 and plan 2 releases was marked
// skipped for good by bash-outcome, whose old Matches knew only Claude
// Code's names. After the requeue, one enrichment pass enriches it.
func TestRequeueSkippedCodexEventIsEnrichedByOnePass(t *testing.T) {
	st := memsession.New()
	sessionEnv(t, st)
	ctx := context.Background()
	if err := st.UpsertSession(ctx, session.Session{SessionID: "cx", AccountID: testAccount, LastSeen: sessionT0}); err != nil {
		t.Fatal(err)
	}
	err := st.InsertHookEvent(ctx, session.Doc{
		"session_id": "cx", "account_id": testAccount, "hook_event_name": "PostToolUse", "clued_agent": "codex",
		"turn_id": "t", "tool_use_id": "c1", "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"},
		"tool_response": "Exit code: 0\nWall time: 0.1 seconds\nOutput:\nREADME.md\ncalc.py\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	read := func() session.Doc {
		t.Helper()
		full, err := st.FullSession(ctx, testAccount, "cx")
		if err != nil {
			t.Fatal(err)
		}
		return full["hook_events"].([]session.Doc)[0]
	}
	stored, err := st.HookEventsWithout(ctx, "agent_event", nil, 10)
	if err != nil || len(stored) != 1 {
		t.Fatalf("stored events %v, err %v", stored, err)
	}
	if err := st.SetEnrichmentSkipped(ctx, "hook_events", stored[0]["_id"], "bash-outcome"); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	one := []session.Enricher{enrichers.BashOutcome}
	if err := enrich.Pass(ctx, st, one, logger); err != nil {
		t.Fatal(err)
	}
	if got := read().Map("enrichments"); got["bash-outcome"] != nil {
		t.Fatalf("enriched while still skipped: %v", got)
	}

	r := runSessionConfig(t, filepath.Join(t.TempDir(), "none.json"), "migrate", "agent-events", "--requeue-skipped")
	if r.code != 0 || !strings.Contains(r.stdout, `"bash-outcome": 1`) {
		t.Fatalf("code %d, out %q, err %q", r.code, r.stdout, r.stderr)
	}
	if err := enrich.Pass(ctx, st, one, logger); err != nil {
		t.Fatal(err)
	}
	got := read().Map("enrichments")
	if got["bash-outcome"] == nil || got["bash-outcome_skipped"] != nil {
		t.Errorf("enrichments after requeue and one pass: %v", got)
	}
}

func TestMigrateSessionAgentsRefusesRemote(t *testing.T) {
	sessionEnv(t, memsession.New())
	t.Setenv("CLUED_SERVER_URL", "https://clued.example.com")
	r := runSession(t, "migrate", "session-agents")
	if r.code == 0 || !strings.Contains(r.stdout+r.stderr, "run it where the server's store is") {
		t.Errorf("code %d, out %q, err %q", r.code, r.stdout, r.stderr)
	}
}

// The Codex sessions hook capture stored without an agent (on Clued Cloud
// before the fix) get it from their agent_event rows; Claude Code's and
// labelled sessions stay as they are, and a second run changes nothing.
func TestMigrateSessionAgentsRelabelsAgentlessCodexSessions(t *testing.T) {
	st := memsession.New()
	sessionEnv(t, st)
	ctx := context.Background()
	for _, s := range []session.Session{
		{SessionID: "cx", Cwd: "/work/codex-app", LastSeen: sessionT0},
		{SessionID: "cx-done", Cwd: "/work/x", Agent: session.AgentCodex, LastSeen: sessionT0},
		{SessionID: "cc", Cwd: "/work/alpha", LastSeen: sessionT0},
	} {
		s.AccountID = testAccount
		if err := st.UpsertSession(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	for sid, agent := range map[string]string{"cx": "codex", "cx-done": "codex", "cc": "claude-code"} {
		ev := session.Doc{"session_id": sid, "account_id": testAccount, "hook_event_name": "Stop",
			"agent_event": session.Doc{"v": 1, "agent": agent, "kind": "agent.stop"}}
		if err := st.InsertHookEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	agentOf := func(sid string) any {
		d, err := st.GetSession(ctx, testAccount, sid)
		if err != nil {
			t.Fatal(err)
		}
		return d["agent"]
	}
	type report struct {
		DryRun bool `json:"dry_run"`
		Agents []struct {
			Agent        string               `json:"agent"`
			Relabelled   []session.SessionRef `json:"relabelled"`
			ProjectPaths int                  `json:"project_paths"`
			Labelled     int                  `json:"already_labelled"`
			Missing      int                  `json:"missing"`
		} `json:"agents"`
	}
	migrate := func(args ...string) report {
		t.Helper()
		raw, err := json.Marshal(sessionResult(t, runSession(t, append([]string{"migrate", "session-agents"}, args...)...)))
		if err != nil {
			t.Fatal(err)
		}
		var rep report
		if err := json.Unmarshal(raw, &rep); err != nil || len(rep.Agents) != 1 || rep.Agents[0].Agent != "codex" {
			t.Fatalf("result %s (%v)", raw, err)
		}
		return rep
	}
	cx := []session.SessionRef{{AccountID: testAccount, SessionID: "cx"}}

	dry := migrate("--dry-run")
	if !dry.DryRun || !reflect.DeepEqual(dry.Agents[0].Relabelled, cx) || dry.Agents[0].ProjectPaths != 1 || dry.Agents[0].Labelled != 1 {
		t.Errorf("dry run = %+v", dry)
	}
	if a := agentOf("cx"); a != nil {
		t.Fatalf("the dry run wrote agent %v", a)
	}

	run := migrate()
	if run.DryRun || !reflect.DeepEqual(run.Agents[0].Relabelled, cx) {
		t.Errorf("run = %+v", run)
	}
	if a := agentOf("cx"); a != "codex" {
		t.Errorf("cx agent = %v, want codex", a)
	}
	if a := agentOf("cc"); a != nil {
		t.Errorf("the Claude Code session got agent %v", a)
	}
	if got := sessionIDs(t, sessionResult(t, runSession(t, "find", "--agent", "codex"))); !reflect.DeepEqual(got, []string{"cx", "cx-done"}) && !reflect.DeepEqual(got, []string{"cx-done", "cx"}) {
		t.Errorf("find --agent codex = %v", got)
	}
	if got := sessionIDs(t, sessionResult(t, runSession(t, "find", "--agent", "claude-code"))); !reflect.DeepEqual(got, []string{"cc"}) {
		t.Errorf("find --agent claude-code = %v", got)
	}

	again := migrate()
	if len(again.Agents[0].Relabelled) != 0 || again.Agents[0].Labelled != 2 {
		t.Errorf("second run = %+v, want nothing relabelled", again)
	}
}
