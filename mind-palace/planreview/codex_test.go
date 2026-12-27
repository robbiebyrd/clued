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
	answer, err := r.Review(t.Context(), request(t))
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
	program, err := filepath.EvalSymlinks(filepath.Join(dir, NameCodex))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"exec", "-", "--ephemeral", "--ignore-user-config",
		"--disable", "hooks", "--disable", "apps", "--disable", "plugins", "--disable", "remote_plugin",
		"-c", `approval_policy="never"`, "-c", `shell_environment_policy.inherit="core"`,
		"-c", `default_permissions="clued-review"`,
		"-c", `permissions.clued-review.filesystem={":minimal"="read",":workspace_roots"="read",` + tomlString(filepath.Dir(program)) + `="read"}`,
		"-c", `permissions.clued-review.network={enabled=false}`,
		"--skip-git-repo-check", "--model", "configured", "--json",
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
	if args := lastCall(t, dir).Args; !slices.Equal(args, []string{"login", "status"}) {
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

func TestCodexFolder(t *testing.T) {
	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	write := func(parts ...string) string {
		t.Helper()
		path := filepath.Join(append([]string{root}, parts...)...)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, nil, 0o700)); err != nil {
			t.Fatal(err)
		}
		return path
	}
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("USERPROFILE", filepath.Join(root, "home"))
	t.Setenv("CODEX_HOME", "")

	// The package as Codex installs itself: rg and bwrap are beside bin/.
	packaged := write("pkg", "bin", "codex")
	write("pkg", "codex-package.json")
	// A folder of programs.
	plain := write("tools", "bin", "codex")
	// A link, as an installer leaves it on PATH.
	link := filepath.Join(root, "link")
	if err := os.Symlink(packaged, link); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	// Folders that hold more than programs.
	inHome := write("home", "codex")
	withLogin := write("state", "codex")
	write("state", "auth.json")
	inCodexHome := write("home", ".codex", "codex")

	for _, tc := range []struct{ name, program, want string }{
		{"the package", packaged, filepath.Join(root, "pkg")},
		{"a folder of programs", plain, filepath.Join(root, "tools", "bin")},
		{"the home folder", inHome, ""},
		{"a folder with a login in it", withLogin, ""},
		{"Codex's own folder", inCodexHome, ""},
		{"a folder that the home folder is in", write("codex"), ""},
		{"no program", filepath.Join(root, "missing", "codex"), ""},
	} {
		if got := codexFolder(tc.program); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	if runtime.GOOS != "windows" {
		if got, want := codexFolder(link), filepath.Join(root, "pkg"); got != want {
			t.Errorf("a link: %q, want %q", got, want)
		}
	}
}

func TestCodexPermissions(t *testing.T) {
	for _, tc := range []struct{ folder, want string }{
		{"", `{":minimal"="read",":workspace_roots"="read"}`},
		{"/opt/codex", `{":minimal"="read",":workspace_roots"="read","/opt/codex"="read"}`},
		{`C:\Program Files\codex "x"`, `{":minimal"="read",":workspace_roots"="read","C:\\Program Files\\codex \"x\""="read"}`},
		// TOML has no escape that Go and Codex are sure to agree on here.
		{"/opt/co\ndex", `{":minimal"="read",":workspace_roots"="read"}`},
	} {
		if got := codexFilesystem(tc.folder); got != tc.want {
			t.Errorf("%q: %s, want %s", tc.folder, got, tc.want)
		}
	}
}

func TestCodexNoticeSaysWhatItCanRead(t *testing.T) {
	fakeCLI(t, NameCodex, fakeConfig{SignedIn: true})
	notice := codexReviewer{}.Check(t.Context()).Notice
	for _, want := range []string{"every file in it", "plan file", "OpenAI", "outside"} {
		if !strings.Contains(notice, want) {
			t.Errorf("no %q in %q", want, notice)
		}
	}
	if strings.Contains(notice, "any file that you can read") {
		t.Errorf("the notice still says that Codex reads everything: %q", notice)
	}
}
