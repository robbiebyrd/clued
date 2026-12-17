package codeevents

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/code"
	"github.com/robbiebyrd/clued/mind-palace/code/codetest"
	"github.com/robbiebyrd/clued/mind-palace/code/memcode"
	"github.com/robbiebyrd/clued/mind-palace/events"
)

const (
	wt  = "wt_0123456789abcdef"
	gh  = "gh_1234"
	oid = "1111111111111111111111111111111111111111"
)

var route = events.Route{Namespace: "ns1", Project: "proj"}

func newHub() events.Hub { return events.NewHub(events.HubOptions{}) }

func sub(t *testing.T, h events.Hub, account string) *events.Stream {
	t.Helper()
	s := h.Subscribe(events.Viewer{Account: account, Namespace: "ns1", Project: "proj"})
	t.Cleanup(s.Close)
	if _, err := s.Add(events.Selector{Topics: []string{"code", "github"}}, nil); err != nil {
		t.Fatal(err)
	}
	return s
}

func next(t *testing.T, s *events.Stream) events.CloudEvent {
	t.Helper()
	for {
		select {
		case e := <-s.C:
			if e.Topic == events.TopicStream {
				continue
			}
			raw, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			if err := events.ValidateEvent(raw); err != nil {
				t.Fatalf("%s does not validate: %v\n%s", e.Type, err, raw)
			}
			return e
		case <-time.After(2 * time.Second):
			t.Fatal("no event")
		}
	}
}

func none(t *testing.T, s *events.Stream) {
	t.Helper()
	select {
	case e := <-s.C:
		if e.Topic != events.TopicStream {
			t.Fatalf("unexpected event %s %s", e.Type, e.Data)
		}
	case <-time.After(150 * time.Millisecond):
	}
}

// put writes a worktree; gh is the GitHub-backed one, with source github
// and, as the GitHub sync stamps it, the claiming account as its owner.
func put(t *testing.T, st code.Store, id, owner string) {
	t.Helper()
	src := ""
	if id == gh {
		src = code.SourceGitHub
	}
	if err := st.PutWorktree(context.Background(), code.Worktree{ID: id, Owner: owner, Source: src, Refs: []string{"main"}, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
}

func upserts(n int) []code.Entry {
	out := make([]code.Entry, n)
	for i := range out {
		out[i] = code.Entry{Path: fmt.Sprintf("pkg/f%03d.go", i), Mode: "100644", GitOID: oid}
	}
	return out
}

func TestWrapPassesCodetest(t *testing.T) {
	codetest.Run(t, func(*testing.T) code.Store { return Wrap(memcode.New(), newHub(), route) })
}

func TestNilPublisherReturnsInner(t *testing.T) {
	in := memcode.New()
	if Wrap(in, nil, route) != code.Store(in) {
		t.Fatal("nil publisher must return the inner store")
	}
}

func TestCommitEvent(t *testing.T) {
	h := newHub()
	s := sub(t, h, "alice")
	st := Wrap(memcode.New(), h, route)
	put(t, st, wt, "alice")
	if e := next(t, s); e.Type != "cloud.clued.code.worktree_updated" {
		t.Fatalf("got %s", e.Type)
	}
	seq, err := st.Commit(context.Background(), code.Change{Owner: "alice", Worktree: wt, Ref: "main", SessionID: "s1",
		Upserts: upserts(150), Deletes: []string{"old.go"}})
	if err != nil {
		t.Fatal(err)
	}
	e := next(t, s)
	var d struct {
		Worktree  string   `json:"worktree"`
		Ref       string   `json:"ref"`
		Seq       int64    `json:"seq"`
		SessionID string   `json:"session_id"`
		Upserts   int      `json:"upserts"`
		Deletes   int      `json:"deletes"`
		Full      bool     `json:"full"`
		Paths     []string `json:"paths"`
		Truncated bool     `json:"truncated"`
	}
	if err := json.Unmarshal(e.Data, &d); err != nil {
		t.Fatal(err)
	}
	if e.Type != "cloud.clued.code.committed" || e.Project != "proj" || e.Subject != wt || e.Payload != events.TierFull ||
		d.Worktree != wt || d.Ref != "main" || d.Seq != seq || d.SessionID != "s1" || d.Upserts != 150 || d.Deletes != 1 ||
		len(d.Paths) != 100 || !d.Truncated || d.Paths[0] != "pkg/f000.go" {
		t.Fatalf("event %+v data %+v", e, d)
	}
	// A small commit lists everything and is not truncated.
	if _, err := st.Commit(context.Background(), code.Change{Owner: "alice", Worktree: wt, Ref: "main", Upserts: upserts(2), Deletes: []string{"x.go"}}); err != nil {
		t.Fatal(err)
	}
	e = next(t, s)
	d.Paths = nil
	_ = json.Unmarshal(e.Data, &d)
	if len(d.Paths) != 3 || d.Truncated || d.Paths[2] != "x.go" {
		t.Fatalf("small commit data %s", e.Data)
	}
}

func TestFailedWritesPublishNothing(t *testing.T) {
	h := newHub()
	s := sub(t, h, "alice")
	st := Wrap(memcode.New(), h, route)
	if _, err := st.Commit(context.Background(), code.Change{Owner: "alice", Worktree: wt, Ref: "main"}); err == nil {
		t.Fatal("commit to an unknown worktree succeeded")
	}
	if err := st.RemoveWorktree(context.Background(), wt); err == nil {
		t.Fatal("removing an unknown worktree succeeded")
	}
	none(t, s)
}

func TestClientWorktreeCommitPrivateToOwner(t *testing.T) {
	h := newHub()
	owner, other := sub(t, h, "alice"), sub(t, h, "bob")
	st := Wrap(memcode.New(), h, route)
	ctx := context.Background()
	put(t, st, wt, "alice")
	// The GitHub-backed worktree, stamped with alice (the claimer) as the
	// sync does: its events are shared all the same.
	put(t, st, gh, "alice")
	if _, err := st.Commit(ctx, code.Change{Owner: "alice", Worktree: wt, Ref: "main", Upserts: upserts(1)}); err != nil {
		t.Fatal(err)
	}
	if err := st.RemoveRef(ctx, wt, "main"); err != nil {
		t.Fatal(err)
	}
	if err := st.RemoveWorktree(ctx, wt); err != nil {
		t.Fatal(err)
	}
	want := []string{"worktree_updated", "worktree_updated", "committed", "ref_removed", "worktree_removed"}
	for _, w := range want {
		if e := next(t, owner); e.Type != "cloud.clued.code."+w {
			t.Fatalf("owner got %s, want %s", e.Type, w)
		}
	}
	// The other account on the same namespace sees only the gh_ worktree's update.
	if e := next(t, other); e.Type != "cloud.clued.code.worktree_updated" || e.Subject != gh {
		t.Fatalf("other got %s %s", e.Type, e.Subject)
	}
	none(t, other)

	// A GitHub-backed commit is shared, and carries no paths or session,
	// whatever owner the change names (the worktree decides, not c.Owner).
	for _, by := range []string{"", "alice"} {
		if _, err := st.Commit(ctx, code.Change{Owner: by, Worktree: gh, Ref: "main", SessionID: "s", Upserts: upserts(2)}); err != nil {
			t.Fatal(err)
		}
		for _, v := range []*events.Stream{owner, other} {
			e := next(t, v)
			var m map[string]any
			_ = json.Unmarshal(e.Data, &m)
			if e.Type != "cloud.clued.code.committed" || m["paths"] != nil || m["session_id"] != nil || m["upserts"] != float64(2) {
				t.Fatalf("shared commit (owner %q) %s", by, e.Data)
			}
		}
	}
	if err := st.RemoveRef(ctx, gh, "main"); err != nil {
		t.Fatal(err)
	}
	if err := st.RemoveWorktree(ctx, gh); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"ref_removed", "worktree_removed"} {
		for _, v := range []*events.Stream{owner, other} {
			if e := next(t, v); e.Type != "cloud.clued.code."+w || e.Subject != gh {
				t.Fatalf("got %s %s, want the shared %s", e.Type, e.Subject, w)
			}
		}
	}
	none(t, owner)
	none(t, other)
}

func TestActivityPerEvent(t *testing.T) {
	h := newHub()
	s, other := sub(t, h, "alice"), sub(t, h, "bob")
	st := Wrap(memcode.New(), h, route)
	evs := []code.Event{
		{Kind: code.EventPush, Delivery: "d1", Worktree: gh, Repo: "o/r", Ref: "main", Commit: oid, Before: oid, Commits: 2, Actor: "octo"},
		{Kind: code.EventPlanSyncProblem, Repo: "o/r", Problems: []string{"bad"}},
		{Kind: code.EventCI, Repo: "o/r", Commit: oid, Name: "build", Status: "completed", Conclusion: "success"},
	}
	if err := st.AppendEvents(context.Background(), evs); err != nil {
		t.Fatal(err)
	}
	for i, ev := range evs {
		for _, v := range []*events.Stream{s, other} {
			e := next(t, v)
			var d map[string]any
			_ = json.Unmarshal(e.Data, &d)
			if e.Type != "cloud.clued.github.activity" || d["kind"] != ev.Kind {
				t.Fatalf("event %d: %s %s", i, e.Type, e.Data)
			}
			if i == 0 && (d["delivery"] != "d1" || d["repo"] != "o/r" || d["ref"] != "main" || d["commit"] != oid || d["actor"] != "octo") {
				t.Fatalf("push data %s", e.Data)
			}
		}
	}
	// An invalid batch fails and publishes nothing.
	if err := st.AppendEvents(context.Background(), []code.Event{{Kind: "ok"}, {Kind: ""}}); err == nil {
		t.Fatal("invalid batch accepted")
	}
	none(t, s)
}

func TestWrapIdempotent(t *testing.T) {
	h := newHub()
	s := sub(t, h, "alice")
	once := Wrap(memcode.New(), h, route)
	twice := Wrap(once, h, route)
	if twice != once {
		t.Fatal("double wrap returned a new store")
	}
	put(t, twice, wt, "alice")
	next(t, s)
	if _, err := twice.Commit(context.Background(), code.Change{Owner: "alice", Worktree: wt, Ref: "main", Upserts: upserts(1)}); err != nil {
		t.Fatal(err)
	}
	next(t, s)
	none(t, s)
}

func TestClientWorktreeWithoutOwnerIsNotPublished(t *testing.T) {
	h := newHub()
	s := sub(t, h, "alice")
	st := Wrap(memcode.New(), h, route)
	put(t, st, wt, "")
	none(t, s)
}

// A gh_ worktree a client created before the transport refused gh_ ids
// (no source github) is not GitHub-backed: its events stay private.
func TestClientGhNamedWorktreeStaysPrivate(t *testing.T) {
	h := newHub()
	owner, other := sub(t, h, "alice"), sub(t, h, "bob")
	st := Wrap(memcode.New(), h, route)
	ctx := context.Background()
	const id = "gh_999"
	put(t, st, id, "alice")
	if _, err := st.Commit(ctx, code.Change{Owner: "alice", Worktree: id, Ref: "main", Upserts: upserts(1)}); err != nil {
		t.Fatal(err)
	}
	if err := st.RemoveRef(ctx, id, "main"); err != nil {
		t.Fatal(err)
	}
	if err := st.RemoveWorktree(ctx, id); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"worktree_updated", "committed", "ref_removed", "worktree_removed"} {
		if e := next(t, owner); e.Type != "cloud.clued.code."+w {
			t.Fatalf("owner got %s, want %s", e.Type, w)
		}
	}
	none(t, other)
}
