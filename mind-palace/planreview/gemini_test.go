package planreview

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// geminiBody is an interaction with the given status and model_output texts,
// and usage 120/34 with the thoughts counted apart, as Google does.
func geminiBody(status string, texts ...string) string {
	steps := `{"type":"thought","signature":"x","summary":[{"type":"text","text":"Reading."}]}`
	for _, text := range texts {
		steps += `,{"type":"model_output","content":[{"type":"text","text":` + quoted(text) + `}]}`
	}
	return `{"id":"int_1","object":"interaction","model":"gemini-answered","status":"` + status + `","steps":[` + steps + `],` +
		`"usage":{"total_input_tokens":120,"total_cached_tokens":0,"total_output_tokens":14,"total_thought_tokens":20,"total_tokens":154}}`
}

func geminiFailed(errs string) string {
	return strings.Replace(geminiBody("failed"), `"steps"`, `"errors":[`+errs+`],"steps"`, 1)
}

var geminiTest = provider{
	name: NameGemini, company: CompanyGoogle, env: "GEMINI_API_KEY", path: "/v1beta/interactions", model: geminiModel,
	notice: geminiNotice,
	at: func(s Settings, base string) Reviewer {
		r := newGemini(s)
		r.base = base
		return r
	},
	answer: func(text string) string { return geminiBody("completed", text) },
	failure: func(kind, message string) string {
		return `{"error":{"code":` + quoted(kind) + `,"message":` + quoted(message) + `}}`
	},
	refusal: geminiFailed(`{"code":"safety","message":"Blocked: ` + promptSecret + `"}`),
	cutOff:  geminiBody("incomplete", `{"verdict":`),
	tooLong: `{"error":{"code":"invalid_request","message":"The input token count (1200000) exceeds the maximum number of tokens allowed (1048576)."}}`,
}

// googleError is the error object of Google's other APIs: a number for the
// code, and a list for the details.
func googleError(code, status, message string) string {
	return `{"error":{"code":` + code + `,"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"R"}],` +
		`"message":` + quoted(message) + `,"status":` + quoted(status) + `}}`
}

func TestGeminiRequest(t *testing.T) {
	_, err, srv := geminiTest.ask(t, 200, geminiTest.answer(validAnswer))
	if err != nil {
		t.Fatal(err)
	}
	call := srv.calls()[0]
	if got := call.header.Get("X-Goog-Api-Key"); got != fakeKey {
		t.Errorf("x-goog-api-key %q", got)
	}
	if call.header.Get("Authorization") != "" {
		t.Error("an Authorization header")
	}
	want := map[string]any{
		"model": geminiModel,
		"input": apiRequest().Prompt,
		"store": false,
		"generation_config": map[string]any{
			"max_output_tokens": float64(apiMaxOutputTokens),
			"thinking_level":    geminiThinking,
		},
		"response_format": map[string]any{
			"type": "text", "mime_type": "application/json", "schema": schemaDoc(t),
		},
	}
	if !reflect.DeepEqual(call.body, want) {
		t.Errorf("got  %v\nwant %v", call.body, want)
	}
}

func TestGeminiNotice(t *testing.T) {
	for name, s := range map[string]Settings{"with a key": geminiTest.settings(), "without a key": {}} {
		notice := newGemini(s).Check(t.Context()).Notice
		for _, want := range []string{"unpaid", "improve its products", "reviewers", "billing"} {
			if !strings.Contains(notice, want) {
				t.Errorf("%s: %q is not in the notice %q", name, want, notice)
			}
		}
	}
}

// Google answers a wrong key with HTTP 400, too.
func TestGeminiBadKeyWithStatus400(t *testing.T) {
	for _, message := range []string{
		"API key not valid. Please pass a valid API key.",
		"API key not valid: " + fakeKey[:12],
		"API key expired. Please renew the API key.",
	} {
		for _, body := range []string{
			geminiTest.failure("invalid_request", message),
			googleError("400", "INVALID_ARGUMENT", message),
		} {
			_, err, _ := geminiTest.ask(t, 400, body)
			if !errors.Is(err, ErrUnauthorized) || !strings.Contains(err.Error(), "review-key set gemini") {
				t.Errorf("%s: %v", body, err)
			}
			if strings.Contains(err.Error(), "API key not valid") || strings.Contains(err.Error(), "API key expired") {
				t.Errorf("Google's message is shown: %v", err)
			}
		}
	}
	_, err, _ := geminiTest.ask(t, 400, geminiTest.failure("invalid_request", "Unknown field."))
	if errors.Is(err, ErrUnauthorized) || !strings.Contains(err.Error(), "Unknown field.") {
		t.Errorf("another bad request: %v", err)
	}
}

func TestGeminiGoogleErrors(t *testing.T) {
	for _, tc := range []struct {
		http             int
		status, message  string
		is               error
		want, neverShown string
	}{
		{429, "RESOURCE_EXHAUSTED", "Quota exceeded.", ErrRateLimited, "RESOURCE_EXHAUSTED: Quota exceeded.", ""},
		{503, "RESOURCE_EXHAUSTED", "Busy.", ErrRateLimited, "Busy.", ""},
		{401, "UNAUTHENTICATED", "Wrong credentials.", ErrUnauthorized, "UNAUTHENTICATED", "Wrong credentials."},
		{403, "PERMISSION_DENIED", "Your project has been denied access.", ErrUnauthorized, "denied access", ""},
		{400, "INVALID_ARGUMENT", "The input token count (9) exceeds the maximum number of tokens allowed (8).", ErrTooLarge, "", ""},
		{400, "INVALID_ARGUMENT", "Bad schema.", nil, "INVALID_ARGUMENT: Bad schema.", ""},
	} {
		_, err, _ := geminiTest.ask(t, tc.http, googleError("400", tc.status, tc.message))
		if err == nil || (tc.is != nil && !errors.Is(err, tc.is)) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.status, err)
		}
		if tc.neverShown != "" && strings.Contains(err.Error(), tc.neverShown) {
			t.Errorf("%s: the message is shown: %v", tc.status, err)
		}
	}
}

// A blocked prompt or answer is an HTTP error whose code names the reason.
func TestGeminiBlocked(t *testing.T) {
	for _, code := range []string{"safety", "jailbreak", "recitation", "language", "prohibited_content", "spii", "blocklist", "content_blocked"} {
		_, err, _ := geminiTest.ask(t, 400, geminiTest.failure(code, "Input blocked: "+promptSecret))
		if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), code) {
			t.Errorf("%s: %v", code, err)
		}
	}
}

// The status decides, also when the text looks like a whole answer.
func TestGeminiStatuses(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		is         error
		want       string
	}{
		{"incomplete", geminiBody("incomplete", validAnswer), nil, "output token limit"},
		{"one request is not enough", geminiBody("requires_continuation", validAnswer), nil, "output token limit"},
		{"failed", geminiFailed(`{"code":"api_error","message":"Oops"}`), nil, "api_error: Oops"},
		{"failed without a word", geminiBody("failed", validAnswer), nil, "failed"},
		{"failed by the rate limit", geminiFailed(`{"code":"rate_limit_exceeded","message":"m"}`), ErrRateLimited, "m"},
		{"failed by the quota", geminiFailed(`{"code":"quota_exceeded","message":"m"}`), ErrRateLimited, "m"},
		{"failed by too many requests", geminiFailed(`{"code":"too_many_requests","message":"m"}`), ErrRateLimited, "m"},
		{"failed with a number", geminiFailed(`{"code":8,"status":"RESOURCE_EXHAUSTED","message":"m"}`), ErrRateLimited, "m"},
		{"cancelled", geminiBody("cancelled", validAnswer), nil, "cancelled"},
		{"action wanted", geminiBody("requires_action", validAnswer), nil, "requires_action"},
		{"no status", geminiBody("", validAnswer), nil, "no status"},
		{"nothing said", geminiBody("completed"), ErrInvalidAnswer, ""},
	} {
		a, err, _ := geminiTest.ask(t, 200, tc.body)
		if err == nil || (tc.is != nil && !errors.Is(err, tc.is)) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
		if tc.is == nil && errors.Is(err, ErrInvalidAnswer) {
			t.Errorf("%s would be asked again", tc.name)
		}
		if a.Verdict != "" {
			t.Errorf("%s: the answer was read", tc.name)
		}
		checkSpent(t, a)
	}
}

func TestGeminiAnswerInSeveralSteps(t *testing.T) {
	a, err, _ := geminiTest.ask(t, 200, geminiBody("completed", validAnswer[:40], validAnswer[40:]))
	if err != nil || a.Verdict != VerdictNeedsChanges {
		t.Errorf("%+v, %v", a, err)
	}
}
