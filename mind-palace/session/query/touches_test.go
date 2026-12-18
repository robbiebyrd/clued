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

const (
	touchOrigin = "git@github.com:o/r.git"
	// touchFork is another repository whose origin an unanchored origin
	// regex would match.
	touchFork = "git@github.com:o/r.git-fork"
)

// seedEdit stores one tracked edit of path by session id at at, adding and
// removing the given lines.
func seedEdit(t *testing.T, st session.Store, id, path string, added, removed int, at time.Time) {
	t.Helper()
	must(t, st.InsertHookEvent(ctx, session.Doc{
		"session_id": id, "account_id": account, "hook_event_name": "PostToolUse", "tool_name": "Edit",
		"tool_input": session.Doc{"file_path": path}, "created_at": at,
		"enrichments": session.Doc{
			"file-tracker":    session.Doc{"file_path": path, "operation": "edit"},
			"edit-diff-stats": session.Doc{"file_path": path, "lines_added": added, "lines_removed": removed},
		},
	}))
}

// seedTouches stores, after since: a session in the main checkout and one
// in a worktree that both edited collect/a.go, one that edited only an
// unrelated file whose path ends the same way, and one of another
// repository; and before since, a session that edited collect/a.go.
func seedTouches(t *testing.T, since time.Time) session.Store {
	t.Helper()
	st := memsession.New()
	seedSession(t, st, account, "main", "/p/r", touchOrigin, since.Add(time.Hour))
	seedSession(t, st, account, "worktree", "/w/x", touchOrigin, since.Add(2*time.Hour))
	seedSession(t, st, account, "old", "/p/r", touchOrigin, since.Add(-time.Hour))
	seedSession(t, st, account, "unrelated", "/p/r", touchOrigin, since.Add(time.Hour))
	seedSession(t, st, account, "fork", "/q", touchFork, since.Add(time.Hour))

	seedEdit(t, st, "main", "/p/r/collect/a.go", 3, 1, since.Add(10*time.Minute))
	seedEdit(t, st, "main", "/p/r/collect/a.go", 2, 0, since.Add(20*time.Minute))
	seedEdit(t, st, "worktree", "/w/x/collect/a.go", 5, 2, since.Add(90*time.Minute))
	seedEdit(t, st, "old", "/p/r/collect/a.go", 1, 1, since.Add(-2*time.Hour))
	seedEdit(t, st, "unrelated", "/p/r/notcollect/a.go", 1, 0, since.Add(30*time.Minute))
	seedEdit(t, st, "fork", "/q/collect/a.go", 1, 0, since.Add(40*time.Minute))
	return st
}

func touchedIDs(touches []query.FileSession) []string {
	ids := make([]string, 0, len(touches))
	for _, ts := range touches {
		ids = append(ids, ts.SessionID)
	}
	return ids
}

func TestBranchTouchesMatchesRelativePaths(t *testing.T) {
	since := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	svc := &query.Service{Store: seedTouches(t, since), AccountID: account}
	got, err := svc.BranchTouches(ctx, query.BranchTouchesArgs{GitOrigin: touchOrigin, Paths: []string{"collect/a.go"}, Since: since})
	if err != nil {
		t.Fatal(err)
	}
	// The worktree's absolute path ends in the branch's relative path; the
	// newest touch comes first.
	if fmt.Sprint(touchedIDs(got)) != "[worktree main]" {
		t.Fatalf("sessions = %v, want [worktree main]", touchedIDs(got))
	}
	w, m := got[0], got[1]
	if w.LinesAdded != 5 || w.LinesRemoved != 2 || fmt.Sprint(w.Files) != "[/w/x/collect/a.go]" {
		t.Errorf("worktree = %+v", w)
	}
	if m.LinesAdded != 5 || m.LinesRemoved != 1 || !m.FirstTouch.Equal(since.Add(10*time.Minute)) || !m.LastTouch.Equal(since.Add(20*time.Minute)) {
		t.Errorf("main = %+v", m)
	}
}

func TestBranchTouchesSince(t *testing.T) {
	since := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	svc := &query.Service{Store: seedTouches(t, since), AccountID: account}
	got, err := svc.BranchTouches(ctx, query.BranchTouchesArgs{GitOrigin: touchOrigin, Paths: []string{"collect/a.go"}, Since: since.Add(-3 * time.Hour)})
	if err != nil || fmt.Sprint(touchedIDs(got)) != "[worktree main old]" {
		t.Fatalf("sessions since earlier = %v (%v), want [worktree main old]", touchedIDs(got), err)
	}
	// A session whose last touch is not after Since is left out, though
	// it touched the file.
	got, err = svc.BranchTouches(ctx, query.BranchTouchesArgs{GitOrigin: touchOrigin, Paths: []string{"collect/a.go"}, Since: since.Add(20 * time.Minute)})
	if err != nil || fmt.Sprint(touchedIDs(got)) != "[worktree]" {
		t.Fatalf("sessions = %v (%v), want [worktree]", touchedIDs(got), err)
	}
}

func TestBranchTouchesOtherOrigin(t *testing.T) {
	since := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	svc := &query.Service{Store: seedTouches(t, since), AccountID: account}
	got, err := svc.BranchTouches(ctx, query.BranchTouchesArgs{GitOrigin: touchFork, Paths: []string{"collect/a.go"}, Since: since})
	if err != nil || fmt.Sprint(touchedIDs(got)) != "[fork]" {
		t.Fatalf("fork sessions = %v (%v), want [fork]", touchedIDs(got), err)
	}
	got, err = svc.BranchTouches(ctx, query.BranchTouchesArgs{GitOrigin: "git@github.com:o/elsewhere.git", Paths: []string{"collect/a.go"}, Since: since})
	if err != nil || len(got) != 0 {
		t.Fatalf("unknown origin = %v (%v), want none", touchedIDs(got), err)
	}
}

func TestBranchTouchesRegexEscapes(t *testing.T) {
	since := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	st := memsession.New()
	seedSession(t, st, account, "literal", "/p/r", touchOrigin, since.Add(time.Hour))
	seedSession(t, st, account, "lookalike", "/p/r", touchOrigin, since.Add(time.Hour))
	seedEdit(t, st, "literal", "/p/r/a+b(1).go", 1, 0, since.Add(time.Minute))
	seedEdit(t, st, "lookalike", "/p/r/aab1.go", 1, 0, since.Add(2*time.Minute))
	svc := &query.Service{Store: st, AccountID: account}
	got, err := svc.BranchTouches(ctx, query.BranchTouchesArgs{GitOrigin: touchOrigin, Paths: []string{"a+b(1).go"}, Since: since})
	if err != nil || fmt.Sprint(touchedIDs(got)) != "[literal]" {
		t.Fatalf("sessions = %v (%v), want [literal]", touchedIDs(got), err)
	}
}

func TestBranchTouchesCapsPaths(t *testing.T) {
	since := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	st := memsession.New()
	seedSession(t, st, account, "first", "/p/r", touchOrigin, since.Add(time.Hour))
	seedSession(t, st, account, "last", "/p/r", touchOrigin, since.Add(time.Hour))
	seedEdit(t, st, "first", "/p/r/f000.go", 1, 0, since.Add(time.Minute))
	seedEdit(t, st, "last", "/p/r/f149.go", 1, 0, since.Add(2*time.Minute))
	paths := make([]string, 150)
	for i := range paths {
		paths[i] = fmt.Sprintf("f%03d.go", i)
	}
	svc := &query.Service{Store: st, AccountID: account}
	got, err := svc.BranchTouches(ctx, query.BranchTouchesArgs{GitOrigin: touchOrigin, Paths: paths, Since: since})
	// The regex holds the first 100 paths only, so f149.go is not asked
	// about.
	if err != nil || fmt.Sprint(touchedIDs(got)) != "[first]" {
		t.Fatalf("sessions = %v (%v), want [first]", touchedIDs(got), err)
	}
}

func TestBranchTouchesKeepsTheNewestTen(t *testing.T) {
	since := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	st := memsession.New()
	for i := range 12 {
		id := fmt.Sprintf("s%02d", i)
		seedSession(t, st, account, id, "/p/r", touchOrigin, since.Add(time.Hour))
		seedEdit(t, st, id, "/p/r/a.go", 1, 0, since.Add(time.Duration(i)*time.Minute))
	}
	svc := &query.Service{Store: st, AccountID: account}
	got, err := svc.BranchTouches(ctx, query.BranchTouchesArgs{GitOrigin: touchOrigin, Paths: []string{"a.go"}, Since: since.Add(-time.Minute)})
	if err != nil || len(got) != 10 || got[0].SessionID != "s11" || got[9].SessionID != "s02" {
		t.Fatalf("sessions = %v (%v), want s11 down to s02", touchedIDs(got), err)
	}
}

func TestBranchTouchesNoPathsNoCall(t *testing.T) {
	// A nil store panics on any call: neither query may reach it.
	svc := &query.Service{AccountID: account}
	for name, args := range map[string]query.BranchTouchesArgs{
		"no paths":  {GitOrigin: touchOrigin},
		"no origin": {Paths: []string{"a.go"}},
	} {
		got, err := svc.BranchTouches(context.Background(), args)
		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("%s: %v (%v), want an empty list", name, got, err)
		}
	}
}
