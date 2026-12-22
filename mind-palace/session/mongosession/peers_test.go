package mongosession_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/mongosession"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

// TestPeersOverMongo checks the peers query against MongoDB: the anchored
// origin regex with metacharacters, the branch and host name of the
// sessions projection, and a subagent of the asking session grouped by
// agent_id.
func TestPeersOverMongo(t *testing.T) {
	uri, dbName, _ := testDB(t)
	ctx := context.Background()
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	if err := s.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = s.Close(ctx) })

	const acc, origin = "acc", "git@github.com:o/r+x.git"
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for _, ss := range []session.Session{
		{SessionID: "peer", AccountID: acc, ProjectPath: "/p/r", Cwd: "/p/r", GitOrigin: origin, GitBranch: "feat/a", LastSeen: now.Add(-time.Minute),
			Host: &session.HostInfo{Hostname: "dev", Username: "u"}},
		{SessionID: "self", AccountID: acc, ProjectPath: "/p/r", Cwd: "/p/r", GitOrigin: origin, LastSeen: now},
		{SessionID: "lookalike", AccountID: acc, ProjectPath: "/p/r", Cwd: "/p/r", GitOrigin: "git@github.com:o/rrx.git", LastSeen: now},
	} {
		if err := s.UpsertSession(ctx, ss); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.SetLiveState(ctx, acc, ss.SessionID, "working", "test", ss.LastSeen); err != nil {
			t.Fatal(err)
		}
	}
	for i, e := range []struct{ id, agent, path string }{
		{"peer", "", "/p/r/collect/a.go"},
		{"self", "ab12", "/w/0185-x/collect/b.go"},
		{"self", "", "/p/r/collect/c.go"},
		{"lookalike", "", "/p/r/collect/d.go"},
	} {
		ev := session.Doc{
			"session_id": e.id, "account_id": acc, "hook_event_name": "PostToolUse", "tool_name": "Edit",
			"created_at": now.Add(-time.Duration(i+1) * time.Minute),
			"agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.post", "tool": map[string]any{"name": "Edit", "kind": "file",
				"files": []any{map[string]any{"path": e.path, "op": "edit"}}}},
			"enrichments": session.Doc{"edit-diff-stats-v2": session.Doc{"files": []any{map[string]any{"file_path": e.path, "op": "edit", "lines_added": 1}}}},
		}
		if e.agent != "" {
			ev["agent_event"].(map[string]any)["subagent"] = map[string]any{"id": e.agent, "type": "general-purpose"}
		}
		if err := s.InsertHookEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	svc := &query.Service{Store: s, AccountID: acc, Now: func() time.Time { return now }}
	got, err := svc.Peers(ctx, query.PeersArgs{GitOrigin: origin, Self: "self"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 2 {
		t.Fatalf("peers = %+v, want peer and self/ab12", got.Items)
	}
	p, a := got.Items[0], got.Items[1]
	if p.SessionID != "peer" || p.StartedOn != "feat/a" || p.Host != "dev" || fmt.Sprint(p.Files) != "[collect/a.go]" {
		t.Errorf("peer = %+v", p)
	}
	if a.SessionID != "self" || a.AgentID != "ab12" || a.AgentType != "general-purpose" || fmt.Sprint(a.Files) != "[/w/0185-x/collect/b.go]" {
		t.Errorf("subagent = %+v", a)
	}
	if fmt.Sprint(got.SelfFiles) != "[collect/c.go]" {
		t.Errorf("self files = %v", got.SelfFiles)
	}
}
