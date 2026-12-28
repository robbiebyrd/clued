package planreview

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

const (
	// anthropicModel is the model Anthropic's models overview says to start
	// with (platform.claude.com/docs/en/models/overview, checked 2026-12-27).
	anthropicModel = "claude-opus-5-6"
	// anthropicEffort is the level Anthropic's effort guide says to start with
	// for anthropicModel, and to set explicitly (checked 2026-12-27). It is
	// sent to that model only: others start elsewhere or refuse the field.
	anthropicEffort = "medium"
	// anthropicVersion is the API version, a required header.
	anthropicVersion = "2026-10-21"

	anthropicBase   = "https://api.anthropic.com"
	anthropicKeyEnv = "ANTHROPIC_API_KEY"
)

// anthropic asks a model through Anthropic's Messages API.
type anthropic struct {
	settings Settings
	base     string // anthropicBase, but in tests
}

func newAnthropic(s Settings) *anthropic { return &anthropic{settings: s, base: anthropicBase} }

func (*anthropic) Name() string    { return NameAnthropic }
func (*anthropic) Company() string { return CompanyAnthropic }

func (a *anthropic) Model() string {
	return a.settings.model(NameAnthropic, "", anthropicModel)
}

func (a *anthropic) Check(context.Context) Availability {
	return checkAPIKey(a.settings, ProviderAnthropic, CompanyAnthropic, anthropicKeyEnv)
}

type anthropicRequest struct {
	Model        string             `json:"model"`
	MaxTokens    int                `json:"max_tokens"`
	Messages     []anthropicMessage `json:"messages"`
	OutputConfig anthropicOutput    `json:"output_config"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type anthropicOutput struct {
	Effort string          `json:"effort,omitempty"`
	Format anthropicFormat `json:"format"`
}

type anthropicFormat struct {
	Type   string          `json:"type"`
	Schema json.RawMessage `json:"schema"`
}

type anthropicResponse struct {
	Model       string `json:"model"`
	StopReason  string `json:"stop_reason"`
	StopDetails struct {
		Category string `json:"category"`
	} `json:"stop_details"`
	Content []struct {
		Type string `json:"type"` // text or thinking
		Text string `json:"text"`
	} `json:"content"`
	Usage anthropicUsage `json:"usage"`
}

// anthropicUsage is Anthropic's count: its three input counters do not
// overlap, as in Usage.
type anthropicUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
}

func (u anthropicUsage) usage() Usage {
	return Usage{
		InputTokens:           u.InputTokens,
		CacheReadInputTokens:  u.CacheReadInputTokens,
		CacheWriteInputTokens: u.CacheCreationInputTokens,
		OutputTokens:          u.OutputTokens,
	}
}

func (a *anthropic) Review(ctx context.Context, req Request) (Answer, error) {
	body := anthropicRequest{
		Model:        a.settings.model(NameAnthropic, req.Model, anthropicModel),
		MaxTokens:    apiMaxOutputTokens,
		Messages:     []anthropicMessage{{Role: "user", Content: req.Prompt}},
		OutputConfig: anthropicOutput{Format: anthropicFormat{Type: "json_schema", Schema: req.Schema}},
	}
	if body.Model == anthropicModel {
		body.OutputConfig.Effort = anthropicEffort
	}
	spent := Answer{Model: body.Model}
	call := newAPICall(a.settings, ProviderAnthropic, CompanyAnthropic, anthropicKeyEnv, req.Prompt)
	header := http.Header{}
	header.Set("X-Api-Key", call.key)
	header.Set("Anthropic-Version", anthropicVersion)
	var res anthropicResponse
	if err := call.post(ctx, a.base+"/v1/messages", header, body, &res); err != nil {
		return spent, err
	}
	spent.Model, spent.Usage = cmp.Or(res.Model, body.Model), res.Usage.usage()

	var text string
	for _, block := range res.Content {
		if block.Type == "text" {
			text = block.Text
		}
	}
	// The text is an answer only after end_turn, even when it looks like one.
	switch res.StopReason {
	case "end_turn":
		return parseSpent(text, spent)
	case "refusal":
		if category := call.safe(res.StopDetails.Category); category != "" {
			return spent, fmt.Errorf("%w (category %s)", ErrRefused, category)
		}
		return spent, ErrRefused
	case "max_tokens":
		return spent, errCutOff
	case "model_context_window_exceeded":
		return spent, fmt.Errorf("%w: the plan and the answer fill its context window", ErrTooLarge)
	case "schema_enforcement_failed": // Anthropic advises to ask again
		return spent, &InvalidAnswerError{Text: text, Problem: "Anthropic reports that it does not fit the schema"}
	case "":
		return spent, errors.New("Anthropic ended the review without a reason")
	}
	return spent, fmt.Errorf("Anthropic ended the review early (%s)", cmp.Or(call.safe(res.StopReason), "unknown reason"))
}
