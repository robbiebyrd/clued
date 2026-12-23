package ingest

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
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

// codexHook reads a recorded Codex hook payload as the hook path hands it
// to ingest: the agent's own JSON plus clued_agent.
func codexHook(t *testing.T, name string) session.Doc {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "agents", "codex", "testdata", "hooks", name))
	if err != nil {
		t.Fatal(err)
	}
	var ev session.Doc
	if err := json.Unmarshal(raw, &ev); err != nil {
		t.Fatal(err)
	}
	ev["clued_agent"] = session.AgentCodex
	return ev
}

// sessionJSON is the stored session document as JSON, the shape every
// reader and the server's transport see.
func sessionJSON(t *testing.T, s session.Store, id string) string {
	t.Helper()
	d, err := s.GetSession(context.Background(), testAccount, id)
	if err != nil {
		t.Fatalf("session %s: %v", id, err)
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestACodexEventStoresTheSessionWithItsAgentAndProjectPath(t *testing.T) {
	f := newFixture(t)
	ev := codexHook(t, "b-shell/06-PostToolUse.json")
	sid, _ := ev.String("session_id")
	f.handle(t, ev)

	sd := sessionDoc(f.store, sid)
	if sd["agent"] != "codex" {
		t.Errorf("agent = %v, want codex", sd["agent"])
	}
	// The cwd in Claude Code's projects naming, read back as the path a
	// Claude Code session in the same directory is stored with.
	want := session.DecodeProjectPath(session.EncodeProjectPath("/tmp/scratch/codex-scratch"))
	if sd["project_path"] != want || want != "/tmp/scratch/codex/scratch" {
		t.Errorf("project_path = %v, want %q", sd["project_path"], want)
	}
	if sd["cwd"] != "/tmp/scratch/codex-scratch" {
		t.Errorf("cwd = %v", sd["cwd"])
	}
	if js := sessionJSON(t, f.store, sid); !strings.Contains(js, `"agent":"codex"`) {
		t.Errorf("stored JSON has no codex agent: %s", js)
	}
}

func TestAClaudeCodeEventStoresNoAgentKey(t *testing.T) {
	f := newFixture(t)
	for _, c := range []struct {
		id    string
		agent any // nil: no clued_agent (clued's own records, an older hook)
	}{{"cc-named", "claude-code"}, {"cc-unnamed", nil}, {"cc-unknown", "cursor"}} {
		ev := session.Doc{"session_id": c.id, "hook_event_name": "PostToolUse", "cwd": "/work/alpha", "tool_name": "Bash",
			"transcript_path": "/home/u/.claude/projects/-work-alpha/" + c.id + ".jsonl"}
		if c.agent != nil {
			ev["clued_agent"] = c.agent
		}
		f.handle(t, ev)
		sd := sessionDoc(f.store, c.id)
		if sd == nil {
			t.Fatalf("%s: session not stored", c.id)
		}
		for _, k := range []string{"agent", "project_path"} {
			if _, has := sd[k]; has {
				t.Errorf("%s: the session has a %s key: %v", c.id, k, sd[k])
			}
		}
		if js := sessionJSON(t, f.store, c.id); strings.Contains(js, `"agent"`) || strings.Contains(js, `"project_path"`) {
			t.Errorf("%s: stored JSON = %s", c.id, js)
		}
	}
}

// A relay is a new Service per hook, so every event of a session is a
// first sight and upserts it again; an event that names no agent (a status
// line sample, a record clued wrote) must not take the agent away.
func TestALaterEventWithoutAnAgentKeepsTheStoredOne(t *testing.T) {
	store := memsession.New()
	first, _ := newService(t, store, &syncBuffer{})
	ev := codexHook(t, "b-shell/06-PostToolUse.json")
	sid, _ := ev.String("session_id")
	if _, err := first.Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	later, _ := newService(t, store, logs)
	if _, err := later.Handle(context.Background(), session.Doc{"session_id": sid, "hook_event_name": session.LimitsEventName, "cwd": "/elsewhere"}); err != nil {
		t.Fatal(err)
	}
	sd := sessionDoc(store, sid)
	if sd["agent"] != "codex" || sd["project_path"] != "/tmp/scratch/codex/scratch" {
		t.Errorf("after an upsert without an agent: agent %v, project_path %v", sd["agent"], sd["project_path"])
	}
	if out := logs.String(); out != "" {
		t.Errorf("logged: %s", out)
	}
}

func TestFindAndPeersNameAHookCapturedCodexSessionCodex(t *testing.T) {
	f := newFixture(t)
	repo := filepath.Join(f.tmp, "repo") // fakeGit gives it an origin
	var sid string
	for _, name := range []string{"b-shell/02-UserPromptSubmit.json", "b-shell/06-PostToolUse.json"} {
		ev := codexHook(t, name)
		ev["cwd"] = repo
		sid, _ = ev.String("session_id")
		f.handle(t, ev)
	}
	f.handle(t, session.Doc{"session_id": "cc", "hook_event_name": "UserPromptSubmit", "cwd": repo, "clued_agent": "claude-code"})

	svc := &query.Service{Store: f.store, AccountID: testAccount, Now: time.Now}
	ids := func(agent string) []string {
		docs, err := svc.FindSessions(context.Background(), query.FindSessionsArgs{Agent: agent, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, d := range docs {
			id, _ := d.String("session_id")
			out = append(out, id)
		}
		return out
	}
	if got := ids("codex"); len(got) != 1 || got[0] != sid {
		t.Errorf("find --agent codex = %v, want [%s]", got, sid)
	}
	if got := ids("claude-code"); len(got) != 1 || got[0] != "cc" {
		t.Errorf("find --agent claude-code = %v, want [cc]", got)
	}

	res, err := svc.Peers(context.Background(), query.PeersArgs{GitOrigin: "https://github.com/test/repo.git", Self: "cc"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].SessionID != sid || res.Items[0].Agent != "codex" {
		t.Errorf("peers = %+v, want the Codex session labelled codex", res.Items)
	}
}
