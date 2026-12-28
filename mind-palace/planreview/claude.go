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

// claudeLoginVariables sign Claude Code in without a stored login, and win
// over one. This list and claudeClouds are from its documentation
// (testdata/README.md has the pages).
var claudeLoginVariables = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"}

type claudeCloud struct {
	name                  string
	switches, credentials []string
}

// claudeClouds are the clouds that Claude Code can use in place of a login:
// the variables that switch one on, and those that sign in there. Settings
// whose names do not look like a secret, such as AWS_PROFILE, need no mention.
var claudeClouds = []claudeCloud{
	{
		"Amazon Bedrock",
		[]string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_MANTLE"},
		[]string{
			"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_BEARER_TOKEN_BEDROCK",
			"AWS_SHARED_CREDENTIALS_FILE", "CLAUDE_CODE_SKIP_BEDROCK_AUTH", "CLAUDE_CODE_SKIP_MANTLE_AUTH",
		},
	},
	{
		"Google Cloud", // its Agent Platform, once Vertex AI
		[]string{"CLAUDE_CODE_USE_VERTEX"},
		[]string{"GOOGLE_APPLICATION_CREDENTIALS", "CLAUDE_CODE_SKIP_VERTEX_AUTH"},
	},
}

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
// there is a stored login. It runs without the login variables and without the
// switches of the clouds, with any of which it always says yes. Its output
// holds the e-mail address and goes nowhere.
func claudeSignedIn(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, cliCheckTimeout)
	defer cancel()
	res, err := runCLI(ctx, NameClaude, "", claudeEnv(nil), "", "auth", "status")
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

// claudeEnv is the environment of Claude Code: childEnv, and the switch of a
// cloud only when it is in kept.
func claudeEnv(kept []string) []string {
	return slices.DeleteFunc(childEnv(os.Environ(), kept...), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		name = strings.ToUpper(name)
		return !slices.Contains(kept, name) && slices.ContainsFunc(claudeClouds, func(cloud claudeCloud) bool {
			return slices.Contains(cloud.switches, name)
		})
	})
}

// switchedOn reports whether Claude Code takes the value of a switch as on.
func switchedOn(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// claudeLogin says whether there is a stored login, and without one names the
// variables that sign Claude Code in: its own, and those of a cloud that is
// switched on, the switch among them. That may be the switch alone, since the
// credentials can be in the cloud's own files. With a login they stay behind,
// so that no variable has another account pay than the user means.
func claudeLogin(ctx context.Context) (stored bool, kept []string, err error) {
	stored, err = claudeSignedIn(ctx)
	if err != nil || stored {
		return stored, nil, err
	}
	names := slices.Clone(claudeLoginVariables)
	for _, cloud := range claudeClouds {
		on := slices.DeleteFunc(slices.Clone(cloud.switches), func(name string) bool { return !switchedOn(name) })
		if len(on) > 0 {
			names = slices.Concat(names, on, cloud.credentials)
		}
	}
	return false, variablesSet(names...), nil
}

func (claudeReviewer) Check(ctx context.Context) Availability {
	if _, err := findCLI(NameClaude); err != nil {
		return Availability{State: StateNotInstalled, Reason: err.Error()}
	}
	stored, kept, err := claudeLogin(ctx)
	switch {
	case err != nil:
		// Not ready even with a key: a login may exist, and then the key is
		// not what the user means to pay with.
		return Availability{State: StateNoLogin, Reason: "`claude auth status` gave no answer", Fix: claudeLoginFix}
	case !stored && len(kept) == 0:
		return Availability{State: StateNoLogin, Reason: "Claude Code is not signed in", Fix: claudeLoginFix}
	}
	notice := claudeNotice + loginNotice("Claude Code", kept)
	for _, cloud := range claudeClouds {
		if slices.ContainsFunc(cloud.switches, func(name string) bool { return slices.Contains(kept, name) }) {
			notice += " The text then goes to " + cloud.name + "."
		}
	}
	return Availability{State: StateReady, Notice: notice}
}

func (r claudeReviewer) Review(ctx context.Context, req Request) (Answer, error) {
	model := r.settings.model(NameClaude, req.Model, claudeDefaultModel)
	failed := Answer{Model: model}
	_, kept, err := claudeLogin(ctx)
	if err != nil {
		return failed, err
	}
	res, err := runCLI(ctx, NameClaude, req.Dir, claudeEnv(kept), req.Prompt,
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
	res = res.hide(kept)
	var out claudeOutput
	if json.Unmarshal(res.stdout, &out) != nil {
		if res.code == 0 {
			return failed, errors.New("claude printed no JSON")
		}
		return failed, res.failure(NameClaude, cliMessage(string(res.stderr), req.Dir))
	}
	failed.Model, failed.Usage = claudeModel(model, out.ModelUsage), out.Usage.usage()
	if res.code != 0 || out.IsError || out.StopReason == "refusal" {
		return failed, out.err(res, model, req.Dir, kept)
	}
	raw := []byte(out.StructuredOutput)
	if len(raw) == 0 {
		raw = hideValues([]byte(out.Result), kept) // JSON in JSON: escaped twice before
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

// err is the error for a run that failed. kept are the login variables that
// Claude Code was given.
func (o claudeOutput) err(res cliResult, model, dir string, kept []string) error {
	message := cliMessage(o.Result, dir)
	switch {
	case o.APIError == "no_credential", o.APIErrorStatus == 401:
		if len(kept) > 0 {
			return fmt.Errorf("%w: correct %s, or run `%s`", ErrUnauthorized, strings.Join(kept, ", "), claudeLoginFix)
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
