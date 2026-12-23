package cli

// A stdio MCP server started from a Codex plugin folder repairs a stale
// plugin-root in clued's data folder (story 0228-wu4).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPServersStartedByCodexRepairAStalePluginRoot(t *testing.T) {
	for name, args := range stdioServers {
		t.Run(name, func(t *testing.T) {
			cache, root, file := codexStarted(t)
			valid := filepath.Join(t.TempDir(), "claude-clued")
			writeTestFile(t, filepath.Join(valid, "scripts", "clued"), "#!/bin/sh\n")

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

func TestMCPServersServeWhenThePluginRootRepairFails(t *testing.T) {
	for name, args := range stdioServers {
		t.Run(name, func(t *testing.T) {
			_, _, file := codexStarted(t)
			if err := os.Mkdir(file, 0o755); err != nil { // unreadable as a file
				t.Fatal(err)
			}
			rc, cs, ctx := startStdioCommand(t, args...)
			if len(toolNames(t, ctx, cs)) == 0 {
				t.Error("no tools served")
			}
			const note = "clued: could not repair the Codex hooks' plugin-root: "
			if got := rc.stderr.String(); strings.Count(got, note) != 1 {
				t.Errorf("stderr = %q, want one line starting %q", got, note)
			}
		})
	}
}

var stdioServers = map[string][]string{
	"session mcp": {"session", "mcp"},
	"mcp":         {"mcp", "--no-session-tools", "--tools", "core"},
}

// codexStarted sets up a temp home with an install record and the process as
// Codex starts a plugin's server: in version 2.0.0's folder of its cache.
func codexStarted(t *testing.T) (cache, root, file string) {
	t.Helper()
	sessionEnv(t, nil)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CLAUDE_PLUGIN_ROOT", "") // set when the tests run under Claude Code
	cache = filepath.Join(home, ".codex", "plugins", "cache", "clued", "clued")
	root = filepath.Join(cache, "2.0.0")
	writeTestFile(t, filepath.Join(root, "scripts", "clued"), "#!/bin/sh\n")
	data := filepath.Join(home, ".claude", "plugins", "data", "clued")
	writeTestFile(t, filepath.Join(data, "codex-hooks.json"), "{}\n")
	t.Setenv("PLUGIN_ROOT", root)
	startIn(t, root)
	return cache, root, filepath.Join(data, "plugin-root")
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
