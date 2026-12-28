package planreview

import (
	"errors"
	"strings"
	"testing"
)

// With a cloud switched on, the text goes to the address that the cloud's own
// variable names.
func TestRunRefusesAnotherAddressOfACloud(t *testing.T) {
	const gateway = "https://gateway.example.com"
	for _, tc := range []struct{ on, variable, before, after string }{
		{"CLAUDE_CODE_USE_BEDROCK", "ANTHROPIC_BEDROCK_BASE_URL", "", gateway},
		{"CLAUDE_CODE_USE_BEDROCK", "ANTHROPIC_BEDROCK_BASE_URL", gateway + "/one", gateway + "/two"},
		{"CLAUDE_CODE_USE_BEDROCK", "AWS_ENDPOINT_URL", "", gateway},
		{"CLAUDE_CODE_USE_BEDROCK", "AWS_ENDPOINT_URL_BEDROCK_RUNTIME", "", gateway},
		{"CLAUDE_CODE_USE_MANTLE", "ANTHROPIC_BEDROCK_MANTLE_BASE_URL", "", gateway},
		{"CLAUDE_CODE_USE_MANTLE", "ANTHROPIC_BEDROCK_MANTLE_BASE_URL", gateway, "https://other.example.com"},
		{"CLAUDE_CODE_USE_VERTEX", "ANTHROPIC_VERTEX_BASE_URL", "", gateway},
		{"CLAUDE_CODE_USE_VERTEX", "ANTHROPIC_VERTEX_BASE_URL", gateway, ""},
		{"CLAUDE_CODE_USE_FOUNDRY", "ANTHROPIC_FOUNDRY_BASE_URL", "", gateway},
		{"CLAUDE_CODE_USE_FOUNDRY", "ANTHROPIC_FOUNDRY_BASE_URL", gateway + "/one", gateway + "/two"},
		{"CLAUDE_CODE_USE_FOUNDRY", "ANTHROPIC_FOUNDRY_RESOURCE", "", "my-resource"},
		{"CLAUDE_CODE_USE_FOUNDRY", "ANTHROPIC_FOUNDRY_RESOURCE", "my-resource", "another-resource"},
	} {
		t.Run(tc.variable+" "+tc.before+" to "+tc.after, func(t *testing.T) {
			dir := fakeCLI(t, NameClaude, fakeConfig{SignedIn: true, Review: goodAnswer(t, NameClaude)})
			t.Setenv(tc.on, "1")
			reviewers := []Reviewer{claudeReviewer{}}
			t.Setenv(tc.variable, tc.before)
			seen := confirmed(t, reviewers, withoutRepo(), Options{})
			t.Setenv(tc.variable, tc.after)
			_, err := Run(t.Context(), reviewers, withoutRepo(), seen)
			if !errors.Is(err, ErrChanged) || strings.Contains(err.Error(), "example.com") || len(reviewCalls(t, dir)) != 0 {
				t.Errorf("err = %v, %d reviews", err, len(reviewCalls(t, dir)))
			}
			t.Setenv(tc.variable, tc.before)
			if res, err := Run(t.Context(), reviewers, withoutRepo(), seen); err != nil || !res.Succeeded() {
				t.Errorf("unchanged: %v, %+v", err, res)
			}
			// What was bound is what Claude Code was given.
			if got, _ := lastCall(t, dir).env(tc.variable); got != tc.before {
				t.Errorf("the review has %s = %q, want %q", tc.variable, got, tc.before)
			}
		})
	}
}

// The dry run shows the hosts of the cloud that is on, and nothing of the
// addresses of Anthropic and of the other clouds.
func TestTheGatewayOfACloud(t *testing.T) {
	const token = "/a-token?t=a-token"
	all := map[string]string{
		"ANTHROPIC_BASE_URL":                "https://anthropic.example.com" + token,
		"ANTHROPIC_BEDROCK_BASE_URL":        "https://bedrock.example.com" + token,
		"ANTHROPIC_BEDROCK_MANTLE_BASE_URL": "https://mantle.example.com" + token,
		"ANTHROPIC_VERTEX_BASE_URL":         "https://vertex.example.com" + token,
		"ANTHROPIC_FOUNDRY_RESOURCE":        "my-resource",
	}
	for _, tc := range []struct {
		on       string
		set      map[string]string
		provider string
		want     string
	}{
		{"", nil, "", "anthropic.example.com"},
		{"CLAUDE_CODE_USE_BEDROCK", nil, "Amazon Bedrock", "bedrock.example.com, mantle.example.com"},
		{"CLAUDE_CODE_USE_BEDROCK", map[string]string{"ANTHROPIC_BEDROCK_MANTLE_BASE_URL": "https://bedrock.example.com/other"}, "Amazon Bedrock", "bedrock.example.com"},
		{"CLAUDE_CODE_USE_MANTLE", map[string]string{"ANTHROPIC_BEDROCK_BASE_URL": ""}, "Amazon Bedrock", "mantle.example.com"},
		{"CLAUDE_CODE_USE_VERTEX", nil, "Google Cloud", "vertex.example.com"},
		{"CLAUDE_CODE_USE_VERTEX", map[string]string{"ANTHROPIC_VERTEX_BASE_URL": ""}, "Google Cloud", ""},
		{"CLAUDE_CODE_USE_FOUNDRY", nil, "Microsoft Foundry", "my-resource"},
		{"CLAUDE_CODE_USE_FOUNDRY", map[string]string{"ANTHROPIC_FOUNDRY_RESOURCE": "https://x.example.com" + token}, "Microsoft Foundry", "a resource whose name is not valid"},
		// Claude Code does not get a value that the masking rules know.
		{"CLAUDE_CODE_USE_FOUNDRY", map[string]string{"ANTHROPIC_FOUNDRY_RESOURCE": secretKey}, "Microsoft Foundry", ""},
	} {
		fakeCLI(t, NameClaude, fakeConfig{SignedIn: true})
		for _, name := range []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"} {
			t.Setenv(name, "")
		}
		if tc.on != "" {
			t.Setenv(tc.on, "1")
		}
		for name, value := range all {
			t.Setenv(name, value)
		}
		for name, value := range tc.set {
			t.Setenv(name, value)
		}
		p, err := DryRun(t.Context(), []Reviewer{claudeReviewer{}}, input, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if got := p.Recipients[0]; got.Provider != tc.provider || got.Gateway != tc.want {
			t.Errorf("%s %v: provider %q, gateway %q, want %q and %q", tc.on, tc.set, got.Provider, got.Gateway, tc.provider, tc.want)
		}
	}
}
