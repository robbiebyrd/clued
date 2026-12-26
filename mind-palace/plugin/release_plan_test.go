package plugin_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The release job leaves a push to a later one only when the later one starts
// a release run too: a push to the documents, the stories or the extension
// does not, and neither does the job's own version bump.
func TestReleasePlanTellsWhatALaterPushReleases(t *testing.T) {
	root, repo := repoRoot(t), t.TempDir()
	write := func(path, text string) {
		t.Helper()
		path = filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	for _, path := range []string{"scripts/release-plan.sh", ".github/workflows/mind-palace.yml"} {
		text, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		write(path, string(text))
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "pushed")
	env := []string{"HOME=" + repo, "PATH=" + os.Getenv("PATH")}
	for _, c := range []struct {
		path  string
		later bool
	}{
		{"docs/stories/0001-a.md", false},
		{"README.md", false},
		{"vscode-extension/package.json", false},
		{".github/workflows/docs.yml", false},
		{"docs/skills/a.md", false},
		{".claude-plugin/plugin.json", false},
		{".claude-plugin/marketplace.json", false},
		{"plugin.json", false},
		{".agents/plugins/marketplace.json", false},
		{"mind-palace/cli/a.go", true},
		{"mind-palace/plugin.json", true},
		{"hooks/lib/a.sh", true},
		{"skills/a/SKILL.md", true},
		{"scripts/clued", true},
		{"Dockerfile.server", true},
		{".mcp.json", true},
		{".github/workflows/mind-palace.yml", true},
	} {
		pushed := git("rev-parse", "HEAD")
		write(c.path, "changed after the push\n"+c.path)
		if c.path == ".github/workflows/mind-palace.yml" {
			text, _ := os.ReadFile(filepath.Join(root, c.path))
			write(c.path, string(text)+"\n# changed\n")
		}
		git("add", "-A")
		git("commit", "-qm", "later")
		r := runScript(t, filepath.Join(repo, "scripts/release-plan.sh"), "", env, "--later", pushed)
		if want := map[bool]string{true: "yes", false: "no"}[c.later]; r.code != 0 || strings.TrimSpace(r.stdout) != want {
			t.Errorf("%s changed: %q, code %d, want %q\n%s", c.path, r.stdout, r.code, want, r.stderr)
		}
	}
	if r := runScript(t, filepath.Join(repo, "scripts/release-plan.sh"), "", env, "--later", "no-such-commit"); r.code == 0 {
		t.Errorf("an unknown commit: code 0, %q", r.stdout)
	}
	write(".github/workflows/mind-palace.yml", "on: push\n")
	if r := runScript(t, filepath.Join(repo, "scripts/release-plan.sh"), "", env, "--later", "HEAD"); r.code == 0 {
		t.Errorf("a workflow without paths: code 0, %q", r.stdout)
	}
}
