package planreview

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// This file is shared by the reviewers that call a provider's HTTP API.

const (
	// apiMaxOutputTokens leaves room for the reasoning, which counts too, and a
	// long list of findings. The default models of all providers accept it.
	apiMaxOutputTokens = 64_000
	// apiMaxResponse caps what is read of a response, in bytes.
	apiMaxResponse = 4 << 20
	// apiMaxMessage caps a provider's own words in an error, in bytes.
	apiMaxMessage = 200
	// apiMaxEcho is how many bytes in a row a provider's message may share
	// with the prompt before it counts as quoting it.
	apiMaxEcho = 24
)

// errCutOff is no ErrInvalidAnswer: asked again, it would be cut off again.
var errCutOff = errors.New("the answer was cut off by the output token limit")

// apiClient has no timeout, because the context of a review has one. It
// follows no redirect, which could take the key and the plan to another host.
var apiClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func reviewKeyCommand(provider string) string {
	return "mind-palace plan review-key set " + provider
}

// checkAPIKey is the Check of a reviewer that needs only a key.
func checkAPIKey(s Settings, provider, company, env string) Availability {
	if key, _ := s.apiKey(provider); key != "" {
		return Availability{State: StateReady}
	}
	return Availability{
		State:  StateNoKey,
		Reason: fmt.Sprintf("no API key for %s (%s is not set and none is stored)", company, env),
		Fix:    reviewKeyCommand(provider),
	}
}

// parseSpent is ParseAnswer, with the model and the tokens of spent.
func parseSpent(text string, spent Answer) (Answer, error) {
	a, err := ParseAnswer([]byte(text))
	a.Model, a.Usage = spent.Model, spent.Usage
	return a, err
}

// apiError is the error object of all providers. Google has two: one with a
// code, and one with a number for the code, a status and a list of details.
type apiError struct {
	Type    string     `json:"type"`
	Code    apiCode    `json:"code"`   // OpenAI, Google
	Status  string     `json:"status"` // Google
	Message string     `json:"message"`
	Details apiDetails `json:"details"`
}

// apiCode is an error code. A number is left out: it repeats the HTTP status.
type apiCode string

func (c *apiCode) UnmarshalJSON(raw []byte) error {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		*c = apiCode(text)
	}
	return nil
}

// apiDetails holds Anthropic's error code. Details of another form are left out.
type apiDetails struct {
	ErrorCode string
}

func (d *apiDetails) UnmarshalJSON(raw []byte) error {
	var details struct {
		ErrorCode string `json:"error_code"`
	}
	if json.Unmarshal(raw, &details) == nil {
		d.ErrorCode = details.ErrorCode
	}
	return nil
}

// blocked are Google's codes for a prompt or an answer that a filter stopped.
var blocked = []string{"safety", "jailbreak", "prohibited_content", "blocklist", "content_blocked", "spii", "recitation", "language"}

// rateLimited are the codes for a rate limit that comes without its HTTP
// status: OpenAI's and Google's.
var rateLimited = []string{"rate_limit_exceeded", "quota_exceeded", "too_many_requests", "RESOURCE_EXHAUSTED"}

// apiCall is one request to a provider, with what its errors must not show.
type apiCall struct {
	provider, company, env string
	key, source            string
	prompt                 string
}

func newAPICall(s Settings, provider, company, env, prompt string) *apiCall {
	key, source := s.apiKey(provider)
	return &apiCall{provider: provider, company: company, env: env, key: key, source: source, prompt: prompt}
}

// post sends body once and reads the response into out. Its errors hold
// neither the key, the prompt nor a body.
func (c *apiCall) post(ctx context.Context, address string, header http.Header, body, out any) error {
	if c.key == "" {
		return fmt.Errorf("%w: there is no API key for %s; run `%s`", ErrUnauthorized, c.company, reviewKeyCommand(c.provider))
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return errors.New("the request could not be written as JSON") // err can quote it
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header = header
	req.Header.Set("Content-Type", "application/json")
	res, err := apiClient.Do(req)
	if err != nil {
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err // the address says nothing new
		}
		return fmt.Errorf("%s could not be reached: %w", c.company, err)
	}
	defer res.Body.Close()
	raw, err = io.ReadAll(io.LimitReader(res.Body, apiMaxResponse+1))
	if res.StatusCode != http.StatusOK {
		var failed struct {
			Error apiError `json:"error"`
		}
		_ = json.Unmarshal(raw, &failed) // a proxy may answer with anything
		return c.failure(fmt.Sprintf("%s answered with HTTP status %d", c.company, res.StatusCode), res.StatusCode, failed.Error)
	}
	switch {
	case err != nil:
		return fmt.Errorf("the response of %s broke off: %w", c.company, err)
	case len(raw) > apiMaxResponse:
		return fmt.Errorf("the response of %s is too long", c.company)
	case json.Unmarshal(raw, out) != nil:
		return fmt.Errorf("the response of %s is not in its documented format", c.company)
	}
	return nil
}

// failure is the error for what a provider reports: with an HTTP status, or
// with 0 inside a response.
func (c *apiCall) failure(what string, status int, e apiError) error {
	code := cmp.Or(string(e.Code), e.Details.ErrorCode, e.Status, e.Type)
	message := strings.ToLower(e.Message)
	// Google answers a wrong key with HTTP status 400 and no code of its own.
	badKey := status == http.StatusUnauthorized ||
		strings.Contains(message, "api key not valid") || strings.Contains(message, "api key expired")
	details := what
	if s := c.safe(code); s != "" {
		details += ", " + s
	}
	// Told of a wrong key, a provider may quote parts of it.
	if s := c.safe(e.Message); s != "" && !badKey {
		details += ": " + s
	}
	switch {
	case status == http.StatusRequestEntityTooLarge, code == "context_length_exceeded",
		strings.HasPrefix(message, "prompt is too long"),                  // Anthropic has no code for it
		strings.Contains(message, "exceeds the maximum number of tokens"): // nor has Google
		return fmt.Errorf("%w: %s", ErrTooLarge, details)
	case strings.Contains(code, "_policy"), // OpenAI's cyber_policy, bio_policy, misalignment_policy_violation
		slices.Contains(blocked, code):
		return fmt.Errorf("%w: %s", ErrRefused, details)
	case badKey, status == http.StatusForbidden:
		return fmt.Errorf("%w: %s. %s", ErrUnauthorized, details, c.replaceKey())
	case status == http.StatusTooManyRequests, slices.Contains(rateLimited, code):
		return fmt.Errorf("%w: %s", ErrRateLimited, details)
	}
	return errors.New(details)
}

// replaceKey says where the key came from and how to replace it. The
// provider's variable wins over a stored key.
func (c *apiCall) replaceKey() string {
	if c.source == c.env {
		return fmt.Sprintf("The key came from %s: change it there, or unset %s and run `%s`", c.env, c.env, reviewKeyCommand(c.provider))
	}
	return fmt.Sprintf("The key came from %s: replace it with `%s`", c.source, reviewKeyCommand(c.provider))
}

// safe is a provider's text on one line and cut short, or empty when it
// quotes the key or the prompt.
func (c *apiCall) safe(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if c.key != "" && strings.Contains(text, c.key) { // before a cut leaves half of it
		return ""
	}
	if len(text) > apiMaxMessage {
		text = strings.ToValidUTF8(text[:apiMaxMessage], "") + "…"
	}
	prompt := strings.Join(strings.Fields(c.prompt), " ")
	for i := 0; i+apiMaxEcho <= len(text); i++ {
		if strings.Contains(prompt, text[i:i+apiMaxEcho]) {
			return ""
		}
	}
	return text
}
