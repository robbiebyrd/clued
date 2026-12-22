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

// TestBranchTouchesOverMongo runs the regexes BranchTouches builds, the
// anchored origin and the alternation of quoted paths, through MongoDB's
// regex engine: a worktree's absolute path matches the relative path, a
// path with metacharacters matches only literally, and another origin
// whose name starts the same way is left out.
func TestBranchTouchesOverMongo(t *testing.T) {
	uri, dbName, _ := testDB(t)
	ctx := context.Background()
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	if err := s.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = s.Close(ctx) })

	const acc, origin = "acc", "git@github.com:o/r.git"
	since := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	for _, ss := range []session.Session{
		{SessionID: "wt", AccountID: acc, ProjectPath: "/w/x", GitOrigin: origin, LastSeen: since.Add(time.Hour)},
		{SessionID: "lookalike", AccountID: acc, ProjectPath: "/p/r", GitOrigin: origin, LastSeen: since.Add(time.Hour)},
		{SessionID: "fork", AccountID: acc, ProjectPath: "/q", GitOrigin: origin + "-fork", LastSeen: since.Add(time.Hour)},
	} {
		if err := s.UpsertSession(ctx, ss); err != nil {
			t.Fatal(err)
		}
	}
	for i, e := range []struct{ id, path string }{
		{"wt", "/w/x/collect/a+b(1).go"},
		{"lookalike", "/p/r/collect/aab1.go"},
		{"fork", "/q/collect/a+b(1).go"},
	} {
		if err := s.InsertHookEvent(ctx, session.Doc{
			"session_id": e.id, "account_id": acc, "hook_event_name": "PostToolUse", "tool_name": "Edit",
			"created_at": since.Add(time.Duration(i+1) * time.Minute),
			"agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.post", "tool": map[string]any{"name": "Edit", "kind": "file",
				"files": []any{map[string]any{"path": e.path, "op": "edit"}}}},
			"enrichments": session.Doc{
				"edit-diff-stats-v2": session.Doc{"files": []any{map[string]any{"file_path": e.path, "op": "edit", "lines_added": 2, "lines_removed": 1}}},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	svc := &query.Service{Store: s, AccountID: acc}
	got, err := svc.BranchTouches(ctx, query.BranchTouchesArgs{GitOrigin: origin, Paths: []string{"x.go", "collect/a+b(1).go"}, Since: since})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].SessionID != "wt" || got[0].LinesAdded != 2 || fmt.Sprint(got[0].Files) != "[/w/x/collect/a+b(1).go]" {
		t.Fatalf("touches = %+v, want the worktree session only", got)
	}
}
