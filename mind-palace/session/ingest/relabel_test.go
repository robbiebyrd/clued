package ingest

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

// relabelStore holds sessions stored the way ingest did before it recorded
// the agent: Codex sessions without one, whose events' agent_event says
// codex.
func relabelStore(t *testing.T, inner session.Store) session.Store {
	t.Helper()
	ctx := context.Background()
	st := agentstore.Wrap(inner, adapters.Default())
	at := time.Date(2026, 12, 22, 16, 0, 0, 0, time.UTC)
	for _, s := range []session.Session{
		{SessionID: "cx-old", Cwd: "/work/codex-app"},
		{SessionID: "cx-path", Cwd: "/work/codex-app", ProjectPath: "/keep"},
		{SessionID: "cx-nocwd"},
		{SessionID: "cx-unfilled", Cwd: "/work/late"},
		{SessionID: "cx-labelled", Cwd: "/work/x", Agent: session.AgentCodex},
		{SessionID: "cc", Cwd: "/work/alpha"},
	} {
		s.AccountID, s.LastSeen = testAccount, at
		if err := st.UpsertSession(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	for _, sid := range []string{"cx-old", "cx-path", "cx-nocwd", "cx-labelled", "ghost"} {
		ev := session.Doc{"session_id": sid, "account_id": testAccount, "hook_event_name": "Stop", "clued_agent": "codex", "turn_id": "t1", "created_at": at}
		if err := st.InsertHookEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.InsertHookEvent(ctx, session.Doc{"session_id": "cc", "account_id": testAccount, "hook_event_name": "Stop", "created_at": at}); err != nil {
		t.Fatal(err)
	}
	// An event stored before the agent_event projection, and not filled
	// yet: its clued_agent still names the agent.
	if err := inner.InsertHookEvent(ctx, session.Doc{"session_id": "cx-unfilled", "account_id": testAccount, "hook_event_name": "Stop", "clued_agent": "codex", "created_at": at}); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestRelabelGivesAgentlessCodexSessionsTheirAgent(t *testing.T) {
	sessiontest.EachStore(t, testRelabel)
}

func testRelabel(t *testing.T, inner session.Store) {
	ctx := context.Background()
	st := relabelStore(t, inner)
	ref := func(sid string) session.SessionRef { return session.SessionRef{AccountID: testAccount, SessionID: sid} }
	wantRelabelled := []session.SessionRef{ref("cx-nocwd"), ref("cx-old"), ref("cx-path"), ref("cx-unfilled")}

	dry, err := Relabel(ctx, st, session.AgentCodex, true)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(dry.Relabelled, wantRelabelled) || dry.ProjectPaths != 2 || dry.Labelled != 1 || dry.Missing != 1 {
		t.Errorf("dry run = %+v", dry)
	}
	if a := sessionDoc(st, "cx-old")["agent"]; a != nil {
		t.Fatalf("a dry run wrote agent %v", a)
	}

	rep, err := Relabel(ctx, st, session.AgentCodex, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rep, dry) {
		t.Errorf("run = %+v, want what the dry run said: %+v", rep, dry)
	}
	for sid, want := range map[string][2]any{
		"cx-old":      {"codex", "/work/codex/app"},
		"cx-path":     {"codex", "/keep"},
		"cx-nocwd":    {"codex", nil},
		"cx-unfilled": {"codex", "/work/late"},
		"cx-labelled": {"codex", nil},
		"cc":          {nil, nil},
	} {
		d := sessionDoc(st, sid)
		if got := [2]any{d["agent"], d["project_path"]}; got != want {
			t.Errorf("%s: agent, project_path = %v, want %v", sid, got, want)
		}
	}
	if _, has := sessionDoc(st, "cc")["agent"]; has {
		t.Error("the Claude Code session got an agent key")
	}

	again, err := Relabel(ctx, st, session.AgentCodex, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Relabelled) != 0 || again.ProjectPaths != 0 || again.Labelled != 5 || again.Missing != 1 {
		t.Errorf("second run = %+v, want nothing relabelled", again)
	}
}

func TestRelabelRefusesClaudeCodeAndUnknownAgents(t *testing.T) {
	for _, agent := range []string{session.AgentClaudeCode, "", "cursor"} {
		if _, err := Relabel(context.Background(), memsession.New(), agent, true); err == nil {
			t.Errorf("Relabel(%q) did not fail", agent)
		}
	}
}
