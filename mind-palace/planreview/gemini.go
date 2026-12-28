package planreview

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

const (
	// geminiModel is the stable model Google's guide to choosing one names for
	// complex work that somebody is waiting for. The stronger gemini-4-carbon
	// is meant for long background runs
	// (aistudio.google.com/docs/choosing-a-model, checked 2026-12-27).
	geminiModel = "gemini-4-neon"
	// geminiThinking is the level Google's thinking guide says to start with
	// for complex tasks (aistudio.google.com/docs/thinking, checked
	// 2026-12-27). It is sent to geminiModel only: another model may refuse it.
	geminiThinking = "high"
	// geminiNotice sums up "How Google Uses Your Data" in the terms of the
	// Gemini API (aistudio.google.com/docs/terms, checked 2026-12-27).
	geminiNotice = "On the unpaid tier of the Gemini API, Google may use what is sent to improve its products, " +
		"and human reviewers may read it: do not send confidential text there. " +
		"With a key of a project that has active billing, Google does not use it to improve its products."

	// geminiTimeout leaves a hard prompt the time to be thought through.
	// Google's guide to long answers advises 15 to 20 minutes for a stream, and
	// gives a request that is not streamed, as this one, 10 minutes at Google
	// (aistudio.google.com/docs/long-decode, checked 2026-12-28).
	geminiTimeout = 15 * time.Minute

	geminiBase   = "https://generativelanguage.googleapis.com"
	geminiKeyEnv = "GEMINI_API_KEY"
)

// gemini asks a model through Google's Interactions API.
type gemini struct {
	settings Settings
	base     string // geminiBase, but in tests
}

func newGemini(s Settings) *gemini { return &gemini{settings: s, base: geminiBase} }

func (*gemini) Name() string    { return NameGemini }
func (*gemini) Company() string { return CompanyGoogle }

func (g *gemini) Model() string {
	return g.settings.model(NameGemini, "", geminiModel)
}

// Check gives the notice also without a key, so that the user reads it before
// storing one.
func (g *gemini) Check(context.Context) Availability {
	a := checkAPIKey(g.settings, ProviderGemini, CompanyGoogle, geminiKeyEnv)
	a.Notice = geminiNotice
	return a
}

type geminiRequest struct {
	Model string `json:"model"`
	Input string `json:"input"`
	// Store is false: Google keeps no copy that can be fetched later.
	Store            bool             `json:"store"`
	GenerationConfig geminiGeneration `json:"generation_config"`
	ResponseFormat   geminiFormat     `json:"response_format"`
}

type geminiGeneration struct {
	MaxOutputTokens int    `json:"max_output_tokens"` // thoughts included
	ThinkingLevel   string `json:"thinking_level,omitempty"`
}

type geminiFormat struct {
	Type     string          `json:"type"`
	MIMEType string          `json:"mime_type"`
	Schema   json.RawMessage `json:"schema"`
}

type geminiResponse struct {
	Model  string     `json:"model"`
	Status string     `json:"status"`
	Errors []apiError `json:"errors"`
	Steps  []struct {
		Type    string `json:"type"` // model_output or thought
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"steps"`
	Usage geminiUsage `json:"usage"`
}

// geminiUsage is Google's count: the input includes the cached tokens, and
// the output leaves out the thoughts, which are billed as output.
type geminiUsage struct {
	TotalInputTokens   int64 `json:"total_input_tokens"`
	TotalCachedTokens  int64 `json:"total_cached_tokens"`
	TotalOutputTokens  int64 `json:"total_output_tokens"`
	TotalThoughtTokens int64 `json:"total_thought_tokens"`
}

func (u geminiUsage) usage() Usage {
	return Usage{
		InputTokens:          max(u.TotalInputTokens-u.TotalCachedTokens, 0),
		CacheReadInputTokens: u.TotalCachedTokens,
		OutputTokens:         u.TotalOutputTokens + u.TotalThoughtTokens,
	}
}

// answer is the text of all output steps, which Google says to join.
func (r *geminiResponse) answer() string {
	var text string
	for _, step := range r.Steps {
		if step.Type != "model_output" {
			continue
		}
		for _, part := range step.Content {
			if part.Type == "text" {
				text += part.Text
			}
		}
	}
	return text
}

func (g *gemini) Review(ctx context.Context, req Request) (Answer, error) {
	body := geminiRequest{
		Model:            g.settings.model(NameGemini, req.Model, geminiModel),
		Input:            req.Prompt,
		GenerationConfig: geminiGeneration{MaxOutputTokens: apiMaxOutputTokens},
		ResponseFormat:   geminiFormat{Type: "text", MIMEType: "application/json", Schema: req.Schema},
	}
	if body.Model == geminiModel {
		body.GenerationConfig.ThinkingLevel = geminiThinking
	}
	spent := Answer{Model: body.Model}
	call := newAPICall(g.settings, ProviderGemini, CompanyGoogle, geminiKeyEnv, req.Prompt)
	header := http.Header{}
	header.Set("X-Goog-Api-Key", call.key)
	var res geminiResponse
	if err := call.post(ctx, g.base+"/v1beta/interactions", header, body, &res); err != nil {
		return spent, err
	}
	spent.Model, spent.Usage = cmp.Or(res.Model, body.Model), res.Usage.usage()

	switch {
	case res.Status == "completed":
		return parseSpent(res.answer(), spent)
	// Some models write less in one request than max_output_tokens allows, and
	// then ask for a second request, which a review does not send.
	case res.Status == "incomplete", res.Status == "requires_continuation":
		return spent, errCutOff
	case len(res.Errors) > 0:
		return spent, call.failure("the review failed at Google", 0, res.Errors[0])
	}
	return spent, fmt.Errorf("Google ended the review early (%s)", cmp.Or(call.safe(res.Status), "no status"))
}
