package cli

// A stdio MCP server started from a Codex plugin folder repairs a stale
// plugin-root in clued's data folder (story 0228-wu4).

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMCPServersStartedByCodexRepairAStalePluginRoot(t *testing.T) {
	for name, args := range map[string][]string{
		"session mcp": {"session", "mcp"},
		"mcp":         {"mcp", "--no-session-tools", "--tools", "core"},
	} {
		t.Run(name, func(t *testing.T) {
			sessionEnv(t, nil)
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("CODEX_HOME", "")
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			cache := filepath.Join(home, ".codex", "plugins", "cache", "clued", "clued")
			root := filepath.Join(cache, "2.0.0")
			valid := filepath.Join(home, "claude-clued")
			for _, dir := range []string{root, valid} {
				writeTestFile(t, filepath.Join(dir, "scripts", "clued"), "#!/bin/sh\n")
			}
			data := filepath.Join(home, ".claude", "plugins", "data", "clued")
			writeTestFile(t, filepath.Join(data, "codex-hooks.json"), "{}\n")
			file := filepath.Join(data, "plugin-root")
			t.Setenv("PLUGIN_ROOT", root)
			startIn(t, root)

			for _, c := range []struct{ before, want string }{
				{filepath.Join(cache, "1.0.0") + "\n", root + "\n"}, // removed by the update
				{valid + "\n", valid + "\n"},
			} {
				writeTestFile(t, file, c.before)
				_, cs, _ := startStdioCommand(t, args...)
				// The repair runs before the server answers initialize.
				if cs.InitializeResult() == nil {
					t.Fatal("no initialize result")
				}
				got, err := os.ReadFile(file)
				if err != nil || string(got) != c.want {
					t.Errorf("plugin-root was %q, now %q (%v), want %q", c.before, got, err, c.want)
				}
				_ = cs.Close()
			}
		})
	}
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
