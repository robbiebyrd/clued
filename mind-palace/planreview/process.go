package planreview

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	// maxCLIOutput is how much a CLI may print on stdout, and on stderr.
	maxCLIOutput = 4 << 20
	// maxCLIMessage caps what an error quotes of a CLI's own message, in bytes.
	maxCLIMessage = 300
	// cliWaitDelay is how long a CLI's pipes may stay open once it has ended
	// or was killed. It is well below stopGrace.
	cliWaitDelay = 2 * time.Second
	// cliCheckTimeout is the time a CLI has to say whether it is signed in.
	cliCheckTimeout = 10 * time.Second
)

// outerSession are the variables by which an agent marks its own session.
// They describe another session than the reviewer's, and one is a token. The
// first fifteen are Claude Code's, seen in its environment. Of Codex's only
// CODEX_SANDBOX_NETWORK_DISABLED was seen; the others are names in its binary
// (testdata/README.md). CLAUDE_CONFIG_DIR and CODEX_HOME are not among them:
// they say where the login is.
var outerSession = []string{
	"CLAUDECODE",
	"CLAUDE_CODE_BRIDGE_SESSION_ID",
	"CLAUDE_CODE_CHILD_NOTES_DIR",
	"CLAUDE_CODE_CHILD_SESSION",
	"CLAUDE_CODE_ENTRYPOINT",
	"CLAUDE_CODE_EXECPATH",
	"CLAUDE_CODE_MESSAGING_SOCKET",
	"CLAUDE_CODE_MESSAGING_TOKEN",
	"CLAUDE_CODE_PERSONS_COREDUMP_FILTER",
	"CLAUDE_CODE_SESSION_ATTENDED",
	"CLAUDE_CODE_SESSION_ID",
	"CLAUDE_CODE_SSE_PORT",
	"CLAUDE_CODE_STARTER_READS_FOLDER_SETTINGS",
	"CLAUDE_EFFORT",
	"CLAUDE_PID",
	"CODEX_CI",
	"CODEX_INTERNAL_ORIGINATOR_OVERRIDE",
	"CODEX_SANDBOX",
	"CODEX_SANDBOX_NETWORK_DISABLED",
	"CODEX_THREAD_ID",
}

// cluedSecrets are clued's own credentials. The address of the database can
// hold a password.
var cluedSecrets = []string{"CLUED_SERVER_TOKEN", "CLUED_SERVER_TOKENS", "CLUED_SERVER_KEY", "CLUED_MONGO_URL"}

// secretWords mark a variable as a secret when its name contains one.
// secretParts do so only as a whole part between underscores: PAT is in PATH,
// PASS in COMPASS, and PWD is the working folder.
var (
	secretWords = []string{"KEY", "TOKEN", "SECRET", "PASSW", "PASSPHRASE", "CREDENTIAL", "AUTH", "COOKIE", "DSN"}
	secretParts = []string{"PASS", "PWD", "PAT"}
)

// proxies are what a CLI needs to reach its provider. A login in the address
// of one stays, since the CLI can not do without it.
var proxies = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"}

// secretName reports whether a variable of this name, in upper case, looks
// like a secret.
func secretName(name string) bool {
	if name == "PWD" || name == "OLDPWD" {
		return false
	}
	if slices.ContainsFunc(secretWords, func(word string) bool { return strings.Contains(name, word) }) {
		return true
	}
	for part := range strings.SplitSeq(name, "_") {
		if slices.Contains(secretParts, part) {
			return true
		}
	}
	return false
}

// childEnv is the environment of a CLI reviewer: the parent's, without what
// marks an outer agent session and without everything that looks like a
// secret, by its name or by a value that the masking rules know, such as a key
// or an address with a login. The variables in keep stay: those that sign the
// reviewer in when it has no stored login. What a reviewer can see can end up in its answer and at its
// provider.
func childEnv(parent []string, keep ...string) []string {
	env := make([]string, 0, len(parent)+1)
	for _, kv := range parent {
		name, value, _ := strings.Cut(kv, "=")
		name = strings.ToUpper(name) // Windows ignores the case of names
		switch {
		case name == session.NoCaptureEnv, slices.Contains(outerSession, name), slices.Contains(cluedSecrets, name):
		case slices.Contains(keep, name), slices.Contains(proxies, name):
			env = append(env, kv)
		case secretName(name), holdsSecret(value):
		default:
			env = append(env, kv)
		}
	}
	return append(env, session.NoCaptureEnv+"=1")
}

// variablesSet are those of names that are set in this environment.
func variablesSet(names ...string) []string {
	var set []string
	for _, name := range names {
		if os.Getenv(name) != "" && !slices.Contains(set, name) {
			set = append(set, name)
		}
	}
	return set
}

// loginNotice says which login variables a CLI without a stored login is
// given: their names, never a value.
func loginNotice(product string, kept []string) string {
	if len(kept) == 0 {
		return ""
	}
	return " " + product + " has no stored login, so it is given these variables of your environment: " + strings.Join(kept, ", ") + "."
}

// minLoginValue is the least length of a login variable's value that is
// looked for in what a CLI writes. A switch such as "1" is no secret, and
// taking it out would break the text.
const minLoginValue = 8

// hideValues takes the values of the named variables out of what a CLI wrote,
// as they stand and as they are written in JSON.
func hideValues(written []byte, names []string) []byte {
	for _, name := range names {
		value := strings.TrimSpace(os.Getenv(name))
		if len(value) < minLoginValue {
			continue
		}
		mask := []byte("[REDACTED:" + name + "]")
		var inJSON bytes.Buffer
		enc := json.NewEncoder(&inJSON)
		enc.SetEscapeHTML(false) // no CLI writes & as \u0026
		if enc.Encode(value) == nil {
			written = bytes.ReplaceAll(written, inJSON.Bytes()[1:inJSON.Len()-2], mask) // without the quotes and the newline
		}
		written = bytes.ReplaceAll(written, []byte(value), mask)
	}
	return written
}

// hide is the result without the values of the named variables.
func (r cliResult) hide(names []string) cliResult {
	r.stdout, r.stderr = hideValues(r.stdout, names), hideValues(r.stderr, names)
	return r
}

// holdsSecret reports whether a built-in masking rule finds a secret in value.
func holdsSecret(value string) bool {
	_, fired := maskBuiltin(value)
	return len(fired) > 0
}

// cliResult is what a CLI that ran to its end left behind.
type cliResult struct {
	stdout, stderr []byte
	// code is the exit code; -1 when a signal ended it.
	code int
}

// failure is the error for a CLI that did not succeed: message is its own
// text, already made fit by cliMessage, or empty.
func (r cliResult) failure(name, message string) error {
	how := fmt.Sprintf("exit %d", r.code)
	if r.code < 0 {
		how = "ended by a signal"
	}
	if message == "" {
		return fmt.Errorf("%s failed (%s) and did not say why", name, how)
	}
	return fmt.Errorf("%s failed (%s): %s", name, how, message)
}

// findCLI returns the path of an installed CLI. One that PATH finds only in
// the current folder does not count: that can be anybody's repository.
func findCLI(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("`%s` is not on PATH", name)
	}
	return path, nil
}

// runCLI runs a CLI to its end, with stdin as its input and never through a
// shell. An exit code other than 0 is no error here. When ctx is done, the
// CLI is ended with what it started, as far as endGroup finds it, and the error
// is ctx's. No error text holds a path, an argument, the input or the output.
func runCLI(ctx context.Context, name, dir string, env []string, stdin string, args ...string) (cliResult, error) {
	path, err := findCLI(name)
	if err != nil {
		return cliResult{}, err
	}
	if filepath.IsAbs(dir) {
		env = append(slices.Clip(env), "PWD="+dir)
	}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	stdout, stderr := cappedBuffer{full: cancel}, cappedBuffer{full: cancel}
	cmd := exec.CommandContext(run, path, args...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, env, strings.NewReader(stdin)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = cliWaitDelay
	ownGroup(cmd)
	cmd.Cancel = func() error { return endGroup(cmd) }
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return cliResult{}, ctx.Err()
		}
		var pathErr *fs.PathError // its text holds the path or the folder
		if errors.As(err, &pathErr) {
			err = pathErr.Err
		}
		return cliResult{}, fmt.Errorf("%s could not be started: %w", name, err)
	}
	err = cmd.Wait()
	endLeftBehind(cmd)
	var exit *exec.ExitError
	switch {
	case stdout.over || stderr.over:
		return cliResult{}, tooMuchOutput(name)
	case err == nil, errors.Is(err, exec.ErrWaitDelay): // it succeeded; something it started held the pipes
	case ctx.Err() != nil:
		return cliResult{}, ctx.Err()
	case !errors.As(err, &exit):
		return cliResult{}, fmt.Errorf("%s could not be run: %w", name, err)
	}
	return cliResult{stdout: stdout.buf.Bytes(), stderr: stderr.buf.Bytes(), code: cmd.ProcessState.ExitCode()}, nil
}

func tooMuchOutput(name string) error {
	return fmt.Errorf("%s printed more than %d MiB", name, maxCLIOutput>>20)
}

// cappedBuffer keeps up to maxCLIOutput bytes. More than that calls full.
// The buffer is a field of its own: embedded, its ReadFrom would let io.Copy go
// past Write.
type cappedBuffer struct {
	buf  bytes.Buffer
	full func()
	over bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.over || b.buf.Len()+len(p) > maxCLIOutput {
		b.over = true
		b.full()
		return len(p), nil
	}
	return b.buf.Write(p)
}

// aPath matches a URL, which stays, or an absolute path of at least two parts
// after the character before it. "/login" is a command, not a path.
var aPath = regexp.MustCompile("(https?://\\S+)|(^|[\\s\"'`(=<\\[:])(?:~|[A-Za-z]:)?(?:[/\\\\][^\\s/\\\\\"'`:;,()<>]+){2,}[/\\\\]?")

// cliMessage makes a CLI's own message fit for an error: its first line,
// short, without the paths of this machine.
func cliMessage(text, dir string) string {
	text, _, _ = strings.Cut(strings.TrimSpace(text), "\n")
	for _, prefix := range []string{"Error: ", "ERROR: "} {
		text = strings.TrimPrefix(text, prefix)
	}
	home, _ := os.UserHomeDir()
	for _, folder := range []string{dir, home} { // these may hold spaces
		if len(folder) > 1 {
			text = strings.ReplaceAll(text, folder, "<path>")
		}
	}
	text = strings.TrimSpace(aPath.ReplaceAllStringFunc(text, func(found string) string {
		m := aPath.FindStringSubmatch(found)
		if m[1] != "" {
			return found
		}
		return m[2] + "<path>"
	}))
	text = strings.ReplaceAll(text, "\x00", "")
	if len(text) > maxCLIMessage {
		text = strings.ToValidUTF8(text[:maxCLIMessage], "") + "…"
	}
	return text
}

// lastProblem is the line of a CLI's stderr that says why it failed: the last
// one marked as an error, else the last one that is not a warning.
func lastProblem(stderr []byte) string {
	var marked, other string
	for line := range strings.Lines(string(stderr)) {
		line = strings.TrimSpace(line)
		switch lower := strings.ToLower(line); {
		case line == "", strings.HasPrefix(lower, "warning:"):
		case strings.HasPrefix(lower, "error:"):
			marked = line
		default:
			other = line
		}
	}
	return cmp.Or(marked, other)
}

// containsAny reports whether s contains one of the parts, which are in lower
// case, in any case.
func containsAny(s string, parts ...string) bool {
	s = strings.ToLower(s)
	return slices.ContainsFunc(parts, func(part string) bool { return strings.Contains(s, part) })
}
