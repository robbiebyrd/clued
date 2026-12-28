package planreview

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// takeFlag returns args with the value of flag replaced, and the value.
func takeFlag(t *testing.T, args []string, flag string) ([]string, string) {
	t.Helper()
	i := slices.Index(args, flag)
	if i < 0 || i+1 == len(args) {
		t.Fatalf("no %s in %q", flag, args)
	}
	args = slices.Clone(args)
	value := args[i+1]
	args[i+1] = "<file>"
	return args, value
}

func TestAntigravityGoodAnswer(t *testing.T) {
	dir := fakeCLI(t, NameAntigravity, fakeConfig{SignedIn: true, Review: goodAnswer(t, NameAntigravity)})
	r := antigravityReviewer{Settings{Models: map[string]string{NameAntigravity: "configured"}}}
	req := request(t)
	answer, err := r.Review(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if answer.Model != "configured" || answer.Verdict != VerdictRethink || len(answer.Findings) != 2 {
		t.Errorf("%+v", answer)
	}
	if want := (Usage{InputTokens: 22069, OutputTokens: 5811}); answer.Usage != want {
		t.Errorf("usage = %+v, want %+v", answer.Usage, want)
	}

	all := calls(t, dir)
	if len(all) != 3 {
		t.Fatalf("%d calls: %+v", len(all), all)
	}
	models, review, clean := all[0], all[1], all[2]
	if args, _ := takeFlag(t, models.Args, "--log-file"); !slices.Equal(args, []string{"--log-file", "<file>", "models"}) {
		t.Errorf("login check: %q", args)
	}
	if v, _ := models.env("HTTPS_PROXY"); v == noNetwork {
		t.Error("the login check before a review has no network")
	}
	args, log := takeFlag(t, review.Args, "--log-file")
	want := []string{
		"--no-server", "--disable-slash-commands", "--settings", antigravitySettings,
		"--output-format", "json", "--json-schema", string(Schema()), "--log-file", "<file>", "--model", "configured",
	}
	if !slices.Equal(args, want) {
		t.Errorf("arguments\n got %q\nwant %q", args, want)
	}
	if args, _ := takeFlag(t, clean.Args, "--log-file"); !slices.Equal(args, []string{
		"--log-file", "<file>", "conversations", "clean", "--yes", "00000000-0000-0000-0000-000000000001",
	}) {
		t.Errorf("removal: %q", args)
	}

	// It never runs in the repository, whose hooks and MCP servers agy would
	// start, and nothing of the review stays in the temporary folder.
	if review.Dir == req.Dir || filepath.Base(review.Dir) != "empty" || filepath.Dir(log) == review.Dir {
		t.Errorf("folder = %q, log = %q", review.Dir, log)
	}
	if _, err := os.Stat(filepath.Dir(log)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder was not removed: %v", err)
	}
}

// The two controls that keep agy from the user's files (testdata/README.md).
func TestAntigravityIsDeniedEverything(t *testing.T) {
	var settings struct {
		NonWorkspace *bool  `json:"allowNonWorkspaceAccess"`
		Tool         string `json:"toolPermission"`
		Permissions  struct{ Allow, Ask, Deny []string }
	}
	if err := json.Unmarshal([]byte(antigravitySettings), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.Tool != "strict" || settings.NonWorkspace == nil || *settings.NonWorkspace {
		t.Errorf("%+v", settings)
	}
	if p := settings.Permissions; len(p.Allow)+len(p.Ask) != 0 ||
		!slices.Equal(p.Deny, []string{"read_file(*)", "write_file(*)", "command(*)", "read_url(*)", "execute_url(*)", "mcp(*)"}) {
		t.Errorf("%+v", p)
	}
}

func TestAntigravityCheck(t *testing.T) {
	dir := fakeCLI(t, NameAntigravity, fakeConfig{SignedIn: true})
	for _, name := range []string{"https_proxy", "HTTPS_PROXY", "NO_PROXY", "no_proxy"} {
		t.Setenv(name, "proxy.example.com")
	}
	a := antigravityReviewer{}.Check(t.Context())
	if !a.Ready() {
		t.Errorf("signed in: %+v", a)
	}
	for _, word := range []string{"empty temporary folder", "only the text", "Google", "search the web", "transcript"} {
		if !strings.Contains(a.Notice, word) {
			t.Errorf("the notice does not say %q: %s", word, a.Notice)
		}
	}
	// It contacts nobody: every connection goes to a proxy that is not there.
	call := lastCall(t, dir)
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		if v, _ := call.env(name); v != noNetwork {
			t.Errorf("%s = %q", name, v)
		}
	}
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		if v, ok := call.env(name); ok {
			t.Errorf("%s = %q", name, v)
		}
	}

	fakeCLI(t, NameAntigravity, fakeConfig{})
	if a := (antigravityReviewer{}).Check(t.Context()); a.State != StateNoLogin || a.Fix != "agy login" || a.Reason == "" {
		t.Errorf("not signed in: %+v", a)
	}
	// An agy that does not know the command, or says something new.
	fakeCLI(t, NameAntigravity, fakeConfig{Status: "someone@example.com is confused", StatusCode: 2})
	if a := (antigravityReviewer{}).Check(t.Context()); a.State != StateNoLogin || strings.Contains(a.Reason, "@") {
		t.Errorf("unreadable: %+v", a)
	}
}

// The token of a login lasts an hour. Without the network agy can not renew
// it and says "Please sign in", as it does without a login: only then is it
// asked once more, with the network.
func TestAntigravityCheckOfALoginThatHasRunOut(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg   fakeConfig
		ready bool
	}{
		"run out":       {fakeConfig{SignedIn: true, Expired: true}, true},
		"not signed in": {fakeConfig{}, false},
	} {
		dir := fakeCLI(t, NameAntigravity, tc.cfg)
		a := antigravityReviewer{}.Check(t.Context())
		if a.Ready() != tc.ready || !tc.ready && (a.State != StateNoLogin || a.Fix != "agy login") {
			t.Errorf("%s: %+v", name, a)
		}
		asked := calls(t, dir)
		if len(asked) != 2 {
			t.Fatalf("%s: %d calls", name, len(asked))
		}
		for i, c := range asked {
			if v, _ := c.env("HTTPS_PROXY"); (v == noNetwork) != (i == 0) || !slices.Contains(c.Args, "models") {
				t.Errorf("%s: call %d, %q, with the proxy %q", name, i, c.Args, v)
			}
		}
	}
	// A login that is found without the network: nobody else is asked.
	dir := fakeCLI(t, NameAntigravity, fakeConfig{SignedIn: true})
	if a := (antigravityReviewer{}).Check(t.Context()); !a.Ready() || len(calls(t, dir)) != 1 {
		t.Errorf("%+v, %d calls", a, len(calls(t, dir)))
	}
}

// With a login the real agy waits for the network that it does not get.
func TestAntigravityCheckDoesNotWaitForTheNetwork(t *testing.T) {
	fakeCLI(t, NameAntigravity, fakeConfig{StatusHang: true})
	start := time.Now()
	if a := (antigravityReviewer{}).Check(t.Context()); !a.Ready() {
		t.Errorf("%+v", a)
	}
	if took := time.Since(start); took > antigravityCheckWait+cliWaitDelay+3*time.Second {
		t.Errorf("it took %s", took)
	}
}

func TestAntigravityErrors(t *testing.T) {
	failed := func(message string) fakeAnswer {
		return fakeAnswer{Code: 1, Stdout: `{"conversation_id":"","status":"ERROR","response":"","error":"` + message + `"}`}
	}
	for name, tc := range map[string]struct {
		answer fakeAnswer
		is     error
		want   []string
	}{
		"no login":       {fakeAnswer{Code: 1, Stdout: fixture(t, "antigravity/no-login.json"), Stderr: fixture(t, "antigravity/no-login.stderr.txt")}, ErrUnauthorized, []string{"agy login"}},
		"unknown model":  {fakeAnswer{Code: 1, Stdout: fixture(t, "antigravity/unknown-model.json"), Stderr: fixture(t, "antigravity/unknown-model.stderr.txt")}, nil, []string{`"asked-for"`, "agy models"}},
		"no network":     {fakeAnswer{Code: 3, Stdout: fixture(t, "antigravity/no-network.json")}, nil, []string{"exit 3", "model not specified"}},
		"denied":         {fakeAnswer{Stdout: fixture(t, "antigravity/denied-strict.json"), Stderr: fixture(t, "antigravity/denied-strict.stderr.txt")}, nil, []string{"denied", "read_file"}},
		"unknown flag":   {fakeAnswer{Code: 2, Stderr: "flags provided but not defined: -settings\nUsage of agy:\n"}, nil, []string{"exit 2"}},
		"bad setting":    {fakeAnswer{Code: 1, Stderr: `Error: --settings: unknown setting "toolPermission"` + "\n"}, nil, []string{`unknown setting "toolPermission"`}},
		"quota":          {failed("RESOURCE_EXHAUSTED: resets at 10:00"), ErrRateLimited, []string{"10:00"}},
		"too large":      {failed("The input token count exceeds the maximum number of tokens allowed"), ErrTooLarge, nil},
		"refusal":        {failed("blocked: PROHIBITED_CONTENT"), ErrRefused, nil},
		"nothing said":   {fakeAnswer{Code: 3}, nil, []string{"exit 3"}},
		"no JSON":        {fakeAnswer{Stdout: "Hello"}, nil, []string{"no JSON"}},
		"invalid answer": {fakeAnswer{Stdout: `{"status":"SUCCESS","response":"Fine.","usage":{"input_tokens":5,"output_tokens":7,"cache_read_tokens":9}}`}, ErrInvalidAnswer, nil},
	} {
		t.Run(name, func(t *testing.T) {
			fakeCLI(t, NameAntigravity, fakeConfig{SignedIn: true, Review: tc.answer})
			req := request(t)
			req.Model = "asked-for"
			answer, err := antigravityReviewer{}.Review(t.Context(), req)
			checkCLIError(t, err, tc.is, tc.want)
			if answer.Model != "asked-for" {
				t.Errorf("model = %q", answer.Model)
			}
			if want := (Usage{InputTokens: 5, CacheReadInputTokens: 9, OutputTokens: 7}); name == "invalid answer" && answer.Usage != want {
				t.Errorf("usage = %+v", answer.Usage)
			}
		})
	}
}

// The plan is sent only once agy has said that it is signed in.
func TestAntigravitySendsNothingWithoutALogin(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg  fakeConfig
		is   error
		want string
	}{
		"not signed in": {fakeConfig{}, ErrUnauthorized, "agy login"},
		"no network":    {fakeConfig{Status: "Error: timed out waiting for available models", StatusCode: 1}, nil, "could not be reached"},
		"unreadable":    {fakeConfig{Status: "Error: something new", StatusCode: 1}, nil, "something new"},
	} {
		dir := fakeCLI(t, NameAntigravity, tc.cfg)
		_, err := antigravityReviewer{}.Review(t.Context(), request(t))
		checkCLIError(t, err, tc.is, []string{tc.want})
		if all := calls(t, dir); len(all) != 1 || !slices.Contains(all[0].Args, "models") {
			t.Errorf("%s: %+v", name, all)
		}
	}
}

// A model can write its answer into `response` twice; structured_output has
// it once.
func TestAntigravityReadsTheStructuredOutput(t *testing.T) {
	fakeCLI(t, NameAntigravity, fakeConfig{SignedIn: true, Review: fakeAnswer{Stdout: fixture(t, "antigravity/good-twice-in-response.json")}})
	answer, err := antigravityReviewer{}.Review(t.Context(), request(t))
	if err != nil || len(answer.Findings) != 3 || answer.Model != antigravityDefaultModel {
		t.Errorf("%v: %+v", err, answer)
	}
}

// Only the conversation of the review is removed, and only by its id.
func TestAntigravityRemovesNoOtherConversation(t *testing.T) {
	for _, id := range []string{"", "--older-than=0s", "../x"} {
		dir := fakeCLI(t, NameAntigravity, fakeConfig{SignedIn: true, Review: fakeAnswer{Stdout: `{"conversation_id":"` + id + `","status":"SUCCESS"}`}})
		_, _ = antigravityReviewer{}.Review(t.Context(), request(t))
		for _, c := range calls(t, dir) {
			if slices.Contains(c.Args, "conversations") {
				t.Errorf("%q: %q", id, c.Args)
			}
		}
	}
}
