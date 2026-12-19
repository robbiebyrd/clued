package ctxsource

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

// fakeBudget is a BudgetSource that records what it was asked.
type fakeBudget struct {
	b              ctxdata.Budget
	err            error
	cwd, sessionID string
	calls          int
}

func (f *fakeBudget) Budget(_ context.Context, cwd, sessionID string) (ctxdata.Budget, error) {
	f.calls++
	f.cwd, f.sessionID = cwd, sessionID
	return f.b, f.err
}

func TestBudgetSourcePassesTheRootAndTheCurrentSession(t *testing.T) {
	root := t.TempDir()
	fb := &fakeBudget{b: ctxdata.Budget{Model: "claude-opus-5-5", HasContext: true, ContextPct: 37, ContextSize: 1000000}}
	r := New(Deps{Root: root, Budget: fb, SessionID: func() string { return "sess-1" }}, Options{})
	b := collectOne(t, r, "budget").(*ctxdata.Budget)
	if b.State != ctxdata.Fresh || b.ContextPct != 37 || b.Model != "claude-opus-5-5" {
		t.Fatalf("budget = %+v", b)
	}
	if fb.cwd != filepath.ToSlash(root) || fb.sessionID != "sess-1" {
		t.Errorf("asked for cwd %q session %q", fb.cwd, fb.sessionID)
	}

	// Without a SessionID the source asks for "", and the adapter takes
	// the newest session of the directory.
	fb = &fakeBudget{}
	collectOne(t, New(Deps{Root: root, Budget: fb}, Options{}), "budget")
	if fb.calls != 1 || fb.sessionID != "" {
		t.Errorf("no SessionID: calls %d, session %q", fb.calls, fb.sessionID)
	}
}

func TestBudgetSourceWithoutSamplesIsFresh(t *testing.T) {
	b := collectOne(t, New(Deps{Root: t.TempDir(), Budget: &fakeBudget{}}, Options{}), "budget").(*ctxdata.Budget)
	if b.State != ctxdata.Fresh || b.HasContext || b.FiveHour != nil || b.SevenDay != nil {
		t.Fatalf("no samples = %+v", b)
	}
}

func TestBudgetSourceStoreFailureIsAnError(t *testing.T) {
	s, _ := New(Deps{Root: t.TempDir(), Budget: &fakeBudget{err: errors.New("boom")}}, Options{}).ByName("budget")
	if v, err := s.Collect(context.Background()); err == nil {
		t.Fatalf("want an error, got %+v", v)
	}
}
