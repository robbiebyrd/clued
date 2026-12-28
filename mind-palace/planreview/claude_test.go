package planreview

import (
	"slices"
	"strings"
	"testing"
)

func TestClaudeGoodAnswer(t *testing.T) {
	dir := fakeCLI(t, NameClaude, fakeConfig{SignedIn: true, Review: goodAnswer(t, NameClaude)})
	req := request(t)
	req.Model = "asked-for"
	answer, err := claudeReviewer{}.Review(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if answer.Model != "claude-fable-5-2" || answer.Verdict != VerdictNeedsChanges || len(answer.Findings) == 0 {
		t.Errorf("%+v", answer)
	}
	if want := (Usage{InputTokens: 8, CacheReadInputTokens: 59985, CacheWriteInputTokens: 30167, OutputTokens: 6798}); answer.Usage != want {
		t.Errorf("usage = %+v, want %+v", answer.Usage, want)
	}
	want := []string{
		"-p", "--restricted", "--tools", "Read,Grep,Glob", "--strict-mcp-config", "--no-session-persistence",
		"--output-format", "json", "--json-schema", string(Schema()), "--model", "asked-for",
	}
	if args := lastCall(t, dir).Args; !slices.Equal(args, want) {
		t.Errorf("arguments\n got %q\nwant %q", args, want)
	}
}

func TestClaudeModel(t *testing.T) {
	used := map[string]claudeModelUsage{"claude-haiku-5-5": {Output: 10}, "claude-opus-5-6": {Output: 500}}
	for asked, want := range map[string]string{"opus": "claude-opus-5-6", "claude-haiku-5-5": "claude-haiku-5-5"} {
		if got := claudeModel(asked, used); got != want {
			t.Errorf("asked for %s: %s, want %s", asked, got, want)
		}
	}
	if got := claudeModel("m", nil); got != "m" {
		t.Errorf("none used: %s", got)
	}
}

func TestClaudeKeyIsRemovedWhenThereIsALogin(t *testing.T) {
	for _, signedIn := range []bool{true, false} {
		dir := fakeCLI(t, NameClaude, fakeConfig{SignedIn: signedIn, Review: goodAnswer(t, NameClaude)})
		t.Setenv("ANTHROPIC_API_KEY", "a-key")
		if a := (claudeReviewer{}).Check(t.Context()); !a.Ready() {
			t.Errorf("signed in %t: %+v", signedIn, a)
		}
		if _, err := (claudeReviewer{}).Review(t.Context(), request(t)); err != nil {
			t.Fatal(err)
		}
		all := calls(t, dir)
		for _, c := range all[:len(all)-1] {
			if _, ok := c.env("ANTHROPIC_API_KEY"); ok || !slices.Equal(c.Args, []string{"--restricted", "auth", "status"}) {
				t.Errorf("login check: %q, with the key: %t", c.Args, ok)
			}
		}
		if _, kept := all[len(all)-1].env("ANTHROPIC_API_KEY"); kept == signedIn {
			t.Errorf("signed in %t: the key was kept: %t", signedIn, kept)
		}
	}
}

func TestClaudeNotice(t *testing.T) {
	fakeCLI(t, NameClaude, fakeConfig{SignedIn: true})
	a := claudeReviewer{}.Check(t.Context())
	if !a.Ready() {
		t.Errorf("%+v", a)
	}
	for _, want := range []string{"empty folder", "--repository", "every file in it", "plan file", "git ignores", "Anthropic"} {
		if !strings.Contains(a.Notice, want) {
			t.Errorf("no %q in %q", want, a.Notice)
		}
	}
}

func TestClaudeCheck(t *testing.T) {
	fakeCLI(t, NameClaude, fakeConfig{SignedIn: true})
	if a := (claudeReviewer{}).Check(t.Context()); !a.Ready() {
		t.Errorf("signed in: %+v", a)
	}
	fakeCLI(t, NameClaude, fakeConfig{})
	if a := (claudeReviewer{}).Check(t.Context()); a.State != StateNoLogin || a.Fix != "claude auth login" || a.Reason == "" {
		t.Errorf("not signed in: %+v", a)
	}
	// An answer that can not be read never lets a key be billed.
	dir := fakeCLI(t, NameClaude, fakeConfig{Status: "someone@example.com is confused"})
	t.Setenv("ANTHROPIC_API_KEY", "a-key")
	a := claudeReviewer{}.Check(t.Context())
	if a.State != StateNoLogin || strings.Contains(a.Reason, "@") {
		t.Errorf("unreadable: %+v", a)
	}
	if _, err := (claudeReviewer{}).Review(t.Context(), request(t)); err == nil || strings.Contains(err.Error(), "@") {
		t.Errorf("unreadable: %v", err)
	}
	for _, c := range calls(t, dir) {
		if c.Stdin != "" {
			t.Error("the plan was sent")
		}
	}
}

func TestClaudeErrors(t *testing.T) {
	failed := func(fields string) fakeAnswer {
		return fakeAnswer{Code: 1, Stdout: `{"is_error":true,"subtype":"success",` + fields + `}`}
	}
	for name, tc := range map[string]struct {
		answer fakeAnswer
		is     error
		want   []string
	}{
		"no login":       {fakeAnswer{Code: 1, Stdout: fixture(t, "claude/no-login.json")}, ErrUnauthorized, []string{"claude auth login"}},
		"rejected":       {fakeAnswer{Code: 1, Stdout: fixture(t, "claude/invalid-key.json")}, ErrUnauthorized, []string{"claude auth login"}},
		"unknown model":  {fakeAnswer{Code: 1, Stdout: fixture(t, "claude/unknown-model.json"), Stderr: fixture(t, "claude/unknown-model.stderr.txt")}, nil, []string{`"asked-for"`}},
		"no network":     {fakeAnswer{Code: 1, Stdout: fixture(t, "claude/no-network.json")}, nil, []string{"could not be reached", "sandbox"}},
		"schema refused": {fakeAnswer{Code: 1, Stderr: fixture(t, "claude/schema-refused.stderr.txt")}, nil, []string{"--json-schema is not a valid JSON Schema"}},
		"429":            {failed(`"api_error_status":429,"result":"Resets at 10:00"`), ErrRateLimited, []string{"10:00"}},
		"too large":      {failed(`"api_error_status":400,"result":"Prompt is too long"`), ErrTooLarge, nil},
		"refusal":        {failed(`"stop_reason":"refusal","result":"No."`), ErrRefused, nil},
		"quiet refusal":  {fakeAnswer{Stdout: `{"is_error":false,"stop_reason":"refusal","result":"No."}`}, ErrRefused, nil},
		"nothing said":   {fakeAnswer{Code: 3}, nil, []string{"exit 3"}},
		"no JSON":        {fakeAnswer{Stdout: "Hello"}, nil, []string{"no JSON"}},
		"invalid answer": {fakeAnswer{Stdout: `{"is_error":false,"structured_output":{"verdict":"great"},"usage":{"output_tokens":7}}`}, ErrInvalidAnswer, nil},
	} {
		t.Run(name, func(t *testing.T) {
			fakeCLI(t, NameClaude, fakeConfig{SignedIn: true, Review: tc.answer})
			req := request(t)
			req.Model = "asked-for"
			answer, err := claudeReviewer{}.Review(t.Context(), req)
			checkCLIError(t, err, tc.is, tc.want)
			if answer.Model != "asked-for" {
				t.Errorf("model = %q", answer.Model)
			}
			if name == "invalid answer" && answer.Usage.OutputTokens != 7 {
				t.Errorf("usage = %+v", answer.Usage)
			}
		})
	}

	fakeCLI(t, NameClaude, fakeConfig{Review: fakeAnswer{Code: 1, Stdout: fixture(t, "claude/invalid-key.json")}})
	t.Setenv("ANTHROPIC_API_KEY", "a-key")
	_, err := claudeReviewer{}.Review(t.Context(), request(t))
	checkCLIError(t, err, ErrUnauthorized, []string{"ANTHROPIC_API_KEY", "claude auth login"})
}
