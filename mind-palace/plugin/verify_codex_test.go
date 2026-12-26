package plugin_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestVerifyCodexNeedsCodex runs scripts/verify-codex.sh without Codex: it
// stops before it makes anything, with exit code 3.
func TestVerifyCodexNeedsCodex(t *testing.T) {
	env := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin"}
	r := runScript(t, filepath.Join(repoRoot(t), "scripts", "verify-codex.sh"), "", env, "--codex", "no-such-codex")
	if r.code != 3 || !strings.Contains(r.stderr, "codex not found") || r.stdout != "" {
		t.Fatalf("want exit code 3 and the cause: %+v", r)
	}
}

// TestVerifyCodexLive runs the check with the real Codex and a stand-in for
// the model. CI has no Codex, so it runs only when CLUED_VERIFY_CODEX=1.
func TestVerifyCodexLive(t *testing.T) {
	if os.Getenv("CLUED_VERIFY_CODEX") != "1" {
		t.Skip("set CLUED_VERIFY_CODEX=1 to run the real Codex")
	}
	args := []string{filepath.Join(repoRoot(t), "scripts", "verify-codex.sh")}
	if uri := os.Getenv("MIND_PALACE_TEST_MONGODB_URI"); uri != "" {
		args = append(args, "--mongo", uri)
	}
	out, err := exec.Command("/bin/bash", args...).CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 3 {
		t.Skipf("something is missing: %s", out)
	}
	if err != nil {
		t.Fatalf("verify-codex.sh: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}
