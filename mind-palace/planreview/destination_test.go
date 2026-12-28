package planreview

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// reviewCalls are the calls of a fake CLI that were given a text: reviews, not
// questions about its login.
func reviewCalls(t *testing.T, dir string) []fakeCall {
	t.Helper()
	return slices.DeleteFunc(calls(t, dir), func(c fakeCall) bool { return c.Stdin == "" })
}

func TestRunRefusesAnotherFolder(t *testing.T) {
	one, two := t.TempDir(), t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(one, link); err != nil {
		t.Skip(err)
	}
	f := &fake{name: "a", review: good}
	in := input
	in.Dir = one
	seen := confirmed(t, []Reviewer{f}, in, Options{})
	in.Dir = two
	if _, err := Run(t.Context(), []Reviewer{f}, in, seen); !errors.Is(err, ErrChanged) || len(f.calls()) != 0 {
		t.Fatalf("another folder: err = %v, %d calls", err, len(f.calls()))
	}
	// Another way to the same folder is no change, and what was confirmed is
	// where the reviewer starts, not the link.
	in.Dir = link
	if _, err := Run(t.Context(), []Reviewer{f}, in, seen); err != nil {
		t.Fatalf("a link to the same folder: %v", err)
	}
	want, _ := filepath.EvalSymlinks(one)
	if got := f.calls()[0].Dir; got != want {
		t.Errorf("started in %q, want %q", got, want)
	}
}

func TestRunRefusesAnotherPlanWithTheSameText(t *testing.T) {
	f := &fake{name: "a", review: good}
	seen := confirmed(t, []Reviewer{f}, input, Options{})
	other := input
	other.Plan = "0002-xyz"
	if _, err := Run(t.Context(), []Reviewer{f}, other, seen); !errors.Is(err, ErrChanged) || len(f.calls()) != 0 {
		t.Errorf("err = %v, %d calls", err, len(f.calls()))
	}
}

// Who gets the text can change with the environment, between the dry run and
// the send.
func TestRunRefusesAnotherDestination(t *testing.T) {
	for name, tc := range map[string]struct{ reviewer, variable, before, after string }{
		"a cloud switched on":       {NameClaude, "CLAUDE_CODE_USE_BEDROCK", "", "1"},
		"a cloud switched off":      {NameClaude, "CLAUDE_CODE_USE_VERTEX", "1", ""},
		"a gateway for claude":      {NameClaude, "ANTHROPIC_BASE_URL", "", "https://gateway.example.com"},
		"another path on a gateway": {NameClaude, "ANTHROPIC_BASE_URL", "https://gateway.example.com/one", "https://gateway.example.com/two"},
		"a gateway for codex":       {NameCodex, "OPENAI_BASE_URL", "", "https://gateway.example.com/v1"},
	} {
		for _, spec := range []string{tc.reviewer, tc.reviewer + ":some-model"} {
			t.Run(name+" "+spec, func(t *testing.T) {
				dir := fakeCLI(t, tc.reviewer, fakeConfig{SignedIn: true, Review: goodAnswer(t, tc.reviewer)})
				r, err := Find(All(Settings{}), spec)
				if err != nil {
					t.Fatal(err)
				}
				in := input
				in.Dir = "" // the folder of input does not exist
				t.Setenv(tc.variable, tc.before)
				seen := confirmed(t, []Reviewer{r}, in, Options{})
				t.Setenv(tc.variable, tc.after)
				if _, err := Run(t.Context(), []Reviewer{r}, in, seen); !errors.Is(err, ErrChanged) || strings.Contains(err.Error(), "gateway.example.com") {
					t.Errorf("err = %v", err)
				}
				if n := len(reviewCalls(t, dir)); n != 0 {
					t.Errorf("the plan was sent %d times", n)
				}
				// As it was confirmed, it is sent.
				t.Setenv(tc.variable, tc.before)
				if res, err := Run(t.Context(), []Reviewer{r}, in, seen); err != nil || !res.Succeeded() {
					t.Errorf("unchanged: %v, %+v", err, res)
				}
			})
		}
	}
}

// A reviewer that reads the repository can quote where it is.
func TestNoResultNamesTheFolder(t *testing.T) {
	in := input
	in.Dir = t.TempDir()
	folder, _ := filepath.EvalSymlinks(in.Dir)
	file := filepath.Join(folder, "main.go")
	quoting := func(answer Answer, err error) *fake {
		return &fake{name: "a", review: func(context.Context, int) (Answer, error) { return answer, err }}
	}
	res := mustRun(t, []Reviewer{
		quoting(Answer{Verdict: VerdictReady, Summary: "I read " + file + ".", Questions: []string{"Is " + folder + " it?"},
			Findings: []Finding{{Severity: SeverityMajor, Title: folder, Problem: "in " + in.Dir, Evidence: file + ":3", Section: "s", Suggestion: "(" + file + ")"}}}, nil),
		quoting(Answer{}, errors.New("can not read "+file)),
		quoting(Answer{}, &InvalidAnswerError{Text: "Look at " + file, Problem: "not JSON"}),
	}, in, Options{})
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	quoted, _ := json.Marshal(folder)
	if strings.Contains(string(raw), strings.Trim(string(quoted), `"`)) {
		t.Errorf("the result names the folder: %s", raw)
	}
	if got := res.Reviews[0].Findings[0].Evidence; got != "<repository>"+string(filepath.Separator)+"main.go:3" {
		t.Errorf("evidence = %q", got)
	}
}

func TestDryRunShowsWhoReallyGetsTheText(t *testing.T) {
	const token = "a-token-in-the-address"
	show := func(t *testing.T, specs ...string) Preview {
		t.Helper()
		var reviewers []Reviewer
		for _, spec := range specs {
			r, err := Find(All(Settings{}), spec)
			if err != nil {
				t.Fatal(err)
			}
			reviewers = append(reviewers, r)
		}
		p, err := DryRun(t.Context(), reviewers, input, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if raw, _ := json.Marshal(p); strings.Contains(string(raw), token) {
			t.Errorf("the whole address is shown: %s", raw)
		}
		return p
	}

	dir := fakeCLI(t, NameClaude, fakeConfig{SignedIn: true})
	if got := show(t, "claude", "claude:m").Recipients; got[0].Provider != "" || got[0].Gateway != "" {
		t.Errorf("Anthropic itself: %+v", got)
	}
	if n := len(calls(t, dir)); n != 1 {
		t.Errorf("claude was asked %d times, want once", n)
	}
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "1")
	t.Setenv("ANTHROPIC_BEDROCK_BASE_URL", "https://gateway.example.com:8443/"+token+"?t="+token)
	for _, got := range show(t, "claude", "claude:m").Recipients {
		if got.Company != CompanyAnthropic || got.Provider != "Amazon Bedrock" || got.Gateway != "gateway.example.com:8443" {
			t.Errorf("got %+v", got)
		}
	}
	if n := len(reviewCalls(t, dir)); n != 0 {
		t.Error("a dry run started a review")
	}

	fakeCLI(t, NameCodex, fakeConfig{SignedIn: true})
	t.Setenv("OPENAI_BASE_URL", "gateway.example.com/"+token)
	if got := show(t, "codex").Recipients[0]; got.Provider != "" || got.Gateway != "an address without a host that can be read" {
		t.Errorf("got %+v", got)
	}
	// An address with a login never reaches the CLI, so it counts for nothing.
	t.Setenv("OPENAI_BASE_URL", "https://deploy:hunter2hunter2@gateway.example.com/")
	if got := show(t, "codex").Recipients[0]; got.Gateway != "" {
		t.Errorf("got %+v", got)
	}

	// Without an answer the dry run shows what it can.
	fakeCLI(t, NameClaude, fakeConfig{Status: "confused"})
	if got := show(t, "claude").Recipients[0]; got.Provider != "" {
		t.Errorf("unreadable: %+v", got)
	}
	t.Setenv("PATH", t.TempDir())
	if got := show(t, "claude").Recipients[0]; got.Provider != "" {
		t.Errorf("not installed: %+v", got)
	}
}

// Claude Code can name another provider as the review starts than it did when
// the send was compared with the dry run.
func TestClaudeIsNotStartedForAnotherProvider(t *testing.T) {
	for _, tc := range []struct{ on, bound string }{{"1", ""}, {"", "Amazon Bedrock"}, {"1", "Google Cloud"}} {
		dir := fakeCLI(t, NameClaude, fakeConfig{SignedIn: true, Review: goodAnswer(t, NameClaude)})
		t.Setenv("CLAUDE_CODE_USE_BEDROCK", tc.on)
		req := request(t)
		req.Provider = tc.bound
		_, err := claudeReviewer{}.Review(t.Context(), req)
		if err == nil || !strings.Contains(err.Error(), "changed since the dry run") || len(reviewCalls(t, dir)) != 0 {
			t.Errorf("%+v: err = %v, %d reviews", tc, err, len(reviewCalls(t, dir)))
		}
	}
}

func TestHideFolders(t *testing.T) {
	p := Prompt{folders: folderSpellings("/app", "/app", "/", "")}
	for text, want := range map[string]string{
		"/app":                     "<repository>",
		"see /app/x.go, /app /app": "see <repository>/x.go, <repository> <repository>",
		"`/app`. file:///app/x":    "`<repository>`. file://<repository>/x",
		"src/app/x ./app /apple":   "src/app/x ./app /apple",
		"/app/app":                 "<repository>/app",
		"nothing / here":           "nothing / here",
	} {
		if got := p.hideFolders(text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}
