package planreview

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"
)

// Names of the reviewers, in the order they are listed.
const (
	NameCodex       = "codex"
	NameClaude      = "claude"
	NameAntigravity = "antigravity"
	NameOpenAI      = "openai"
	NameGemini      = "gemini"
	NameAnthropic   = "anthropic"
)

// Kinds of a reviewer.
const (
	KindCLI = "cli" // runs on this machine; its Notice says what it can read
	KindAPI = "api" // sees only the text it is sent
)

// Kind is the kind of the reviewer with this name, "" for an unknown name.
func Kind(name string) string {
	switch name {
	case NameCodex, NameClaude, NameAntigravity:
		return KindCLI
	case NameOpenAI, NameGemini, NameAnthropic:
		return KindAPI
	}
	return ""
}

// TimeLimit is how long the reviewer with this name may take: the set limit,
// else the reviewer's own.
func TimeLimit(name string, set time.Duration) time.Duration {
	if set > 0 {
		return set
	}
	if name == NameGemini {
		return geminiTimeout
	}
	return DefaultTimeout
}

// Companies that a reviewer sends the plan to, as shown to the user.
const (
	CompanyOpenAI    = "OpenAI"
	CompanyAnthropic = "Anthropic"
	CompanyGoogle    = "Google"
)

// Providers of an API key, the argument of Settings.Key.
const (
	ProviderOpenAI    = "openai"
	ProviderAnthropic = "anthropic"
	ProviderGemini    = "gemini"
)

// Settings is what the reviewers need of this machine's configuration. The
// command layer fills it from the per-machine config only, never from a file
// of the repository.
type Settings struct {
	// Models maps a reviewer's name to the model to use in place of the
	// adapter's default.
	Models map[string]string
	// Key returns the API key of a provider and where it comes from, for the
	// user to read ("OPENAI_API_KEY", "config.json"); both are empty when there
	// is none. It may be nil.
	Key func(provider string) (key, source string)
}

// apiKey is Key, also when that is nil.
func (s Settings) apiKey(provider string) (key, source string) {
	if s.Key == nil {
		return "", ""
	}
	return s.Key(provider)
}

// model is the model a reviewer uses: the one of the request, else the
// configured one, else the adapter's default.
func (s Settings) model(reviewer, requested, byDefault string) string {
	return cmp.Or(requested, s.Models[reviewer], byDefault)
}

// Find returns the reviewer that spec, "name" or "name:model", asks for. With
// a model, the returned reviewer always uses that one, so that one run can ask
// the same reviewer with two models.
func Find(reviewers []Reviewer, spec string) (Reviewer, error) {
	name, model, hasModel := strings.Cut(spec, ":")
	names := make([]string, len(reviewers))
	for i, r := range reviewers {
		names[i] = r.Name()
		if names[i] != name {
			continue
		}
		switch {
		case !hasModel:
			return r, nil
		case model == "":
			return nil, fmt.Errorf("reviewer %q names no model after the colon", spec)
		}
		return withModel{r, model}, nil
	}
	return nil, fmt.Errorf("unknown reviewer %q; the reviewers are: %s", name, cmp.Or(strings.Join(names, ", "), "none"))
}

// withModel is a reviewer that is asked with a certain model.
type withModel struct {
	Reviewer
	model string
}

func (m withModel) Model() string { return m.model }

func (m withModel) Review(ctx context.Context, req Request) (Answer, error) {
	req.Model = m.model
	return m.Reviewer.Review(ctx, req)
}
