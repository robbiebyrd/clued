package planreview

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func anthropicBody(stop, content string) string {
	return `{"type":"message","role":"assistant","model":"claude-answered","content":[` + content + `],` +
		`"stop_reason":"` + stop + `","stop_details":null,"usage":{"input_tokens":120,"output_tokens":34}}`
}

func textBlock(text string) string { return `{"type":"text","text":` + quoted(text) + `}` }

var anthropicTest = provider{
	name: NameAnthropic, company: CompanyAnthropic, env: "ANTHROPIC_API_KEY", path: "/v1/messages", model: anthropicModel,
	at: func(s Settings, base string) Reviewer {
		r := newAnthropic(s)
		r.base = base
		return r
	},
	answer: func(text string) string {
		return anthropicBody("end_turn", `{"type":"thinking","thinking":"","signature":"x"},`+textBlock(text))
	},
	failure: func(kind, message string) string {
		return `{"type":"error","error":{"type":` + quoted(kind) + `,"message":` + quoted(message) + `},"request_id":"req_1"}`
	},
	// A refusal can come with a complete-looking answer.
	refusal: strings.Replace(anthropicBody("refusal", textBlock(validAnswer)), `"stop_details":null`,
		`"stop_details":{"type":"refusal","category":"cyber","explanation":"`+promptSecret+`"}`, 1),
	cutOff:  anthropicBody("max_tokens", textBlock(`{"verdict":`)),
	tooLong: `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 1200000 tokens > 1000000 maximum"}}`,
}

func TestAnthropicRequest(t *testing.T) {
	_, err, srv := anthropicTest.ask(t, 200, anthropicTest.answer(validAnswer))
	if err != nil {
		t.Fatal(err)
	}
	call := srv.calls()[0]
	if got := call.header.Get("X-Api-Key"); got != fakeKey {
		t.Errorf("x-api-key %q", got)
	}
	if got := call.header.Get("Anthropic-Version"); got != "2026-10-21" {
		t.Errorf("anthropic-version %q", got)
	}
	if call.header.Get("Authorization") != "" {
		t.Error("an Authorization header")
	}
	want := map[string]any{
		"model":      anthropicModel,
		"max_tokens": float64(apiMaxOutputTokens),
		"messages":   []any{map[string]any{"role": "user", "content": apiRequest().Prompt}},
		"output_config": map[string]any{
			"effort": anthropicEffort,
			"format": map[string]any{"type": "json_schema", "schema": schemaDoc(t)},
		},
	}
	if !reflect.DeepEqual(call.body, want) {
		t.Errorf("got  %v\nwant %v", call.body, want)
	}
}

// stop_reason decides, also when the text looks like a whole answer.
func TestAnthropicStopReasons(t *testing.T) {
	for _, tc := range []struct {
		stop string
		is   error
		want string
	}{
		{"refusal", ErrRefused, ""},
		{"max_tokens", nil, "output token limit"},
		{"model_context_window_exceeded", ErrTooLarge, ""},
		{"schema_enforcement_failed", ErrInvalidAnswer, ""},
		{"pause_turn", nil, "pause_turn"},
		{"", nil, "without a reason"},
	} {
		a, err, _ := anthropicTest.ask(t, 200, anthropicBody(tc.stop, textBlock(validAnswer)))
		if err == nil || (tc.is != nil && !errors.Is(err, tc.is)) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v", tc.stop, err)
		}
		if tc.is == nil && errors.Is(err, ErrInvalidAnswer) {
			t.Errorf("%q would be asked again", tc.stop)
		}
		if a.Verdict != "" {
			t.Errorf("%q: the answer was read", tc.stop)
		}
		checkSpent(t, a)
	}
	if _, err, _ := anthropicTest.ask(t, 200, anthropicTest.refusal); !strings.Contains(err.Error(), "cyber") {
		t.Errorf("the refusal's category is not named: %v", err)
	}
}
