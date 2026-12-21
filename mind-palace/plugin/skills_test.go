package plugin_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The plugin's skills follow the open Agent Skills layout (a folder with a
// SKILL.md whose front matter holds exactly name and description), so any
// agent that reads the standard can use them, and the slash commands are
// the skills themselves (no command file shares a skill's name).

// optionalSkillKeys are the only front matter keys besides name and description.
var optionalSkillKeys = map[string]bool{"argument-hint": true, "disable-model-invocation": true}

var frontMatterKey = regexp.MustCompile(`^([A-Za-z_-]+):`)

// frontMatter returns the top-level keys and their raw values of a Markdown
// file's YAML front matter.
func frontMatter(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	if len(lines) == 0 || lines[0] != "---" {
		t.Fatalf("%s: no front matter", path)
	}
	fm := map[string]string{}
	for _, l := range lines[1:] {
		if l == "---" {
			return fm
		}
		if m := frontMatterKey.FindStringSubmatch(l); m != nil {
			fm[m[1]] = strings.TrimSpace(strings.TrimPrefix(l, m[1]+":"))
		}
	}
	t.Fatalf("%s: front matter not closed", path)
	return nil
}

func TestSkillsAreAgentSkills(t *testing.T) {
	root := repoRoot(t)
	entries, err := os.ReadDir(filepath.Join(root, "skills"))
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() {
			t.Errorf("skills/%s is not a folder: a skill is skills/<name>/SKILL.md", e.Name())
			continue
		}
		have[e.Name()] = true
		path := filepath.Join(root, "skills", e.Name(), "SKILL.md")
		fm := frontMatter(t, path)
		// Through a symlink install the folder two directories above a
		// SKILL.md can be a repository's own .agents folder: skills name an
		// absolute CLAUDE_PLUGIN_ROOT instead.
		if body, err := os.ReadFile(path); err == nil && strings.Contains(string(body), "two directories above") {
			t.Errorf("%s says the plugin folder is \"two directories above\" the skill; name an absolute CLAUDE_PLUGIN_ROOT", path)
		}
		for k := range fm {
			if k != "name" && k != "description" && !optionalSkillKeys[k] {
				t.Errorf("%s: front matter key %q is not allowed (name, description, %v)", path, k, optionalSkillKeys)
			}
		}
		if fm["name"] != e.Name() {
			t.Errorf("%s: name = %q, want %q", path, fm["name"], e.Name())
		}
		if strings.Trim(fm["description"], ` "'`) == "" {
			t.Errorf("%s: empty description", path)
		}
	}
	for _, name := range []string{"clued-setup", "clued-uninstall", "clued-prime", "clued-remember"} {
		if !have[name] {
			t.Errorf("skills/%s is missing", name)
		}
	}
	// Setup and uninstall change config and stop services: only the user starts them.
	for _, name := range []string{"clued-setup", "clued-uninstall"} {
		if fm := frontMatter(t, filepath.Join(root, "skills", name, "SKILL.md")); fm["disable-model-invocation"] != "true" {
			t.Errorf("skills/%s: disable-model-invocation = %q, want true", name, fm["disable-model-invocation"])
		}
		b, err := os.ReadFile(filepath.Join(root, "skills", name, "agents", "openai.yaml"))
		if err != nil {
			t.Errorf("skills/%s: %v", name, err)
		} else if !strings.Contains(string(b), "allow_implicit_invocation: false") {
			t.Errorf("skills/%s/agents/openai.yaml lacks allow_implicit_invocation: false", name)
		}
	}
	// A command of a skill's name is shadowed by the skill: no such file.
	for name := range have {
		if _, err := os.Stat(filepath.Join(root, "commands", name+".md")); err == nil {
			t.Errorf("commands/%s.md shares a name with a skill, which shadows it", name)
		}
	}
}
