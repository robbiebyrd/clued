package planreview

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// claudeDefaultModel is the model for a plan review as of 2026-12-27, the
// same as the Anthropic API's. Without --model the account's default runs.
const claudeDefaultModel = "claude-opus-5-6"

// anthropicAPIKey is the variable that wins over Claude Code's login.
const anthropicAPIKey = "ANTHROPIC_API_KEY"

// claudeLoginFix is the command that signs Claude Code in.
const claudeLoginFix = "claude auth login"

// claudeNotice is what the user is told before Claude Code reviews: its file
// tools reach the whole folder it starts in (testdata/README.md).
const claudeNotice = "Claude Code gets the masked text and starts in an empty folder. " +
	"With --repository it starts in the repository and can read every file in it, the plan file as it is " +
	"and files that git ignores, such as a .env, among them; that is not masked and can go to Anthropic."

// claudeReviewer asks the installed Claude Code, with the user's login. What
// the CLI does is recorded in testdata/README.md.
type claudeReviewer struct{ settings Settings }

func (claudeReviewer) Name() string    { return NameClaude }
func (claudeReviewer) Company() string { return CompanyAnthropic }

// claudeSignedIn asks `claude auth status`, which contacts nobody, whether
// there is a login. It runs without ANTHROPIC_API_KEY, with which it always
// says yes. Its output holds the e-mail address and goes nowhere.
func claudeSignedIn(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, cliCheckTimeout)
	defer cancel()
	res, err := runCLI(ctx, NameClaude, "", childEnv(os.Environ()), "", "auth", "status")
	if err != nil {
		return false, err
	}
	var status struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	if json.Unmarshal(res.stdout, &status) != nil || status.LoggedIn == nil {
		return false, errors.New("`claude auth status` gave no answer that can be read")
	}
	return *status.LoggedIn, nil
}

func (claudeReviewer) Check(ctx context.Context) Availability {
	if _, err := findCLI(NameClaude); err != nil {
		return Availability{State: StateNotInstalled, Reason: err.Error()}
	}
	signedIn, err := claudeSignedIn(ctx)
	switch {
	case err != nil:
		// Not ready even with a key: a login may exist, and then the key is
		// not what the user means to pay with.
		return Availability{State: StateNoLogin, Reason: "`claude auth status` gave no answer", Fix: claudeLoginFix}
	case !signedIn && os.Getenv(anthropicAPIKey) == "":
		return Availability{State: StateNoLogin, Reason: "Claude Code is not signed in", Fix: claudeLoginFix}
	}
	return Availability{State: StateReady, Notice: claudeNotice}
}

func (r claudeReviewer) Review(ctx context.Context, req Request) (Answer, error) {
	model := r.settings.model(NameClaude, req.Model, claudeDefaultModel)
	failed := Answer{Model: model}
	signedIn, err := claudeSignedIn(ctx)
	if err != nil {
		return failed, err
	}
	var keep []string
	if !signedIn {
		keep = []string{anthropicAPIKey}
	}
	res, err := runCLI(ctx, NameClaude, req.Dir, childEnv(os.Environ(), keep...), req.Prompt,
		"-p",
		// Confines the file tools to req.Dir. They stay when that is empty:
		// they find nothing there, and one command line was tried.
		"--restricted",
		"--tools", "Read,Grep,Glob",
		"--strict-mcp-config",
		"--no-session-persistence",
		"--output-format", "json",
		"--json-schema", string(req.Schema),
		"--model", model)
	if err != nil {
		return failed, err
	}
	var out claudeOutput
	if json.Unmarshal(res.stdout, &out) != nil {
		if res.code == 0 {
			return failed, errors.New("claude printed no JSON")
		}
		return failed, res.failure(NameClaude, cliMessage(string(res.stderr), req.Dir))
	}
	failed.Model, failed.Usage = claudeModel(model, out.ModelUsage), out.Usage.usage()
	if res.code != 0 || out.IsError || out.StopReason == "refusal" {
		return failed, out.err(res, model, req.Dir, !signedIn && os.Getenv(anthropicAPIKey) != "")
	}
	raw := []byte(out.StructuredOutput)
	if len(raw) == 0 {
		raw = []byte(out.Result)
	}
	answer, err := ParseAnswer(raw)
	answer.Model, answer.Usage = failed.Model, failed.Usage
	return answer, err
}

// claudeOutput is the object that --output-format json prints. Its subtype is
// "success" in failures too, so it is not read.
type claudeOutput struct {
	IsError          bool                        `json:"is_error"`
	StopReason       string                      `json:"stop_reason"`
	APIError         string                      `json:"api_error"`
	APIErrorStatus   int                         `json:"api_error_status"`
	APIErrorType     string                      `json:"api_error_type"`
	Result           string                      `json:"result"`
	StructuredOutput json.RawMessage             `json:"structured_output"`
	ModelUsage       map[string]claudeModelUsage `json:"modelUsage"`
	Usage            claudeUsage                 `json:"usage"`
}

type claudeModelUsage struct {
	Output int64 `json:"outputTokens"`
}

// claudeUsage has counters that do not overlap, as Usage wants them.
type claudeUsage struct {
	Input      int64 `json:"input_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
	Output     int64 `json:"output_tokens"`
}

func (u claudeUsage) usage() Usage {
	return Usage{InputTokens: u.Input, CacheReadInputTokens: u.CacheRead, CacheWriteInputTokens: u.CacheWrite, OutputTokens: u.Output}
}

// claudeModel is the model that answered: the one asked for when it was used,
// else (the user can ask for "opus") the used one that wrote most.
func claudeModel(asked string, used map[string]claudeModelUsage) string {
	if _, ok := used[asked]; ok || len(used) == 0 {
		return asked
	}
	names := make([]string, 0, len(used))
	for name := range used {
		names = append(names, name)
	}
	return slices.MaxFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(used[a].Output, used[b].Output), strings.Compare(b, a))
	})
}

// err is the error for a run that failed. withKey says that it used
// ANTHROPIC_API_KEY.
func (o claudeOutput) err(res cliResult, model, dir string, withKey bool) error {
	message := cliMessage(o.Result, dir)
	switch {
	case o.APIError == "no_credential", o.APIErrorStatus == 401:
		if withKey {
			return fmt.Errorf("%w: correct %s, or unset it and run `%s`", ErrUnauthorized, anthropicAPIKey, claudeLoginFix)
		}
		return fmt.Errorf("%w: run `%s`", ErrUnauthorized, claudeLoginFix)
	// No limit was reached in the try-out: 429 is what the API answers, in the
	// field where 401 and 404 were seen.
	case o.APIErrorStatus == 429:
		return fmt.Errorf("%w: %s", ErrRateLimited, message)
	case o.APIErrorStatus == 404 && o.APIErrorType == "not_found_error":
		return fmt.Errorf("claude can not use the model %q: it may not exist, or the account has no access to it", model)
	case o.APIError == "connection_failed":
		return errors.New("claude: the API could not be reached; inside another agent's sandbox the network may be blocked")
	// Neither was observed. "refusal" is the stop_reason of the Messages API;
	// 413 is its status for a request that is too large, and the text is in
	// the binary of Claude Code 2.1.358.
	case o.StopReason == "refusal":
		return ErrRefused
	case o.APIErrorStatus == 413, containsAny(o.Result, "prompt is too long"):
		return ErrTooLarge
	}
	return res.failure(NameClaude, message)
}
