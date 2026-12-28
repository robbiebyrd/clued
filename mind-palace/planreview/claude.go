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

// claudeLoginVariables sign Claude Code in at Anthropic without a stored
// login, and win over one. This list and claudeClouds are from its
// documentation, and each name is in the program of the pinned version
// (testdata/README.md has the pages and what was seen).
var claudeLoginVariables = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"}

type claudeCloud struct {
	name                  string
	providers             []string // what `claude auth status` calls it
	switches, credentials []string
	// addresses are the variables that say where the cloud is reached. They do
	// not look like a secret, so Claude Code gets them in any case.
	addresses []string
}

// claudeClouds are the clouds that Claude Code can send the text to in place
// of Anthropic: the variables that switch one on, and those that sign in
// there or name another address. Settings whose names do not look like a secret, such as AWS_PROFILE,
// need no mention.
var claudeClouds = []claudeCloud{
	{
		"Amazon Bedrock",
		[]string{"bedrock", "mantle"},
		[]string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_MANTLE"},
		[]string{
			"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_BEARER_TOKEN_BEDROCK",
			"AWS_SHARED_CREDENTIALS_FILE", "CLAUDE_CODE_SKIP_BEDROCK_AUTH", "CLAUDE_CODE_SKIP_MANTLE_AUTH",
		},
		// Both services can be on at once.
		[]string{"ANTHROPIC_BEDROCK_BASE_URL", "ANTHROPIC_BEDROCK_MANTLE_BASE_URL", "AWS_ENDPOINT_URL_BEDROCK_RUNTIME", "AWS_ENDPOINT_URL"},
	},
	{
		"Google Cloud", // its Agent Platform, once Vertex AI
		[]string{"vertex"},
		[]string{"CLAUDE_CODE_USE_VERTEX"},
		[]string{"GOOGLE_APPLICATION_CREDENTIALS", "CLAUDE_CODE_SKIP_VERTEX_AUTH"},
		[]string{"ANTHROPIC_VERTEX_BASE_URL"},
	},
	{
		"Microsoft Foundry",
		[]string{"foundry"},
		[]string{"CLAUDE_CODE_USE_FOUNDRY"},
		[]string{"ANTHROPIC_FOUNDRY_API_KEY", "ANTHROPIC_FOUNDRY_AUTH_TOKEN", "CLAUDE_CODE_SKIP_FOUNDRY_AUTH"},
		[]string{"ANTHROPIC_FOUNDRY_BASE_URL", foundryResource},
	},
}

// claudeSwitchPrefix starts the name of every variable that switches Claude
// Code to another provider. A switch that claudeClouds does not have, of a
// later version too, is removed: the text would go where no notice says.
const claudeSwitchPrefix = "CLAUDE_CODE_USE_"

// claudeFederation are the variables of workload identity federation, which
// is not supported. They are removed: with them `claude auth status` reports
// a login that is not stored.
var claudeFederation = []string{"ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_ORGANIZATION_ID"}

// claudeOwnProvider is what `claude auth status` calls Anthropic's own API.
const claudeOwnProvider = "firstParty"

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

func (r claudeReviewer) Model() string {
	return r.settings.model(NameClaude, "", claudeDefaultModel)
}

// claudeStatus asks `claude --restricted auth status`, which contacts
// nobody, whether Claude Code is signed in and who its provider is, with the
// environment that claudeEnv makes of kept. It resolves settings as a review
// does: --restricted leaves the user's and the folder's settings unread, so a
// login or a cloud that only they name counts in neither, and it runs in an
// empty folder of its own, never in the user's. Its output holds the e-mail
// address and goes nowhere.
func claudeStatus(ctx context.Context, kept []string) (signedIn bool, provider string, err error) {
	ctx, cancel := context.WithTimeout(ctx, cliCheckTimeout)
	defer cancel()
	empty, err := os.MkdirTemp("", "clued-review-") // mode 0700
	if err != nil {
		return false, "", errors.New("no temporary folder could be made")
	}
	defer os.RemoveAll(empty)
	res, err := runCLI(ctx, NameClaude, empty, claudeEnv(kept), "", "--restricted", "auth", "status")
	if err != nil {
		return false, "", err
	}
	var status struct {
		LoggedIn *bool  `json:"loggedIn"`
		Provider string `json:"apiProvider"`
	}
	if json.Unmarshal(res.stdout, &status) != nil || status.LoggedIn == nil {
		return false, "", errors.New("`claude auth status` gave no answer that can be read")
	}
	return *status.LoggedIn, status.Provider, nil
}

// claudeEnv is the environment of Claude Code: childEnv, without the
// variables of federation and without every switch that is not in kept.
func claudeEnv(kept []string) []string {
	return slices.DeleteFunc(childEnv(os.Environ(), kept...), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		name = strings.ToUpper(name)
		return slices.Contains(claudeFederation, name) || strings.HasPrefix(name, claudeSwitchPrefix) && !slices.Contains(kept, name)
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

// claudeSignIn is how Claude Code signs in for a review, and who gets the
// text.
type claudeSignIn struct {
	stored bool     // there is a login that needs no variable
	login  []string // the variables that sign in at Anthropic and are kept
	cloud  []string // the switches and credentials of a cloud that are kept
	clouds []string // who gets the text in place of Anthropic; none for Anthropic itself
}

func (s claudeSignIn) kept() []string { return slices.Concat(s.login, s.cloud) }

// provider is who gets the text in place of Anthropic, "" for Anthropic.
func (s claudeSignIn) provider() string { return strings.Join(s.clouds, " or ") }

func (s claudeSignIn) ready() bool { return s.stored || len(s.login)+len(s.cloud) > 0 }

// claudeLogin finds out how Claude Code signs in. Its own login variables
// are kept only without a stored login, so that no variable has another
// account pay than the user means. A cloud is another matter: it decides who
// gets the text, and in Claude Code itself it wins over a login. So a cloud
// that a variable switches on stays on in both cases, with the credentials of
// the environment that belong to it, which may be none: they can be in the
// cloud's own files. Who then gets the text is not taken from the names of the
// variables: Claude Code is asked, with the environment of the review.
func claudeLogin(ctx context.Context) (claudeSignIn, error) {
	// Without the login variables and the switches: with any of them the
	// answer is always yes.
	stored, provider, err := claudeStatus(ctx, nil)
	if err != nil {
		return claudeSignIn{}, err
	}
	s := claudeSignIn{stored: stored}
	if !stored {
		s.login = variablesSet(claudeLoginVariables...)
	}
	var names []string // the clouds whose switch is on
	for _, cloud := range claudeClouds {
		on := slices.DeleteFunc(slices.Clone(cloud.switches), func(name string) bool { return !switchedOn(name) })
		if len(on) > 0 {
			names = append(names, cloud.name)
			s.cloud = append(s.cloud, variablesSet(slices.Concat(on, cloud.credentials)...)...)
		}
	}
	if len(names) == 0 {
		// A provider that is on without any variable, as a managed settings
		// file could do, which --restricted may still read: the review
		// has it too.
		if provider != "" && provider != claudeOwnProvider {
			s.clouds = []string{claudeProviderName(provider)}
			for _, cloud := range claudeClouds {
				if slices.Contains(cloud.providers, provider) {
					s.cloud = variablesSet(cloud.credentials...)
				}
			}
		}
		return s, nil
	}
	signedIn, provider, err := claudeStatus(ctx, s.kept())
	switch {
	case err != nil:
		return claudeSignIn{}, err
	case !signedIn || provider == claudeOwnProvider: // the switch does nothing in this Claude Code
		s.cloud = nil
	case provider == "": // a Claude Code that does not say
		s.clouds = names
	default:
		s.clouds = []string{claudeProviderName(provider)}
	}
	return s, nil
}

// claudeProviderName is the name of a provider as `claude auth status` has
// it. One that claudeClouds does not have is named as it stands.
func claudeProviderName(provider string) string {
	for _, cloud := range claudeClouds {
		if slices.Contains(cloud.providers, provider) {
			return cloud.name
		}
	}
	return fmt.Sprintf("the provider %q", provider)
}

// notice is what the user is told about the login and about who gets the
// text: names of variables, never a value.
func (s claudeSignIn) notice() string {
	notice := loginNotice("Claude Code", s.login)
	if len(s.clouds) == 0 {
		return notice
	}
	notice += " Claude Code is set up to send the text to " + s.provider() + ", not to Anthropic itself."
	if len(s.cloud) > 0 {
		notice += " For that it is given these variables of your environment, with or without a stored login: " + strings.Join(s.cloud, ", ") + "."
	}
	return notice
}

func (claudeReviewer) Check(ctx context.Context) Availability {
	if _, err := findCLI(NameClaude); err != nil {
		return Availability{State: StateNotInstalled, Reason: err.Error()}
	}
	s, err := claudeLogin(ctx)
	switch {
	case err != nil:
		// Not ready even with a key: a login may exist, and then the key is
		// not what the user means to pay with.
		return Availability{State: StateNoLogin, Reason: "`claude auth status` gave no answer", Fix: claudeLoginFix}
	case !s.ready():
		return Availability{State: StateNoLogin, Reason: "Claude Code is not signed in", Fix: claudeLoginFix}
	}
	return Availability{State: StateReady, Notice: claudeNotice + s.notice()}
}

// errOtherProvider is why a review by Claude Code is not started.
var errOtherProvider = errors.New("who gets the text from Claude Code changed since the dry run, so it was not started; do the dry run again")

// destination asks Claude Code as Check does.
func (claudeReviewer) destination(ctx context.Context) destination {
	s, _ := claudeLogin(ctx) // without an answer, as for Anthropic itself
	var names []string
	for _, cloud := range claudeClouds {
		if slices.Contains(s.clouds, cloud.name) {
			names = append(names, cloud.addresses...)
		}
	}
	if len(names) == 0 {
		names = []string{"ANTHROPIC_BASE_URL"}
	}
	to := addressedBy(names...)
	to.provider = s.provider()
	return to
}

func (r claudeReviewer) Review(ctx context.Context, req Request) (Answer, error) {
	model := r.settings.model(NameClaude, req.Model, claudeDefaultModel)
	failed := Answer{Model: model}
	s, err := claudeLogin(ctx)
	if err != nil {
		return failed, err
	}
	if s.provider() != req.Provider {
		return failed, errOtherProvider
	}
	kept := s.kept()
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
		return failed, out.err(res, model, req.Dir, s)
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

// err is the error for a run that failed. s is how Claude Code was signed in.
func (o claudeOutput) err(res cliResult, model, dir string, s claudeSignIn) error {
	message := cliMessage(o.Result, dir)
	switch {
	case o.APIError == "no_credential", o.APIErrorStatus == 401:
		kept := strings.Join(s.kept(), ", ")
		switch {
		case len(s.clouds) > 0 && kept != "": // a login at Anthropic would not be used
			return fmt.Errorf("%w by %s: correct %s", ErrUnauthorized, strings.Join(s.clouds, " or "), kept)
		case len(s.clouds) > 0:
			return fmt.Errorf("%w by %s, which Claude Code is set up for without a variable of your environment", ErrUnauthorized, strings.Join(s.clouds, " or "))
		case kept != "":
			return fmt.Errorf("%w: correct %s, or run `%s`", ErrUnauthorized, kept, claudeLoginFix)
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
