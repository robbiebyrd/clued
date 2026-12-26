package plugin_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type settingsGroup struct {
	Matcher string `json:"matcher"`
	Hooks   []struct {
		Command string `json:"command"`
	} `json:"hooks"`
}

type settings map[string]json.RawMessage

func (s settings) hooks(t *testing.T) map[string][]settingsGroup {
	t.Helper()
	raw, ok := s["hooks"]
	if !ok {
		t.Fatal("hooks key missing")
	}
	var h map[string][]settingsGroup
	if err := json.Unmarshal(raw, &h); err != nil {
		t.Fatal(err)
	}
	return h
}

// registerHooks runs `hooks/register-hooks --settings` (the opt-in settings
// mirror) against dir/settings.json, seeded with seed (or absent when seed
// is empty), and returns the resulting settings.
func registerHooks(t *testing.T, dir, seed string, times int) settings {
	t.Helper()
	return registerHooksWith(t, dir, seed, times, "--settings")
}

// developerHome is the HOME the tests were started with.
var developerHome = os.Getenv("HOME")

// registerHooksWith is registerHooks with the given register-hooks arguments.
func registerHooksWith(t *testing.T, dir, seed string, times int, args ...string) settings {
	t.Helper()
	requireJq(t)
	path := filepath.Join(dir, "settings.json")
	os.Remove(path)
	if seed != "" {
		if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// register-hooks always writes the launcher and plugin-root of clued's own
	// data folder under HOME, whatever CLAUDE_PLUGIN_DATA says: never under
	// the developer's, which would then name this checkout. A test that set
	// its own HOME keeps it.
	if os.Getenv("HOME") == developerHome {
		t.Setenv("HOME", t.TempDir())
	}
	env := append(os.Environ(), "CLAUDE_CONFIG_DIR="+dir, "CLAUDE_PLUGIN_DATA="+filepath.Join(dir, "data"))
	for i := 0; i < times; i++ {
		if r := runScript(t, filepath.Join(repoRoot(t), "hooks/register-hooks"), "", env, args...); r.code != 0 {
			t.Fatalf("register-hooks failed: %+v", r)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s settings
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// launcherIn is the launcher register-hooks writes for the settings dir
// registerHooks used, quoted as settings commands start with it.
func launcherIn(dir string) string {
	return `"` + filepath.Join(dir, "data", "bin", "clued-hook") + `"`
}

func hasSuffixCommand(g settingsGroup, suffix string) bool {
	for _, h := range g.Hooks {
		if strings.HasSuffix(h.Command, suffix) {
			return true
		}
	}
	return false
}

func TestRegisterHooksCreatesHooksKeyInEmptySettings(t *testing.T) {
	registerHooks(t, t.TempDir(), "{}", 1).hooks(t)
}

func TestRegisterHooksWritesAllRequiredEventTypes(t *testing.T) {
	h := registerHooks(t, t.TempDir(), "{}", 1).hooks(t)
	for _, ev := range []string{"SessionStart", "PreToolUse", "PostToolUse", "UserPromptSubmit", "Stop", "SessionEnd", "Notification", "SubagentStop"} {
		if len(h[ev]) == 0 {
			t.Errorf("%s missing", ev)
		}
	}
}

func TestRegisterHooksPointsToCorrectAbsolutePaths(t *testing.T) {
	dir := t.TempDir()
	h := registerHooks(t, dir, "{}", 1).hooks(t)
	// The generated hooks.json lists the hook run entry before the relay.
	if got := h["PreToolUse"][1].Hooks[0].Command; got != launcherIn(dir)+" event-relay" {
		t.Errorf("relay = %q", got)
	}
	g := h["SessionStart"][0]
	if !hasSuffixCommand(g, "check-setup") || !hasSuffixCommand(g, "session-start") {
		t.Errorf("SessionStart commands = %+v", g.Hooks)
	}
}

func TestRegisterHooksIsIdempotent(t *testing.T) {
	h := registerHooks(t, t.TempDir(), "{}", 2).hooks(t)
	// PreToolUse carries two clued entries: the relay and the hook run
	// (the write guard and the peer guard).
	for ev, want := range map[string]int{"PreToolUse": 2, "PostToolUse": 1, "SessionStart": 1} {
		if len(h[ev]) != want {
			t.Errorf("%s has %d entries after second run, want %d", ev, len(h[ev]), want)
		}
	}
}

func TestRegisterHooksReplacesStaleCluedEntries(t *testing.T) {
	seed := `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"/old/path/hooks/event-relay","async":true}]}]}}`
	dir := t.TempDir()
	h := registerHooks(t, dir, seed, 1).hooks(t)
	if len(h["PreToolUse"]) != 2 {
		t.Fatalf("PreToolUse = %d entries, want the relay and hook run only", len(h["PreToolUse"]))
	}
	if got := h["PreToolUse"][1].Hooks[0].Command; got != launcherIn(dir)+" event-relay" {
		t.Errorf("relay = %q", got)
	}
}

func TestRegisterHooksPreservesNonCluedHooks(t *testing.T) {
	seed := `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"/other/plugin/hook"}]}]}}`
	dir := t.TempDir()
	h := registerHooks(t, dir, seed, 1).hooks(t)
	if len(h["PreToolUse"]) != 3 {
		t.Fatalf("PreToolUse = %d entries, want 3", len(h["PreToolUse"]))
	}
	var other, relay bool
	for _, g := range h["PreToolUse"] {
		other = other || g.Hooks[0].Command == "/other/plugin/hook"
		relay = relay || g.Hooks[0].Command == launcherIn(dir)+" event-relay"
	}
	if !other || !relay {
		t.Errorf("other=%v relay=%v", other, relay)
	}
}

func TestRegisterHooksPreservesUnrelatedSettingsKeys(t *testing.T) {
	s := registerHooks(t, t.TempDir(), `{"model":"sonnet","spinnerTipsEnabled":false}`, 1)
	if string(s["model"]) != `"sonnet"` || string(s["spinnerTipsEnabled"]) != "false" {
		t.Errorf("model=%s spinnerTipsEnabled=%s", s["model"], s["spinnerTipsEnabled"])
	}
}

func TestRegisterHooksSucceedsWhenSettingsMissing(t *testing.T) {
	registerHooks(t, t.TempDir(), "", 1).hooks(t)
}

func TestRegisterHooksAddsWriteGuardWithItsMatcher(t *testing.T) {
	h := registerHooks(t, t.TempDir(), "{}", 1).hooks(t)
	var guards, relays int
	for _, g := range h["PreToolUse"] {
		if hasSuffixCommand(g, " hook run --agent claude-code") {
			guards++
			if g.Matcher != writeGuardMatcher {
				t.Errorf("matcher = %q", g.Matcher)
			}
		}
		if hasSuffixCommand(g, "event-relay") {
			relays++
		}
	}
	if guards != 1 || relays != 1 {
		t.Errorf("guards=%d relays=%d, want 1 and 1", guards, relays)
	}
}

func TestRegisterHooksKeepsOneGuardWhenRunTwice(t *testing.T) {
	h := registerHooks(t, t.TempDir(), "{}", 2).hooks(t)
	n := 0
	for _, g := range h["PreToolUse"] {
		if hasSuffixCommand(g, " hook run --agent claude-code") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("guards = %d, want 1", n)
	}
}

func TestRegisterHooksRetiresTheBashPlanGuard(t *testing.T) {
	seed := `{"hooks":{"PreToolUse":[{"matcher":"Write|Edit","hooks":[{"type":"command","command":"/old/clued/hooks/guard-superpowers-plans"}]}]}}`
	h := registerHooks(t, t.TempDir(), seed, 1).hooks(t)
	for _, g := range h["PreToolUse"] {
		if hasSuffixCommand(g, "guard-superpowers-plans") {
			t.Errorf("stale bash guard kept: %+v", g)
		}
	}
	if len(h["PreToolUse"]) != 2 {
		t.Errorf("PreToolUse = %d entries, want the relay and hook run", len(h["PreToolUse"]))
	}
}

func TestRegisterHooksMirrorsTheBinaryHooks(t *testing.T) {
	dir := t.TempDir()
	h := registerHooks(t, dir, "{}", 2).hooks(t)
	cmd := launcherIn(dir) + " hook run --agent claude-code"
	for _, ev := range []string{"Stop", "PreToolUse", "UserPromptSubmit", "SessionStart"} {
		n := 0
		for _, g := range h[ev] {
			for _, hk := range g.Hooks {
				if hk.Command == cmd {
					n++
					if ev == "PreToolUse" && g.Matcher != writeGuardMatcher {
						t.Errorf("PreToolUse matcher = %q", g.Matcher)
					}
				}
			}
		}
		if n != 1 {
			t.Errorf("%s: %q registered %d times after two runs, want 1", ev, cmd, n)
		}
	}
	// hook run and the relay share one group where they share a matcher.
	for _, ev := range []string{"Stop", "UserPromptSubmit"} {
		if len(h[ev]) != 1 || len(h[ev][0].Hooks) != 2 {
			t.Errorf("%s = %+v, want one group of hook run and the relay", ev, h[ev])
		}
	}
}

func TestRegisterHooksReplacesStaleBinaryHooks(t *testing.T) {
	seed := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"/old/path/scripts/clued hook stop-guard"}]},{"hooks":[{"type":"command","command":"\"/old/path/scripts/clued\" hook stop-guard"}]}]}}`
	h := registerHooks(t, t.TempDir(), seed, 1).hooks(t)
	for _, g := range h["Stop"] {
		for _, hk := range g.Hooks {
			if strings.HasPrefix(hk.Command, "/old/path/") {
				t.Errorf("stale entry kept: %q", hk.Command)
			}
		}
	}
	if len(h["Stop"]) != 1 || len(h["Stop"][0].Hooks) != 2 {
		t.Errorf("Stop = %+v, want one group of hook run and the relay", h["Stop"])
	}
}

func TestRegisterHooksRemovesTheLegacyMirrorByDefault(t *testing.T) {
	seed := `{"model":"sonnet","hooks":{
		"PreToolUse":[{"hooks":[{"type":"command","command":"/old/clued/hooks/event-relay","async":true}]},{"hooks":[{"type":"command","command":"/other/plugin/hook"}]}],
		"SessionStart":[{"hooks":[{"type":"command","command":"/old/clued/hooks/check-setup"},{"type":"command","command":"/old/clued/scripts/clued hook prime"}]}],
		"Stop":[{"hooks":[{"type":"command","command":"/old/clued/scripts/clued hook stop-guard"}]}]}}`
	s := registerHooksWith(t, t.TempDir(), seed, 1)
	h := s.hooks(t)
	if len(h) != 1 || len(h["PreToolUse"]) != 1 || h["PreToolUse"][0].Hooks[0].Command != "/other/plugin/hook" {
		t.Errorf("hooks = %+v, want only the other plugin's", h)
	}
	if string(s["model"]) != `"sonnet"` {
		t.Errorf("model = %s", s["model"])
	}
}

func TestRegisterHooksAddsNoHooksKeyByDefault(t *testing.T) {
	s := registerHooksWith(t, t.TempDir(), "{}", 2)
	if _, ok := s["hooks"]; ok {
		t.Errorf("hooks key written: %s", s["hooks"])
	}
}

// register-hooks --codex installs the Codex hooks through the launcher, keeps
// the user's entries, is idempotent, and hooks/uninstall takes them out again.
func TestRegisterHooksCodexInstallsAndUninstallRemoves(t *testing.T) {
	requireJq(t)
	home := t.TempDir()
	codexHome := filepath.Join(home, "codex")
	if err := os.MkdirAll(codexHome, 0o755); err != nil {
		t.Fatal(err)
	}
	user := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"/usr/local/bin/mine"}]}]}}`
	hooksFile := filepath.Join(codexHome, "hooks.json")
	if err := os.WriteFile(hooksFile, []byte(user), 0o644); err != nil {
		t.Fatal(err)
	}
	env := remoteEnv(t, home, closedPort(t), "CODEX_HOME="+codexHome, "CLAUDE_CONFIG_DIR="+filepath.Join(home, ".claude"))
	data := filepath.Join(home, ".claude", "plugins", "data", "clued")
	env = append(env, "CLAUDE_PLUGIN_DATA="+data)
	var first []byte
	for i := 0; i < 2; i++ {
		r := runScript(t, filepath.Join(repoRoot(t), "hooks/register-hooks"), "", env, "--codex")
		if r.code != 0 || !strings.Contains(r.stdout, "registered the Codex hooks as trusted in "+hooksFile) {
			t.Fatalf("run %d: %+v", i, r)
		}
		b, err := os.ReadFile(hooksFile)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = b
		} else if string(b) != string(first) {
			t.Error("second run changed hooks.json")
		}
	}
	var d struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string } `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(first, &d); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(data, "bin", "clued-hook")
	if g := d.Hooks["PreToolUse"]; len(g) != 2 || g[0].Hooks[0].Command != "/usr/local/bin/mine" || g[1].Hooks[0].Command != launcher+" hook run --agent codex" {
		t.Errorf("PreToolUse = %+v", g)
	}
	if _, err := os.Stat(filepath.Join(data, "codex-hooks.json")); err != nil {
		t.Fatal(err)
	}
	r := runScript(t, filepath.Join(repoRoot(t), "hooks/uninstall"), "", env, "--keep-config", "--keep-server", "--keep-mongo-binary")
	if r.code != 0 || !strings.Contains(r.stdout, "removed clued's hooks from Codex's hooks.json") {
		t.Fatalf("uninstall: %+v", r)
	}
	b, _ := os.ReadFile(hooksFile)
	d.Hooks = nil
	if err := json.Unmarshal(b, &d); err != nil || len(d.Hooks) != 1 || len(d.Hooks["PreToolUse"]) != 1 {
		t.Errorf("after uninstall: %s (%v)", b, err)
	}
	if _, err := os.Stat(filepath.Join(data, "codex-hooks.json")); !os.IsNotExist(err) {
		t.Error("record kept")
	}
}

// check-setup reports a Codex entry that is not trusted, and only when codex
// is installed and register-hooks --codex left its record.
func TestCheckSetupReportsCodexHooksThatAreNotTrusted(t *testing.T) {
	requireJq(t)
	home := t.TempDir()
	codexHome := filepath.Join(home, "codex")
	data := filepath.Join(home, ".claude", "plugins", "data", "clued")
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(data, "config.json"), []byte("{}"), 0o644)
	fake := t.TempDir()
	writeExecutable(t, fake, "codex", "#!/bin/sh\n")
	env := remoteEnv(t, home, closedPort(t), "CODEX_HOME="+codexHome, "CLAUDE_PLUGIN_DATA="+data)
	env = append(env, "PATH="+fake+":"+binaryDir(t)+":/usr/bin:/bin")
	if r := runScript(t, filepath.Join(repoRoot(t), "hooks/register-hooks"), "", env, "--codex"); r.code != 0 {
		t.Fatalf("register-hooks: %+v", r)
	}
	check := filepath.Join(repoRoot(t), "hooks/check-setup")
	if r := runScript(t, check, "", env); r.stdout != "" {
		t.Fatalf("trusted entries reported: %s", r.stdout)
	}
	if err := os.Remove(filepath.Join(codexHome, "config.toml")); err != nil {
		t.Fatal(err)
	}
	r := runScript(t, check, "", env)
	msg := systemMessage(t, r)
	if !strings.Contains(msg, "Codex hooks: SessionStart untrusted") || !strings.Contains(msg, "register-hooks --codex") {
		t.Errorf("message = %s", msg)
	}
	// Without codex on PATH nothing is checked.
	env = append(env, "PATH="+binaryDir(t)+":/usr/bin:/bin")
	if r := runScript(t, check, "", env); r.stdout != "" {
		t.Errorf("reported without codex: %s", r.stdout)
	}
}

// An entry the user edited gets no trust row, so register-hooks must not say
// everything is trusted.
func TestRegisterHooksCodexSaysWhenAnEntryIsNotTrusted(t *testing.T) {
	requireJq(t)
	home := t.TempDir()
	codexHome := filepath.Join(home, "codex")
	data := filepath.Join(home, ".claude", "plugins", "data", "clued")
	env := remoteEnv(t, home, closedPort(t), "CODEX_HOME="+codexHome, "CLAUDE_CONFIG_DIR="+filepath.Join(home, ".claude"), "CLAUDE_PLUGIN_DATA="+data)
	script := filepath.Join(repoRoot(t), "hooks/register-hooks")
	if r := runScript(t, script, "", env, "--codex"); r.code != 0 || !strings.Contains(r.stdout, "as trusted in") {
		t.Fatalf("first run: %+v", r)
	}
	hf := filepath.Join(codexHome, "hooks.json")
	b, _ := os.ReadFile(hf)
	os.WriteFile(hf, []byte(strings.Replace(string(b), `"timeout": 10`, `"timeout": 99`, 1)), 0o644)
	r := runScript(t, script, "", env, "--codex")
	if r.code != 0 || strings.Contains(r.stdout, "as trusted in") || !strings.Contains(r.stdout, "not trusted") {
		t.Errorf("second run: %+v", r)
	}
}

// On the run that downloads the binary the shim writes to stderr before the
// result comes: that text reaches the user and not the parser, so the report
// still names the file and an entry that is not trusted. Here the download
// fails, and the shim goes on with the binary on PATH.
func TestRegisterHooksCodexReportsRightWhenTheShimHasAMessage(t *testing.T) {
	requireJq(t)
	home := t.TempDir()
	hooksFile := filepath.Join(home, "codex", "hooks.json")
	script := filepath.Join(repoRoot(t), "hooks/register-hooks")
	const message = "clued: could not download file://"
	// After a failed download the shim is silent for ten minutes, so each run
	// removes its note of it.
	run := func(t *testing.T, args ...string) result {
		t.Helper()
		env := remoteEnv(t, home, closedPort(t), "CODEX_HOME="+filepath.Dir(hooksFile), "CLAUDE_CONFIG_DIR="+filepath.Join(home, ".claude"),
			"CLUED_RELEASE_URL=file://"+filepath.Join(home, "no-release"))
		os.Remove(filepath.Join(home, ".claude", "plugins", "data", "clued", "bin", "releases", "v"+pluginVersion(t), ".download-failed"))
		r := runScript(t, script, "", env, append([]string{"--codex"}, args...)...)
		if r.code != 0 {
			t.Fatalf("register-hooks: %+v", r)
		}
		return r
	}

	r := run(t)
	if !strings.Contains(r.stdout, "registered the Codex hooks as trusted in "+hooksFile+"\n") {
		t.Errorf("all trusted: stdout = %q, want the file named", r.stdout)
	}
	if !strings.Contains(r.stderr, message) {
		t.Errorf("the shim's message is not shown: stderr = %q", r.stderr)
	}

	b, err := os.ReadFile(hooksFile)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(b), `"timeout": 10`, `"timeout": 99`, 1)
	if edited == string(b) {
		t.Fatal("no entry with a timeout of 10 to edit")
	}
	if err := os.WriteFile(hooksFile, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	r = run(t)
	if strings.Contains(r.stdout, "as trusted in") || !strings.Contains(r.stdout, "registered the Codex hooks in "+hooksFile+"; 1 not trusted") {
		t.Errorf("an edited entry: stdout = %q, want it reported as not trusted", r.stdout)
	}
	if !strings.Contains(r.stderr, message) {
		t.Errorf("an edited entry: the shim's message is not shown: stderr = %q", r.stderr)
	}

	if r = run(t, "--quiet"); r.stdout != "" || r.stderr != "" {
		t.Errorf("--quiet printed %q and %q", r.stdout, r.stderr)
	}
}

// An error of the install is still shown, and --quiet hides it.
func TestRegisterHooksCodexShowsTheErrorOfTheInstall(t *testing.T) {
	requireJq(t)
	home := t.TempDir()
	codexHome := filepath.Join(home, "codex")
	if err := os.MkdirAll(codexHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte("not = = toml\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := remoteEnv(t, home, closedPort(t), "CODEX_HOME="+codexHome, "CLAUDE_CONFIG_DIR="+filepath.Join(home, ".claude"))
	script := filepath.Join(repoRoot(t), "hooks/register-hooks")
	r := runScript(t, script, "", env, "--codex")
	if strings.Contains(r.stdout, "registered the Codex hooks") || !strings.Contains(r.stderr, "config.toml") || !strings.Contains(r.stderr, "could not install the Codex hooks") {
		t.Errorf("got %+v, want the error of the install", r)
	}
	if r := runScript(t, script, "", env, "--codex", "--quiet"); r.stdout != "" || r.stderr != "" {
		t.Errorf("--quiet printed %q and %q", r.stdout, r.stderr)
	}
}

// The Codex entries run one launcher, in clued's own data folder, whatever
// CLAUDE_PLUGIN_DATA says: /clued-setup installs them from its Bash tool
// (CLAUDE_PLUGIN_DATA unset), while every session start refreshes the
// launcher as a plugin hook (CLAUDE_PLUGIN_DATA set to a folder per plugin
// id). After a plugin update moved the root, the Codex launcher runs the new
// root; check-setup reads the record from the same folder, and a plugin-root
// naming a removed folder is reported, not run as a silent no-op (review I-1).
func TestCodexLauncherFollowsAMovedPluginRoot(t *testing.T) {
	requireJq(t)
	home := t.TempDir()
	codexHome := filepath.Join(home, "codex")
	clued := filepath.Join(home, ".claude", "plugins", "data", "clued")
	perID := filepath.Join(home, ".claude", "plugins", "data", "clued-clued-local")
	if err := os.MkdirAll(clued, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(clued, "config.json"), []byte("{}"), 0o644)
	repo := repoRoot(t)
	env := remoteEnv(t, home, closedPort(t), "CODEX_HOME="+codexHome, "CLAUDE_CONFIG_DIR="+filepath.Join(home, ".claude"))

	// /clued-setup: no CLAUDE_PLUGIN_DATA.
	if r := runScript(t, filepath.Join(repo, "hooks/register-hooks"), "", env, "--codex"); r.code != 0 || !strings.Contains(r.stdout, "as trusted in") {
		t.Fatalf("register-hooks --codex: %+v", r)
	}
	launcher := filepath.Join(clued, "bin", "clued-hook")
	if b, _ := os.ReadFile(filepath.Join(codexHome, "hooks.json")); !strings.Contains(string(b), launcher+" hook run --agent codex") {
		t.Fatalf("hooks.json does not run %s:\n%s", launcher, b)
	}

	// A plugin update: the new root (symlinked hooks, a scripts/clued that
	// records its runs) starts a session as a plugin hook would.
	moved := t.TempDir()
	for _, d := range []string{"hooks", ".claude-plugin"} {
		if err := os.Symlink(filepath.Join(repo, d), filepath.Join(moved, d)); err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(filepath.Join(moved, "scripts"), 0o755)
	ran := filepath.Join(moved, "ran")
	writeExecutable(t, filepath.Join(moved, "scripts"), "clued", "#!/bin/bash\necho \"$*\" >> '"+ran+"'\nexec '"+filepath.Join(repo, "scripts", "clued")+"' \"$@\"\n")
	if r := runScript(t, filepath.Join(moved, "hooks/register-hooks"), "", append(env, "CLAUDE_PLUGIN_DATA="+perID), "--quiet"); r.code != 0 {
		t.Fatalf("session-start refresh: %+v", r)
	}
	for _, d := range []string{clued, perID} {
		if b, _ := os.ReadFile(filepath.Join(d, "plugin-root")); strings.TrimSpace(string(b)) != moved {
			t.Errorf("%s/plugin-root = %q, want %s", d, b, moved)
		}
	}
	// The Codex launcher now runs the moved root.
	payload := `{"hook_event_name":"Stop","session_id":"s","turn_id":"t","cwd":"/tmp","stop_hook_active":false}`
	if r := runScript(t, launcher, payload, append(env, "CLUED_NO_CAPTURE=1"), "hook", "run", "--agent", "codex"); r.code != 0 {
		t.Fatalf("launcher: %+v", r)
	}
	if b, _ := os.ReadFile(ran); !strings.Contains(string(b), "hook run --agent codex") {
		t.Errorf("the moved root did not run: %q", b)
	}

	// check-setup, run as a plugin hook (CLAUDE_PLUGIN_DATA per plugin id),
	// reads the record from clued's folder and reports a plugin-root that
	// names a removed folder.
	fake := t.TempDir()
	writeExecutable(t, fake, "codex", "#!/bin/sh\n")
	checkEnv := append(env, "CLAUDE_PLUGIN_DATA="+perID, "PATH="+fake+":"+binaryDir(t)+":/usr/bin:/bin")
	check := filepath.Join(repo, "hooks/check-setup")
	if r := runScript(t, check, "", checkEnv); r.stdout != "" {
		t.Fatalf("a reachable launcher reported: %s", r.stdout)
	}
	os.WriteFile(filepath.Join(clued, "plugin-root"), []byte(filepath.Join(home, "gone", "1.2.39")+"\n"), 0o644)
	msg := systemMessage(t, runScript(t, check, "", checkEnv))
	if !strings.Contains(msg, "Codex hooks: SessionStart unreachable") || !strings.Contains(msg, "register-hooks --codex") {
		t.Errorf("message = %s", msg)
	}
}
