package mcprepo

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCodexPluginRoot(t *testing.T) {
	home := t.TempDir()
	at := func(parts ...string) string { return filepath.Join(append([]string{home}, parts...)...) }
	cached := []string{"plugins", "cache", "clued", "clued", "1.0.0"}
	codex := at(append([]string{".codex"}, cached...)...)
	claude := at(append([]string{".claude"}, cached...)...)
	cases := []struct {
		name, root, wd, claudeDir, claudeRoot string
		want                                  bool
	}{
		{name: "the default Codex cache", root: codex, wd: codex, want: true},
		{name: "a folder inside it as cwd", root: codex, wd: filepath.Join(codex, "scripts"), want: true},
		{name: "another CODEX_HOME's cache", root: at(append([]string{"elsewhere"}, cached...)...), wd: at(append([]string{"elsewhere"}, cached...)...), want: true},
		{name: "Codex's cache with CLAUDE_CONFIG_DIR set", root: codex, wd: codex, claudeDir: at("cc"), want: true},
		{name: "Claude Code's cache", root: claude, wd: claude},
		{name: "~/.claude's cache with another CLAUDE_CONFIG_DIR", root: claude, wd: claude, claudeDir: at("cc")},
		{name: "CLAUDE_CONFIG_DIR's cache", root: at(append([]string{"cc"}, cached...)...), wd: at(append([]string{"cc"}, cached...)...), claudeDir: at("cc")},
		{name: "CLAUDE_PLUGIN_ROOT set", root: codex, wd: codex, claudeRoot: codex},
		{name: "started elsewhere", root: codex, wd: at("src", "repo")},
		{name: "a dev checkout", root: at("src", "clued"), wd: at("src", "clued")},
		{name: "a relative root", root: filepath.Join(cached...), wd: codex},
		{name: "no PLUGIN_ROOT", wd: codex},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := map[string]string{"PLUGIN_ROOT": c.root, "CLAUDE_CONFIG_DIR": c.claudeDir, "CLAUDE_PLUGIN_ROOT": c.claudeRoot}
			r := &Resolver{
				Getenv:  func(n string) string { return env[n] },
				HomeDir: func() (string, error) { return home, nil },
				Getwd:   func() (string, error) { return c.wd, nil },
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

// Symlinks: a Codex cache reached through a link counts, and a link in a
// Codex cache to Claude Code's plugin folder does not.
func TestCodexPluginRootFollowsSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	home := t.TempDir()
	version := func(base ...string) string {
		return filepath.Join(append(base, "plugins", "cache", "clued", "clued", "1.0.0")...)
	}
	mkdir := func(p string) string {
		t.Helper()
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	link := func(to, at string) string {
		t.Helper()
		mkdir(filepath.Dir(at))
		if err := os.Symlink(to, at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	root := func(plugin, wd string) string {
		r := &Resolver{
			Getenv:  func(n string) string { return map[string]string{"PLUGIN_ROOT": plugin}[n] },
			HomeDir: func() (string, error) { return home, nil },
			Getwd:   func() (string, error) { return wd, nil },
		}
		return r.CodexPluginRoot()
	}
	real := mkdir(version(filepath.Join(home, "disk", "codex")))
	link(filepath.Join(home, "disk", "codex"), filepath.Join(home, ".codex"))
	linked := version(filepath.Join(home, ".codex"))
	// The kernel names the working directory with links followed.
	if got := root(linked, real); got != linked {
		t.Errorf("a linked CODEX_HOME: %q, want %q", got, linked)
	}
	claude := mkdir(version(filepath.Join(home, ".claude")))
	sneaky := link(claude, version(filepath.Join(home, "other")))
	if got := root(sneaky, claude); got != "" {
		t.Errorf("a link to Claude Code's plugin folder: %q, want none", got)
	}
}
