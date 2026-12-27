package planreview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	fakeKey      = "fake-key-3f9c51d07b"
	promptSecret = "the heron lands on the seventh quay at dawn"
	validAnswer  = `{"verdict":"needs_changes","summary":"s","findings":[{"severity":"major","section":"Scope","title":"t","problem":"p","evidence":"e","suggestion":"g"}],"questions":["q"]}`
)

// recorded is a request that a test server received.
type recorded struct {
	method, path, query string
	header              http.Header
	raw                 string
	body                map[string]any
}

// apiServer answers every request with one status and body and records it.
type apiServer struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []recorded
}

func newAPIServer(t *testing.T, status int, header http.Header, body string) *apiServer {
	t.Helper()
	s := &apiServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		call := recorded{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, header: r.Header.Clone(), raw: string(raw)}
		_ = json.Unmarshal(raw, &call.body)
		s.mu.Lock()
		s.reqs = append(s.reqs, call)
		s.mu.Unlock()
		for name, values := range header {
			w.Header()[name] = values
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *apiServer) calls() []recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recorded(nil), s.reqs...)
}

// provider is what differs between the APIs in the tests they share.
type provider struct {
	name, company, env, path, model string
	// at returns the adapter, pointed at a test server.
	at func(s Settings, base string) Reviewer
	// answer is a good response with text as the model's answer, and usage 120/34.
	answer func(text string) string
	// failure is the body of an error response.
	failure func(kind, message string) string
	refusal string
	cutOff  string
	// tooLong is the message or the code of a prompt over the context window.
	tooLong string
	// notice is what Check tells the user before the first use, if anything.
	notice string
}

func quoted(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

var openAITest = provider{
	name: NameOpenAI, company: CompanyOpenAI, env: "OPENAI_API_KEY", path: "/v1/responses", model: openAIModel,
	at: func(s Settings, base string) Reviewer {
		r := newOpenAI(s)
		r.base = base
		return r
	},
	answer: func(text string) string {
		return `{"model":"gpt-answered","status":"completed","error":null,"incomplete_details":null,"output":[` +
			`{"type":"reasoning","summary":[]},` +
			`{"type":"message","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"Reading."}]},` +
			`{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":` + quoted(text) + `}]}],` +
			`"usage":{"input_tokens":120,"output_tokens":34,"output_tokens_details":{"reasoning_tokens":20}}}`
	},
	failure: func(kind, message string) string {
		return `{"error":{"message":` + quoted(message) + `,"type":"invalid_request_error","param":null,"code":` + quoted(kind) + `}}`
	},
	refusal: `{"model":"gpt-answered","status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"I can not help with ` + promptSecret + `"}]}],"usage":{"input_tokens":120,"output_tokens":34}}`,
	cutOff: `{"model":"gpt-answered","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},` +
		`"output":[{"type":"message","content":[{"type":"output_text","text":"{\"verdict\":"}]}],"usage":{"input_tokens":120,"output_tokens":34}}`,
	tooLong: `{"error":{"message":"Your input exceeds the context window of this model.","type":"invalid_request_error","param":"input","code":"context_length_exceeded"}}`,
}

var apiProviders = []provider{openAITest, geminiTest, anthropicTest}

func eachProvider(t *testing.T, test func(t *testing.T, p provider)) {
	for _, p := range apiProviders {
		t.Run(p.name, func(t *testing.T) { test(t, p) })
	}
}

func (p provider) settings() Settings {
	return Settings{Key: func(provider string) (string, string) {
		if provider == p.name {
			return fakeKey, "config.json"
		}
		return "wrong-provider", "nowhere"
	}}
}

func apiRequest() Request {
	return Request{Prompt: "Review this <plan> & say:\n" + promptSecret + "\n", Dir: "/repo/secret-folder", Schema: Schema()}
}

// ask sends one review to a server that answers with status and body.
func (p provider) ask(t *testing.T, status int, body string) (Answer, error, *apiServer) {
	t.Helper()
	srv := newAPIServer(t, status, nil, body)
	a, err := p.at(p.settings(), srv.URL).Review(t.Context(), apiRequest())
	if n := len(srv.calls()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
	checkNoLeak(t, err)
	return a, err, srv
}

func checkNoLeak(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	for _, secret := range []string{fakeKey, fakeKey[:8], promptSecret, "secret-folder"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error shows %q: %v", secret, err)
		}
	}
}

func checkSpent(t *testing.T, a Answer) {
	t.Helper()
	if !strings.HasSuffix(a.Model, "-answered") || a.Usage != (Usage{InputTokens: 120, OutputTokens: 34}) {
		t.Errorf("model %q, usage %+v", a.Model, a.Usage)
	}
}

func TestAPIGoodAnswer(t *testing.T) {
	eachProvider(t, func(t *testing.T, p provider) {
		a, err, srv := p.ask(t, 200, p.answer(validAnswer))
		if err != nil {
			t.Fatal(err)
		}
		checkSpent(t, a)
		if a.Verdict != VerdictNeedsChanges || len(a.Findings) != 1 || a.Findings[0].Suggestion != "g" || len(a.Questions) != 1 {
			t.Errorf("%+v", a)
		}
		call := srv.calls()[0]
		if call.method != http.MethodPost || call.path != p.path || call.query != "" {
			t.Errorf("%s %s?%s", call.method, call.path, call.query)
		}
		if got := call.header.Get("Content-Type"); got != "application/json" {
			t.Errorf("content type %q", got)
		}
		if strings.Contains(call.raw, fakeKey) || strings.Contains(call.raw, "secret-folder") {
			t.Error("the body holds the key or the folder")
		}
		if call.body["model"] != p.model {
			t.Errorf("model %v, want %s", call.body["model"], p.model)
		}
	})
}

// Cached tokens are counted apart from the input, whichever way the provider
// counts them: OpenAI and Google within their input tokens, Anthropic beside
// them. Google counts no tokens written to the cache.
func TestAPICachedTokens(t *testing.T) {
	for name, tc := range map[string]struct {
		p            provider
		plain, usage string
		want         Usage
	}{
		"openai": {
			openAITest,
			`"input_tokens":120,"output_tokens":34,`,
			`"input_tokens":120,"input_tokens_details":{"cached_tokens":90,"cache_write_tokens":10},"output_tokens":34,`,
			Usage{InputTokens: 20, CacheReadInputTokens: 90, CacheWriteInputTokens: 10, OutputTokens: 34},
		},
		"gemini": {
			geminiTest,
			`"total_cached_tokens":0,`,
			`"total_cached_tokens":90,`,
			Usage{InputTokens: 30, CacheReadInputTokens: 90, OutputTokens: 34},
		},
		"anthropic": {
			anthropicTest,
			`"input_tokens":120,"output_tokens":34}`,
			`"input_tokens":20,"cache_creation_input_tokens":10,"cache_read_input_tokens":90,"output_tokens":34}`,
			Usage{InputTokens: 20, CacheReadInputTokens: 90, CacheWriteInputTokens: 10, OutputTokens: 34},
		},
	} {
		t.Run(name, func(t *testing.T) {
			body := tc.p.answer(validAnswer)
			if strings.Count(body, tc.plain) != 1 {
				t.Fatalf("the good answer no longer holds %s", tc.plain)
			}
			a, err, _ := tc.p.ask(t, 200, strings.Replace(body, tc.plain, tc.usage, 1))
			if err != nil {
				t.Fatal(err)
			}
			if a.Usage != tc.want {
				t.Errorf("usage %+v, want %+v", a.Usage, tc.want)
			}
		})
	}
}

func TestOpenAIRequest(t *testing.T) {
	_, err, srv := openAITest.ask(t, 200, openAITest.answer(validAnswer))
	if err != nil {
		t.Fatal(err)
	}
	call := srv.calls()[0]
	if got := call.header.Get("Authorization"); got != "Bearer "+fakeKey {
		t.Errorf("Authorization %q", got)
	}
	want := map[string]any{
		"model":             openAIModel,
		"input":             apiRequest().Prompt,
		"store":             false,
		"max_output_tokens": float64(apiMaxOutputTokens),
		"reasoning":         map[string]any{"effort": openAIEffort},
		"text": map[string]any{"format": map[string]any{
			"type": "json_schema", "name": "plan_review", "strict": true, "schema": schemaDoc(t),
		}},
	}
	if !reflect.DeepEqual(call.body, want) {
		t.Errorf("got  %v\nwant %v", call.body, want)
	}
}

func TestAPIRefusal(t *testing.T) {
	eachProvider(t, func(t *testing.T, p provider) {
		a, err, _ := p.ask(t, 200, p.refusal)
		if !errors.Is(err, ErrRefused) {
			t.Errorf("%v", err)
		}
		checkSpent(t, a)
	})
}

func TestAPIAnswerCutOff(t *testing.T) {
	eachProvider(t, func(t *testing.T, p provider) {
		a, err, _ := p.ask(t, 200, p.cutOff)
		if err == nil || errors.Is(err, ErrInvalidAnswer) || !strings.Contains(err.Error(), "output token limit") {
			t.Errorf("%v", err)
		}
		checkSpent(t, a)
	})
}

func TestAPIInvalidAnswer(t *testing.T) {
	eachProvider(t, func(t *testing.T, p provider) {
		const text = "I like the plan."
		a, err, _ := p.ask(t, 200, p.answer(text))
		var invalid *InvalidAnswerError
		if !errors.As(err, &invalid) || invalid.Text != text {
			t.Errorf("%v", err)
		}
		checkSpent(t, a)
	})
}

// A response that is not the provider's JSON is no answer of the model.
func TestAPIUnreadableResponse(t *testing.T) {
	eachProvider(t, func(t *testing.T, p provider) {
		for _, body := range []string{"", "<html>" + promptSecret, `{"model": 3}`} {
			a, err, _ := p.ask(t, 200, body)
			if err == nil || errors.Is(err, ErrInvalidAnswer) || a.Model != p.model {
				t.Errorf("%q: model %q, %v", body, a.Model, err)
			}
		}
		_, err, _ := p.ask(t, 200, strings.Repeat(" ", apiMaxResponse+1))
		if err == nil || !strings.Contains(err.Error(), "too long") {
			t.Errorf("a response over the limit: %v", err)
		}
	})
}

func TestAPIErrorStatuses(t *testing.T) {
	eachProvider(t, func(t *testing.T, p provider) {
		fix := "mind-palace plan review-key set " + p.name
		for _, tc := range []struct {
			name   string
			status int
			body   string
			is     error
			want   []string
		}{
			{"wrong key", 401, p.failure("bad_key", "Incorrect API key: "+fakeKey), ErrUnauthorized, []string{"config.json", fix}},
			{"no permission", 403, p.failure("no_access", "Country not supported"), ErrUnauthorized, []string{"config.json", fix, "Country not supported"}},
			{"rate limit", 429, p.failure("slow_down", "Try again later."), ErrRateLimited, []string{"slow_down", "Try again later."}},
			{"too many bytes", 413, "<html>too large</html>", ErrTooLarge, nil},
			{"too many tokens", 400, p.tooLong, ErrTooLarge, nil},
			{"unknown model", 404, p.failure("model_not_found", "The model nope does not exist."), nil, []string{"404", "model_not_found", "The model nope does not exist."}},
			{"server error", 500, p.failure("server_error", "Oops"), nil, []string{"500", "Oops"}},
			{"not JSON", 502, "<html>Bad gateway " + promptSecret, nil, []string{"502"}},
			{"key in the message", 400, p.failure("bad", "You sent "+fakeKey), nil, []string{"400", "bad"}},
			{"key where the message is cut", 400, p.failure("bad", strings.Repeat("x", apiMaxMessage-len(fakeKey)/2)+fakeKey), nil, []string{"400", "bad"}},
			{"prompt in the message", 400, p.failure("bad", "You sent "+promptSecret), nil, []string{"400", "bad"}},
			{"prompt in the code", 400, p.failure(promptSecret, "Bad."), nil, []string{"400", "Bad."}},
		} {
			a, err, _ := p.ask(t, tc.status, tc.body)
			if err == nil {
				t.Errorf("%s: no error", tc.name)
				continue
			}
			for _, known := range []error{ErrUnauthorized, ErrRateLimited, ErrTooLarge, ErrRefused, ErrInvalidAnswer} {
				if errors.Is(err, known) != (known == tc.is) {
					t.Errorf("%s: is %q = %v: %v", tc.name, known, errors.Is(err, known), err)
				}
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%s: %q is not in %v", tc.name, want, err)
				}
			}
			if a.Model != p.model {
				t.Errorf("%s: model %q", tc.name, a.Model)
			}
		}
		_, err, _ := p.ask(t, 500, p.failure("x", strings.Repeat("é", 5000)))
		if len(err.Error()) > 400 || !strings.Contains(err.Error(), "é…") {
			t.Errorf("a long message has %d bytes in the error", len(err.Error()))
		}
	})
}

// The provider's variable wins over a stored key, so storing one is not enough.
func TestAPIRejectedKeyFromAVariable(t *testing.T) {
	eachProvider(t, func(t *testing.T, p provider) {
		srv := newAPIServer(t, 401, nil, "")
		s := Settings{Key: func(string) (string, string) { return fakeKey, p.env }}
		_, err := p.at(s, srv.URL).Review(t.Context(), apiRequest())
		if !errors.Is(err, ErrUnauthorized) || !strings.Contains(err.Error(), "unset "+p.env) ||
			!strings.Contains(err.Error(), "mind-palace plan review-key set "+p.name) {
			t.Errorf("%v", err)
		}
	})
}

func TestAPIRedirectIsNotFollowed(t *testing.T) {
	eachProvider(t, func(t *testing.T, p provider) {
		for _, status := range []int{302, 307, 308} {
			other := newAPIServer(t, 200, nil, p.answer(validAnswer))
			srv := newAPIServer(t, status, http.Header{"Location": {other.URL + "/elsewhere"}}, "")
			_, err := p.at(p.settings(), srv.URL).Review(t.Context(), apiRequest())
			if err == nil || !strings.Contains(err.Error(), fmt.Sprint(status)) {
				t.Errorf("%d: %v", status, err)
			}
			if n := len(other.calls()); n != 0 {
				t.Errorf("%d: the redirect was followed", status)
			}
			if n := len(srv.calls()); n != 1 {
				t.Errorf("%d: %d requests", status, n)
			}
		}
	})
}

func TestAPIModelChoice(t *testing.T) {
	eachProvider(t, func(t *testing.T, p provider) {
		srv := newAPIServer(t, 200, nil, p.answer(validAnswer))
		s := p.settings()
		s.Models = map[string]string{p.name: "configured"}
		for _, tc := range [][2]string{{"", "configured"}, {"asked", "asked"}} {
			req := apiRequest()
			req.Model = tc[0]
			if _, err := p.at(s, srv.URL).Review(t.Context(), req); err != nil {
				t.Fatal(err)
			}
			calls := srv.calls()
			last := calls[len(calls)-1]
			if last.body["model"] != tc[1] {
				t.Errorf("model %v, want %s", last.body["model"], tc[1])
			}
			// Another model may not take the effort of the default one.
			if strings.Contains(last.raw, `"effort"`) || strings.Contains(last.raw, `"thinking_level"`) {
				t.Errorf("%s is sent an effort", tc[1])
			}
		}
	})
}

func TestAPICheck(t *testing.T) {
	eachProvider(t, func(t *testing.T, p provider) {
		srv := newAPIServer(t, 500, nil, "")
		r := p.at(p.settings(), srv.URL)
		if r.Name() != p.name || r.Company() != p.company {
			t.Errorf("%s of %s", r.Name(), r.Company())
		}
		if got := r.Check(t.Context()); got != (Availability{State: StateReady, Notice: p.notice}) {
			t.Errorf("with a key: %+v", got)
		}
		r = p.at(Settings{}, srv.URL)
		got := r.Check(t.Context())
		if got.State != StateNoKey || !strings.Contains(got.Reason, p.company) || !strings.Contains(got.Reason, p.env) ||
			got.Fix != "mind-palace plan review-key set "+p.name || got.Notice != p.notice {
			t.Errorf("without a key: %+v", got)
		}
		if _, err := r.Review(t.Context(), apiRequest()); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("a review without a key: %v", err)
		}
		if n := len(srv.calls()); n != 0 {
			t.Errorf("%d requests", n)
		}
	})
}

func TestAPIHonoursTheContext(t *testing.T) {
	eachProvider(t, func(t *testing.T, p provider) {
		arrived, release := make(chan struct{}), make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			close(arrived)
			<-release
		}))
		defer srv.Close()
		defer close(release)
		ctx, cancel := context.WithCancel(t.Context())
		go func() { <-arrived; cancel() }()
		_, err := p.at(p.settings(), srv.URL).Review(ctx, apiRequest())
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%v", err)
		}
		checkNoLeak(t, err)
	})
}

func TestAPIThroughRun(t *testing.T) {
	eachProvider(t, func(t *testing.T, p provider) {
		in := input
		in.Content = promptSecret
		for _, tc := range []struct {
			name, body, status string
			http, requests     int
			usage              Usage
		}{
			{"good", p.answer(validAnswer), StatusOK, 200, 1, Usage{InputTokens: 120, OutputTokens: 34}},
			{"invalid twice", p.answer("Hm."), StatusInvalidAnswer, 200, 2, Usage{InputTokens: 240, OutputTokens: 68}},
			{"rate limit", p.failure("slow_down", "Later."), StatusFailed, 429, 1, Usage{}},
			{"refusal", p.refusal, StatusRefused, 200, 1, Usage{InputTokens: 120, OutputTokens: 34}},
			{"cut off", p.cutOff, StatusFailed, 200, 1, Usage{InputTokens: 120, OutputTokens: 34}},
		} {
			srv := newAPIServer(t, tc.http, nil, tc.body)
			res := mustRun(t, []Reviewer{p.at(p.settings(), srv.URL)}, in, Options{Timeout: 30 * time.Second})
			r := res.Reviews[0]
			if r.Status != tc.status || r.Usage != tc.usage || r.Model == "" {
				t.Errorf("%s: %+v", tc.name, r)
			}
			if n := len(srv.calls()); n != tc.requests {
				t.Errorf("%s: %d requests, want %d", tc.name, n, tc.requests)
			}
			checkNoLeak(t, errors.New(r.Reason))
			if tc.status == StatusInvalidAnswer && r.Answer != "Hm." {
				t.Errorf("answer %q", r.Answer)
			}
		}
	})
}

// The addresses are fixed: no setting changes where a key goes.
func TestAPIAddresses(t *testing.T) {
	if got := newOpenAI(Settings{}).base; got != "https://api.openai.com" {
		t.Error(got)
	}
	if got := newGemini(Settings{}).base; got != "https://generativelanguage.googleapis.com" {
		t.Error(got)
	}
	if got := newAnthropic(Settings{}).base; got != "https://api.anthropic.com" {
		t.Error(got)
	}
	var names []string
	for _, r := range All(Settings{}) {
		names = append(names, r.Name())
	}
	list := strings.Join(names, " ")
	if !strings.HasSuffix(list, NameOpenAI+" "+NameGemini+" "+NameAnthropic) {
		t.Errorf("listed: %s", list)
	}
}

func TestOpenAIOtherEnds(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		is         error
		want       string
	}{
		{"content filter", `{"status":"incomplete","incomplete_details":{"reason":"content_filter"}}`, ErrRefused, "content filter"},
		{"other incomplete", `{"status":"incomplete","incomplete_details":{"reason":"max_messages"}}`, nil, "max_messages"},
		{"incomplete for no reason", `{"status":"incomplete"}`, nil, "incomplete"},
		{"failed", `{"status":"failed","error":{"code":"server_error","message":"Oops"}}`, nil, "server_error: Oops"},
		{"failed without a word", `{"status":"failed"}`, nil, "failed"},
		{"failed by the rate limit", `{"status":"failed","error":{"code":"rate_limit_exceeded","message":"m"}}`, ErrRateLimited, "m"},
		{"failed by policy", `{"status":"failed","error":{"code":"bio_policy","message":"m"}}`, ErrRefused, "bio_policy"},
		{"failed by size", `{"status":"failed","error":{"code":"context_length_exceeded","message":"m"}}`, ErrTooLarge, ""},
		{"nothing said", `{"status":"completed","output":[]}`, ErrInvalidAnswer, ""},
	} {
		_, err, _ := openAITest.ask(t, 200, tc.body)
		if err == nil || (tc.is != nil && !errors.Is(err, tc.is)) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
		if tc.is == nil && errors.Is(err, ErrInvalidAnswer) {
			t.Errorf("%s would be asked again", tc.name)
		}
	}
	// A blocked prompt is an HTTP error with the same codes.
	if _, err, _ := openAITest.ask(t, 400, openAITest.failure("cyber_policy", "Blocked.")); !errors.Is(err, ErrRefused) {
		t.Errorf("%v", err)
	}
}
