package mcprepo

import (
	"path/filepath"
	"testing"
)

func TestCodexPluginRoot(t *testing.T) {
	home := t.TempDir()
	at := func(parts ...string) string { return filepath.Join(append([]string{home}, parts...)...) }
	cached := []string{"plugins", "cache", "clued", "clued", "1.0.0"}
	cases := []struct {
		name, root, claudeDir string
		want                  bool
	}{
		{"the default Codex cache", at(append([]string{".codex"}, cached...)...), "", true},
		{"another CODEX_HOME's cache", at(append([]string{"elsewhere"}, cached...)...), "", true},
		{"Claude Code's cache", at(append([]string{".claude"}, cached...)...), "", false},
		{"CLAUDE_CONFIG_DIR's cache", at(append([]string{"cc"}, cached...)...), at("cc"), false},
		{"a dev checkout", at("src", "clued"), "", false},
		{"a relative root", filepath.Join(cached...), "", false},
		{"no PLUGIN_ROOT", "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := map[string]string{"PLUGIN_ROOT": c.root, "CLAUDE_CONFIG_DIR": c.claudeDir}
			r := &Resolver{
				Getenv:  func(n string) string { return env[n] },
				HomeDir: func() (string, error) { return home, nil },
			}
			want := ""
			if c.want {
				want = c.root
			}
			if got := r.CodexPluginRoot(); got != want {
				t.Errorf("CodexPluginRoot() = %q, want %q", got, want)
			}
		})
	}
}
