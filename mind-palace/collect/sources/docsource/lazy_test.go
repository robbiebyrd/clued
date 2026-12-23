package docsource

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxsource"
	"github.com/robbiebyrd/clued/mind-palace/kind"
)

// The lazy source opens nothing until it is read, then reads as Open's does.
func TestLazyOpensAtTheFirstRead(t *testing.T) {
	root := t.TempDir()
	src := OpenLazy(root)
	// Written after OpenLazy: only a palace opened by the read sees it.
	plan := writePlan(t, filepath.Join(root, "docs", "plans"), "in_progress", "File plan")

	got, err := src.ActivePlans(ctx)
	if err != nil || len(got) != 1 || got[0].ID != plan.ID() {
		t.Fatalf("ActivePlans = %+v, %v; want the plan %s", got, err, plan.ID())
	}
	if content, err := src.PlanContent(ctx, plan.ID()); err != nil || !strings.HasPrefix(content, "# File plan") {
		t.Errorf("PlanContent = %q, %v", content, err)
	}
	if stories, err := src.ActiveStories(ctx); err != nil || len(stories) != 0 {
		t.Errorf("ActiveStories = %v, %v; want none", stories, err)
	}
	if sums, err := src.Summaries(ctx, kind.Plan, []string{plan.ID()}); err != nil || len(sums) != 1 {
		t.Errorf("Summaries = %v, %v; want the plan", sums, err)
	}
	if err := src.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if _, err := src.ActivePlans(ctx); !errors.Is(err, ctxsource.ErrNoDocs) {
		t.Errorf("a read after Close: %v, want ErrNoDocs", err)
	}
}

func TestLazyWithoutAPalaceHasNoDocuments(t *testing.T) {
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "mind-palace.config.yaml"), []byte("plans: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, root := range map[string]string{"no palace": t.TempDir(), "a config file that does not parse": broken} {
		src := OpenLazy(root)
		if _, err := src.ActiveStories(ctx); !errors.Is(err, ctxsource.ErrNoDocs) {
			t.Errorf("%s: ActiveStories: %v, want ErrNoDocs", name, err)
		}
		if _, err := src.ActivePlans(ctx); !errors.Is(err, ctxsource.ErrNoDocs) {
			t.Errorf("%s: ActivePlans: %v, want ErrNoDocs", name, err)
		}
		if err := src.Close(); err != nil {
			t.Errorf("%s: Close: %v", name, err)
		}
	}
}
