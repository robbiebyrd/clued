package plugin_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// apacheLicenseSHA256 is the sha256 of the verbatim Apache-2.0 text at
// https://www.apache.org/licenses/LICENSE-2.0.txt (202 lines).
const apacheLicenseSHA256 = "cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30"

// readPair reads name at the repository root and in mind-palace/ and fails
// unless both exist and are byte-equal.
func readPair(t *testing.T, name string) []byte {
	t.Helper()
	root := repoRoot(t)
	top, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatalf("root %s: %v", name, err)
	}
	mod, err := os.ReadFile(filepath.Join(root, "mind-palace", name))
	if err != nil {
		t.Fatalf("mind-palace/%s: %v", name, err)
	}
	if !bytes.Equal(top, mod) {
		t.Fatalf("%s and mind-palace/%s differ", name, name)
	}
	return top
}

// TestLicenseFilesMatch checks that the Apache-2.0 licence is the verbatim
// text and that the Go module carries a byte-identical copy (a module zip
// only holds files under the module directory).
func TestLicenseFilesMatch(t *testing.T) {
	b := readPair(t, "LICENSE")
	sum := sha256.Sum256(b)
	if got := hex.EncodeToString(sum[:]); got != apacheLicenseSHA256 {
		t.Fatalf("LICENSE sha256 = %s, want %s (the verbatim Apache-2.0 text)", got, apacheLicenseSHA256)
	}
}

func TestNoticeFiles(t *testing.T) {
	b := readPair(t, "NOTICE")
	if !strings.Contains(string(b), "Copyright 2026 Space Hippo, LC") {
		t.Fatalf("NOTICE lacks the copyright line:\n%s", b)
	}
}

// TestManifestLicense checks the SPDX id in the plugin manifest and in the
// marketplace entry.
func TestManifestLicense(t *testing.T) {
	root := repoRoot(t)
	var plugin struct {
		License string `json:"license"`
	}
	readJSON(t, filepath.Join(root, ".claude-plugin", "plugin.json"), &plugin)
	if plugin.License != "Apache-2.0" {
		t.Errorf("plugin.json license = %q, want Apache-2.0", plugin.License)
	}
	var market struct {
		Plugins []struct {
			License string `json:"license"`
		} `json:"plugins"`
	}
	readJSON(t, filepath.Join(root, ".claude-plugin", "marketplace.json"), &market)
	if len(market.Plugins) == 0 || market.Plugins[0].License != "Apache-2.0" {
		t.Errorf("marketplace.json plugins[0].license is not Apache-2.0: %+v", market.Plugins)
	}
}

// TestPluginValidateStrict runs `claude plugin validate --strict` on the
// marketplace and the plugin manifest when claude is installed (it needs
// no credentials; a throwaway CLAUDE_CONFIG_DIR keeps the user's untouched).
func TestPluginValidateStrict(t *testing.T) {
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("claude not installed")
	}
	root := repoRoot(t)
	for _, target := range []string{root, filepath.Join(root, ".claude-plugin", "plugin.json")} {
		cmd := exec.Command(claude, "plugin", "validate", target, "--strict")
		cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+t.TempDir())
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("claude plugin validate %s --strict: %v\n%s", target, err, b)
		}
	}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// TestServerImageLabels checks the OCI labels and the third-party licence
// tree of the server image.
func TestServerImageLabels(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "Dockerfile.server"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`org.opencontainers.image.licenses="Apache-2.0"`,
		`org.opencontainers.image.title="clued-server"`,
		`org.opencontainers.image.vendor="Space Hippo, LC"`,
		`/usr/share/licenses/clued-server/`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("Dockerfile.server lacks %s", want)
		}
	}
}

// TestBuildBinariesLicenses runs `build-binaries.sh --licenses`, which
// downloads go-licenses and the module's dependencies, so it is skipped
// with -short.
func TestBuildBinariesLicenses(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads go-licenses; skipped with -short")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	root := repoRoot(t)
	out := t.TempDir()
	cmd := exec.Command("/bin/bash", filepath.Join(root, "scripts", "build-binaries.sh"), "--licenses", out)
	cmd.Env = os.Environ()
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build-binaries.sh --licenses: %v\n%s", err, b)
	}
	tree := filepath.Join(out, "THIRD_PARTY_LICENSES")
	if _, err := os.Stat(filepath.Join(tree, "github.com", "robbiebyrd", "clued", "mind-palace", "LICENSE")); err != nil {
		t.Errorf("own licence missing: %v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(tree, "golang.org", "x", "*", "LICENSE"))
	if len(matches) == 0 {
		t.Errorf("no golang.org/x/*/LICENSE under %s", tree)
	}
	if _, err := os.Stat(filepath.Join(out, "THIRD_PARTY_LICENSES.tar.gz")); err != nil {
		t.Errorf("THIRD_PARTY_LICENSES.tar.gz missing: %v", err)
	}
}

// TestContributingDCO checks the contributor terms: the DCO with a Sign-off
// section, the trademark note and the private security contact.
func TestContributingDCO(t *testing.T) {
	root := repoRoot(t)
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	c := read("CONTRIBUTING.md")
	for _, want := range []string{"Developer Certificate of Origin", "\n## Sign-off\n", "git commit -s", "security@clued.cloud"} {
		if !strings.Contains(c, want) {
			t.Errorf("CONTRIBUTING.md lacks %q", want)
		}
	}
	if !strings.Contains(read("TRADEMARKS.md"), "Space Hippo, LC") {
		t.Error("TRADEMARKS.md does not name the owner")
	}
	if !strings.Contains(read("SECURITY.md"), "security@clued.cloud") {
		t.Error("SECURITY.md lacks security@clued.cloud")
	}
}

// TestCheckDCO runs scripts/check-dco.sh over a throwaway repository: a
// signed-off commit passes, one without a sign-off (or signed off by
// someone else) fails, and a bot's commit is skipped.
func TestCheckDCO(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	env := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1"}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(author, msg string) {
		t.Helper()
		name, email, _ := strings.Cut(author, " <")
		email = strings.TrimSuffix(email, ">")
		git("-c", "user.name="+name, "-c", "user.email="+email, "commit", "-q", "--allow-empty", "-m", msg)
	}
	git("init", "-q")
	commit("Base <base@example.com>", "base")
	base := git("rev-parse", "HEAD")
	check := func() result {
		return runScriptIn(t, dir, filepath.Join(repoRoot(t), "scripts", "check-dco.sh"), "", env, base, "HEAD")
	}

	commit("Ada <ada@example.com>", "signed\n\nSigned-off-by: Ada <ADA@example.com>")
	commit("dependabot[bot] <49699333+dependabot[bot]@users.noreply.github.com>", "bump")
	if r := check(); r.code != 0 {
		t.Fatalf("signed-off range failed: %+v", r)
	}
	commit("Bob <bob@example.com>", "unsigned")
	commit("Eve <eve@example.com>", "someone else's\n\nSigned-off-by: Ada <ada@example.com>")
	r := check()
	if r.code != 1 || !strings.Contains(r.stderr, "unsigned") || !strings.Contains(r.stderr, "someone else's") || strings.Contains(r.stderr, " signed\n") {
		t.Errorf("got %+v, want both unsigned commits named", r)
	}
}

// TestCopiedCodeAttribution checks the code adapted from agenthooks (MIT):
// each adapter folder holds the complete upstream licence and an UPSTREAM.md;
// every non-test Go file starts with the attribution header unless
// UPSTREAM.md lists it under "Original files"; both NOTICE files are
// byte-identical and name agenthooks.
func TestCopiedCodeAttribution(t *testing.T) {
	root := repoRoot(t)
	const header = "// Adapted from github.com/speakeasy-api/agenthooks v0.7.7 ("
	const tail = "), Copyright (c) 2026 Speakeasy, MIT licence; see LICENSE.agenthooks."
	mitParts := []string{
		"MIT License",
		"Copyright (c) 2026 Speakeasy",
		"Permission is hereby granted, free of charge, to any person obtaining a copy",
		"of this software and associated documentation files (the \"Software\"), to deal",
		"The above copyright notice and this permission notice shall be included in all",
		"THE SOFTWARE IS PROVIDED \"AS IS\", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR",
		"IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,",
		"SOFTWARE.",
	}
	headerChecked := 0
	var licence []byte
	for _, f := range []string{"", "claudecode", "codex"} {
		dir := filepath.Join(root, "mind-palace", "agenthook", f)
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		lic, err := os.ReadFile(filepath.Join(dir, "LICENSE.agenthooks"))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for _, part := range mitParts {
			if !strings.Contains(string(lic), part) {
				t.Errorf("%s/LICENSE.agenthooks lacks %q", f, part)
			}
		}
		if licence != nil && !bytes.Equal(licence, lic) {
			t.Errorf("%s/LICENSE.agenthooks differs from the other folder's", f)
		}
		licence = lic
		upB, err := os.ReadFile(filepath.Join(dir, "UPSTREAM.md"))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		up := string(upB)
		original := ""
		if _, after, ok := strings.Cut(up, "## Original files"); ok {
			original = after
		}
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range files {
			base := filepath.Base(p)
			if strings.HasSuffix(base, "_test.go") {
				continue
			}
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			first, _, _ := strings.Cut(string(b), "\n")
			if strings.HasPrefix(first, header) && strings.HasSuffix(first, tail) {
				headerChecked++
				continue
			}
			if !strings.Contains(original, "`"+base+"`") {
				t.Errorf("%s/%s lacks the attribution header and is not under \"Original files\" in UPSTREAM.md; first line: %q", f, base, first)
			}
		}
	}
	// Clued's own packages under agenthook/: header, or listed by path under
	// "Original files" in agenthook/UPSTREAM.md.
	upTop, err := os.ReadFile(filepath.Join(root, "mind-palace", "agenthook", "UPSTREAM.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, origTop, _ := strings.Cut(string(upTop), "## Original files")
	for _, sub := range []string{"adapters", "agenthooktest"} {
		files, _ := filepath.Glob(filepath.Join(root, "mind-palace", "agenthook", sub, "*.go"))
		if len(files) == 0 {
			t.Errorf("no Go files under agenthook/%s", sub)
		}
		for _, p := range files {
			base := filepath.Base(p)
			if strings.HasSuffix(base, "_test.go") {
				continue
			}
			b, _ := os.ReadFile(p)
			first, _, _ := strings.Cut(string(b), "\n")
			if strings.HasPrefix(first, header) && strings.HasSuffix(first, tail) {
				continue
			}
			if !strings.Contains(origTop, "`"+sub+"/"+base+"`") {
				t.Errorf("agenthook/%s/%s lacks the header and is not under \"Original files\" in agenthook/UPSTREAM.md", sub, base)
			}
		}
	}
	if headerChecked == 0 {
		t.Fatal("no file was checked for the attribution header")
	}
	n := readPair(t, "NOTICE") // fails unless byte-identical
	if !strings.Contains(string(n), "agenthooks v0.7.7") || !strings.Contains(string(n), "Speakeasy") {
		t.Errorf("NOTICE does not name agenthooks:\n%s", n)
	}
}
