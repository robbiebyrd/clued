package query_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

const peerOrigin = "git@github.com:o/r.git"

var peerNow = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

// seedPeerSession stores a session of the origin (or another) in /p/r on
// branch main of host dev, last seen ago before peerNow, in that live state.
func seedPeerSession(t *testing.T, st session.Store, acc, id, origin, state string, ago time.Duration) {
	t.Helper()
	at := peerNow.Add(-ago)
	must(t, st.UpsertSession(ctx, session.Session{
		SessionID: id, AccountID: acc, ProjectPath: "/p/r", Cwd: "/p/r", GitOrigin: origin, GitBranch: "main-" + id,
		LastSeen: at, Host: &session.HostInfo{Hostname: "dev"},
	}))
	if _, _, err := st.SetLiveState(ctx, acc, id, state, "test", at); err != nil {
		t.Fatal(err)
	}
}

// fileAgentEvent is the agent_event of a file-tool call on path: a tool.pre
// read or list, or a tool.post write or edit.
func fileAgentEvent(kind, tool, op, path string) map[string]any {
	return map[string]any{"v": 1, "agent": "claude-code", "kind": kind,
		"tool": map[string]any{"name": tool, "kind": "file", "files": []any{map[string]any{"path": path, "op": op}}}}
}

// seedTracked stores a file-tool call: a Read, Glob or LS as a tool.pre read
// or list, a Write or Edit as a measured tool.post; agent is empty for a
// main thread.
func seedTracked(t *testing.T, st session.Store, acc, id, agent, tool, path string, ago time.Duration) {
	t.Helper()
	op := map[string]string{"Read": "read", "Write": "write", "Edit": "edit", "Glob": "list", "LS": "list"}[tool]
	ev := session.Doc{"session_id": id, "account_id": acc, "tool_name": tool, "created_at": peerNow.Add(-ago)}
	if op == "write" || op == "edit" {
		ev["agent_event"] = fileAgentEvent("tool.post", tool, op, path)
		ev["enrichments"] = session.Doc{"edit-diff-stats-v2": session.Doc{"files": []any{map[string]any{"file_path": path, "op": op, "lines_added": 1}}}}
	} else {
		ev["agent_event"] = fileAgentEvent("tool.pre", tool, op, path)
	}
	if agent != "" {
		ev["agent_event"].(map[string]any)["subagent"] = map[string]any{"id": agent, "type": "general-purpose"}
	}
	must(t, st.InsertHookEvent(ctx, ev))
}

// seedMeasured stores a measured tool.post Edit.
func seedMeasured(t *testing.T, st session.Store, acc, id, path string, ago time.Duration) {
	t.Helper()
	must(t, st.InsertHookEvent(ctx, session.Doc{
		"session_id": id, "account_id": acc, "tool_name": "Edit", "created_at": peerNow.Add(-ago),
		"agent_event": fileAgentEvent("tool.post", "Edit", "edit", path),
		"enrichments": session.Doc{"edit-diff-stats-v2": session.Doc{"files": []any{map[string]any{"file_path": path, "op": "edit", "lines_added": 1}}}},
	}))
}

// FileEvents counts the call too (countingStore is in verify_test.go).
func (c *countingStore) FileEvents(ctx context.Context, q session.FileQuery) ([]session.FileRow, error) {
	c.count("FileEvents")
	return c.Store.FileEvents(ctx, q)
}

// seedPeers stores the peers scenario: working s1 with twelve edits (one
// outside the project path, one repeated, one older than the window) and
// reads; waiting s2 with one measured edit; working s6 with no edit;
// waiting s7 with only reads; ended s3, a working s4 last seen 2h ago, s5
// of another origin and f1 of another account, all with edits; and self,
// whose main thread edited self.go and whose subagent a1 edited a file in
// its worktree, while subagent a2 only read.
func seedPeers(t *testing.T) session.Store {
	t.Helper()
	st := memsession.New()
	seedPeerSession(t, st, account, "s1", peerOrigin, "working", 2*time.Minute)
	seedPeerSession(t, st, account, "s2", peerOrigin, "waiting", 10*time.Minute)
	seedPeerSession(t, st, account, "s3", peerOrigin, "ended", 3*time.Minute)
	seedPeerSession(t, st, account, "s4", peerOrigin, "working", 2*time.Hour)
	seedPeerSession(t, st, account, "s5", peerOrigin+"-fork", "working", time.Minute)
	seedPeerSession(t, st, account, "s6", peerOrigin, "working", 4*time.Minute)
	seedPeerSession(t, st, account, "s7", peerOrigin, "waiting", 5*time.Minute)
	seedPeerSession(t, st, foreign, "f1", peerOrigin, "working", time.Minute)
	seedPeerSession(t, st, account, "self", peerOrigin, "working", 0)

	// s1: f00.go (oldest) … f10.go (newest) inside the project, other.go
	// outside it, f05.go edited twice, old.go before the window.
	for i := 0; i <= 10; i++ {
		tool := "Edit"
		if i%2 == 0 {
			tool = "Write"
		}
		seedTracked(t, st, account, "s1", "", tool, fmt.Sprintf("/p/r/pkg/f%02d.go", i), time.Duration(25-i)*time.Minute)
	}
	seedTracked(t, st, account, "s1", "", "Edit", "/p/r/pkg/f05.go", 3*time.Minute)
	seedTracked(t, st, account, "s1", "", "Edit", "/elsewhere/other.go", 13*time.Minute)
	seedTracked(t, st, account, "s1", "", "Edit", "/p/r/old.go", 40*time.Minute)
	seedTracked(t, st, account, "s1", "", "Read", "/p/r/read.go", time.Minute)
	seedTracked(t, st, account, "s1", "", "Glob", "/p/r", time.Minute)
	seedTracked(t, st, account, "s1", "", "LS", "/p/r/pkg", time.Minute)

	seedMeasured(t, st, account, "s2", "/p/r/b.go", 12*time.Minute)
	seedTracked(t, st, account, "s7", "", "Read", "/p/r/b.go", 6*time.Minute)

	seedTracked(t, st, account, "s3", "", "Edit", "/p/r/ended.go", 4*time.Minute)
	seedTracked(t, st, account, "s4", "", "Edit", "/p/r/stale.go", 5*time.Minute)
	seedTracked(t, st, account, "s5", "", "Edit", "/p/r/fork.go", time.Minute)
	seedTracked(t, st, foreign, "f1", "", "Edit", "/p/r/foreign.go", time.Minute)

	seedTracked(t, st, account, "self", "", "Edit", "/p/r/self.go", 2*time.Minute)
	seedTracked(t, st, account, "self", "", "Read", "/p/r/selfread.go", time.Minute)
	seedTracked(t, st, account, "self", "a1", "Write", "/w/0185-x/sub.go", 7*time.Minute)
	seedTracked(t, st, account, "self", "a1", "Edit", "/p/r/pkg/shared.go", 6*time.Minute)
	seedTracked(t, st, account, "self", "a2", "Read", "/p/r/pkg/shared.go", 6*time.Minute)
	return st
}

func peerKey(p query.Peer) string {
	if p.AgentID != "" {
		return p.SessionID + "/" + p.AgentID
	}
	return p.SessionID
}

func TestPeers(t *testing.T) {
	st := &countingStore{Store: seedPeers(t)}
	svc := &query.Service{Store: st, AccountID: account, Now: func() time.Time { return peerNow }}
	got, err := svc.Peers(ctx, query.PeersArgs{GitOrigin: peerOrigin, Self: "self"})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(st.calls) != "[FindSessions FileEvents]" {
		t.Errorf("store calls = %v, want one FindSessions and one FileEvents", st.calls)
	}
	byKey := map[string]query.Peer{}
	var keys []string
	for _, p := range got.Items {
		byKey[peerKey(p)] = p
		keys = append(keys, peerKey(p))
	}
	// Newest first: s1 (2m), s6 (4m), self/a1 (6m), s2 (10m).
	if fmt.Sprint(keys) != "[s1 s6 self/a1 s2]" {
		t.Fatalf("peers = %v, want [s1 s6 self/a1 s2]", keys)
	}

	s1 := byKey["s1"]
	wantFiles := "[pkg/f05.go /elsewhere/other.go pkg/f10.go pkg/f09.go pkg/f08.go pkg/f07.go pkg/f06.go pkg/f04.go pkg/f03.go pkg/f02.go]"
	if fmt.Sprint(s1.Files) != wantFiles {
		t.Errorf("s1 files = %v, want %v", s1.Files, wantFiles)
	}
	if s1.Edited != 12 {
		t.Errorf("s1 edited = %d, want 12 (eleven in the project and one outside, not old.go)", s1.Edited)
	}
	if s1.LiveState != "working" || s1.StartedOn != "main-s1" || s1.Host != "dev" || s1.Cwd != "/p/r" || s1.ProjectPath != "/p/r" ||
		s1.AgentID != "" || !s1.LastSeen.Equal(peerNow.Add(-2*time.Minute)) {
		t.Errorf("s1 = %+v", s1)
	}

	if s2 := byKey["s2"]; fmt.Sprint(s2.Files) != "[b.go]" || s2.Edited != 1 || s2.LiveState != "waiting" {
		t.Errorf("s2 = %+v", s2)
	}
	if s6 := byKey["s6"]; len(s6.Files) != 0 || s6.Edited != 0 || s6.Files == nil {
		t.Errorf("s6 (working, no edit) = %+v, want a peer with an empty file list", s6)
	}

	a1 := byKey["self/a1"]
	if fmt.Sprint(a1.Files) != "[pkg/shared.go /w/0185-x/sub.go]" || a1.Edited != 2 {
		t.Errorf("a1 files = %v (%d), want [pkg/shared.go /w/0185-x/sub.go] (2)", a1.Files, a1.Edited)
	}
	if a1.AgentType != "general-purpose" || a1.SessionID != "self" || !a1.LastSeen.Equal(peerNow.Add(-6*time.Minute)) ||
		a1.LiveState != "working" || a1.StartedOn != "main-self" {
		t.Errorf("a1 = %+v", a1)
	}

	if fmt.Sprint(got.SelfFiles) != "[self.go]" {
		t.Errorf("self files = %v, want [self.go]", got.SelfFiles)
	}
}

func TestPeersWindow(t *testing.T) {
	svc := &query.Service{Store: seedPeers(t), AccountID: account, Now: func() time.Time { return peerNow }}
	// A 3-minute window keeps s1 (last seen 2m ago) with only its edit of
	// f05.go 3 minutes ago, and self's main thread edit; s6, s2 and a1
	// fall outside.
	got, err := svc.Peers(ctx, query.PeersArgs{GitOrigin: peerOrigin, Self: "self", Within: 3 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 || got.Items[0].SessionID != "s1" || fmt.Sprint(got.Items[0].Files) != "[pkg/f05.go]" {
		t.Errorf("peers = %+v, want s1 with [pkg/f05.go]", got.Items)
	}
	if fmt.Sprint(got.SelfFiles) != "[self.go]" {
		t.Errorf("self files = %v", got.SelfFiles)
	}
}

func TestPeersNoOrigin(t *testing.T) {
	st := &countingStore{Store: memsession.New()}
	svc := &query.Service{Store: st, AccountID: account}
	got, err := svc.Peers(ctx, query.PeersArgs{Self: "self"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 0 || got.Items == nil || len(got.SelfFiles) != 0 || len(st.calls) != 0 {
		t.Errorf("no origin = %+v, calls %v; want empty without a store call", got, st.calls)
	}
}

func TestPeersFilesPerPeer(t *testing.T) {
	svc := &query.Service{Store: seedPeers(t), AccountID: account, Now: func() time.Time { return peerNow }}
	got, err := svc.Peers(ctx, query.PeersArgs{GitOrigin: peerOrigin, Self: "self", FilesPerPeer: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range got.Items {
		if p.SessionID == "s1" && p.AgentID == "" {
			if len(p.Files) != 12 || p.Edited != 12 || p.Files[11] != "pkg/f00.go" {
				t.Errorf("s1 files = %v (%d), want all twelve, the oldest pkg/f00.go last", p.Files, p.Edited)
			}
			return
		}
	}
	t.Fatalf("s1 missing from %+v", got.Items)
}

func TestPeersCarryTheirAgent(t *testing.T) {
	st := memsession.New()
	seedPeerSession(t, st, account, "cc", peerOrigin, "working", time.Minute)
	must(t, st.UpsertSession(ctx, session.Session{
		SessionID: "cx", AccountID: account, ProjectPath: "/p/r", Cwd: "/p/r", GitOrigin: peerOrigin, Agent: session.AgentCodex,
		LastSeen: peerNow.Add(-2 * time.Minute),
	}))
	if _, _, err := st.SetLiveState(ctx, account, "cx", "working", "test", peerNow.Add(-2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	svc := &query.Service{Store: st, AccountID: account, Now: func() time.Time { return peerNow }}
	got, err := svc.Peers(ctx, query.PeersArgs{GitOrigin: peerOrigin})
	if err != nil {
		t.Fatal(err)
	}
	agents := map[string]string{}
	for _, p := range got.Items {
		agents[p.SessionID] = p.Agent
	}
	if fmt.Sprint(agents) != "map[cc:claude-code cx:codex]" {
		t.Errorf("agents = %v", agents)
	}
}

func TestPeersSeeCodexEdits(t *testing.T) {
	st := memsession.New()
	seedPeerSession(t, st, account, "cx", peerOrigin, "working", time.Minute)
	seedPeerSession(t, st, account, "me", peerOrigin, "working", time.Minute)
	ae := map[string]any{"v": 1, "agent": "codex", "kind": "tool.post",
		"tool": map[string]any{"name": "apply_patch", "kind": "file", "call_id": "c1", "files": []any{
			map[string]any{"path": "/p/r/a.go", "op": "edit"},
			map[string]any{"path": "/p/r/c.go", "op": "delete"},
			map[string]any{"path": "/p/r/new.go", "op": "move", "from": "/p/r/old.go"},
			map[string]any{"path": "/p/r/seen.go", "op": "read"},
		}}}
	must(t, st.InsertHookEvent(ctx, session.Doc{"session_id": "cx", "account_id": account, "created_at": peerNow.Add(-2 * time.Minute), "agent_event": ae,
		"enrichments": session.Doc{"edit-diff-stats-v2": session.Doc{"files": []any{
			map[string]any{"file_path": "/p/r/a.go", "op": "edit", "lines_added": 1},
			map[string]any{"file_path": "/p/r/c.go", "op": "delete", "lines_removed": 2},
			map[string]any{"file_path": "/p/r/new.go", "op": "move"},
		}}}}))
	svc := &query.Service{Store: st, AccountID: account, Now: func() time.Time { return peerNow }}
	res, err := svc.Peers(ctx, query.PeersArgs{GitOrigin: peerOrigin, Self: "me"})
	must(t, err)
	var got *query.Peer
	for i := range res.Items {
		if res.Items[i].SessionID == "cx" {
			got = &res.Items[i]
		}
	}
	if got == nil {
		t.Fatalf("codex peer missing: %+v", res.Items)
	}
	want := []string{"a.go", "c.go", "new.go"}
	if len(got.Files) != 3 {
		t.Fatalf("files = %v, want %v", got.Files, want)
	}
	m := map[string]bool{}
	for _, f := range got.Files {
		m[f] = true
	}
	for _, w := range want {
		if !m[w] {
			t.Errorf("files = %v, missing %s", got.Files, w)
		}
	}
}
