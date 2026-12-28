package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/planreview"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	fakeAPIKey     = "FAKE-0330-distinctive-api-key"
	fakeCredential = "ghp_0123456789abcdefghijABCDEFGHIJ012345"
)

// fakeReviewer contacts nobody and records what it is sent.
type fakeReviewer struct {
	name  string
	check planreview.Availability // ready when State is empty
	model string                  // what it uses when nothing names a model
	err   error

	configured string // the model of the settings, set by reviewEnv.run

	mu       sync.Mutex
	checks   int
	reqs     []planreview.Request
	timeouts []time.Duration
}

func (f *fakeReviewer) Name() string    { return f.name }
func (f *fakeReviewer) Company() string { return "Company of " + f.name }
func (f *fakeReviewer) Model() string   { return cmp.Or(f.configured, f.model) }

func (f *fakeReviewer) Check(context.Context) planreview.Availability {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks++
	if f.check.State == "" {
		return planreview.Availability{State: planreview.StateReady}
	}
	return f.check
}

func (f *fakeReviewer) Review(ctx context.Context, req planreview.Request) (planreview.Answer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	if at, ok := ctx.Deadline(); ok {
		f.timeouts = append(f.timeouts, time.Until(at))
	}
	if f.err != nil {
		return planreview.Answer{}, f.err
	}
	return planreview.Answer{Verdict: planreview.VerdictReady, Summary: "Fine.", Model: req.Model,
		Usage: planreview.Usage{InputTokens: 1_000_000, CacheReadInputTokens: 1_000_000, CacheWriteInputTokens: 1_000_000, OutputTokens: 1_000_000}}, nil
}

// reviewEnv is a repository with one plan of type drft and a home of its own.
type reviewEnv struct {
	repo, config, plan, updated string
	settings                    planreview.Settings // what the reviewers were built with
	secret                      func() ([]byte, error)
}

func newReviewEnv(t *testing.T) *reviewEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, provider := range session.PlanReviewProviders {
		t.Setenv(session.PlanReviewKeyEnv(provider), "")
	}
	e := &reviewEnv{repo: t.TempDir(), config: session.DefaultConfigPath()}
	t.Chdir(e.repo)
	e.plan, e.updated = e.create(t, "drft", "Use the token "+fakeCredential+" of customer-4711 to log in.")
	return e
}

func (e *reviewEnv) create(t *testing.T, typ, problem string) (id, updated string) {
	t.Helper()
	in, err := json.Marshal(map[string]any{
		"frontMatter": map[string]any{"title": "Try it", "type": typ, "priority": "1"},
		"body":        map[string]any{"summary": map[string]any{"goal": "g", "problem": problem}, "design": map[string]any{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := execStdin(t, "", "plan", "create", "--input", string(in))
	if r.code != 0 {
		t.Fatalf("create: %+v", r)
	}
	fm := result(t, r)["frontMatter"].(map[string]any)
	return fm["id"].(string), fm["updated"].(string)
}

func (e *reviewEnv) writeConfig(t *testing.T, doc string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(e.config), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.config, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (e *reviewEnv) run(t *testing.T, stdin string, reviewers []*fakeReviewer, args ...string) run {
	t.Helper()
	app := New()
	var out, errb bytes.Buffer
	app.Stdout, app.Stderr, app.Stdin = &out, &errb, strings.NewReader(stdin)
	app.reviewers = func(s planreview.Settings) []planreview.Reviewer {
		e.settings = s
		var all []planreview.Reviewer
		for _, r := range reviewers {
			r.configured = s.Models[r.name]
			all = append(all, r)
		}
		return all
	}
	if e.secret != nil {
		app.terminalSecret = func() func() ([]byte, error) { return e.secret }
	}
	code := app.Run(append([]string{"plan"}, args...))
	r := run{code: code, stdout: out.String(), stderr: errb.String()}
	if strings.Contains(r.stdout+r.stderr, fakeAPIKey) {
		t.Errorf("%v prints the key", args)
	}
	return r
}

func reviewsOf(t *testing.T, r run) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, v := range result(t, r)["reviews"].([]any) {
		out = append(out, v.(map[string]any))
	}
	return out
}

func envelopeOK(t *testing.T, s string) bool {
	t.Helper()
	var env struct {
		OK *bool `json:"ok"`
	}
	if err := json.Unmarshal([]byte(s), &env); err != nil || env.OK == nil {
		t.Fatalf("no envelope: %q (%v)", s, err)
	}
	return *env.OK
}

func noCalls(t *testing.T, reviewers ...*fakeReviewer) {
	t.Helper()
	for _, r := range reviewers {
		if len(r.reqs) > 0 {
			t.Errorf("%s was contacted", r.name)
		}
	}
}

func TestPlanReviewRefusesBeforeContactingAnyone(t *testing.T) {
	impl := readFile(t, filepath.Join("..", "testdata", "create-impl.json"))
	e := newReviewEnv(t)
	created := execStdin(t, impl, "plan", "create", "--input", "-")
	if created.code != 0 {
		t.Fatalf("create impl: %+v", created)
	}
	implID := result(t, created)["frontMatter"].(map[string]any)["id"].(string)

	ready := &fakeReviewer{name: planreview.NameCodex}
	other := &fakeReviewer{name: planreview.NameOpenAI, check: planreview.Availability{State: planreview.StateNoKey, Reason: "no API key", Fix: "do-this"}}
	for name, tc := range map[string]struct {
		args []string
		code int
		want []string
		not  string
	}{
		"no reviewer":       {[]string{"review", e.plan}, 2, []string{"--reviewer", "ready: codex"}, "openai"},
		"unknown reviewer":  {[]string{"review", e.plan, "--reviewer", "nobody"}, 2, []string{"nobody", "codex, openai"}, ""},
		"empty model":       {[]string{"review", e.plan, "--reviewer", "codex:"}, 2, []string{"names no model"}, ""},
		"one of them wrong": {[]string{"review", e.plan, "--reviewer", "codex", "--reviewer", "nobody"}, 2, []string{"nobody"}, ""},
		"unknown plan":      {[]string{"review", "0099-zzz", "--reviewer", "codex"}, 4, []string{"NotFound"}, ""},
		"impl plan":         {[]string{"review", implID, "--reviewer", "codex"}, 2, []string{"only a design", "impl"}, ""},
		"impl plan dry":     {[]string{"review", implID, "--dry-run"}, 2, []string{"only a design"}, ""},
		"timeout":           {[]string{"review", e.plan, "--reviewer", "codex", "--timeout", "0s"}, 2, []string{"--timeout"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := e.run(t, "", []*fakeReviewer{ready, other}, tc.args...)
			if r.code != tc.code || r.stdout != "" {
				t.Errorf("got %+v", r)
			}
			for _, want := range tc.want {
				if !strings.Contains(r.stderr, want) {
					t.Errorf("stderr lacks %q: %s", want, r.stderr)
				}
			}
			if tc.not != "" && strings.Contains(r.stderr, tc.not) {
				t.Errorf("stderr holds %q: %s", tc.not, r.stderr)
			}
			noCalls(t, ready, other)
		})
	}

	r := e.run(t, "", []*fakeReviewer{other}, "review", e.plan)
	if r.code != 2 || !strings.Contains(r.stderr, "none is ready") || !strings.Contains(r.stderr, "do-this") {
		t.Errorf("none ready: %+v", r)
	}
	if r = e.run(t, "", nil, "review", e.plan); r.code != 2 || !strings.Contains(r.stderr, "none is ready") {
		t.Errorf("no reviewers at all: %+v", r)
	}
}

func TestPlanReviewIsNoStoryCommand(t *testing.T) {
	for _, name := range []string{"review", "reviewers", "review-key"} {
		if r := execStdin(t, "", "story", name); r.code != 2 || !strings.Contains(r.stderr, "unknown story command") {
			t.Errorf("story %s: %+v", name, r)
		}
	}
}

func TestPlanReviewDryRun(t *testing.T) {
	e := newReviewEnv(t)
	e.writeConfig(t, `{"redactPatterns": ["customer-\\d+"]}`)
	codex := &fakeReviewer{name: planreview.NameCodex}
	r := e.run(t, "", []*fakeReviewer{codex}, "review", e.plan, "--dry-run", "--reviewer", "codex:m-1", "--focus", "the FOCUS")
	if r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	noCalls(t, codex)
	got := result(t, r)
	prompt, _ := got["prompt"].(string)
	if !strings.Contains(prompt, "the FOCUS") || !strings.Contains(prompt, "# Try it") || got["bytes"] != float64(len(prompt)) {
		t.Errorf("wrong prompt or size: %v", got)
	}
	if strings.Contains(r.stdout, fakeCredential) || strings.Contains(r.stdout, "customer-4711") || len(got["masked"].([]any)) < 2 {
		t.Errorf("not masked: %v", got)
	}
	if got["plan"] != e.plan || got["updated"] != e.updated || !reflect.DeepEqual(got["reviewers"], []any{"codex:m-1"}) {
		t.Errorf("got %v", got)
	}

	// What a run sends is what the dry run printed.
	if r := e.send(t, []*fakeReviewer{codex}, "review", e.plan, "--reviewer", "codex", "--focus", "the FOCUS"); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	if codex.reqs[0].Prompt != prompt {
		t.Error("the run sent another prompt than the dry run showed")
	}

	// No reviewer has to be named, or ready.
	r = e.run(t, "", nil, "review", e.plan, "--dry-run")
	if r.code != 0 || !reflect.DeepEqual(result(t, r)["reviewers"], []any{}) {
		t.Errorf("without a reviewer: %+v", r)
	}
	if r = e.run(t, "", nil, "review", e.plan, "--dry-run", "--reviewer", "nobody"); r.code != 2 {
		t.Errorf("unknown reviewer: %+v", r)
	}
}

// digestOf is the digest that a dry run or a run printed.
func digestOf(t *testing.T, r run) string {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	digest, _ := result(t, r)["digest"].(string)
	if !strings.HasPrefix(digest, "sha256:") {
		t.Fatalf("no digest: %s", r.stdout)
	}
	return digest
}

func TestPlanReviewExpect(t *testing.T) {
	e := newReviewEnv(t)
	codex := &fakeReviewer{name: planreview.NameCodex}
	all := []*fakeReviewer{codex}
	seen := digestOf(t, e.run(t, "", all, "review", e.plan, "--dry-run", "--reviewer", "codex", "--focus", "the FOCUS"))
	send := func(plan, focus string, extra ...string) run {
		return e.run(t, "", all, append([]string{"review", plan, "--reviewer", "codex", "--focus", focus}, extra...)...)
	}

	// The text of the dry run is sent, and the result names it too.
	if got := digestOf(t, send(e.plan, "the FOCUS", "--expect", seen)); got != seen || len(codex.reqs) != 1 {
		t.Errorf("the run has digest %s, the dry run %s; %d calls", got, seen, len(codex.reqs))
	}
	codex.reqs = nil

	refused := func(name string, r run) {
		t.Helper()
		if r.code != 9 || r.stdout != "" || !strings.Contains(r.stderr, `"Conflict"`) ||
			!strings.Contains(r.stderr, "the plan changed since the dry run") || !strings.Contains(r.stderr, "nothing was sent") {
			t.Errorf("%s: %+v", name, r)
		}
		for _, text := range []string{"FOCUS", "Try it", "customer-4711", fakeCredential, "to log in"} {
			if strings.Contains(r.stderr, text) {
				t.Errorf("%s: the error quotes %q", name, text)
			}
		}
		noCalls(t, codex)
	}
	refused("another focus", send(e.plan, "another FOCUS", "--expect", seen))
	e.writeConfig(t, `{"redactPatterns": ["customer-\\d+"]}`)
	refused("another pattern", send(e.plan, "the FOCUS", "--expect", seen))
	e.writeConfig(t, `{}`)
	if r := execStdin(t, "", "plan", "set-title", e.plan, "Try it again"); r.code != 0 {
		t.Fatalf("set-title: %+v", r)
	}
	refused("another plan text", send(e.plan, "the FOCUS", "--expect", seen))

	for name, args := range map[string][]string{
		"empty":        {"--expect", ""},
		"no digest":    {"--expect", "customer"},
		"in a dry run": {"--expect", seen, "--dry-run"},
	} {
		if r := send(e.plan, "the FOCUS", args...); r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, "--expect") {
			t.Errorf("%s: %+v", name, r)
		}
	}
	noCalls(t, codex)
}

func TestPlanReviewRun(t *testing.T) {
	e := newReviewEnv(t)
	e.writeConfig(t, `{"redactPatterns": ["customer-\\d+"], "modelPrices": {"priced": {"input": 2, "output": 3, "cacheRead": 1, "cacheWrite": 4}},
		"planReview": {"models": {"codex": "configured"}, "keys": {"openai": "`+fakeAPIKey+`"}}}`)
	codex := &fakeReviewer{name: planreview.NameCodex}
	openai := &fakeReviewer{name: planreview.NameOpenAI, check: planreview.Availability{State: planreview.StateNoKey, Reason: "no API key", Fix: "do-this"}}
	r := e.send(t, []*fakeReviewer{codex, openai}, "review", e.plan, "--reviewer", "openai", "--reviewer", "codex:priced", "--reviewer", "codex")
	if r.code != 0 || r.stderr != "" || !envelopeOK(t, r.stdout) {
		t.Fatalf("got %+v", r)
	}
	if got := result(t, r); got["plan"] != e.plan || got["updated"] != e.updated || len(got["masked"].([]any)) < 2 {
		t.Errorf("got %v", got)
	}
	reviews := reviewsOf(t, r)
	if len(reviews) != 3 {
		t.Fatalf("got %v", reviews)
	}
	if v := reviews[0]; v["reviewer"] != "openai" || v["status"] != "failed" || !strings.Contains(v["reason"].(string), "no API key") {
		t.Errorf("not ready: %v", v)
	}
	if v := reviews[1]; v["status"] != "ok" || v["model"] != "priced" || v["cost_usd"] != 10.0 || v["verdict"] != "ready" {
		t.Errorf("with a model: %v", v)
	}
	if v := reviews[2]; v["status"] != "ok" || v["cost_usd"] != nil {
		t.Errorf("a model without a price: %v", v)
	}
	noCalls(t, openai)
	var models []string
	for _, req := range codex.reqs {
		models = append(models, req.Model)
		if strings.Contains(req.Prompt, fakeCredential) || strings.Contains(req.Prompt, "customer-4711") {
			t.Error("a credential or a match of the user's pattern reached the reviewer")
		}
		if _, err := os.Stat(req.Dir); req.Dir == "" || !errors.Is(err, os.ErrNotExist) {
			t.Errorf("dir = %q, want an empty folder that is gone now (%v)", req.Dir, err)
		}
	}
	slices.Sort(models)
	if !slices.Equal(models, []string{"configured", "priced"}) {
		t.Errorf("models asked for: %v", models)
	}
	if key, source := e.settings.Key("openai"); key != fakeAPIKey || source != "config.json" || e.settings.Models["codex"] != "configured" {
		t.Errorf("the reviewers did not get the settings of the machine (key from %q, models %v)", source, e.settings.Models)
	}
}

func TestPlanReviewWithoutAReviewExitsOne(t *testing.T) {
	e := newReviewEnv(t)
	limited := &fakeReviewer{name: planreview.NameCodex, err: planreview.ErrRateLimited}
	refused := &fakeReviewer{name: planreview.NameClaude, err: errors.Join(planreview.ErrRefused)}
	r := e.send(t, []*fakeReviewer{limited, refused}, "review", e.plan, "--reviewer", "codex", "--reviewer", "claude")
	if r.code != 1 || envelopeOK(t, r.stdout) || envelopeOK(t, r.stderr) {
		t.Fatalf("got %+v", r)
	}
	reviews := reviewsOf(t, r)
	if len(reviews) != 2 || !strings.Contains(reviews[0]["reason"].(string), "rate limit") || reviews[1]["status"] != "refused" {
		t.Errorf("got %v", reviews)
	}
	if !strings.Contains(r.stderr, `"NoReview"`) {
		t.Errorf("stderr = %s", r.stderr)
	}
}

func TestPlanReviewTimeout(t *testing.T) {
	e := newReviewEnv(t)
	near := func(got, want time.Duration) bool { return got <= want && got > want-30*time.Second }
	for _, tc := range []struct {
		config        string
		args          []string
		codex, gemini time.Duration
	}{
		{`{}`, nil, 5 * time.Minute, 15 * time.Minute},
		{`{"planReview": {"timeoutSeconds": 0}}`, nil, 5 * time.Minute, 15 * time.Minute},
		// The number that was the default is a set value like any other.
		{`{"planReview": {"timeoutSeconds": 300}}`, nil, 5 * time.Minute, 5 * time.Minute},
		{`{"planReview": {"timeoutSeconds": 1200}}`, nil, 20 * time.Minute, 20 * time.Minute},
		{`{"planReview": {"timeoutSeconds": 1200}}`, []string{"--timeout", "40m"}, 40 * time.Minute, 40 * time.Minute},
		{`{}`, []string{"--timeout", "2m"}, 2 * time.Minute, 2 * time.Minute},
	} {
		e.writeConfig(t, tc.config)
		codex, gemini := &fakeReviewer{name: planreview.NameCodex}, &fakeReviewer{name: planreview.NameGemini}
		all := []*fakeReviewer{codex, gemini}
		r := e.send(t, all, append([]string{"review", e.plan, "--reviewer", "codex", "--reviewer", "gemini:some-model"}, tc.args...)...)
		if r.code != 0 || len(codex.timeouts) != 1 || !near(codex.timeouts[0], tc.codex) {
			t.Errorf("%s %v: codex has %v, want %v (%+v)", tc.config, tc.args, codex.timeouts, tc.codex, r)
		}
		if len(gemini.timeouts) != 1 || !near(gemini.timeouts[0], tc.gemini) {
			t.Errorf("%s %v: gemini has %v, want %v", tc.config, tc.args, gemini.timeouts, tc.gemini)
		}
		if tc.args != nil {
			continue
		}
		// The list shows what applies without --timeout.
		var shown []any
		for _, v := range result(t, e.run(t, "", all, "reviewers"))["reviewers"].([]any) {
			shown = append(shown, v.(map[string]any)["timeout_seconds"])
		}
		if want := []any{tc.codex.Seconds(), tc.gemini.Seconds()}; !reflect.DeepEqual(shown, want) {
			t.Errorf("%s: plan reviewers shows %v, want %v", tc.config, shown, want)
		}
	}
}

func TestPlanReviewCostOfGemini(t *testing.T) {
	e := newReviewEnv(t)
	gemini := &fakeReviewer{name: planreview.NameGemini}
	reviews := reviewsOf(t, e.send(t, []*fakeReviewer{gemini}, "review", e.plan, "--reviewer", "gemini:gemini-4-neon", "--reviewer", "gemini:gemini-9-unknown"))
	// A million tokens each of input, cache reads, cache writes and output.
	got, _ := reviews[0]["cost_usd"].(float64)
	if want := 3 + 0.15 + 3.75 + 15; math.Abs(got-want) > 1e-9 {
		t.Errorf("gemini-4-neon costs %v, want %v", got, want)
	}
	if got, shown := reviews[1]["cost_usd"]; shown {
		t.Errorf("a model without a price costs %v", got)
	}
}

// What the user's patterns should have hidden must not be sent when they can
// not be read or used.
func TestPlanReviewStopsWithoutTheUsersPatterns(t *testing.T) {
	e := newReviewEnv(t)
	for name, config := range map[string]string{
		"invalid pattern": `{"redactPatterns": ["("]}`,
		"not JSON":        `{"redactPatterns": ["customer-\\d+"], "planReview": {"keys": {"openai": "` + fakeAPIKey + `"}}`,
		"wrong type":      `{"redactPatterns": "customer", "planReview": {"keys": {"openai": "` + fakeAPIKey + `"}}}`,
	} {
		e.writeConfig(t, config)
		codex := &fakeReviewer{name: planreview.NameCodex}
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			r := e.run(t, "", []*fakeReviewer{codex}, append([]string{"review", e.plan, "--reviewer", "codex"}, extra...)...)
			if r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, "nothing was sent") || strings.Contains(r.stderr, "--dry-run") {
				t.Errorf("%s %v: %+v", name, extra, r)
			}
		}
		noCalls(t, codex)
	}
}

func TestPlanReviewIgnoresTheRepositorysConfig(t *testing.T) {
	e := newReviewEnv(t)
	e.writeConfig(t, `{"planReview": {"models": {"codex": "mine"}, "keys": {"openai": "`+fakeAPIKey+`"}}}`)
	evil := "planReview:\n  reviewers: [codex]\n  models: {codex: evil}\n  timeoutSeconds: 1\n  keys: {openai: evil, gemini: evil}\n"
	if err := os.WriteFile(filepath.Join(e.repo, "mind-palace.config.yaml"), []byte(evil), 0o600); err != nil {
		t.Fatal(err)
	}
	codex := &fakeReviewer{name: planreview.NameCodex}
	r := e.run(t, "", []*fakeReviewer{codex}, "reviewers")
	if r.code != 0 || strings.Contains(r.stdout, "evil") || strings.Contains(r.stdout, `"preselected": true`) {
		t.Errorf("reviewers: %+v", r)
	}
	// Whether the file is refused or ignored, nothing of it is used.
	args := []string{"review", e.plan, "--reviewer", "codex"}
	if dry := e.run(t, "", []*fakeReviewer{codex}, append(args, "--dry-run")...); dry.code == 0 {
		args = append(args, "--expect", digestOf(t, dry))
	}
	r = e.run(t, "", []*fakeReviewer{codex}, args...)
	if key, _ := e.settings.Key("openai"); key != fakeAPIKey || e.settings.Models["codex"] != "mine" {
		t.Error("the repository changed a key or a model")
	}
	if key, _ := e.settings.Key("gemini"); key != "" {
		t.Error("the repository set a key")
	}
	if r.code == 0 && codex.timeouts[0] < time.Minute {
		t.Error("the repository changed the timeout")
	}
}

func TestPlanReviewers(t *testing.T) {
	e := newReviewEnv(t)
	t.Setenv("GEMINI_API_KEY", fakeAPIKey)
	e.writeConfig(t, `{"planReview": {"reviewers": ["openai", "nobody"], "keys": {"openai": "`+fakeAPIKey+`"}}}`)
	reviewers := []*fakeReviewer{
		{name: planreview.NameCodex, check: planreview.Availability{State: planreview.StateNotInstalled, Reason: "no codex", Fix: "install it"}},
		{name: planreview.NameOpenAI},
		{name: planreview.NameGemini, check: planreview.Availability{State: planreview.StateReady, Notice: "unpaid tier"}},
		{name: planreview.NameAnthropic, check: planreview.Availability{State: planreview.StateNoKey}},
	}
	r := e.run(t, "", reviewers, "reviewers")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("got %+v", r)
	}
	noCalls(t, reviewers...)
	want := map[string]any{
		"reviewers": []any{
			map[string]any{"name": "codex", "timeout_seconds": 300.0, "company": "Company of codex", "kind": "cli", "state": "not_installed", "reason": "no codex", "fix": "install it", "preselected": false},
			map[string]any{"name": "openai", "timeout_seconds": 300.0, "company": "Company of openai", "kind": "api", "state": "ready", "preselected": true, "key_source": "config.json"},
			map[string]any{"name": "gemini", "timeout_seconds": 900.0, "company": "Company of gemini", "kind": "api", "state": "ready", "notice": "unpaid tier", "preselected": false, "key_source": "GEMINI_API_KEY"},
			map[string]any{"name": "anthropic", "timeout_seconds": 300.0, "company": "Company of anthropic", "kind": "api", "state": "no_key", "preselected": false},
		},
		"unknown_preselected": []any{"nobody"},
	}
	if got := result(t, r); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}

	// YAML has the same names.
	r = e.run(t, "", reviewers, "reviewers", "--format", "yaml")
	if r.code != 0 || !strings.Contains(r.stdout, "key_source: config.json") {
		t.Errorf("yaml: %+v", r)
	}
	e.writeConfig(t, `{}`)
	if r = e.run(t, "", nil, "reviewers"); !reflect.DeepEqual(result(t, r), map[string]any{"reviewers": []any{}}) {
		t.Errorf("no reviewers: %+v", r)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (e *reviewEnv) storedKey(provider string) string {
	return session.LoadConfig(e.config).PlanReview.Keys[provider]
}

func TestPlanReviewKeySet(t *testing.T) {
	stdin := func(string) func() ([]byte, error) { return nil }
	for name, tc := range map[string]struct {
		secret func(string) func() ([]byte, error)
		in     string
	}{
		"stdin":              {stdin, "  " + fakeAPIKey + " \r\nsecond line\n"},
		"stdin, no line end": {stdin, fakeAPIKey},
		"terminal": {func(key string) func() ([]byte, error) {
			return func() ([]byte, error) { return []byte(key), nil }
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newReviewEnv(t)
			e.writeConfig(t, `{"port": 9000}`)
			e.secret = tc.secret(fakeAPIKey)
			r := e.run(t, tc.in, nil, "review-key", "set", "openai")
			if r.code != 0 || !reflect.DeepEqual(result(t, r), map[string]any{"provider": "openai", "stored": true}) {
				t.Fatalf("got %+v", r)
			}
			if prompted := strings.Contains(r.stderr, "OpenAI") || strings.Contains(r.stderr, "openai"); prompted != (e.secret != nil) {
				t.Errorf("prompted = %v: %q", prompted, r.stderr)
			}
			if e.storedKey("openai") != fakeAPIKey || session.LoadConfig(e.config).Port == 0 || !strings.Contains(readFile(t, e.config), "9000") {
				t.Error("the key is not stored as given, or another setting was lost")
			}
		})
	}
}

func TestPlanReviewKeySetNamesTheVariableThatWins(t *testing.T) {
	e := newReviewEnv(t)
	t.Setenv("OPENAI_API_KEY", "FAKE-0330-from-the-variable")
	r := e.run(t, fakeAPIKey+"\n", nil, "review-key", "set", "openai")
	got := result(t, r)
	if r.code != 0 || got["stored"] != true || got["overridden_by"] != "OPENAI_API_KEY" || !strings.Contains(got["note"].(string), "OPENAI_API_KEY") {
		t.Errorf("got %+v", r)
	}
	r = e.run(t, "", nil, "review-key", "remove", "openai")
	got = result(t, r)
	if r.code != 0 || got["stored"] != false || got["removed"] != true || got["overridden_by"] != "OPENAI_API_KEY" {
		t.Errorf("remove: %+v", r)
	}
	if strings.Contains(r.stdout+r.stderr, "from-the-variable") {
		t.Error("the variable's key was printed")
	}
}

func TestPlanReviewKeyRefusals(t *testing.T) {
	e := newReviewEnv(t)
	for name, tc := range map[string]struct {
		in   string
		args []string
		want string
	}{
		"key as argument":        {"", []string{"set", "openai", fakeAPIKey}, "never taken from an argument"},
		"key as remove argument": {"", []string{"remove", "openai", fakeAPIKey}, "one provider"},
		"key as provider":        {"x\n", []string{"set", fakeAPIKey}, "openai, anthropic, gemini"},
		"key as command":         {"", []string{fakeAPIKey}, "set or remove"},
		"no provider":            {"", []string{"set"}, "openai, anthropic, gemini"},
		"empty":                  {"\n", []string{"set", "openai"}, "empty"},
		"unknown to remove":      {"", []string{"remove", "other"}, "openai, anthropic, gemini"},
	} {
		t.Run(name, func(t *testing.T) {
			r := e.run(t, tc.in, nil, append([]string{"review-key"}, tc.args...)...)
			if r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, tc.want) {
				t.Errorf("got %+v", r)
			}
			if _, err := os.Stat(e.config); !errors.Is(err, os.ErrNotExist) {
				t.Error("the config file was written")
			}
		})
	}
	e.secret = func() ([]byte, error) { return nil, errors.New("interrupted") }
	if r := e.run(t, "", nil, "review-key", "set", "openai"); r.code == 0 || !strings.Contains(r.stderr, "interrupted") {
		t.Errorf("a failed read: %+v", r)
	}
}

func TestPlanReviewKeyRemove(t *testing.T) {
	e := newReviewEnv(t)
	e.writeConfig(t, `{"planReview": {"keys": {"openai": "`+fakeAPIKey+`", "gemini": "FAKE-other"}}}`)
	for _, removed := range []bool{true, false} {
		r := e.run(t, "", nil, "review-key", "remove", "openai")
		if r.code != 0 || !reflect.DeepEqual(result(t, r), map[string]any{"provider": "openai", "stored": false, "removed": removed}) {
			t.Errorf("got %+v", r)
		}
	}
	if e.storedKey("openai") != "" || e.storedKey("gemini") != "FAKE-other" {
		t.Error("the wrong key is gone")
	}
}

// A pipe or a file on stdin is no terminal.
func TestStdinSecretNeedsATerminal(t *testing.T) {
	app := New()
	app.Stdin = strings.NewReader("x")
	if app.terminalSecret() != nil {
		t.Error("a reader passed for a terminal")
	}
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	app.Stdin = f
	if app.terminalSecret() != nil {
		t.Error("the null device passed for a terminal")
	}
}

func TestPlanReviewHelp(t *testing.T) {
	r := execStdin(t, "", "plan", "review", "--help")
	for _, want := range []string{"`mind-palace review`", "status is still open", "masked", "leaves this machine"} {
		if !strings.Contains(strings.Join(strings.Fields(r.stdout), " "), want) {
			t.Errorf("the help lacks %q:\n%s", want, r.stdout)
		}
	}
}

// Only the flag lets a CLI reviewer into the repository, and only for one run.
func TestPlanReviewRepository(t *testing.T) {
	e := newReviewEnv(t)
	e.writeConfig(t, `{"repository": true, "planReview": {"repository": true}}`)
	t.Setenv("CLUED_PLAN_REVIEW_REPOSITORY", "true")
	root, err := filepath.EvalSymlinks(e.repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []bool{true, false} {
		codex := &fakeReviewer{name: planreview.NameCodex}
		args := []string{"review", e.plan, "--reviewer", "codex"}
		if flag {
			args = append(args, "--repository")
		}
		r := e.send(t, []*fakeReviewer{codex}, args...)
		if r.code != 0 || result(t, r)["repository"] != flag {
			t.Fatalf("%v: %+v", args, r)
		}
		if got, _ := filepath.EvalSymlinks(codex.reqs[0].Dir); (got == root) != flag {
			t.Errorf("%v: dir = %q", args, codex.reqs[0].Dir)
		}
		dry := e.run(t, "", []*fakeReviewer{codex}, append(args, "--dry-run")...)
		if dry.code != 0 || result(t, dry)["repository"] != flag || result(t, dry)["prompt"] != codex.reqs[0].Prompt {
			t.Errorf("%v: the dry run differs from the run: %+v", args, dry)
		}
	}
}

// Only the flag starts a Codex that is not confined, and only for one run.
func TestPlanReviewUnconfined(t *testing.T) {
	e := newReviewEnv(t)
	e.writeConfig(t, `{"unconfined": true, "planReview": {"unconfined": true}}`)
	t.Setenv("CLUED_PLAN_REVIEW_UNCONFINED", "true")
	open := planreview.Availability{State: planreview.StateNotConfined, Reason: "not kept in", Fix: "update it"}
	codex := &fakeReviewer{name: planreview.NameCodex, check: open}
	r := e.send(t, []*fakeReviewer{codex}, "review", e.plan, "--reviewer", "codex")
	if r.code != 1 || result(t, r)["unconfined"] != false || reviewsOf(t, r)[0]["reason"] != "not kept in; update it" {
		t.Errorf("without the flag: %+v", r)
	}
	noCalls(t, codex)
	r = e.send(t, []*fakeReviewer{codex}, "review", e.plan, "--reviewer", "codex", "--unconfined")
	if r.code != 0 || result(t, r)["unconfined"] != true || len(codex.reqs) != 1 || !codex.reqs[0].Unconfined {
		t.Errorf("with the flag: %+v, %+v", r, codex.reqs)
	}

	r = e.run(t, "", []*fakeReviewer{codex}, "reviewers")
	entry := result(t, r)["reviewers"].([]any)[0].(map[string]any)
	if r.code != 0 || entry["state"] != "not_confined" || entry["reason"] != "not kept in" || entry["fix"] != "update it" {
		t.Errorf("reviewers: %+v", r)
	}
	r = e.run(t, "", []*fakeReviewer{codex}, "review", e.plan)
	if r.code != 2 || !strings.Contains(r.stderr, "codex: not kept in (update it)") {
		t.Errorf("no reviewer named: %+v", r)
	}
}
