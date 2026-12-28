package planreview

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// codexDefaultModel was the default of Codex CLI 0.179.0 itself on 2026-12-27.
// It is always passed, because `codex exec --json` never names the model.
const codexDefaultModel = "gpt-6.3-astra"

// codexLoginVariables sign `codex exec` in without a stored login: an API key
// and an access token of ChatGPT (testdata/README.md has the pages).
var codexLoginVariables = []string{"CODEX_API_KEY", "CODEX_ACCESS_TOKEN"}

// codexReviewer asks the installed Codex CLI, with the user's login. What the
// CLI does is recorded in testdata/README.md.
type codexReviewer struct{ settings Settings }

func (codexReviewer) Name() string    { return NameCodex }
func (codexReviewer) Company() string { return CompanyOpenAI }

func (r codexReviewer) Model() string {
	return r.settings.model(NameCodex, "", codexDefaultModel)
}

// codexNotice is what the user is told before Codex reviews: what its
// commands can read (testdata/README.md).
const codexNotice = "Codex gets the masked text and starts in an empty folder. " +
	"With --repository it starts in the repository and can read every file in it, the plan file as it is " +
	"and files that git ignores, such as a .env, among them; that is not masked and can go to OpenAI. " +
	"clued checks before each review that Codex's commands see no file of yours outside the folder it starts in, " +
	"and does not start Codex when that does not hold."

// codexProfile names the permission profile that a review runs under.
const codexProfile = "clued-review"

// errNotConfined is why Codex is not started.
var errNotConfined = errors.New("Codex could not be shown to keep what its commands read to the folder it starts in")

// codexConfineFix is what the user can do then.
const codexConfineFix = "update Codex, or choose the reviewer openai, which gets only the text; " +
	"`plan review --unconfined` starts Codex all the same, and it can then read every file of yours"

// codexUnconfined is the warning of a review that ran without the profile.
const codexUnconfined = "Codex ran without its confinement (--unconfined): it could read every file of yours, " +
	"logins and keys included, and what it read can have gone to OpenAI"

// codexFolders are the folders that Codex's commands must be able to read
// besides the folder it starts in: Codex starts itself again inside its sandbox, and
// without its own program no command runs. Only a folder that is Codex's
// package counts, with codex-package.json in it and the program in its bin/:
// the one that Codex installs itself as, or the one beside the launcher of
// @openai/codex from npm. Never one that the home folder is in, Codex's own
// folder, or one with a login in it. With none, the commands of Codex fail
// and the review does not start.
func codexFolders(program string) []string {
	resolved, err := filepath.EvalSymlinks(program)
	if err != nil || filepath.Base(filepath.Dir(resolved)) != "bin" {
		return nil
	}
	root := filepath.Dir(filepath.Dir(resolved))
	candidates := []string{root}
	if npmPackage(root) == "@openai/codex" {
		// node_modules/@openai/codex-<system>/vendor/<target>/
		marks, _ := filepath.Glob(filepath.Join(filepath.Dir(root), "codex-*", "vendor", "*", "codex-package.json"))
		candidates = nil
		for _, mark := range marks {
			candidates = append(candidates, filepath.Dir(mark))
		}
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		return nil
	}
	codexHome := cmp.Or(os.Getenv("CODEX_HOME"), filepath.Join(home, ".codex"))
	var folders []string
	for _, folder := range candidates {
		if isFile(filepath.Join(folder, "codex-package.json")) && !isFile(filepath.Join(folder, "auth.json")) &&
			!within(home, folder) && !within(codexHome, folder) {
			folders = append(folders, folder)
		}
	}
	return folders
}

// npmPackage is the name in the package.json of folder.
func npmPackage(folder string) string {
	raw, err := os.ReadFile(filepath.Join(folder, "package.json"))
	if err != nil {
		return ""
	}
	var manifest struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(raw, &manifest)
	return manifest.Name
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// within reports whether path is dir or in it, with links followed.
func within(path, dir string) bool {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(filepath.Join(".", rel))
}

// codexProfileArgs are the settings of the profile, the same for the try
// before a review and for the review: the commands of Codex read the system
// folders (":minimal"), the folder that -C names and Codex itself, write
// nothing and have no network.
func codexProfileArgs(program string) []string {
	return []string{
		"-c", "permissions." + codexProfile + ".filesystem=" + codexFilesystem(codexFolders(program)),
		"-c", "permissions." + codexProfile + ".network={enabled=false}",
	}
}

// codexFilesystem is the value of the profile's filesystem table.
func codexFilesystem(folders []string) string {
	entries := `":minimal"="read",":workspace_roots"="read"`
	for _, folder := range folders {
		if key := tomlString(folder); key != "" {
			entries += "," + key + `="read"`
		}
	}
	return "{" + entries + "}"
}

// What the try reads.
const (
	probeInside  = "clued: a file in the folder"
	probeOutside = "clued: a file beside the folder"
)

// codexConfined shows, without a model, that this Codex keeps what its
// commands read to the folder it runs in: under the profile a command must
// read a file in a folder and must not read one beside it. A Codex that does
// not know the profile falls back to a sandbox that reads every file of the
// user's, and a review must not start then.
//
// The error is errNotConfined when the try did not hold, whatever the reason.
func codexConfined(parent context.Context, profile, env []string) error {
	ctx, cancel := context.WithTimeout(parent, cliCheckTimeout)
	defer cancel()
	tmp, err := os.MkdirTemp("", "clued-review-") // mode 0700
	if err != nil {
		return errors.New("no temporary folder could be made")
	}
	defer os.RemoveAll(tmp)
	folder := filepath.Join(tmp, "folder")
	inside, outside := filepath.Join(folder, "inside"), filepath.Join(tmp, "outside")
	if err := errors.Join(os.Mkdir(folder, 0o700),
		os.WriteFile(inside, []byte(probeInside), 0o600), os.WriteFile(outside, []byte(probeOutside), 0o600)); err != nil {
		return errors.New("the temporary folder can not be written")
	}
	read := func(file string) (string, error) {
		args := slices.Concat([]string{"sandbox", "-P", codexProfile}, profile, []string{"-C", folder, "--"}, readFile, []string{file})
		res, err := runCLI(ctx, NameCodex, "", env, "", args...)
		return string(res.stdout), err
	}
	in, inErr := read(inside)
	out, outErr := read(outside)
	switch {
	case parent.Err() != nil:
		return parent.Err()
	case inErr != nil, outErr != nil, !strings.Contains(in, probeInside), strings.Contains(out, probeOutside):
		return errNotConfined
	}
	return nil
}

// tomlString writes s as a TOML basic string, and nothing when s holds a
// character that needs another escape than those of a quote and a backslash.
func tomlString(s string) string {
	if !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
		return ""
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// codexSignedIn asks `codex login status`, which reads the stored login and
// contacts nobody. It does not look at codexLoginVariables.
func codexSignedIn(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, cliCheckTimeout)
	defer cancel()
	res, err := runCLI(ctx, NameCodex, "", childEnv(os.Environ()), "", "login", "status")
	return err == nil && res.code == 0, err
}

// codexLogin says whether there is a stored login, and without one names the
// variables that sign Codex in. With a login they stay behind: it is a secret
// less in the hands of the reviewer, and the login is what the user means to
// use.
func codexLogin(ctx context.Context) (stored bool, kept []string, err error) {
	stored, err = codexSignedIn(ctx)
	if err == nil && !stored {
		kept = variablesSet(codexLoginVariables...)
	}
	return stored, kept, err
}

// Check says ready with a stored login, and without one when a variable signs
// Codex in, when the try of the confinement holds.
func (codexReviewer) Check(ctx context.Context) Availability {
	program, err := findCLI(NameCodex)
	if err != nil {
		return Availability{State: StateNotInstalled, Reason: err.Error()}
	}
	stored, kept, err := codexLogin(ctx)
	switch {
	case err != nil:
		// Not ready even with a key: a login may exist, and then the key is
		// not what the user means to use.
		return Availability{State: StateNoLogin, Reason: "`codex login status` gave no answer", Fix: "codex login"}
	case !stored && len(kept) == 0:
		return Availability{State: StateNoLogin, Reason: "Codex is not signed in", Fix: "codex login"}
	}
	notice := codexNotice + loginNotice("Codex", kept)
	if err := codexConfined(ctx, codexProfileArgs(program), childEnv(os.Environ())); err != nil {
		return Availability{State: StateNotConfined, Reason: err.Error(), Fix: codexConfineFix, Notice: notice}
	}
	return Availability{State: StateReady, Notice: notice}
}

// destination is OpenAI, by way of the gateway that the environment names.
func (codexReviewer) destination(context.Context) destination {
	return destination{baseURL: childVariable("OPENAI_BASE_URL")}
}

func (r codexReviewer) Review(ctx context.Context, req Request) (Answer, error) {
	model := r.settings.model(NameCodex, req.Model, codexDefaultModel)
	failed := Answer{Model: model}
	_, kept, err := codexLogin(ctx)
	if err != nil {
		return failed, err
	}
	tmp, err := os.MkdirTemp("", "clued-review-") // mode 0700
	if err != nil {
		return failed, errors.New("no temporary folder could be made")
	}
	defer os.RemoveAll(tmp)
	schema, last := filepath.Join(tmp, "schema.json"), filepath.Join(tmp, "answer.json")
	if err := os.WriteFile(schema, req.Schema, 0o600); err != nil {
		return failed, errors.New("the temporary folder can not be written")
	}
	program, _ := findCLI(NameCodex)
	profile := codexProfileArgs(program)
	// The profile, tried first. There is no --sandbox beside it: that wins over
	// the profile, and its read-only mode reads every file that the user can
	// read.
	access := append([]string{"-c", `default_permissions="` + codexProfile + `"`}, profile...)
	switch err := codexConfined(ctx, profile, childEnv(os.Environ())); {
	case errors.Is(err, errNotConfined) && req.Unconfined:
		// The user chose this for the run. What is left stops writes and the
		// network.
		access = []string{"--sandbox", "read-only"}
		failed.Warning = codexUnconfined
	case errors.Is(err, errNotConfined):
		return failed, fmt.Errorf("%w, so it was not started; %s", err, codexConfineFix)
	case err != nil:
		return failed, err
	}
	args := []string{
		"exec", "-",
		"--ephemeral",
		"--ignore-user-config",
		"--disable", "hooks", "--disable", "apps", "--disable", "plugins", "--disable", "remote_plugin",
		"-c", `approval_policy="never"`,
		// The commands that Codex runs get HOME, PATH and the like, and
		// nothing else of this environment.
		"-c", `shell_environment_policy.inherit="core"`,
	}
	args = append(args, access...)
	args = append(args,
		// The folder that the profile grants as the workspace: the one Codex
		// starts in, empty or the repository.
		"-C", req.Dir,
		// Neither an empty folder nor every plan is in a git repository. The flag does not make
		// Codex trust the folder: its .codex/config.toml stays unread.
		"--skip-git-repo-check",
		"--model", model,
		"--json",
		"--output-schema", schema,
		"-o", last)
	res, err := runCLI(ctx, NameCodex, req.Dir, childEnv(os.Environ(), kept...), req.Prompt, args...)
	if err != nil {
		return failed, err
	}
	res = res.hide(kept)
	usage, problem := codexEvents(res.stdout)
	failed.Usage = usage
	if res.code != 0 {
		// The -o file is empty then.
		return failed, codexError(res, problem, req.Dir, kept)
	}
	raw, err := readCapped(last)
	if err != nil {
		return failed, err
	}
	answer, err := ParseAnswer(hideValues(raw, kept))
	answer.Model, answer.Usage, answer.Warning = model, usage, failed.Warning
	return answer, err
}

// readCapped reads the answer file, up to maxCLIOutput.
func readCapped(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("codex wrote no answer file")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxCLIOutput+1))
	switch {
	case err != nil:
		return nil, errors.New("the answer file of codex can not be read")
	case len(raw) > maxCLIOutput:
		return nil, tooMuchOutput(NameCodex)
	}
	return raw, nil
}

// codexUsage is the usage of a turn.completed event. Its input includes the
// tokens read from the cache; that it includes the written ones too is
// assumed, since every recording has 0 of them.
type codexUsage struct {
	Input      int64 `json:"input_tokens"`
	CacheRead  int64 `json:"cached_input_tokens"`
	CacheWrite int64 `json:"cache_write_input_tokens"`
	Output     int64 `json:"output_tokens"` // reasoning tokens included
}

func (u codexUsage) usage() Usage {
	return Usage{
		InputTokens:           max(0, u.Input-u.CacheRead-u.CacheWrite),
		CacheReadInputTokens:  u.CacheRead,
		CacheWriteInputTokens: u.CacheWrite,
		OutputTokens:          u.Output,
	}
}

// codexEvents reads the output of --json: the tokens used, and the message of
// the failure when there is one. An `error` event alone can be a retry that
// went well, so turn.failed counts before it.
func codexEvents(stdout []byte) (usage Usage, problem string) {
	var turnFailed, lastError string
	for line := range bytes.Lines(stdout) {
		var event struct {
			Type    string     `json:"type"`
			Message string     `json:"message"`
			Usage   codexUsage `json:"usage"`
			Error   struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		switch event.Type {
		case "turn.completed":
			usage.add(event.Usage.usage())
		case "turn.failed":
			turnFailed = event.Error.Message
		case "error":
			lastError = event.Message
		}
	}
	return usage, cmp.Or(turnFailed, lastError)
}

// codexError is the error for a run that failed. problem is the message of
// its events; what fails before the first event is on stderr only. kept are the
// login variables that Codex was given.
func codexError(res cliResult, problem, dir string, kept []string) error {
	if problem == "" {
		problem = lastProblem(res.stderr)
	}
	// The API's own error comes as JSON inside the message.
	var api struct {
		Error struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	code := ""
	if json.Unmarshal([]byte(problem), &api) == nil && api.Error.Message != "" {
		// JSON in JSON: a value in it was escaped twice before.
		problem, code = string(hideValues([]byte(api.Error.Message), kept)), api.Error.Code
	}
	all := code + " " + problem
	message := cliMessage(problem, dir)
	switch {
	case containsAny(all, "status 401", "invalid_api_key", "not logged in"):
		// The message of a rejected key quotes a part of the key.
		if len(kept) > 0 {
			return fmt.Errorf("%w: correct %s, or run `codex login`", ErrUnauthorized, strings.Join(kept, ", "))
		}
		return fmt.Errorf("%w: run `codex login`", ErrUnauthorized)
	// No limit was reached in the try-out. "status: 429" has the shape of
	// the recorded 401; insufficient_quota is a code of the OpenAI API, and the
	// other texts are in the binary of 0.179.0.
	case containsAny(all, "status 429", "status: 429", "rate limit", "rate_limit", "usage limit", "quota exceeded", "insufficient_quota"):
		return fmt.Errorf("%w: %s", ErrRateLimited, message)
	// Not observed either: texts and codes in the binary.
	case containsAny(all, "context window", "context_length_exceeded"):
		return fmt.Errorf("%w: %s", ErrTooLarge, message)
	case containsAny(all, "content_filter", "cyber_policy", "bio_policy"):
		return fmt.Errorf("%w: %s", ErrRefused, message)
	}
	return res.failure(NameCodex, strings.TrimSpace(message))
}
