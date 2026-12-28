package cli

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/planreview"
)

// send runs `plan review` as the user is to do it: a dry run with the same
// arguments, then the send with its digest.
func (e *reviewEnv) send(t *testing.T, reviewers []*fakeReviewer, args ...string) run {
	t.Helper()
	seen := digestOf(t, e.run(t, "", reviewers, append(slices.Clone(args), "--dry-run")...))
	return e.run(t, "", reviewers, append(slices.Clone(args), "--expect", seen)...)
}

func TestPlanReviewSendsOnlyWhatTheDryRunBound(t *testing.T) {
	e := newReviewEnv(t)
	const config = `{"planReview": {"models": {"codex": "configured"}}}`
	e.writeConfig(t, config)
	codex, openai, gemini := &fakeReviewer{name: planreview.NameCodex}, &fakeReviewer{name: planreview.NameOpenAI}, &fakeReviewer{name: planreview.NameGemini}
	all := []*fakeReviewer{codex, openai, gemini}
	review := func(args ...string) run {
		return e.run(t, "", all, append([]string{"review", e.plan}, args...)...)
	}
	confirmed := []string{"--reviewer", "codex", "--reviewer", "openai:m-1"}
	seen := digestOf(t, review(append(slices.Clone(confirmed), "--dry-run")...))
	untouched := func(name string) {
		t.Helper()
		noCalls(t, all...)
		for _, f := range all {
			if f.checks > 0 {
				t.Errorf("%s: %s was checked", name, f.name)
			}
			f.reqs, f.checks = nil, 0
		}
	}
	refused := func(name string, r run) {
		t.Helper()
		if r.code != 9 || r.stdout != "" || !strings.Contains(r.stderr, `"Conflict"`) || !strings.Contains(r.stderr, "nothing was sent") {
			t.Errorf("%s: %+v", name, r)
		}
		untouched(name)
	}
	for name, args := range map[string][]string{
		"another reviewer":     {"--reviewer", "codex", "--reviewer", "gemini:m-1"},
		"one reviewer more":    {"--reviewer", "codex", "--reviewer", "openai:m-1", "--reviewer", "gemini"},
		"one reviewer less":    {"--reviewer", "codex"},
		"another model":        {"--reviewer", "codex", "--reviewer", "openai:m-2"},
		"one model more":       {"--reviewer", "codex", "--reviewer", "openai:m-1", "--reviewer", "openai:m-2"},
		"--unconfined added":   append(slices.Clone(confirmed), "--unconfined"),
		"--repository added":   append(slices.Clone(confirmed), "--repository"),
		"the models exchanged": {"--reviewer", "codex:m-1", "--reviewer", "openai:configured"},
	} {
		refused(name, review(append(args, "--expect", seen)...))
	}
	e.writeConfig(t, `{"planReview": {"models": {"codex": "changed"}}}`)
	refused("another configured model", review(append(slices.Clone(confirmed), "--expect", seen)...))
	e.writeConfig(t, config)

	// Without a digest nothing goes out at all.
	r := review(confirmed...)
	if r.code != 2 || r.stdout != "" {
		t.Errorf("without --expect: %+v", r)
	}
	for _, want := range []string{"nothing was sent", "--dry-run", "--expect", "digest"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("without --expect: the error lacks %q: %s", want, r.stderr)
		}
	}
	untouched("without --expect")

	// The order, a reviewer named twice and a model written out are the same.
	for name, args := range map[string][]string{
		"as confirmed":      confirmed,
		"another order":     {"--reviewer", "openai:m-1", "--reviewer", "codex"},
		"one of them twice": {"--reviewer", "codex", "--reviewer", "openai:m-1", "--reviewer", "codex"},
		"the model named":   {"--reviewer", "codex:configured", "--reviewer", "openai:m-1"},
	} {
		if got := digestOf(t, review(append(slices.Clone(args), "--expect", seen)...)); got != seen {
			t.Errorf("%s: digest %s, want %s", name, got, seen)
		}
	}
	for _, req := range codex.reqs {
		if req.Model != "configured" {
			t.Errorf("codex was asked for the model %q, not the one that was confirmed", req.Model)
		}
	}
}

func TestPlanReviewDryRunSaysWhatIsBound(t *testing.T) {
	e := newReviewEnv(t)
	e.writeConfig(t, `{"planReview": {"models": {"codex": "configured"}}}`)
	all := []*fakeReviewer{{name: planreview.NameCodex}, {name: planreview.NameOpenAI}}
	got := result(t, e.run(t, "", all, "review", e.plan, "--dry-run", "--unconfined", "--reviewer", "openai:m-1", "--reviewer", "codex", "--reviewer", "codex"))
	want := []any{
		map[string]any{"reviewer": "codex", "company": "Company of codex", "model": "configured"},
		map[string]any{"reviewer": "openai", "company": "Company of openai", "model": "m-1"},
	}
	if !reflect.DeepEqual(got["recipients"], want) || got["repository"] != false || got["unconfined"] != true {
		t.Errorf("got %v", got)
	}
	if !reflect.DeepEqual(got["reviewers"], []any{"openai:m-1", "codex", "codex"}) {
		t.Errorf("reviewers = %v, want them as typed", got["reviewers"])
	}

	// With nobody to send it to there is nothing to confirm.
	r := e.run(t, "", all, "review", e.plan, "--dry-run")
	got = result(t, r)
	if _, shown := got["digest"]; shown || r.code != 0 || got["prompt"] == "" || got["bytes"] == nil || got["masked"] == nil || !reflect.DeepEqual(got["recipients"], []any{}) {
		t.Errorf("without a reviewer: %+v", r)
	}
	noCalls(t, all...)
}
