package planreview

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary stand in for a CLI: started under the name
// codex, claude or agy it answers as its fake.json says, and runs no test.
func TestMain(m *testing.M) {
	switch name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"); name {
	case NameCodex, NameClaude, antigravityCLI:
		os.Exit(fakeMain(name))
	}
	os.Exit(m.Run())
}

// fakeAnswer is what the fake CLI does in a review.
type fakeAnswer struct {
	Stdout, Stderr string
	// Last goes to the file that -o names, which exists in any case.
	Last string
	Code int
	// Spew is how many bytes more go to stdout, and SpewErr to stderr.
	Spew, SpewErr int
	// Child starts a process that keeps the pipes open; Detached puts it in a
	// process group of its own. Hang then waits for the end.
	Child, Detached, Hang bool
}

// fakeConfig is the fake.json beside the fake CLI.
type fakeConfig struct {
	// SignedIn is what the login check says.
	SignedIn bool
	// Expired is a login of agy whose token has run out: without the network
	// agy says that it is not signed in.
	Expired bool
	// Status replaces the output of the login check.
	Status string
	// StatusCode replaces the exit code of agy's login check, and StatusHang
	// lets it wait, as the real one does with a login and no network.
	StatusCode int
	StatusHang bool
	// StatusSpew is how many bytes more the login check prints.
	StatusSpew int
	// Sandbox is what `codex sandbox` does with a file: nothing set reads it
	// only in the folder given with -C, "open" reads every file, "broken"
	// runs no command, and "none" does not know the command.
	Sandbox string
	Review  fakeAnswer
}

// fakeCall is what the fake CLI received; a line of calls.jsonl.
type fakeCall struct {
	Args []string
	Env  []string
	Dir  string
	// DirMode and DirNames are the mode of Dir and what is in it.
	DirMode  os.FileMode
	DirNames []string
	Stdin    string
	// Schema and SchemaMode are the --output-schema file and the mode of its
	// folder, TempDir.
	Schema, TempDir string
	SchemaMode      os.FileMode
	ChildPID        int
}

func (c fakeCall) env(name string) (string, bool) {
	for _, kv := range c.Env {
		if k, v, _ := strings.Cut(kv, "="); k == name {
			return v, true
		}
	}
	return "", false
}

func fakeMain(name string) int {
	if len(os.Args) == 2 && os.Args[1] == "sleep" {
		time.Sleep(time.Minute)
		return 0
	}
	dir := filepath.Dir(os.Args[0])
	var cfg fakeConfig
	raw, err := os.ReadFile(filepath.Join(dir, "fake.json"))
	if err == nil {
		err = json.Unmarshal(raw, &cfg)
	}
	if err != nil {
		panic(err)
	}
	call := fakeCall{Args: os.Args[1:], Env: os.Environ()}
	call.Dir, _ = os.Getwd()
	if info, err := os.Stat(call.Dir); err == nil {
		call.DirMode = info.Mode().Perm()
	}
	entries, _ := os.ReadDir(call.Dir)
	for _, e := range entries {
		call.DirNames = append(call.DirNames, e.Name())
	}
	record := func() {
		line, _ := json.Marshal(call)
		f, err := os.OpenFile(filepath.Join(dir, "calls.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			panic(err)
		}
		defer f.Close()
		fmt.Fprintf(f, "%s\n", line)
	}

	if slices.Contains(call.Args, "status") {
		record()
		signedIn := cfg.SignedIn
		if name == NameClaude {
			// As the real one does: a login variable, the variables of
			// federation or the switch of a cloud is a login, and the first
			// switch names the provider.
			for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_FEDERATION_RULE_ID"} {
				signedIn = signedIn || os.Getenv(name) != ""
			}
			provider := "firstParty"
			for _, cloud := range [][2]string{
				{"CLAUDE_CODE_USE_BEDROCK", "bedrock"}, {"CLAUDE_CODE_USE_MANTLE", "mantle"}, {"CLAUDE_CODE_USE_VERTEX", "vertex"},
				{"CLAUDE_CODE_USE_FOUNDRY", "foundry"}, {"CLAUDE_CODE_USE_ANTHROPIC_AWS", "anthropicAws"},
				{"CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "anthropicGoogleCloud"}, {"CLAUDE_CODE_USE_A_LATER_CLOUD", "later"},
			} {
				if os.Getenv(cloud[0]) != "" && provider == "firstParty" {
					provider, signedIn = cloud[1], true
				}
			}
			fmt.Print(orElse(cfg.Status, fmt.Sprintf(`{"loggedIn": %t, "apiProvider": %q, "email": "someone@example.com"}`, signedIn, provider)))
		}
		fmt.Print(strings.Repeat("x", cfg.StatusSpew))
		if signedIn {
			return 0
		}
		return 1
	}

	if len(call.Args) > 0 && call.Args[0] == "sandbox" {
		record()
		return fakeSandbox(cfg.Sandbox, call.Args)
	}

	if name == antigravityCLI && slices.Contains(call.Args, "models") {
		record()
		return fakeModels(cfg)
	}
	if name == antigravityCLI && slices.Contains(call.Args, "conversations") {
		record()
		return 0
	}

	stdin, _ := io.ReadAll(os.Stdin)
	call.Stdin = string(stdin)
	if i := slices.Index(call.Args, "--output-schema"); i >= 0 {
		schema, _ := os.ReadFile(call.Args[i+1])
		call.Schema, call.TempDir = string(schema), filepath.Dir(call.Args[i+1])
		if info, err := os.Stat(call.TempDir); err == nil {
			call.SchemaMode = info.Mode().Perm()
		}
	}
	if i := slices.Index(call.Args, "-o"); i >= 0 {
		if err := os.WriteFile(call.Args[i+1], []byte(cfg.Review.Last), 0o600); err != nil {
			panic(err)
		}
	}
	if cfg.Review.Child {
		child := exec.Command(os.Args[0], "sleep")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if cfg.Review.Detached {
			detach(child)
		}
		if err := child.Start(); err != nil {
			panic(err)
		}
		call.ChildPID = child.Process.Pid
	}
	record()
	fmt.Print(cfg.Review.Stdout, strings.Repeat("x", cfg.Review.Spew))
	fmt.Fprint(os.Stderr, cfg.Review.Stderr, strings.Repeat("x", cfg.Review.SpewErr))
	if cfg.Review.Hang {
		time.Sleep(time.Minute)
	}
	return cfg.Review.Code
}

// fakeModels is `agy models`, with the texts of the real one.
func fakeModels(cfg fakeConfig) int {
	fmt.Fprintln(os.Stderr, "Fetching available models...")
	switch {
	case cfg.StatusHang:
		time.Sleep(time.Minute)
	case cfg.Status != "":
		fmt.Fprintln(os.Stderr, cfg.Status)
	case !cfg.SignedIn, cfg.Expired && os.Getenv("HTTPS_PROXY") == noNetwork:
		fmt.Fprintln(os.Stderr, "Error: Please sign in to view available models. Launch the CLI without arguments to sign in.")
		return 1
	case os.Getenv("HTTPS_PROXY") == noNetwork:
		fmt.Fprintln(os.Stderr, "Error: timed out waiting for available models")
		return 1
	default:
		fmt.Println("gemini-helium-high\tGemini Helium (High)")
	}
	return cfg.StatusCode
}

// fakeSandbox reads the file that the last argument names, as the command
// would that `codex sandbox` runs under a permission profile.
func fakeSandbox(mode string, args []string) int {
	file := args[len(args)-1]
	folder := ""
	if i := slices.Index(args, "-C"); i >= 0 {
		folder = args[i+1]
	}
	switch {
	case mode == "none":
		fmt.Fprintln(os.Stderr, "error: unrecognized subcommand 'sandbox'")
		return 2
	case mode == "broken":
		fmt.Fprintln(os.Stderr, "bwrap: execvp codex: No such file or directory")
		return 1
	case mode != "open" && filepath.Dir(file) != folder:
		fmt.Fprintln(os.Stderr, "cat: No such file or directory")
		return 1
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		panic(err)
	}
	os.Stdout.Write(raw)
	return 0
}

func orElse(s, other string) string {
	if s == "" {
		return other
	}
	return s
}

// fakeCLI makes the test binary the only program on PATH, under the name of
// that reviewer's program, and returns the folder it is in. No login variable is set.
func fakeCLI(t *testing.T, name string, cfg fakeConfig) string {
	t.Helper()
	if name == NameAntigravity {
		name = antigravityCLI
	}
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		raw, readErr := os.ReadFile(self)
		err = errors.Join(readErr, os.WriteFile(filepath.Join(dir, name+".exe"), raw, 0o700))
	} else {
		err = os.Symlink(self, filepath.Join(dir, name))
	}
	raw, jsonErr := json.Marshal(cfg)
	if err := errors.Join(err, jsonErr, os.WriteFile(filepath.Join(dir, "fake.json"), raw, 0o600)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("GORACE", "atexit_sleep_ms=0") // with -race each fake would end a second late
	for _, key := range []string{
		"CODEX_API_KEY", "CODEX_ACCESS_TOKEN", "OPENAI_API_KEY",
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_VERTEX",
		"ANTHROPIC_BASE_URL", "OPENAI_BASE_URL", "CLAUDE_CODE_USE_FOUNDRY",
		"ANTHROPIC_BEDROCK_BASE_URL", "ANTHROPIC_BEDROCK_MANTLE_BASE_URL", "AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_BEDROCK_RUNTIME",
		"ANTHROPIC_VERTEX_BASE_URL", "ANTHROPIC_FOUNDRY_BASE_URL", "ANTHROPIC_FOUNDRY_RESOURCE",
	} {
		t.Setenv(key, "") // restores it after the test
		os.Unsetenv(key)
	}
	return dir
}

func calls(t *testing.T, dir string) []fakeCall {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "calls.jsonl"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var all []fakeCall
	for line := range strings.Lines(string(raw)) {
		if !strings.HasSuffix(line, "\n") {
			break // the fake is still writing it
		}
		var c fakeCall
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			t.Fatal(err)
		}
		all = append(all, c)
	}
	return all
}

// lastCall is the last thing the fake received: the review. What removes the
// saved conversation after it does not count.
func lastCall(t *testing.T, dir string) fakeCall {
	t.Helper()
	all := slices.DeleteFunc(calls(t, dir), func(c fakeCall) bool { return slices.Contains(c.Args, "conversations") })
	if len(all) == 0 {
		t.Fatal("the CLI was not started")
	}
	return all[len(all)-1]
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

const secretPrompt = "Review this plan: the prompt."

func request(t *testing.T) Request {
	return Request{Prompt: secretPrompt, Dir: t.TempDir(), Schema: Schema()}
}

// requestTo is request for a text that the user confirmed for this provider.
func requestTo(t *testing.T, provider string) Request {
	req := request(t)
	req.Provider = provider
	return req
}

func goodAnswer(t *testing.T, name string) fakeAnswer {
	switch name {
	case NameCodex:
		return fakeAnswer{Stdout: fixture(t, "codex/good.jsonl"), Last: fixture(t, "codex/good.last.json")}
	case NameAntigravity:
		return fakeAnswer{Stdout: fixture(t, "antigravity/good.json")}
	}
	return fakeAnswer{Stdout: fixture(t, "claude/good.json")}
}

func cliReviewers() []Reviewer {
	return []Reviewer{codexReviewer{}, claudeReviewer{}, antigravityReviewer{}}
}

func TestProcessEnvironmentAndInput(t *testing.T) {
	gone := []string{
		"CLAUDECODE", "CLAUDE_CODE_BRIDGE_SESSION_ID", "CLAUDE_CODE_CHILD_NOTES_DIR", "CLAUDE_CODE_CHILD_SESSION",
		"CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_EXECPATH", "CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN",
		"CLAUDE_CODE_PERSONS_COREDUMP_FILTER", "CLAUDE_CODE_SESSION_ATTENDED", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_SSE_PORT",
		"CLAUDE_CODE_STARTER_READS_FOLDER_SETTINGS", "CLAUDE_EFFORT", "CLAUDE_PID",
		"CODEX_THREAD_ID", "CODEX_SANDBOX", "CODEX_SANDBOX_NETWORK_DISABLED", "CODEX_CI", "CODEX_INTERNAL_ORIGINATOR_OVERRIDE",
		"CLUED_SERVER_TOKEN", "CLUED_SERVER_TOKENS", "CLUED_SERVER_KEY", "CLUED_MONGO_URL",
		"GEMINI_API_KEY", "github_token", "My_Secret_Thing", "DB_PASSWORD", "GOOGLE_APPLICATION_CREDENTIALS", "AWS_ACCESS_KEY_ID",
		"OPENAI_API_KEY", "SENTRY_DSN", "DB_PASS", "MYSQL_PWD", "NPM_AUTH", "SSH_AUTH_SOCK", "GH_PAT", "SESSION_COOKIE",
	}
	// A value that the masking rules know is a secret under any name; the
	// proxies stay, because the CLI can not reach its provider without them.
	secretValues := map[string]string{
		"REPORT_TARGET": "https://deploy:hunter2hunter2@db.example.com/reports",
		"SOME_SETTING":  secretKey,
	}
	stay := []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "HTTPS_PROXY", "SOMETHING_ELSE", "PATH_OF_PATTERNS", "COMPASS_MODE"}
	own := map[string][]string{
		NameCodex:  {"CODEX_API_KEY", "CODEX_ACCESS_TOKEN"},
		NameClaude: {"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"},
	}
	for _, r := range cliReviewers() {
		t.Run(r.Name(), func(t *testing.T) {
			dir := fakeCLI(t, r.Name(), fakeConfig{SignedIn: r.Name() == NameAntigravity, Review: goodAnswer(t, r.Name())})
			for _, name := range slices.Concat(gone, stay, own[NameCodex], own[NameClaude]) {
				t.Setenv(name, "value-of-"+name)
			}
			for name, value := range secretValues {
				t.Setenv(name, value)
			}
			const proxy = "http://proxyuser:proxypass1234@proxy.example.com:3128"
			t.Setenv("HTTP_PROXY", proxy)
			t.Setenv("CLUED_NO_CAPTURE", "0")
			req := request(t)
			if _, err := r.Review(t.Context(), req); err != nil {
				t.Fatal(err)
			}
			call := lastCall(t, dir)
			if v, _ := call.env("CLUED_NO_CAPTURE"); v != "1" {
				t.Errorf("CLUED_NO_CAPTURE = %q", v)
			}
			if v, _ := call.env("HTTP_PROXY"); v != proxy {
				t.Errorf("HTTP_PROXY = %q", v)
			}
			absent := slices.Clone(gone)
			for name := range secretValues {
				absent = append(absent, name)
			}
			for other, names := range own {
				if other != r.Name() {
					absent = append(absent, names...)
				}
			}
			for _, name := range absent {
				if _, ok := call.env(name); ok {
					t.Errorf("the child sees %s", name)
				}
			}
			for _, name := range slices.Concat(stay, own[r.Name()]) {
				if v, _ := call.env(name); v != "value-of-"+name {
					t.Errorf("%s = %q", name, v)
				}
			}
			if call.Stdin != secretPrompt {
				t.Errorf("stdin = %q", call.Stdin)
			}
			if args := strings.Join(call.Args, " "); strings.Contains(args, "the prompt") || strings.Contains(args, "value-of-") {
				t.Errorf("arguments = %q", args)
			}
			if r.Name() == NameAntigravity {
				return // it runs in an empty folder: TestAntigravityGoodAnswer
			}
			want, _ := filepath.EvalSymlinks(req.Dir)
			if got, _ := filepath.EvalSymlinks(call.Dir); got != want {
				t.Errorf("folder = %q, want %q", got, want)
			}
			if pwd, _ := call.env("PWD"); pwd != req.Dir {
				t.Errorf("PWD = %q, want %q", pwd, req.Dir)
			}
		})
	}
}

func TestProcessOutputIsCapped(t *testing.T) {
	for _, r := range cliReviewers() {
		for _, a := range []fakeAnswer{{Spew: maxCLIOutput + 1, Hang: true}, {SpewErr: maxCLIOutput + 1}} {
			fakeCLI(t, r.Name(), fakeConfig{SignedIn: true, Review: a})
			_, err := r.Review(t.Context(), request(t))
			if err == nil || !strings.Contains(err.Error(), "more than 4 MiB") {
				t.Errorf("%s: %v", r.Name(), err)
			}
		}
	}
	// The answer file has the same limit.
	fakeCLI(t, NameCodex, fakeConfig{Review: fakeAnswer{Last: strings.Repeat("x", maxCLIOutput+1)}})
	if _, err := (codexReviewer{}).Review(t.Context(), request(t)); err == nil || !strings.Contains(err.Error(), "more than 4 MiB") {
		t.Errorf("answer file: %v", err)
	}
	// Exactly the limit is not too much.
	fakeCLI(t, NameCodex, fakeConfig{Review: fakeAnswer{Spew: maxCLIOutput}})
	if _, err := (codexReviewer{}).Review(t.Context(), request(t)); !errors.Is(err, ErrInvalidAnswer) {
		t.Errorf("4 MiB: %v", err)
	}
}

func TestProcessStartErrorNamesNoPath(t *testing.T) {
	for _, r := range cliReviewers() {
		if r.Name() == NameAntigravity {
			continue // it does not run in the folder of the request
		}
		fakeCLI(t, r.Name(), fakeConfig{SignedIn: true})
		req := request(t)
		req.Dir = filepath.Join(req.Dir, "gone")
		_, err := r.Review(t.Context(), req)
		if err == nil || strings.Contains(err.Error(), req.Dir) || !strings.Contains(err.Error(), "could not be started") {
			t.Errorf("%s: %v", r.Name(), err)
		}
	}
}

func TestNotInstalled(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CODEX_API_KEY", "k")
	t.Setenv("ANTHROPIC_API_KEY", "k")
	for _, r := range cliReviewers() {
		if a := r.Check(t.Context()); a.State != StateNotInstalled || a.Reason == "" {
			t.Errorf("%s: %+v", r.Name(), a)
		}
		if _, err := r.Review(t.Context(), request(t)); err == nil {
			t.Errorf("%s: a review without the CLI is no error", r.Name())
		}
	}
}

func TestReviewsOfTheCLIsThroughRun(t *testing.T) {
	verdicts := map[string]string{NameCodex: VerdictNeedsChanges, NameClaude: VerdictNeedsChanges, NameAntigravity: VerdictRethink}
	for name, verdict := range verdicts {
		dir := fakeCLI(t, name, fakeConfig{SignedIn: true, Review: goodAnswer(t, name)})
		r, err := Find(All(Settings{}), name)
		if err != nil {
			t.Fatal(err)
		}
		in := input
		in.Dir = t.TempDir()
		got := mustRun(t, []Reviewer{r}, in, Options{}).Reviews[0]
		if got.Status != StatusOK || got.Verdict != verdict || len(got.Findings) == 0 || got.Model == "" || got.Usage.OutputTokens == 0 {
			t.Errorf("%s: %+v", name, got)
		}
		if prompt, _ := BuildPrompt(in, nil); lastCall(t, dir).Stdin != prompt.Text {
			t.Errorf("%s got another prompt", name)
		}

		// An answer in another format is asked for once more.
		dir = fakeCLI(t, name, fakeConfig{SignedIn: true, Review: fakeAnswer{
			Last: "I like it.", Stdout: `{"is_error": false, "result": "I like it.", "response": "I like it."}`,
		}})
		got = mustRun(t, []Reviewer{r}, in, Options{}).Reviews[0]
		if got.Status != StatusInvalidAnswer || got.Answer != "I like it." {
			t.Errorf("%s: %+v", name, got)
		}
		reviews := 0
		for _, c := range calls(t, dir) {
			if c.Stdin != "" {
				reviews++
			}
		}
		if reviews != 2 {
			t.Errorf("%s was asked %d times", name, reviews)
		}
	}
}

func TestCLIMessage(t *testing.T) {
	for in, want := range map[string]string{
		"Error: it broke\nmore":                      "it broke",
		"can not read /home/me/x/y.json, sorry":      "can not read <path>, sorry",
		`in "/repo dir/sub" and (/usr/lib/z)`:        `in "<path>/sub" and (<path>)`,
		`at C:\Users\me\x.txt`:                       "at <path>",
		"see https://example.com/a/b and run /login": "see https://example.com/a/b and run /login",
		strings.Repeat("é", 1000):                    strings.Repeat("é", 1000), // Review.mask cuts it
	} {
		if got := cliMessage(in, "/repo dir"); got != want {
			t.Errorf("cliMessage(%.40q) = %q, want %q", in, got, want)
		}
	}
}

// repository is a folder with a file in it.
func repository(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A CLI reviewer gets the text alone: it starts in an empty folder of its own,
// which is gone afterwards, however the review ended.
func TestCLIStartsInAnEmptyFolder(t *testing.T) {
	good := map[string]fakeAnswer{} // read before the folder changes
	for _, r := range cliReviewers() {
		good[r.Name()] = goodAnswer(t, r.Name())
	}
	t.Chdir(repository(t)) // where the command itself runs
	for _, r := range cliReviewers() {
		for name, tc := range map[string]struct {
			answer  fakeAnswer
			timeout time.Duration
			status  string
		}{
			"good":           {good[r.Name()], 0, StatusOK},
			"failed":         {fakeAnswer{Code: 3}, 0, StatusFailed},
			"invalid answer": {fakeAnswer{Last: "Fine.", Stdout: `{"is_error": false, "result": "Fine."}`}, 0, StatusInvalidAnswer},
			"timeout":        {fakeAnswer{Hang: true}, 3 * time.Second, StatusTimeout}, // the fake has started by then, also with -race
		} {
			t.Run(r.Name()+" "+name, func(t *testing.T) {
				dir := fakeCLI(t, r.Name(), fakeConfig{SignedIn: true, Review: tc.answer})
				in := input
				in.Dir = ""
				res := mustRun(t, []Reviewer{r}, in, Options{Timeout: tc.timeout})
				if res.Reviews[0].Status != tc.status || res.Repository {
					t.Errorf("%+v", res)
				}
				call := lastCall(t, dir)
				if call.Stdin == "" {
					t.Fatal("no review was started")
				}
				if len(call.DirNames) != 0 {
					t.Errorf("the folder holds %q", call.DirNames)
				}
				if filepath.Separator == '/' && call.DirMode != 0o700 {
					t.Errorf("the folder has mode %o", call.DirMode)
				}
				if _, err := os.Stat(call.Dir); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("the folder was not removed: %v", err)
				}
				checkStartFolder(t, r.Name(), call)
			})
		}
	}
}

func TestCLIStartsInTheRepositoryWhenAllowed(t *testing.T) {
	for _, r := range cliReviewers() {
		dir := fakeCLI(t, r.Name(), fakeConfig{SignedIn: true, Review: goodAnswer(t, r.Name())})
		in := input
		in.Dir = repository(t)
		res := mustRun(t, []Reviewer{r}, in, Options{})
		if res.Reviews[0].Status != StatusOK || !res.Repository {
			t.Errorf("%s: %+v", r.Name(), res)
		}
		call := lastCall(t, dir)
		want, _ := filepath.EvalSymlinks(in.Dir)
		got, _ := filepath.EvalSymlinks(call.Dir)
		if r.Name() == NameAntigravity {
			// Never the repository: agy runs the hooks of the folder it is in.
			if got == want || len(call.DirNames) != 0 {
				t.Errorf("%s: started in %q, which holds %q", r.Name(), call.Dir, call.DirNames)
			}
			continue
		}
		if got != want {
			t.Errorf("%s: folder %q, want %q", r.Name(), got, want)
		}
		if _, err := os.Stat(filepath.Join(in.Dir, ".env")); err != nil {
			t.Errorf("%s: the repository was touched: %v", r.Name(), err)
		}
		checkStartFolder(t, r.Name(), call)
	}
}

// checkStartFolder: the folder that Codex's profile grants is the one it was
// started in.
func checkStartFolder(t *testing.T, name string, call fakeCall) {
	t.Helper()
	if name != NameCodex {
		return
	}
	i := slices.Index(call.Args, "-C")
	if i < 0 {
		t.Fatalf("no -C in %q", call.Args)
	}
	if pwd, _ := call.env("PWD"); call.Args[i+1] != pwd || filepath.Base(pwd) != filepath.Base(call.Dir) {
		t.Errorf("-C %q, started in %q", call.Args[i+1], call.Dir)
	}
	if !strings.Contains(strings.Join(call.Args, " "), `":workspace_roots"="read"`) {
		t.Errorf("the profile does not grant the folder: %q", call.Args)
	}
}

// loginCase is one way to sign a CLI in through the environment.
type loginCase struct {
	name     string
	reviewer Reviewer
	set      map[string]string // the variables of the login
	other    []string          // secrets that do not belong to it
}

// cloud is who gets the text in place of Anthropic.
func (tc loginCase) cloud() string {
	switch {
	case tc.set["CLAUDE_CODE_USE_BEDROCK"] != "", tc.set["CLAUDE_CODE_USE_MANTLE"] != "":
		return "Amazon Bedrock"
	case tc.set["CLAUDE_CODE_USE_VERTEX"] != "":
		return "Google Cloud"
	case tc.set["CLAUDE_CODE_USE_FOUNDRY"] != "":
		return "Microsoft Foundry"
	}
	return ""
}

const loginMarker = "MARKER-0341-first-value"

func loginCases() []loginCase {
	aws := []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_BEARER_TOKEN_BEDROCK", "AWS_SHARED_CREDENTIALS_FILE"}
	google := []string{"GOOGLE_APPLICATION_CREDENTIALS"}
	with := func(on string, names ...string) map[string]string {
		set := map[string]string{}
		if on != "" {
			set[on] = "1"
		}
		for _, name := range names {
			set[name] = loginMarker + "-" + name
		}
		return set
	}
	return []loginCase{
		{"codex key", codexReviewer{}, with("", "CODEX_API_KEY"), slices.Concat(aws, google)},
		{"codex access token", codexReviewer{}, with("", "CODEX_ACCESS_TOKEN"), slices.Concat(aws, google)},
		{"claude key", claudeReviewer{}, with("", "ANTHROPIC_API_KEY"), slices.Concat(aws, google)},
		{"claude bearer", claudeReviewer{}, with("", "ANTHROPIC_AUTH_TOKEN"), slices.Concat(aws, google)},
		{"claude oauth", claudeReviewer{}, with("", "CLAUDE_CODE_OAUTH_TOKEN"), slices.Concat(aws, google)},
		{"bedrock", claudeReviewer{}, with("CLAUDE_CODE_USE_BEDROCK", aws...), google},
		{"bedrock with the files of ~/.aws", claudeReviewer{}, with("CLAUDE_CODE_USE_BEDROCK"), google},
		{"mantle", claudeReviewer{}, with("CLAUDE_CODE_USE_MANTLE", aws...), google},
		{"vertex", claudeReviewer{}, with("CLAUDE_CODE_USE_VERTEX", google...), aws},
		{"foundry key", claudeReviewer{}, with("CLAUDE_CODE_USE_FOUNDRY", "ANTHROPIC_FOUNDRY_API_KEY"), slices.Concat(aws, google)},
		{"foundry token", claudeReviewer{}, with("CLAUDE_CODE_USE_FOUNDRY", "ANTHROPIC_FOUNDRY_AUTH_TOKEN"), slices.Concat(aws, google)},
	}
}

// Without a stored login a CLI keeps its own login variables, and with one
// they are removed. A cloud that is switched on stays on in both cases, with
// its credentials, as in Claude Code itself, and the notice names it. Every
// other secret is removed in both cases.
func TestLoginFromTheEnvironment(t *testing.T) {
	for _, tc := range loginCases() {
		for _, stored := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, stored login %t", tc.name, stored), func(t *testing.T) {
				dir := fakeCLI(t, tc.reviewer.Name(), fakeConfig{SignedIn: stored, Review: goodAnswer(t, tc.reviewer.Name())})
				for name, value := range tc.set {
					t.Setenv(name, value)
				}
				for _, name := range append(tc.other, "GITHUB_TOKEN") {
					t.Setenv(name, "value-of-"+name)
				}
				a := tc.reviewer.Check(t.Context())
				if !a.Ready() {
					t.Fatalf("%+v", a)
				}
				if _, err := tc.reviewer.Review(t.Context(), requestTo(t, tc.cloud())); err != nil {
					t.Fatal(err)
				}
				all := calls(t, dir)
				cloud := tc.cloud()
				kept := !stored || cloud != ""
				if strings.Contains(a.Notice, "send the text to "+cloud+", not to Anthropic itself") != (cloud != "") {
					t.Errorf("stored %t: the notice about %q: %q", stored, cloud, a.Notice)
				}
				for name, value := range tc.set {
					want := value
					if !kept {
						want = ""
					}
					if got, _ := all[len(all)-1].env(name); got != want {
						t.Errorf("the review has %s = %q, want %q", name, got, want)
					}
					if strings.Contains(a.Notice, name) != kept {
						t.Errorf("stored %t: the notice about %s: %q", stored, name, a.Notice)
					}
					// Each time Claude Code is asked first without any of them,
					// and with a cloud a second time as the review will run.
					for i, c := range all[:len(all)-1] {
						if _, ok := c.env(name); ok != (cloud != "" && i%2 == 1) {
							t.Errorf("call %d, %q, has %s: %t", i, c.Args, name, ok)
						}
					}
				}
				for _, name := range append(tc.other, "GITHUB_TOKEN") {
					if _, ok := all[len(all)-1].env(name); ok {
						t.Errorf("the review has %s", name)
					}
				}
			})
		}
	}
}

// A cloud that is switched on gets the text also with a stored login; the
// variables that sign in at Anthropic still depend on one.
func TestACloudStaysOnWithAStoredLogin(t *testing.T) {
	for _, stored := range []bool{false, true} {
		dir := fakeCLI(t, NameClaude, fakeConfig{SignedIn: stored, Review: goodAnswer(t, NameClaude)})
		t.Setenv("CLAUDE_CODE_USE_BEDROCK", "true")
		t.Setenv("AWS_ACCESS_KEY_ID", loginMarker)
		t.Setenv("ANTHROPIC_API_KEY", loginMarker+"-key")
		a := claudeReviewer{}.Check(t.Context())
		if !a.Ready() || !strings.Contains(a.Notice, "send the text to Amazon Bedrock, not to Anthropic itself") ||
			strings.Contains(a.Notice, "ANTHROPIC_API_KEY") == stored || strings.Contains(a.Notice, "no stored login") == stored {
			t.Errorf("stored %t: %+v", stored, a)
		}
		if _, err := (claudeReviewer{}).Review(t.Context(), requestTo(t, "Amazon Bedrock")); err != nil {
			t.Fatal(err)
		}
		review := lastCall(t, dir)
		if on, _ := review.env("CLAUDE_CODE_USE_BEDROCK"); on != "true" {
			t.Errorf("stored %t: the switch is %q", stored, on)
		}
		if id, _ := review.env("AWS_ACCESS_KEY_ID"); id != loginMarker {
			t.Errorf("stored %t: the credential of the cloud is %q", stored, id)
		}
		if _, ok := review.env("ANTHROPIC_API_KEY"); ok == stored {
			t.Errorf("stored %t: the key of Anthropic was kept: %t", stored, ok)
		}
	}
}

// The switch of a provider that clued does not know, and the variables of
// federation, never reach Claude Code: the text would go where no notice
// says, or a login would be reported that is not stored.
func TestUnknownSwitchesAndFederationAreRemoved(t *testing.T) {
	names := []string{
		"CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "CLAUDE_CODE_USE_GATEWAY",
		"CLAUDE_CODE_USE_A_LATER_CLOUD", "ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_ORGANIZATION_ID",
	}
	for _, stored := range []bool{false, true} {
		dir := fakeCLI(t, NameClaude, fakeConfig{SignedIn: stored, Review: goodAnswer(t, NameClaude)})
		for _, name := range names {
			t.Setenv(name, "1")
		}
		a := claudeReviewer{}.Check(t.Context())
		if a.Ready() != stored || strings.Contains(a.Notice, "not to Anthropic itself") {
			t.Errorf("stored %t: %+v", stored, a)
		}
		// Also a review that is started all the same has none of them.
		if _, err := (claudeReviewer{}).Review(t.Context(), request(t)); err != nil && stored {
			t.Fatal(err)
		}
		for _, c := range calls(t, dir) {
			for _, name := range names {
				if _, ok := c.env(name); ok {
					t.Errorf("stored %t: %q has %s", stored, c.Args, name)
				}
			}
		}
	}
}

// Claude Code is asked about its login as a review is started: with
// --restricted, which leaves the settings of the user and of the folder
// unread, and in an empty folder of its own. A cloud that only a settings
// file names is in neither, so no notice speaks of it.
func TestClaudeIsAskedAsAReviewIsStarted(t *testing.T) {
	dir := fakeCLI(t, NameClaude, fakeConfig{SignedIn: true})
	here := repository(t)
	t.Chdir(here)
	t.Setenv("CLAUDE_CODE_USE_VERTEX", "1")
	if a := (claudeReviewer{}).Check(t.Context()); !a.Ready() {
		t.Fatalf("%+v", a)
	}
	asked := calls(t, dir)
	if len(asked) != 2 {
		t.Fatalf("%d calls", len(asked))
	}
	want, _ := filepath.EvalSymlinks(here)
	for _, c := range asked {
		if !slices.Equal(c.Args, []string{"--restricted", "auth", "status"}) {
			t.Errorf("asked with %q", c.Args)
		}
		if got, _ := filepath.EvalSymlinks(c.Dir); got == want || len(c.DirNames) != 0 {
			t.Errorf("asked in %q, which holds %q", c.Dir, c.DirNames)
		}
		if _, err := os.Stat(c.Dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the folder was not removed: %v", err)
		}
	}
}

// Who gets the text is what Claude Code says with the environment of the
// review, not what the names of the variables suggest.
func TestTheNoticeNamesTheProviderThatClaudeCodeNames(t *testing.T) {
	const cloud = "not to Anthropic itself"
	for status, want := range map[string]string{
		`{"loggedIn": true, "apiProvider": "mantle"}`:     "send the text to Amazon Bedrock, " + cloud,
		`{"loggedIn": true, "apiProvider": "foundry"}`:    "send the text to Microsoft Foundry, " + cloud,
		`{"loggedIn": true, "apiProvider": "later"}`:      `send the text to the provider "later", ` + cloud,
		`{"loggedIn": true}`:                              "send the text to Google Cloud, " + cloud, // an older Claude Code: by the switch
		`{"loggedIn": true, "apiProvider": "firstParty"}`: "",                                        // the switch does nothing
	} {
		dir := fakeCLI(t, NameClaude, fakeConfig{Status: status, Review: goodAnswer(t, NameClaude)})
		t.Setenv("CLAUDE_CODE_USE_VERTEX", "1")
		t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", loginMarker)
		a := claudeReviewer{}.Check(t.Context())
		if !a.Ready() || strings.Contains(a.Notice, cloud) != (want != "") || !strings.Contains(a.Notice, want) {
			t.Errorf("%s: %+v", status, a)
		}
		provider := strings.TrimSuffix(strings.TrimPrefix(want, "send the text to "), ", "+cloud)
		if _, err := (claudeReviewer{}).Review(t.Context(), requestTo(t, provider)); err != nil {
			t.Fatal(err)
		}
		// A switch that does nothing is not passed on, and nor are its credentials.
		review := lastCall(t, dir)
		_, on := review.env("CLAUDE_CODE_USE_VERTEX")
		_, credential := review.env("GOOGLE_APPLICATION_CREDENTIALS")
		if on != (want != "") || credential != on || strings.Contains(a.Notice, "GOOGLE_APPLICATION_CREDENTIALS") != on {
			t.Errorf("%s: the switch was kept: %t, its credential: %t, notice %q", status, on, credential, a.Notice)
		}
	}
}

// A provider that Claude Code names without any variable, as a managed
// settings file could switch one on, gets the text of the review too: the
// notice names it, and its credentials are kept.
func TestAProviderWithoutAVariableIsNamed(t *testing.T) {
	for provider, want := range map[string]string{
		"bedrock": "send the text to Amazon Bedrock, not to Anthropic itself",
		"later":   `send the text to the provider "later", not to Anthropic itself`,
	} {
		dir := fakeCLI(t, NameClaude, fakeConfig{Status: `{"loggedIn": true, "apiProvider": "` + provider + `"}`, Review: goodAnswer(t, NameClaude)})
		t.Setenv("AWS_ACCESS_KEY_ID", loginMarker)
		t.Setenv("ANTHROPIC_API_KEY", loginMarker+"-key")
		a := claudeReviewer{}.Check(t.Context())
		if !a.Ready() || !strings.Contains(a.Notice, want) || strings.Contains(a.Notice, "ANTHROPIC_API_KEY") {
			t.Errorf("%s: %+v", provider, a)
		}
		named := strings.TrimSuffix(strings.TrimPrefix(want, "send the text to "), ", not to Anthropic itself")
		if _, err := (claudeReviewer{}).Review(t.Context(), requestTo(t, named)); err != nil {
			t.Fatal(err)
		}
		review := lastCall(t, dir)
		if _, ok := review.env("AWS_ACCESS_KEY_ID"); ok != (provider == "bedrock") || strings.Contains(a.Notice, "AWS_ACCESS_KEY_ID") != ok {
			t.Errorf("%s: the credential of Amazon was kept: %t, notice %q", provider, ok, a.Notice)
		}
		if _, ok := review.env("ANTHROPIC_API_KEY"); ok {
			t.Errorf("%s: the key of Anthropic was kept", provider)
		}
	}
}

// The credentials of a cloud alone are no login, and a switch that is off
// passes none.
func TestCloudCredentialsNeedTheirSwitch(t *testing.T) {
	for _, off := range []string{"", "0", "false"} {
		fakeCLI(t, NameClaude, fakeConfig{})
		t.Setenv("AWS_ACCESS_KEY_ID", loginMarker)
		t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", loginMarker)
		t.Setenv("CLAUDE_CODE_USE_BEDROCK", off)
		t.Setenv("CLAUDE_CODE_USE_VERTEX", off)
		if a := (claudeReviewer{}).Check(t.Context()); a.State != StateNoLogin {
			t.Errorf("switch %q: %+v", off, a)
		}
	}
}

// A CLI that quotes its credentials, in an answer or an error, shows none.
func TestNoValueOfALoginVariableIsShown(t *testing.T) {
	// A value that is written in another way in JSON.
	const value = loginMarker + "\"C:\\x"
	quoted, _ := json.Marshal(value)
	inJSON := string(quoted[1 : len(quoted)-1])
	nested := func(s string) []byte { raw, _ := json.Marshal(s); return raw }
	for _, tc := range loginCases() {
		name := tc.reviewer.Name()
		answer := `{"verdict": "ready", "summary": "I saw ` + inJSON + `", "findings": [], "questions": ["` + inJSON + `?"]}`
		for what, reply := range map[string]fakeAnswer{
			"answer":         {Last: answer, Stdout: `{"is_error": false, "structured_output": ` + answer + `}`},
			"invalid answer": {Last: "I saw " + value, Stdout: `{"is_error": false, "result": "I saw ` + inJSON + `"}`},
			"nested answer":  {Last: answer, Stdout: `{"is_error": false, "result": ` + string(nested(answer)) + `}`},
			"nested error": {Code: 1, Stdout: `{"type": "turn.failed", "is_error": true, "result": "x", "error": {"message": ` +
				string(nested(`{"error": {"code": "c", "message": "bad `+inJSON+`"}}`)) + `}}`},
			"error": {Code: 1, Stderr: "Error: the credential " + value + " is wrong"},
			"error in JSON": {Code: 1, Stdout: `{"type": "turn.failed", "is_error": true, "result": "bad ` + inJSON +
				`", "error": {"message": "bad ` + inJSON + `"}}`},
			"rejected": {Code: 1, Stdout: `{"type": "turn.failed", "is_error": true, "api_error_status": 401, "result": "bad ` + inJSON +
				`", "error": {"message": "status 401: ` + inJSON + `"}}`},
		} {
			t.Run(tc.name+" "+what, func(t *testing.T) {
				dir := fakeCLI(t, name, fakeConfig{Review: reply})
				for variable, v := range tc.set {
					if v != "1" {
						v = value
					}
					t.Setenv(variable, v)
				}
				res := mustRun(t, []Reviewer{tc.reviewer}, withoutRepo(), Options{})
				shown, err := json.Marshal([]any{res, tc.reviewer.Check(t.Context())})
				if err != nil {
					t.Fatal(err)
				}
				if len(tc.set) == 1 && tc.set["CLAUDE_CODE_USE_BEDROCK"] != "" {
					return // no value to look for
				}
				if strings.Contains(string(shown), "MARKER-0341") {
					t.Errorf("shown: %s", shown)
				}
				for _, c := range calls(t, dir) {
					if strings.Contains(strings.Join(c.Args, " ")+c.Stdin, "MARKER-0341") {
						t.Errorf("%q", c.Args)
					}
				}
				if what == "rejected" {
					for variable := range tc.set {
						if !strings.Contains(res.Reviews[0].Reason, variable) {
							t.Errorf("the reason does not name %s: %q", variable, res.Reviews[0].Reason)
						}
					}
				}
			})
		}
	}
}

// withoutRepo is input without a repository.
func withoutRepo() Input {
	in := input
	in.Dir = ""
	return in
}
