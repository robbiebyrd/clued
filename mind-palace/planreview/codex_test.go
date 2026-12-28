package planreview

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCodexGoodAnswer(t *testing.T) {
	dir := fakeCLI(t, NameCodex, fakeConfig{Review: goodAnswer(t, NameCodex)})
	r := codexReviewer{Settings{Models: map[string]string{NameCodex: "configured"}}}
	req := request(t)
	answer, err := r.Review(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if answer.Model != "configured" || answer.Verdict != VerdictNeedsChanges || len(answer.Findings) == 0 {
		t.Errorf("%+v", answer)
	}
	// 78,386 tokens in, of which 57,040 were cached.
	if want := (Usage{InputTokens: 21346, CacheReadInputTokens: 57040, OutputTokens: 719}); answer.Usage != want {
		t.Errorf("usage = %+v, want %+v", answer.Usage, want)
	}

	call := lastCall(t, dir)
	args := slices.Clone(call.Args)
	if i := slices.Index(args, "-C"); i < 0 || args[i+1] != req.Dir {
		t.Errorf("-C does not name the start folder: %q", args)
	} else {
		args[i+1] = "<folder>"
	}
	for _, flag := range []string{"--output-schema", "-o"} {
		i := slices.Index(args, flag)
		if i < 0 {
			t.Fatalf("no %s in %q", flag, args)
		}
		if filepath.Dir(args[i+1]) != call.TempDir {
			t.Errorf("%s is not in the private folder", flag)
		}
		args[i+1] = "<file>"
	}
	want := []string{
		"exec", "-", "--ephemeral", "--ignore-user-config",
		"--disable", "hooks", "--disable", "apps", "--disable", "plugins", "--disable", "remote_plugin",
		"-c", `approval_policy="never"`, "-c", `shell_environment_policy.inherit="core"`,
		"-c", `default_permissions="clued-review"`,
		"-c", `permissions.clued-review.filesystem={":minimal"="read",":workspace_roots"="read"}`,
		"-c", `permissions.clued-review.network={enabled=false}`,
		"-C", "<folder>", "--skip-git-repo-check", "--model", "configured", "--json",
		"--output-schema", "<file>", "-o", "<file>",
	}
	if !slices.Equal(args, want) {
		t.Errorf("arguments\n got %q\nwant %q", args, want)
	}
	// The --sandbox flag wins over the permission profile, and its read-only
	// mode reads every file (testdata/README.md).
	if slices.Contains(args, "--sandbox") || slices.Contains(args, "-s") {
		t.Errorf("--sandbox is passed: %q", args)
	}
	// Before the review, the profile was tried on a file in a folder and on
	// one beside it, with the settings of the review.
	var probes [][]string
	for _, c := range calls(t, dir) {
		if len(c.Args) > 0 && c.Args[0] == "sandbox" {
			probes = append(probes, c.Args)
		}
	}
	if len(probes) != 2 {
		t.Fatalf("%d probes: %q", len(probes), probes)
	}
	for _, probe := range probes {
		head := []string{
			"sandbox", "-P", "clued-review",
			"-c", `permissions.clued-review.filesystem={":minimal"="read",":workspace_roots"="read"}`,
			"-c", `permissions.clued-review.network={enabled=false}`,
			"-C",
		}
		if len(probe) < len(head)+3 || !slices.Equal(probe[:len(head)], head) || probe[len(head)+1] != "--" {
			t.Errorf("probe %q", probe)
		}
	}
	if call.Schema != string(Schema()) {
		t.Errorf("schema = %q", call.Schema)
	}
	if filepath.Separator == '/' && call.SchemaMode != 0o700 {
		t.Errorf("the folder has mode %o", call.SchemaMode)
	}
	if _, err := os.Stat(call.TempDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder was not removed: %v", err)
	}
}

func TestCodexCacheWritesAreTakenOutOfTheInput(t *testing.T) {
	u := codexUsage{Input: 100, CacheRead: 60, CacheWrite: 30, Output: 5}.usage()
	if want := (Usage{InputTokens: 10, CacheReadInputTokens: 60, CacheWriteInputTokens: 30, OutputTokens: 5}); u != want {
		t.Errorf("%+v", u)
	}
	if u := (codexUsage{Input: 1, CacheRead: 60}).usage(); u.InputTokens != 0 {
		t.Errorf("negative input: %+v", u)
	}
}

func TestCodexErrors(t *testing.T) {
	failed := func(message string) fakeAnswer {
		return fakeAnswer{Code: 1, Stdout: `{"type":"turn.failed","error":{"message":"` + message + `"}}` + "\n"}
	}
	for name, tc := range map[string]struct {
		answer fakeAnswer
		is     error // nil for a plain error
		want   []string
	}{
		"no login":        {fakeAnswer{Code: 1, Stderr: fixture(t, "codex/no-login.stderr.txt")}, ErrUnauthorized, []string{"codex login"}},
		"rejected key":    {fakeAnswer{Code: 1, Stdout: fixture(t, "codex/invalid-key.jsonl")}, ErrUnauthorized, []string{"codex login"}},
		"rejected, plain": {fakeAnswer{Code: 1, Stderr: fixture(t, "codex/invalid-key.stderr.txt")}, ErrUnauthorized, []string{"codex login"}},
		"unknown model":   {fakeAnswer{Code: 1, Stdout: fixture(t, "codex/unknown-model.jsonl")}, nil, []string{"no-such-model-tryout", "not supported"}},
		"schema refused":  {fakeAnswer{Code: 1, Stdout: fixture(t, "codex/schema-refused.jsonl")}, nil, []string{"Invalid schema"}},
		"no repository":   {fakeAnswer{Code: 1, Stderr: fixture(t, "codex/not-a-repository.stderr.txt")}, nil, []string{"Not inside a trusted directory"}},
		"usage limit":     {failed("You've hit your usage limit. Try again at 10:00."), ErrRateLimited, []string{"10:00"}},
		"429":             {failed("exceeded retry limit, last status: 429 Too Many Requests"), ErrRateLimited, nil},
		"too large":       {failed("Codex ran out of room in the model's context window."), ErrTooLarge, nil},
		"content filter":  {failed("Incomplete response returned, reason: content_filter"), ErrRefused, nil},
		"nothing said":    {fakeAnswer{Code: 3}, nil, []string{"exit 3"}},
		"invalid answer":  {fakeAnswer{Stdout: fixture(t, "codex/good.jsonl"), Last: "Fine."}, ErrInvalidAnswer, nil},
		"empty answer":    {fakeAnswer{}, ErrInvalidAnswer, nil},
	} {
		t.Run(name, func(t *testing.T) {
			fakeCLI(t, NameCodex, fakeConfig{Review: tc.answer})
			answer, err := codexReviewer{}.Review(t.Context(), request(t))
			checkCLIError(t, err, tc.is, tc.want)
			if answer.Model != codexDefaultModel {
				t.Errorf("model = %q", answer.Model)
			}
			if name == "invalid answer" && answer.Usage.OutputTokens != 719 {
				t.Errorf("usage = %+v", answer.Usage)
			}
		})
	}
}

// checkCLIError checks the kind and the text of an error of an adapter.
func checkCLIError(t *testing.T, err, is error, want []string) {
	t.Helper()
	if err == nil {
		t.Fatal("no error")
	}
	for _, known := range []error{ErrRefused, ErrUnauthorized, ErrRateLimited, ErrTooLarge, ErrInvalidAnswer} {
		if errors.Is(err, known) != (known == is) {
			t.Errorf("%v: errors.Is(%v) = %t", err, known, known != is)
		}
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("%q does not say %q", err, w)
		}
	}
	for _, never := range []string{"the prompt", "<scratch>", "API key provided", "@", os.TempDir()} {
		if strings.Contains(err.Error(), never) {
			t.Errorf("%q says %q", err, never)
		}
	}
}

func TestCodexCheck(t *testing.T) {
	dir := fakeCLI(t, NameCodex, fakeConfig{SignedIn: true})
	if a := (codexReviewer{}).Check(t.Context()); !a.Ready() {
		t.Errorf("signed in: %+v", a)
	}
	if args := calls(t, dir)[0].Args; !slices.Equal(args, []string{"login", "status"}) {
		t.Errorf("arguments = %q", args)
	}
	fakeCLI(t, NameCodex, fakeConfig{})
	if a := (codexReviewer{}).Check(t.Context()); a.State != StateNoLogin || a.Fix != "codex login" || a.Reason == "" {
		t.Errorf("not signed in: %+v", a)
	}
	t.Setenv("CODEX_API_KEY", "a-key")
	if a := (codexReviewer{}).Check(t.Context()); !a.Ready() {
		t.Errorf("with CODEX_API_KEY: %+v", a)
	}
	if a := (codexReviewer{}).Check(t.Context()); !strings.Contains(a.Notice, "every file in it") {
		t.Errorf("the notice does not say what Codex can read: %q", a.Notice)
	}
}

// With a login the key would be one more secret in the reviewer's hands, and
// perhaps another account than the user means.
func TestCodexKeyIsRemovedWhenThereIsALogin(t *testing.T) {
	for signedIn, want := range map[bool]bool{true: false, false: true} {
		dir := fakeCLI(t, NameCodex, fakeConfig{SignedIn: signedIn, Review: goodAnswer(t, NameCodex)})
		t.Setenv("CODEX_API_KEY", "a-key")
		if _, err := (codexReviewer{}).Review(t.Context(), request(t)); err != nil {
			t.Fatal(err)
		}
		if _, has := lastCall(t, dir).env("CODEX_API_KEY"); has != want {
			t.Errorf("signed in %v: the child has the key: %v", signedIn, has)
		}
	}
}

// When the login can not be asked for, nothing says that the key is what the
// user means to use: no review, and not ready.
func TestCodexFailsClosedWhenTheLoginIsUnknown(t *testing.T) {
	dir := fakeCLI(t, NameCodex, fakeConfig{StatusSpew: maxCLIOutput + 1, Review: goodAnswer(t, NameCodex)})
	t.Setenv("CODEX_API_KEY", "a-key")
	if a := (codexReviewer{}).Check(t.Context()); a.Ready() || a.State != StateNoLogin {
		t.Errorf("check: %+v", a)
	}
	if _, err := (codexReviewer{}).Review(t.Context(), request(t)); err == nil {
		t.Error("a review ran")
	}
	if args := lastCall(t, dir).Args; !slices.Equal(args, []string{"login", "status"}) {
		t.Errorf("the last call was %q", args)
	}
}

func TestCodexFolders(t *testing.T) {
	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	write := func(content string, parts ...string) string {
		t.Helper()
		path := filepath.Join(append([]string{root}, parts...)...)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o700)); err != nil {
			t.Fatal(err)
		}
		return path
	}
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("USERPROFILE", filepath.Join(root, "home"))
	t.Setenv("CODEX_HOME", "")

	// The package as Codex installs itself: rg and bwrap are beside bin/.
	packaged := write("", "pkg", "bin", "codex")
	write("{}", "pkg", "codex-package.json")
	// From npm: a launcher, and the same package in a folder beside it.
	launcher := write("", "npm", "node_modules", "@openai", "codex", "bin", "codex.js")
	write(`{"name": "@openai/codex"}`, "npm", "node_modules", "@openai", "codex", "package.json")
	write("{}", "npm", "node_modules", "@openai", "codex-linux-x64", "vendor", "a-triple", "codex-package.json")
	// Another package with a program of that name.
	other := write("", "other", "node_modules", "@else", "codex", "bin", "codex.js")
	write(`{"name": "@else/codex"}`, "other", "node_modules", "@else", "codex", "package.json")
	write("{}", "other", "node_modules", "@else", "codex-linux-x64", "vendor", "a-triple", "codex-package.json")
	// A folder of programs: nothing says that it holds Codex alone.
	plain := write("", "tools", "bin", "codex")
	// Packages in folders that hold more than Codex.
	withLogin := write("", "state", "bin", "codex")
	write("{}", "state", "codex-package.json")
	write("{}", "state", "auth.json")
	asHome := write("", "home", "bin", "codex")
	write("{}", "home", "codex-package.json")
	asCodexHome := write("", "home", ".codex", "bin", "codex")
	write("{}", "home", ".codex", "codex-package.json")

	for _, tc := range []struct {
		name, program string
		want          []string
	}{
		{"the package", packaged, []string{filepath.Join(root, "pkg")}},
		{"from npm", launcher, []string{filepath.Join(root, "npm", "node_modules", "@openai", "codex-linux-x64", "vendor", "a-triple")}},
		{"another package of that name", other, nil},
		{"a folder of programs", plain, nil},
		{"a package with a login in it", withLogin, nil},
		{"the home folder", asHome, nil},
		{"Codex's own folder", asCodexHome, nil},
		{"no program", filepath.Join(root, "missing", "codex"), nil},
	} {
		if got := codexFolders(tc.program); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(packaged, link); err == nil {
		if got, want := codexFolders(link), []string{filepath.Join(root, "pkg")}; !slices.Equal(got, want) {
			t.Errorf("a link: %q, want %q", got, want)
		}
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	}
}

// A Codex that does not know the profile would read every file of the
// user's, so the review does not start unless the profile was seen to hold.
func TestCodexIsNotStartedWhenItsReadsAreNotConfined(t *testing.T) {
	for _, sandbox := range []string{"open", "broken", "none"} {
		dir := fakeCLI(t, NameCodex, fakeConfig{SignedIn: true, Sandbox: sandbox, Review: goodAnswer(t, NameCodex)})
		_, err := codexReviewer{}.Review(t.Context(), request(t))
		if !errors.Is(err, errNotConfined) {
			t.Errorf("%s: err = %v", sandbox, err)
		}
		for _, c := range calls(t, dir) {
			if len(c.Args) > 0 && c.Args[0] == "exec" {
				t.Errorf("%s: Codex was started: %q", sandbox, c.Args)
			}
		}
	}
}

func TestCodexPermissions(t *testing.T) {
	for _, tc := range []struct {
		folders []string
		want    string
	}{
		{nil, `{":minimal"="read",":workspace_roots"="read"}`},
		{[]string{"/opt/codex", "/opt/other"}, `{":minimal"="read",":workspace_roots"="read","/opt/codex"="read","/opt/other"="read"}`},
		{[]string{`C:\Program Files\codex "x"`}, `{":minimal"="read",":workspace_roots"="read","C:\\Program Files\\codex \"x\""="read"}`},
		// TOML has no escape that Go and Codex are sure to agree on here.
		{[]string{"/opt/co\ndex"}, `{":minimal"="read",":workspace_roots"="read"}`},
	} {
		if got := codexFilesystem(tc.folders); got != tc.want {
			t.Errorf("%q: %s, want %s", tc.folders, got, tc.want)
		}
	}
}

func TestCodexNoticeSaysWhatItCanRead(t *testing.T) {
	fakeCLI(t, NameCodex, fakeConfig{SignedIn: true})
	notice := codexReviewer{}.Check(t.Context()).Notice
	for _, want := range []string{"every file in it", "git ignores", "plan file", "OpenAI", "outside", "before each review", "empty folder", "--repository"} {
		if !strings.Contains(notice, want) {
			t.Errorf("no %q in %q", want, notice)
		}
	}
	if strings.Contains(notice, "any file that you can read") {
		t.Errorf("the notice still says that Codex reads everything: %q", notice)
	}
}

// started are the arguments of the reviews that the fake was started for.
func started(t *testing.T, dir string) [][]string {
	t.Helper()
	var out [][]string
	for _, c := range calls(t, dir) {
		if len(c.Args) > 0 && c.Args[0] == "exec" {
			out = append(out, c.Args)
		}
	}
	return out
}

// The check tries the confinement, so that a list of the reviewers does not
// call one ready that would not be started.
func TestCodexCheckTriesTheConfinement(t *testing.T) {
	for _, sandbox := range []string{"open", "broken", "none"} {
		dir := fakeCLI(t, NameCodex, fakeConfig{SignedIn: true, Sandbox: sandbox})
		a := codexReviewer{}.Check(t.Context())
		if a.State != StateNotConfined || a.Ready() || a.Reason == "" || a.Notice == "" {
			t.Errorf("%s: %+v", sandbox, a)
		}
		for _, want := range []string{"pdate Codex", NameOpenAI, "--unconfined", "every file"} {
			if !strings.Contains(a.Fix, want) {
				t.Errorf("%s: no %q in the fix %q", sandbox, want, a.Fix)
			}
		}
		if got := started(t, dir); len(got) != 0 {
			t.Errorf("%s: a model was asked: %q", sandbox, got)
		}
		// The fix is a text and no command.
		if why := a.why(); strings.Contains(why, "run `") || !strings.Contains(why, a.Fix) {
			t.Errorf("%s: %q", sandbox, why)
		}
	}
	fakeCLI(t, NameCodex, fakeConfig{Sandbox: "open"})
	if a := (codexReviewer{}).Check(t.Context()); a.State != StateNoLogin {
		t.Errorf("not signed in and not confined: %+v", a)
	}
}

func TestCodexUnconfined(t *testing.T) {
	in := input
	in.Dir = ""
	for _, tc := range []struct {
		sandbox     string
		unconfined  bool
		run, warned bool
	}{
		{"open", false, false, false},
		{"broken", false, false, false},
		{"none", false, false, false},
		{"open", true, true, true},
		{"broken", true, true, true},
		{"none", true, true, true},
		// Where the try holds the flag changes nothing.
		{"", true, true, false},
		{"", false, true, false},
	} {
		dir := fakeCLI(t, NameCodex, fakeConfig{SignedIn: true, Sandbox: tc.sandbox, Review: goodAnswer(t, NameCodex)})
		r := mustRun(t, []Reviewer{codexReviewer{}}, in, Options{Unconfined: tc.unconfined}).Reviews[0]
		runs := started(t, dir)
		if (r.Status == StatusOK) != tc.run || (len(runs) == 1) != tc.run {
			t.Errorf("%+v: %d runs, %+v", tc, len(runs), r)
			continue
		}
		if (r.Warning != "") != tc.warned || tc.warned && !strings.Contains(r.Warning, "every file") {
			t.Errorf("%+v: warning %q", tc, r.Warning)
		}
		if !tc.run {
			if !strings.Contains(r.Reason, "--unconfined") {
				t.Errorf("%+v: reason %q", tc, r.Reason)
			}
			continue
		}
		args := strings.Join(runs[0], " ")
		if strings.Contains(args, "--sandbox read-only") != tc.warned || strings.Contains(args, "permissions") == tc.warned {
			t.Errorf("%+v: arguments %q", tc, args)
		}
		if tc.warned && lastCall(t, dir).DirNames != nil {
			t.Errorf("%+v: not started in an empty folder", tc)
		}
	}
}

// The warning stands beside a failure and an invalid answer too: Codex ran.
func TestCodexUnconfinedWarnsWhateverCameOfIt(t *testing.T) {
	for _, answer := range []fakeAnswer{{Code: 3}, {Last: "Fine."}} {
		fakeCLI(t, NameCodex, fakeConfig{SignedIn: true, Sandbox: "open", Review: answer})
		r := mustRun(t, []Reviewer{codexReviewer{}}, input, Options{Unconfined: true}).Reviews[0]
		if r.Status == StatusOK || r.Warning == "" {
			t.Errorf("%+v", r)
		}
	}
}

// Only the state that the flag is about is passed over.
func TestUnconfinedMakesNoOtherReviewerReady(t *testing.T) {
	for _, state := range []string{StateNoLogin, StateNotInstalled, StateNoKey} {
		f := &fake{name: NameCodex, review: good, check: func() Availability { return Availability{State: state} }}
		if r := mustRun(t, []Reviewer{f}, input, Options{Unconfined: true}).Reviews[0]; r.Status != StatusFailed || len(f.calls()) != 0 {
			t.Errorf("%s: %+v", state, r)
		}
	}
}
