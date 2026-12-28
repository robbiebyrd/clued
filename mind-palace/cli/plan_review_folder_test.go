package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/planreview"
)

// The same plan in another checkout is another folder to open.
func TestPlanReviewBindsTheFolder(t *testing.T) {
	e := newReviewEnv(t)
	other := t.TempDir()
	if err := os.CopyFS(other, os.DirFS(e.repo)); err != nil {
		t.Fatal(err)
	}
	codex := &fakeReviewer{name: planreview.NameCodex}
	all := []*fakeReviewer{codex}
	args := []string{"review", e.plan, "--reviewer", "codex", "--repository"}
	dry := e.run(t, "", all, append(slices.Clone(args), "--dry-run")...)
	seen := digestOf(t, dry)
	root, err := filepath.EvalSymlinks(e.repo)
	if err != nil {
		t.Fatal(err)
	}
	if got := result(t, dry); got["repository_path"] != root || got["repository"] != true || strings.Contains(got["prompt"].(string), root) {
		t.Errorf("repository_path = %v, want %q, and not in the prompt", got["repository_path"], root)
	}
	send := append(slices.Clone(args), "--expect", seen)
	t.Chdir(other)
	r := e.run(t, "", all, send...)
	if r.code != 9 || r.stdout != "" || strings.Contains(r.stderr, root) || strings.Contains(r.stderr, other) || codex.checks > 0 {
		t.Errorf("from another folder: %+v, %d checks", r, codex.checks)
	}
	noCalls(t, codex)
	t.Chdir(e.repo)
	r = e.run(t, "", all, send...)
	if digestOf(t, r) != seen || result(t, r)["repository"] != true || strings.Contains(r.stdout, "repository_path") || strings.Contains(r.stdout, root) {
		t.Errorf("from the same folder: %+v", r)
	}
	if got := result(t, e.run(t, "", all, "review", e.plan, "--reviewer", "codex", "--dry-run")); got["repository_path"] != nil {
		t.Errorf("without --repository: repository_path = %v", got["repository_path"])
	}
}

func TestPlanReviewBindsThePlan(t *testing.T) {
	e := newReviewEnv(t)
	twin, _ := e.create(t, "drft", "Use the token "+fakeCredential+" of customer-4711 to log in.")
	codex := &fakeReviewer{name: planreview.NameCodex}
	all := []*fakeReviewer{codex}
	one := result(t, e.run(t, "", all, "review", e.plan, "--reviewer", "codex", "--dry-run"))
	two := result(t, e.run(t, "", all, "review", twin, "--reviewer", "codex", "--dry-run"))
	if one["prompt"] != two["prompt"] || twin == e.plan {
		t.Fatal("the two plans do not have the same text")
	}
	if r := e.run(t, "", all, "review", twin, "--reviewer", "codex", "--expect", one["digest"].(string)); r.code != 9 || codex.checks > 0 {
		t.Errorf("got %+v, %d checks", r, codex.checks)
	}
	noCalls(t, codex)
}
