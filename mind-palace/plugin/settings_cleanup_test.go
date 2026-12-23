package plugin_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// hooks/settings-cleanup is what hooks/uninstall and the clued-uninstall
// skill run to take clued's status line and hook mirror out of settings.json.

const userHookSettings = `"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"/usr/local/bin/mine"}]}]}`

// installedSettings seeds a settings.json with seed, then has register-hooks
// add clued's status line and settings mirror to it, as a real setup does.
func installedSettings(t *testing.T, seed string) (home, cfg string, env []string) {
	t.Helper()
	requireJq(t)
	home = t.TempDir()
	cfg = filepath.Join(home, "claude-config")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	writeCluedConfig(t, home, true)
	env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLAUDE_CONFIG_DIR=" + cfg}
	if r := runScript(t, hook(t, "register-hooks"), "", env, "--settings", "--quiet"); r.code != 0 {
		t.Fatalf("register-hooks: %+v", r)
	}
	if s := readSettings(t, cfg); !strings.Contains(s, "clued-hook") || !strings.Contains(s, "hook status") {
		t.Fatalf("nothing installed: %s", s)
	}
	return home, cfg, env
}

func TestSettingsCleanupRestoresTheStatusLineAndRemovesTheMirror(t *testing.T) {
	home, cfg, env := installedSettings(t, `{"model":"m","statusLine":{"type":"command","command":"my-line --x"},`+userHookSettings+`}`)
	// The settings file is a link into a dotfiles checkout.
	path := filepath.Join(cfg, "settings.json")
	target := filepath.Join(home, "dotfiles-settings.json")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}

	r := runScript(t, hook(t, "settings-cleanup"), "", env)
	want := "clued: status line restored\nclued: removed clued hooks from " + path + "\n"
	if r.code != 0 || r.stdout != want {
		t.Fatalf("settings-cleanup: %+v, want stdout %q", r, want)
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("settings.json is no longer a link (%v)", err)
	}
	if fi, err := os.Stat(target); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode not kept: %v %v", fi.Mode(), err)
	}
	s := settingsHooks(t, cfg)
	if got := identities(s); len(got) != 1 || len(got["PreToolUse"]) != 1 || got["PreToolUse"][0] != "/usr/local/bin/mine" {
		t.Errorf("hooks after cleanup = %v, want only the user's", got)
	}
	var doc struct {
		Model      string `json:"model"`
		StatusLine struct {
			Command string `json:"command"`
		} `json:"statusLine"`
	}
	readJSON(t, path, &doc)
	if doc.StatusLine.Command != "my-line --x" || doc.Model != "m" {
		t.Errorf("settings = %+v", doc)
	}
	if _, err := os.Stat(dataPath(home, "statusline.json")); !os.IsNotExist(err) {
		t.Error("statusline.json kept")
	}

	// A second run finds nothing to do.
	before := readSettings(t, cfg)
	if r := runScript(t, hook(t, "settings-cleanup"), "", env); r.code != 0 || r.stdout != "" || r.stderr != "" {
		t.Errorf("second run: %+v", r)
	}
	if after := readSettings(t, cfg); after != before {
		t.Errorf("second run changed settings:\n%s", after)
	}
}

func TestSettingsCleanupDeletesAStatusLineThatReplacedNothing(t *testing.T) {
	_, cfg, env := installedSettings(t, `{"model":"m"}`)
	if r := runScript(t, hook(t, "settings-cleanup"), "", env); r.code != 0 || !strings.Contains(r.stdout, "status line restored") {
		t.Fatalf("settings-cleanup: %+v", r)
	}
	s := readSettings(t, cfg)
	if strings.Contains(s, "statusLine") || strings.Contains(s, "hooks") || !strings.Contains(s, `"model"`) {
		t.Errorf("settings = %s", s)
	}
}

func TestSettingsCleanupLeavesAUsersSettingsAlone(t *testing.T) {
	requireJq(t)
	for name, seed := range map[string]string{
		// Laid out as jq (and Claude Code) write it: a rewrite of any other
		// layout counts as a change.
		"own status line and hooks": `{
  "statusLine": {
    "type": "command",
    "command": "my-line"
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "/usr/local/bin/mine"
          }
        ]
      }
    ]
  }
}
`,
		"not JSON": "{not json",
		// Not laid out as jq writes it: a rewrite would change the bytes.
		"compact, no hooks":    `{"model":"m","permissions":{"allow":["Bash(ls)"]}}`,
		"compact, user hooks":  `{` + userHookSettings + `}`,
		"compact, empty hooks": `{"hooks":{"Stop":[]}}`,
		"no trailing newline":  "{\n  \"model\": \"m\"\n}",
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			cfg := filepath.Join(home, ".claude")
			if err := os.MkdirAll(cfg, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(seed), 0o600); err != nil {
				t.Fatal(err)
			}
			r := runScript(t, hook(t, "settings-cleanup"), "", []string{"HOME=" + home, "PATH=/usr/bin:/bin"})
			if r.code != 0 || r.stdout != "" {
				t.Errorf("settings-cleanup: %+v", r)
			}
			if got := readSettings(t, cfg); got != seed {
				t.Errorf("settings changed: %s", got)
			}
		})
	}
}

func TestSettingsCleanupWithoutJqSaysSo(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".claude")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"statusLine":{"command":"/x/scripts/clued hook status"}}`
	if err := os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	for _, name := range []string{"bash", "dirname"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	r := runScript(t, hook(t, "settings-cleanup"), "", []string{"HOME=" + home, "PATH=" + bin})
	if r.code != 0 || r.stdout != "" || !strings.Contains(r.stderr, "jq not found") {
		t.Errorf("settings-cleanup: %+v", r)
	}
	if got := readSettings(t, cfg); got != seed {
		t.Errorf("settings changed: %s", got)
	}
}

// A status line that cannot be written back keeps the record of the command
// it replaced, and is not reported as restored.
func TestSettingsCleanupKeepsTheRecordWhenTheWriteFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	home, cfg, env := installedSettings(t, `{"statusLine":{"type":"command","command":"my-line"}}`)
	before := readSettings(t, cfg)
	// No temp file can be made next to settings.json.
	if err := os.Chmod(cfg, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfg, 0o700) })

	r := runScript(t, hook(t, "settings-cleanup"), "", env)
	if r.code != 0 || r.stdout != "" || !strings.Contains(r.stderr, "status line was not restored") {
		t.Errorf("settings-cleanup: %+v", r)
	}
	if got := readSettings(t, cfg); got != before {
		t.Errorf("settings changed: %s", got)
	}
	if _, err := os.Stat(dataPath(home, "statusline.json")); err != nil {
		t.Errorf("statusline.json: %v", err)
	}
}
