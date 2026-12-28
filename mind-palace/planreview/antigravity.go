package planreview

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// antigravityCLI is the program of the Antigravity CLI.
const antigravityCLI = "agy"

// antigravityDefaultModel was the default of agy 1.6.4 itself on 2026-12-28.
// It is always passed, because the output never names the model.
const antigravityDefaultModel = "gemini-helium-high"

// antigravityLoginFix is the command that signs agy in.
const antigravityLoginFix = "agy login"

// antigravityNotice is what the user is told before Antigravity reviews
// (testdata/README.md).
const antigravityNotice = "Antigravity runs in an empty temporary folder and is denied every file, command, URL and MCP server, " +
	"so it gets only the text that is sent, which goes to Google. " +
	"It can still search the web, with words from the plan. " +
	"The hooks, MCP servers and GEMINI.md of your own Antigravity settings can still be loaded. " +
	"agy keeps a transcript of the review, the text and the answer, in ~/.gemini/antigravity-cli on this machine."

// antigravitySettings are the settings of one review; agy does not save them.
// Two controls that do not need each other keep agy from the user's files:
//   - a deny rule for each kind of action, which wins over the user's own
//     allow rules. agy ignores a rule for an action that it does not know;
//   - toolPermission "strict", under which every such action asks first, also
//     when an allow rule matches, and without a terminal the answer is no.
//
// An agy that does not know --settings, a key in it or the value "strict"
// ends with an error before it sends anything.
const antigravitySettings = `{"allowNonWorkspaceAccess":false,"toolPermission":"strict","permissions":{"allow":[],"ask":[],` +
	`"deny":["read_file(*)","write_file(*)","command(*)","read_url(*)","execute_url(*)","mcp(*)"]}}`

const (
	// antigravityCheckWait is how long the offline login check waits. Without
	// a login agy says so in half a second; with one it waits 10 s for a
	// network that it does not get.
	antigravityCheckWait = 3 * time.Second
	// antigravityModelsTimeout is longer than the 10 s after which `agy models`
	// itself gives up without a network.
	antigravityModelsTimeout = 20 * time.Second
)

// noNetwork is a proxy that nobody serves: a program that uses it reaches
// no other machine.
const noNetwork = "http://127.0.0.1:9"

// antigravityReviewer asks the installed Antigravity CLI, with the user's
// login. What the CLI does is recorded in testdata/README.md.
type antigravityReviewer struct{ settings Settings }

func (antigravityReviewer) Name() string    { return NameAntigravity }
func (antigravityReviewer) Company() string { return CompanyGoogle }

func (r antigravityReviewer) Model() string {
	return r.settings.model(NameAntigravity, "", antigravityDefaultModel)
}

// noLogin reports whether `agy models` ended because there is no login. Its
// exit code is 1 for every failure.
func (r cliResult) noLogin() bool {
	return r.code != 0 && containsAny(string(r.stderr), "please sign in")
}

// offline is env with every connection sent to noNetwork.
func offline(env []string) []string {
	env = slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(proxies, strings.ToUpper(name))
	})
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		env = append(env, name+"="+noNetwork, strings.ToLower(name)+"="+noNetwork)
	}
	return env
}

// antigravityModels runs `agy models` with its log in a folder that is
// removed: the log holds the e-mail address of the account.
func antigravityModels(ctx context.Context, env []string) (cliResult, error) {
	tmp, err := os.MkdirTemp("", "clued-review-") // mode 0700
	if err != nil {
		return cliResult{}, errors.New("no temporary folder could be made")
	}
	defer os.RemoveAll(tmp)
	return runCLI(ctx, antigravityCLI, tmp, env, "", "--log-file", filepath.Join(tmp, "agy.log"), "models")
}

// Check asks `agy models` without a network first: agy has no command that
// tells of a login offline, and where the login is kept differs
// (testdata/README.md). Any sign that it went looking for the network means
// that there is a login, and then nobody was contacted. "Please sign in" is
// no proof of the opposite: the token of a login lasts an hour, and without a
// network agy can not renew it and says the same. Only after that answer
// does Check ask once more with the network, which reaches Google and sends
// nothing of a plan. Review asks again before it sends the plan.
func (antigravityReviewer) Check(ctx context.Context) Availability {
	if _, err := findCLI(antigravityCLI); err != nil {
		return Availability{State: StateNotInstalled, Reason: err.Error()}
	}
	env := childEnv(os.Environ())
	wait, cancel := context.WithTimeout(ctx, antigravityCheckWait)
	defer cancel()
	res, err := antigravityModels(wait, offline(env))
	switch {
	case err == nil && res.noLogin():
		switch err := antigravitySignedIn(ctx, env, ""); {
		case err == nil:
			return Availability{State: StateReady, Notice: antigravityNotice}
		case errors.Is(err, ErrUnauthorized):
			return Availability{State: StateNoLogin, Reason: "Antigravity is not signed in", Fix: antigravityLoginFix}
		}
		return Availability{State: StateNoLogin, Reason: "Antigravity is not signed in, or Google was not reached to renew its login, which lasts an hour"}
	case errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil,
		err == nil && (res.code == 0 || containsAny(string(res.stderr), "timed out waiting for available models")):
		return Availability{State: StateReady, Notice: antigravityNotice}
	}
	return Availability{State: StateNoLogin, Reason: "`agy models` did not say whether Antigravity is signed in", Fix: antigravityLoginFix}
}

// antigravitySignedIn lists the models, which needs the login and the
// network, and sends nothing of the plan. Without a login a review would
// print a sign-in URL and wait a minute for a code.
func antigravitySignedIn(ctx context.Context, env []string, dir string) error {
	wait, cancel := context.WithTimeout(ctx, antigravityModelsTimeout)
	defer cancel()
	res, err := antigravityModels(wait, env)
	switch {
	case err != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded):
		return errors.New("agy: the list of models did not come in time")
	case err != nil:
		return err
	case res.noLogin():
		return fmt.Errorf("%w: run `%s`", ErrUnauthorized, antigravityLoginFix)
	case containsAny(string(res.stderr), "timed out waiting for available models"):
		return errors.New("agy: Google could not be reached; inside another agent's sandbox the network may be blocked")
	case res.code != 0:
		return res.failure(antigravityCLI, cliMessage(lastProblem(res.stderr), dir))
	}
	return nil
}

func (r antigravityReviewer) Review(ctx context.Context, req Request) (Answer, error) {
	model := r.settings.model(NameAntigravity, req.Model, antigravityDefaultModel)
	failed := Answer{Model: model}
	env := childEnv(os.Environ())
	if err := antigravitySignedIn(ctx, env, req.Dir); err != nil {
		return failed, err
	}
	tmp, err := os.MkdirTemp("", "clued-review-") // mode 0700
	if err != nil {
		return failed, errors.New("no temporary folder could be made")
	}
	defer os.RemoveAll(tmp)
	// Never the repository: agy runs the hooks and starts the MCP servers of
	// the folder it is in, also of one that the user does not trust.
	empty, log := filepath.Join(tmp, "empty"), filepath.Join(tmp, "agy.log")
	if err := os.Mkdir(empty, 0o700); err != nil {
		return failed, errors.New("the temporary folder can not be written")
	}
	// There is no -p: it takes the prompt as an argument, which others on this
	// machine can read. Without it, and with no terminal, stdin is the prompt.
	res, err := runCLI(ctx, antigravityCLI, empty, env, req.Prompt,
		"--no-server",
		"--disable-slash-commands",
		"--settings", antigravitySettings,
		"--output-format", "json",
		"--json-schema", string(req.Schema),
		"--log-file", log,
		"--model", model)
	if err != nil {
		return failed, err
	}
	var out antigravityOutput
	if json.Unmarshal(res.stdout, &out) != nil {
		if res.code == 0 {
			return failed, errors.New("agy printed no JSON")
		}
		return failed, res.failure(antigravityCLI, cliMessage(lastProblem(res.stderr), req.Dir))
	}
	forgetConversation(ctx, env, tmp, log, out.ConversationID)
	failed.Usage = out.Usage.usage()
	if res.code != 0 || out.Status == "ERROR" {
		return failed, out.err(res, model, req.Dir)
	}
	// `response` can hold the answer twice, so it counts only when there is no
	// structured_output.
	raw := []byte(out.StructuredOutput)
	if len(raw) == 0 {
		if strings.TrimSpace(out.Response) == "" && len(out.Denied) > 0 {
			return failed, fmt.Errorf("agy asked for something it is denied (%s) and ended without an answer", cliMessage(out.Denied[0].Action, req.Dir))
		}
		raw = []byte(out.Response)
	}
	answer, err := ParseAnswer(raw)
	answer.Model, answer.Usage = failed.Model, failed.Usage
	return answer, err
}

// aConversation is the form of a conversation's id.
var aConversation = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// forgetConversation removes the conversation of a review from the saved
// ones, where agy lists it and can resume it. agy has no way not to save one,
// and leaves a transcript behind even so, as the notice says. A failure
// changes nothing about the answer.
func forgetConversation(ctx context.Context, env []string, dir, log, id string) {
	if !aConversation.MatchString(id) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, cliCheckTimeout)
	defer cancel()
	_, _ = runCLI(ctx, antigravityCLI, dir, env, "", "--log-file", log, "conversations", "clean", "--yes", id)
}

// antigravityOutput is the object that --output-format json prints. Its
// status is "SUCCESS" also when a denied action ended the run.
type antigravityOutput struct {
	ConversationID   string           `json:"conversation_id"`
	Status           string           `json:"status"`
	Response         string           `json:"response"`
	Error            string           `json:"error"`
	StructuredOutput json.RawMessage  `json:"structured_output"`
	Usage            antigravityUsage `json:"usage"`
	Denied           []struct {
		Action string `json:"action"`
	} `json:"denied_actions"`
}

// antigravityUsage has an input without the tokens read from the cache (a
// recording has more of these than input) and an output with the thinking.
type antigravityUsage struct {
	Input     int64 `json:"input_tokens"`
	CacheRead int64 `json:"cache_read_tokens"`
	Output    int64 `json:"output_tokens"`
}

func (u antigravityUsage) usage() Usage {
	return Usage{InputTokens: u.Input, CacheReadInputTokens: u.CacheRead, OutputTokens: u.Output}
}

// err is the error for a run that failed.
func (o antigravityOutput) err(res cliResult, model, dir string) error {
	problem := cmp.Or(o.Error, lastProblem(res.stderr))
	message := cliMessage(problem, dir)
	switch {
	case containsAny(problem, "authentication failed"):
		return fmt.Errorf("%w: run `%s`", ErrUnauthorized, antigravityLoginFix)
	case containsAny(problem, "invalid model selection"):
		return fmt.Errorf("agy can not use the model %q; `agy models` lists those it can", model)
	// None of the following was observed: they are texts and codes in the
	// binary of 1.6.4.
	case containsAny(problem, "resource_exhausted", "quota exceeded", "quota reached"):
		return fmt.Errorf("%w: %s", ErrRateLimited, message)
	case containsAny(problem, "exceeds the maximum number of tokens"):
		return fmt.Errorf("%w: %s", ErrTooLarge, message)
	case containsAny(problem, "prohibited_content"):
		return fmt.Errorf("%w: %s", ErrRefused, message)
	}
	return res.failure(antigravityCLI, message)
}
