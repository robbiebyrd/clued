package plugin_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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

// Codex's hooks run the launcher in clued's data folder and are removed by
// the record in that folder, so the uninstall skill removes them before
// anything deletes the folder.

const (
	codexRecord     = "~/.claude/plugins/data/clued/codex-hooks.json"
	codexRecordCopy = "~/.clued-uninstall/codex-hooks.json"
	codexRemoval    = `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" hook uninstall --agent codex --record-file ` + codexRecord
)

// removesDataDir matches a command that deletes the whole data folder (or its
// launcher), not one of the folders inside it.
var removesDataDir = regexp.MustCompile(`(?m)\brm\s+(?:-[a-zA-Z]+\s+)+"?(?:~|\$HOME|\$\{HOME\})/\.claude/plugins/data/clued(?:/?"?(?:\s|;|&|\||$)|/bin)`)

var bashBlock = regexp.MustCompile("(?ms)^```bash\n(.*?)^```")

func uninstallSkill(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "skills", "clued-uninstall", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// skillSection returns the "## <prefix>…" section of a skill, heading included.
func skillSection(t *testing.T, skill, prefix string) string {
	t.Helper()
	start := strings.Index(skill, "\n## "+prefix)
	if start < 0 {
		t.Fatalf("no section %q", prefix)
	}
	rest := skill[start+1:]
	if end := strings.Index(rest, "\n## "); end >= 0 {
		return rest[:end]
	}
	return rest
}

func TestUninstallSkillDetectsCodexHooks(t *testing.T) {
	skill := uninstallSkill(t)
	want := "!`test -f " + codexRecord + ` && echo "codex hooks: installed" || echo "codex hooks: absent"` + "`"
	if !strings.Contains(skillSection(t, skill, "Step 1 "), want) {
		t.Errorf("Step 1 lacks the detection line %s", want)
	}
	if s := skillSection(t, skill, "Step 2 "); !strings.Contains(s, "remove clued's Codex hooks") || !strings.Contains(s, "codex hooks: installed") {
		t.Error("Step 2 does not offer to remove clued's Codex hooks when the record is present")
	}
}

func TestUninstallSkillRemovesCodexHooksFirst(t *testing.T) {
	skill := uninstallSkill(t)
	at := strings.Index(skill, codexRemoval)
	if at < 0 {
		t.Fatalf("the skill does not run %s", codexRemoval)
	}
	// Only the commands count: prose that quotes one is not a step.
	removals := 0
	for _, block := range bashBlock.FindAllStringSubmatchIndex(skill, -1) {
		for _, r := range removesDataDir.FindAllStringIndex(skill[block[2]:block[3]], -1) {
			removals++
			if block[2]+r[0] < at {
				t.Errorf("the data folder is removed before the Codex hooks, at byte %d", block[2]+r[0])
			}
		}
	}
	if removals == 0 {
		t.Fatal("found no command that removes the data folder: the pattern is out of date")
	}
}

func TestRemovesDataDirPattern(t *testing.T) {
	for _, c := range []string{
		"rm -rf ~/.claude/plugins/data/clued\n",
		"rm -fr ~/.claude/plugins/data/clued/",
		"rm -r -f ~/.claude/plugins/data/clued;",
		`rm -rf "$HOME/.claude/plugins/data/clued"`,
		"rm -f ~/.claude/plugins/data/clued/bin/clued-hook",
	} {
		if !removesDataDir.MatchString(c) {
			t.Errorf("not matched: %q", c)
		}
	}
	if c := "rm -rf ~/.claude/plugins/data/clued/catchup\n"; removesDataDir.MatchString(c) {
		t.Errorf("matched: %q", c)
	}
}

// The status line is restored from statusline.json in the data folder, so
// the skill runs the script hooks/uninstall uses before anything deletes it,
// whether or not the folder goes.
func TestUninstallSkillCleansSettingsFirst(t *testing.T) {
	const cleanup = `bash "${CLAUDE_PLUGIN_ROOT}/hooks/settings-cleanup"`
	skill := uninstallSkill(t)
	step := skillSection(t, skill, "Step 4c ")
	if !strings.Contains(step, "\n"+cleanup+"\n") {
		t.Errorf("Step 4c does not run %s", cleanup)
	}
	at := strings.Index(skill, cleanup)
	for _, block := range bashBlock.FindAllStringSubmatchIndex(skill, -1) {
		for _, r := range removesDataDir.FindAllStringIndex(skill[block[2]:block[3]], -1) {
			if at < 0 || block[2]+r[0] < at {
				t.Errorf("the data folder is removed before the settings cleanup, at byte %d", block[2]+r[0])
			}
		}
	}
	if !strings.Contains(step, "even when the config folder is kept") {
		t.Error("Step 4c does not say it runs when the config is kept")
	}
	if strings.Contains(skill, "do not handle") {
		t.Error("the skill still says the status line and mirror are not handled")
	}
	if s := skillSection(t, skill, "Step 8 "); !strings.Contains(s, "status line") || !strings.Contains(s, "hook mirror") {
		t.Error("Step 8 does not report the status line and hook mirror")
	}
}

// The skill says what the non-interactive hooks/uninstall leaves behind, so
// nobody takes it for a full replacement of the steps.
func TestUninstallSkillSaysWhatTheScriptLeaves(t *testing.T) {
	skill := uninstallSkill(t)
	at := strings.Index(skill, "The non-interactive `hooks/uninstall`")
	if at < 0 {
		t.Fatal("the skill does not describe hooks/uninstall")
	}
	para, _, _ := strings.Cut(skill[at:], "\n\n")
	_, not, found := strings.Cut(para, "It does not remove ")
	if !found {
		t.Fatal(`the paragraph lacks "It does not remove …"`)
	}
	for _, want := range []string{"~/data/db", "transcripts-mongo", "volume", "mcpServers.clued"} {
		if !strings.Contains(not, want) {
			t.Errorf("what hooks/uninstall does not remove lacks %q", want)
		}
	}
	if strings.Contains(para, "same cleanup") {
		t.Error("hooks/uninstall is not the same cleanup as the steps")
	}
}

func TestUninstallSkillKeepsTheCodexRecordOnFailure(t *testing.T) {
	step := skillSection(t, uninstallSkill(t), "Step 4b ")
	for _, want := range []string{
		"If the command fails",
		"umask 077",
		"cp " + codexRecord + " " + codexRecordCopy,
		"chmod 600 " + codexRecordCopy,
		"clued-hook hook run --agent codex",
		"by hand",
		"warning",
		"pointing at a missing launcher",
		"ask again",
		"When the config folder is about to be removed",
		"If the record is still there",
		"`modified`",
	} {
		if !strings.Contains(step, want) {
			t.Errorf("the Codex step lacks %q", want)
		}
	}
	if !strings.Contains(skillSection(t, uninstallSkill(t), "Step 5 "), "finish Step 4b before") {
		t.Error("Step 5 does not say to finish Step 4b first")
	}
	if !strings.Contains(skillSection(t, uninstallSkill(t), "Step 8 "), "Codex hooks") {
		t.Error("Step 8 does not report the Codex hooks' state")
	}
}

// The block in the user's AGENTS.md or CLAUDE.md is written and removed by
// mind-palace, never by the model: setup shows the file and asks first, and
// uninstall runs before the record in the data folder can go.
func TestSkillsManageTheAgentGuideBlock(t *testing.T) {
	const (
		dryRun = `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" agent-guide add --dry-run`
		add    = `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" agent-guide add --file `
		remove = `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" agent-guide remove`
	)
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "skills", "clued-setup", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	step := skillSection(t, string(b), "Step 8b ")
	look, ask, write := strings.Index(step, dryRun), strings.Index(step, "AskUserQuestion"), strings.Index(step, add)
	if look < 0 || ask < look || write < ask {
		t.Errorf("Step 8b should look (%d), ask (%d) and only then write (%d)", look, ask, write)
	}
	if !strings.Contains(step, "without a yes") {
		t.Error("Step 8b does not say that nothing is written without a yes")
	}

	skill := uninstallSkill(t)
	at := strings.Index(skill, "\n"+remove+"\n")
	if at < 0 {
		t.Fatalf("the uninstall skill does not run %s", remove)
	}
	for _, block := range bashBlock.FindAllStringSubmatchIndex(skill, -1) {
		for _, r := range removesDataDir.FindAllStringIndex(skill[block[2]:block[3]], -1) {
			if block[2]+r[0] < at {
				t.Errorf("the data folder is removed before the agent guide block, at byte %d", block[2]+r[0])
			}
		}
	}
}

// Codex's hooks alone store no transcript, so setup asks about codexCapture,
// in a section of its own that every store leads to, and writes the key only
// after a yes. TestSkillsSetupWritesCodexCapture and
// TestSkillsSetupRestartsTheDaemonForCodex run its commands.
func TestSkillsSetupAsksAboutCodexTranscripts(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "skills", "clued-setup", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	skill := string(b)
	step := skillSection(t, skill, "Step 8a ")
	at := -1
	for _, want := range []string{
		"command -v codex",
		"AskUserQuestion",
		"'.codexCapture = true'",
		"daemon.pid",
		`bash "${CLAUDE_PLUGIN_ROOT}/hooks/session-start"`,
		`bash "${CLAUDE_PLUGIN_ROOT}/hooks/register-hooks" --codex`,
		`"${CLAUDE_PLUGIN_ROOT}/scripts/clued" session backfill --codex`,
	} {
		i := strings.Index(step, want)
		if i <= at {
			t.Errorf("Step 8a: %q is at %d, want it there and after what comes before it (%d)", want, i, at)
		}
		at = max(at, i)
	}
	ask, _, _ := strings.Cut(step, "'.codexCapture = true'")
	for _, want := range []string{"off by default", "local MongoDB", "clued server", "update", "**No**", "write nothing"} {
		if !strings.Contains(ask, want) {
			t.Errorf("Step 8a does not say %q before it writes", want)
		}
	}
	if !strings.Contains(step, `chmod 600 "$TMP"`) {
		t.Error("Step 8a does not keep the mode of the config file")
	}
	rest := strings.Replace(skill, step, "", 1)
	for _, only := range []string{"codexCapture = true", "register-hooks\" --codex"} {
		if strings.Contains(rest, only) {
			t.Errorf("%q is outside Step 8a too", only)
		}
	}
	if !strings.Contains(skillSection(t, skill, "Step 9 "), "Codex") {
		t.Error("Step 9 does not report Codex")
	}
}

// codexSetupBlock is the bash block of the clued-setup skill's Step 8a that
// holds text, as a script with the plugin root filled in.
func codexSetupBlock(t *testing.T, text string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "skills", "clued-setup", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range bashBlock.FindAllStringSubmatch(skillSection(t, string(b), "Step 8a "), -1) {
		if strings.Contains(m[1], text) {
			path := filepath.Join(t.TempDir(), "step8a.sh")
			if err := os.WriteFile(path, []byte(strings.ReplaceAll(m[1], "${CLAUDE_PLUGIN_ROOT}", repoRoot(t))), 0o600); err != nil {
				t.Fatal(err)
			}
			return path
		}
	}
	t.Fatalf("no bash block with %q in Step 8a", text)
	return ""
}

// The command that turns the transcripts on keeps the other keys and leaves
// the file readable by its owner only.
func TestSkillsSetupWritesCodexCapture(t *testing.T) {
	requireJq(t)
	home := t.TempDir()
	cfg := filepath.Join(home, ".claude", "plugins", "data", "clued", "config.json")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte(`{"mongoUrl":"mongodb://127.0.0.1:1","redactAtCapture":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := runScript(t, codexSetupBlock(t, "codexCapture = true"), "", []string{"HOME=" + home, "PATH=/usr/bin:/bin"}); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	b, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"mongoUrl": "mongodb://127.0.0.1:1", "redactAtCapture": true, "codexCapture": true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("config = %v, want %v", got, want)
	}
	if fi, err := os.Stat(cfg); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v (%v), want 0600", fi.Mode().Perm(), err)
	}
}

// The slug in check-setup's warning is the project field of whoami, which
// remote.project can set: the setup skill explains it by that field.
func TestSetupSkillExplainsTheProjectOfTheCheck(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "skills", "clued-setup", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, text, found := strings.Cut(string(b), "Then check that the token covers the repository you are in.")
	text, _, ended := strings.Cut(text, "```bash")
	if !found || !ended {
		t.Fatal("the setup skill does not check that the token covers the repository")
	}
	for _, want := range []string{"`project`", "`remote.project`", "`mind-palace.config.yaml`", "git origin", "directory name"} {
		if !strings.Contains(text, want) {
			t.Errorf("the project of the check is explained without %s", want)
		}
	}
}
