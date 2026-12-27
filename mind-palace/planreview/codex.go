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
	"strings"
	"unicode"
	"unicode/utf8"
)

// codexDefaultModel was the default of Codex CLI 0.179.0 itself on 2026-12-27.
// It is always passed, because `codex exec --json` never names the model.
const codexDefaultModel = "gpt-6.3-astra"

// codexAPIKey is the variable `codex exec` takes a key from when there is no
// stored login.
const codexAPIKey = "CODEX_API_KEY"

// codexReviewer asks the installed Codex CLI, with the user's login. What the
// CLI does is recorded in testdata/README.md.
type codexReviewer struct{ settings Settings }

func (codexReviewer) Name() string    { return NameCodex }
func (codexReviewer) Company() string { return CompanyOpenAI }

// codexNotice is what the user is told before Codex reviews: what its
// commands can read (testdata/README.md).
const codexNotice = "Codex runs in the repository and can read every file in it, the plan file as it is among them. " +
	"Masking covers only the text that is sent. What Codex reads can go to OpenAI. " +
	"clued starts Codex so that its commands see no file outside the repository, apart from the system folders " +
	"and Codex's own program. That was seen to hold with Codex 0.179.0 on Linux."

// codexProfile names the permission profile that a review runs under.
const codexProfile = "clued-review"

// codexFolder is the folder that Codex's commands must be able to read
// besides the repository: Codex starts itself again inside its sandbox, and
// without its own program no command runs. It is the package that Codex
// installs itself as, where rg is beside the program, or else the folder of
// the program. It is nothing when that folder holds more than programs: one
// that the home folder is in, Codex's own folder, or one with a login in it.
// The commands of Codex then fail, and it reviews the text alone.
func codexFolder(program string) string {
	resolved, err := filepath.EvalSymlinks(program)
	if err != nil {
		return ""
	}
	dir := filepath.Dir(resolved)
	if root := filepath.Dir(dir); filepath.Base(dir) == "bin" && isFile(filepath.Join(root, "codex-package.json")) {
		dir = root
	}
	home, _ := os.UserHomeDir()
	if home == "" || within(home, dir) || within(cmp.Or(os.Getenv("CODEX_HOME"), filepath.Join(home, ".codex")), dir) ||
		isFile(filepath.Join(dir, "auth.json")) {
		return ""
	}
	return dir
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

// codexFilesystem is what the commands of Codex may read, as the value of a
// filesystem table: the system folders (":minimal"), the working folder and
// folder, when there is one. Nothing may be written.
func codexFilesystem(folder string) string {
	entries := `":minimal"="read",":workspace_roots"="read"`
	if key := tomlString(folder); folder != "" && key != "" {
		entries += "," + key + `="read"`
	}
	return "{" + entries + "}"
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
// contacts nobody. It does not look at CODEX_API_KEY.
func codexSignedIn(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, cliCheckTimeout)
	defer cancel()
	res, err := runCLI(ctx, NameCodex, "", childEnv(os.Environ()), "", "login", "status")
	return err == nil && res.code == 0, err
}

// Check says ready with a stored login, and without one when CODEX_API_KEY is
// set.
func (codexReviewer) Check(ctx context.Context) Availability {
	if _, err := findCLI(NameCodex); err != nil {
		return Availability{State: StateNotInstalled, Reason: err.Error()}
	}
	signedIn, err := codexSignedIn(ctx)
	switch {
	case err != nil:
		// Not ready even with a key: a login may exist, and then the key is
		// not what the user means to use.
		return Availability{State: StateNoLogin, Reason: "`codex login status` gave no answer", Fix: "codex login"}
	case signedIn, os.Getenv(codexAPIKey) != "":
		return Availability{State: StateReady, Notice: codexNotice}
	}
	return Availability{State: StateNoLogin, Reason: "Codex is not signed in", Fix: "codex login"}
}

func (r codexReviewer) Review(ctx context.Context, req Request) (Answer, error) {
	model := r.settings.model(NameCodex, req.Model, codexDefaultModel)
	failed := Answer{Model: model}
	// With a login the key stays behind: it is one secret less in the hands of
	// the reviewer, and the login is what the user means to use.
	signedIn, err := codexSignedIn(ctx)
	if err != nil {
		return failed, err
	}
	var keep []string
	if !signedIn {
		keep = []string{codexAPIKey}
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
	res, err := runCLI(ctx, NameCodex, req.Dir, childEnv(os.Environ(), keep...), req.Prompt,
		"exec", "-",
		"--ephemeral",
		"--ignore-user-config",
		"--disable", "hooks", "--disable", "apps", "--disable", "plugins", "--disable", "remote_plugin",
		"-c", `approval_policy="never"`,
		// The commands that Codex runs get HOME, PATH and the like, and
		// nothing else of this environment.
		"-c", `shell_environment_policy.inherit="core"`,
		// The commands read the system folders, the working folder and Codex
		// itself, write nothing and have no network. There is no --sandbox:
		// it wins over the profile, and its read-only mode reads every file
		// that the user can read.
		"-c", `default_permissions="`+codexProfile+`"`,
		"-c", "permissions."+codexProfile+".filesystem="+codexFilesystem(codexFolder(program)),
		"-c", "permissions."+codexProfile+".network={enabled=false}",
		// A plan can live outside a git repository. The flag does not make
		// Codex trust the folder: its .codex/config.toml stays unread.
		"--skip-git-repo-check",
		"--model", model,
		"--json",
		"--output-schema", schema,
		"-o", last)
	if err != nil {
		return failed, err
	}
	usage, problem := codexEvents(res.stdout)
	failed.Usage = usage
	if res.code != 0 {
		// The -o file is empty then.
		return failed, codexError(res, problem, req.Dir)
	}
	raw, err := readCapped(last)
	if err != nil {
		return failed, err
	}
	answer, err := ParseAnswer(raw)
	answer.Model, answer.Usage = model, usage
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
// its events; what fails before the first event is on stderr only.
func codexError(res cliResult, problem, dir string) error {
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
		problem, code = api.Error.Message, api.Error.Code
	}
	all := code + " " + problem
	message := cliMessage(problem, dir)
	switch {
	case containsAny(all, "status 401", "invalid_api_key", "not logged in"):
		// The message of a rejected key quotes a part of the key.
		if os.Getenv(codexAPIKey) != "" {
			return fmt.Errorf("%w: correct %s, or unset it and run `codex login`", ErrUnauthorized, codexAPIKey)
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
