package planreview

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

const (
	// openAIModel is the model OpenAI's models page says to start with for
	// complex reasoning (developers.openai.com/api/docs/models, checked
	// 2026-12-27).
	openAIModel = "gpt-6.3-astra"
	// openAIEffort is what OpenAI's reasoning guide advises for hard reasoning
	// where quality matters more than latency (checked 2026-12-27). It is sent
	// to openAIModel only: another model may refuse it.
	openAIEffort = "high"

	openAIBase   = "https://api.openai.com"
	openAIKeyEnv = "OPENAI_API_KEY"
)

// openAI asks a model through OpenAI's Responses API.
type openAI struct {
	settings Settings
	base     string // openAIBase, but in tests
}

func newOpenAI(s Settings) *openAI { return &openAI{settings: s, base: openAIBase} }

func (*openAI) Name() string    { return NameOpenAI }
func (*openAI) Company() string { return CompanyOpenAI }

func (o *openAI) Model() string {
	return o.settings.model(NameOpenAI, "", openAIModel)
}

func (o *openAI) Check(context.Context) Availability {
	return checkAPIKey(o.settings, ProviderOpenAI, CompanyOpenAI, openAIKeyEnv)
}

type openAIRequest struct {
	Model string `json:"model"`
	Input string `json:"input"`
	// Store is false: OpenAI keeps no copy that can be fetched later.
	Store           bool             `json:"store"`
	MaxOutputTokens int              `json:"max_output_tokens"`
	Reasoning       *openAIReasoning `json:"reasoning,omitempty"`
	Text            openAIText       `json:"text"`
}

type openAIReasoning struct {
	Effort string `json:"effort"`
}

type openAIText struct {
	Format openAIFormat `json:"format"`
}

type openAIFormat struct {
	Type   string          `json:"type"`
	Name   string          `json:"name"`
	Strict bool            `json:"strict"`
	Schema json.RawMessage `json:"schema"`
}

type openAIResponse struct {
	Model             string    `json:"model"`
	Status            string    `json:"status"`
	Error             *apiError `json:"error"`
	IncompleteDetails struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Output []struct {
		Type    string `json:"type"`
		Content []struct {
			Type string `json:"type"` // output_text or refusal
			Text string `json:"text"`
		} `json:"content"`
	} `json:"output"`
	Usage openAIUsage `json:"usage"`
}

// openAIUsage is OpenAI's count, whose input_tokens include the cached ones.
type openAIUsage struct {
	InputTokens        int64 `json:"input_tokens"`
	InputTokensDetails struct {
		CachedTokens     int64 `json:"cached_tokens"`
		CacheWriteTokens int64 `json:"cache_write_tokens"`
	} `json:"input_tokens_details"`
	OutputTokens int64 `json:"output_tokens"` // reasoning included
}

// usage is the count with the cached tokens apart, as Usage wants them.
func (u openAIUsage) usage() Usage {
	read, written := u.InputTokensDetails.CachedTokens, u.InputTokensDetails.CacheWriteTokens
	return Usage{
		InputTokens:           max(u.InputTokens-read-written, 0),
		CacheReadInputTokens:  read,
		CacheWriteInputTokens: written,
		OutputTokens:          u.OutputTokens,
	}
}

// answer is the text of the last message, since earlier ones can be
// commentary, and whether the model refused.
func (r *openAIResponse) answer() (text string, refused bool) {
	for _, item := range r.Output {
		if item.Type != "message" {
			continue
		}
		text = ""
		for _, part := range item.Content {
			switch part.Type {
			case "refusal":
				return "", true
			case "output_text":
				text += part.Text
			}
		}
	}
	return text, false
}

func (o *openAI) Review(ctx context.Context, req Request) (Answer, error) {
	body := openAIRequest{
		Model:           o.settings.model(NameOpenAI, req.Model, openAIModel),
		Input:           req.Prompt,
		MaxOutputTokens: apiMaxOutputTokens,
		Text:            openAIText{Format: openAIFormat{Type: "json_schema", Name: "plan_review", Strict: true, Schema: req.Schema}},
	}
	if body.Model == openAIModel {
		body.Reasoning = &openAIReasoning{Effort: openAIEffort}
	}
	spent := Answer{Model: body.Model}
	call := newAPICall(o.settings, ProviderOpenAI, CompanyOpenAI, openAIKeyEnv, req.Prompt)
	var res openAIResponse
	err := call.post(ctx, o.base+"/v1/responses", http.Header{"Authorization": {"Bearer " + call.key}}, body, &res)
	if err != nil {
		return spent, err
	}
	spent.Model, spent.Usage = cmp.Or(res.Model, body.Model), res.Usage.usage()

	text, refused := res.answer()
	reason := res.IncompleteDetails.Reason
	switch {
	case refused:
		return spent, ErrRefused
	case res.Status == "completed":
		return parseSpent(text, spent)
	case reason == "max_output_tokens":
		return spent, errCutOff
	case reason == "content_filter":
		return spent, fmt.Errorf("%w: OpenAI's content filter ended the answer", ErrRefused)
	case res.Error != nil:
		return spent, call.failure("the review failed at OpenAI", 0, *res.Error)
	}
	return spent, fmt.Errorf("OpenAI ended the review early (%s)", cmp.Or(call.safe(cmp.Or(reason, res.Status)), "no status"))
}
