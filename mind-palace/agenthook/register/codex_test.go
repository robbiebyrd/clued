package register_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/register"
)

func codexReg(t *testing.T) *agenthook.Registry {
	t.Helper()
	return registry(t,
		syncL("guard", 2*time.Second, []agenthook.Kind{agenthook.KindToolPre}, nil, nil),
		agenthook.Listener{
			Name: "capture", Mode: agenthook.Background, Timeout: time.Second,
			Observe: func(context.Context, *agenthook.Event) error { return nil },
		})
}

func codexOpts(t *testing.T) register.CodexOptions {
	t.Helper()
	home := t.TempDir()
	o := register.CodexOptions{
		HooksFile:  filepath.Join(home, "codex", "hooks.json"),
		ConfigToml: filepath.Join(home, "codex", "config.toml"),
		RecordFile: filepath.Join(home, "clued", "codex-hooks.json"),
		Launcher:   filepath.Join(home, "clued", "bin", "clued-hook"),
	}
	fakeLauncher(t, o.Launcher, filepath.Join(home, "plugin"))
	return o
}

// fakeLauncher writes a launcher and its plugin-root naming root, a folder
// holding scripts/clued, the layout hooks/register-hooks writes.
func fakeLauncher(t *testing.T, launcher, root string) {
	t.Helper()
	for path, body := range map[string]string{
		launcher: "#!/bin/sh\n",
		filepath.Join(filepath.Dir(filepath.Dir(launcher)), "plugin-root"): root + "\n",
		filepath.Join(root, "scripts", "clued"):                            "#!/bin/sh\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// An entry whose launcher cannot reach clued (no launcher, or a plugin-root
// naming a folder that is gone, as after a plugin update the launcher was
// not refreshed for) is unreachable, not ok: Codex would run it as a silent
// no-op (review I-1).
func TestCodexCheckReportsAnUnreachableLauncher(t *testing.T) {
	o := codexOpts(t)
	if err := register.CodexInstall(codexReg(t), o); err != nil {
		t.Fatal(err)
	}
	if m := stateCounts(t, o); m[register.CheckOK] != 14 {
		t.Fatalf("states = %v", m)
	}
	pr := filepath.Join(filepath.Dir(filepath.Dir(o.Launcher)), "plugin-root")
	for name, breakIt := range map[string]func(){
		"plugin root gone":    func() { os.WriteFile(pr, []byte("/nonexistent/clued/1.2.39\n"), 0o644) },
		"no scripts/clued":    func() { os.WriteFile(pr, []byte(t.TempDir()+"\n"), 0o644) },
		"no plugin-root file": func() { os.Remove(pr) },
		"no launcher":         func() { os.Remove(o.Launcher) },
	} {
		t.Run(name, func(t *testing.T) {
			fakeLauncher(t, o.Launcher, filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(o.Launcher))), "plugin"))
			breakIt()
			res, err := register.CodexCheck(codexReg(t), o)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range res {
				if r.State != register.CheckUnreachable || !strings.Contains(r.Next, "register-hooks --codex") {
					t.Errorf("%s: %+v", r.Event, r)
				}
			}
		})
	}
}

func stateCounts(t *testing.T, o register.CodexOptions) map[register.CheckState]int {
	t.Helper()
	res, err := register.CodexCheck(codexReg(t), o)
	if err != nil {
		t.Fatal(err)
	}
	m := map[register.CheckState]int{}
	for _, r := range res {
		m[r.State]++
	}
	return m
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type codexDoc struct {
	Hooks map[string][]struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Type                   string `json:"type"`
			Command                string `json:"command"`
			Timeout                int    `json:"timeout"`
			AdditionalContextLimit int    `json:"additionalContextLimit"`
		} `json:"hooks"`
	} `json:"hooks"`
}

func parseCodex(t *testing.T, p string) codexDoc {
	t.Helper()
	var d codexDoc
	if err := json.Unmarshal([]byte(readFile(t, p)), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestCodexInstallWritesOneGroupPerEvent(t *testing.T) {
	o := codexOpts(t)
	if err := register.CodexInstall(codexReg(t), o); err != nil {
		t.Fatal(err)
	}
	d := parseCodex(t, o.HooksFile)
	if len(d.Hooks) != 14 {
		t.Fatalf("events = %d, want 14", len(d.Hooks))
	}
	want := register.Quote(o.Launcher) + " hook run --agent codex"
	for ev, groups := range d.Hooks {
		if len(groups) != 1 || len(groups[0].Hooks) != 1 {
			t.Fatalf("%s: %+v", ev, groups)
		}
		h := groups[0].Hooks[0]
		if h.Command != want || h.Type != "command" {
			t.Errorf("%s: %+v", ev, h)
		}
		wantT := register.CodexEntryTimeout
		if ev == "SessionEnd" || ev == "Interrupt" {
			wantT = 3 // the top of Codex's 1..3 s clamp for these events
		}
		if h.Timeout != wantT {
			t.Errorf("%s timeout = %d, want %d", ev, h.Timeout, wantT)
		}
		if h.AdditionalContextLimit != 0 {
			t.Errorf("%s additionalContextLimit = %d, want none (Codex's default)", ev, h.AdditionalContextLimit)
		}
	}
	if fi, err := os.Stat(o.RecordFile); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("record: %v %v", fi, err)
	}
}

func TestCodexInstallIdempotent(t *testing.T) {
	o := codexOpts(t)
	reg := codexReg(t)
	if err := register.CodexInstall(reg, o); err != nil {
		t.Fatal(err)
	}
	h1, r1 := readFile(t, o.HooksFile), readFile(t, o.RecordFile)
	if err := register.CodexInstall(reg, o); err != nil {
		t.Fatal(err)
	}
	if readFile(t, o.HooksFile) != h1 || readFile(t, o.RecordFile) != r1 {
		t.Error("second install changed a file")
	}
}

const userHooks = `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"/usr/local/bin/mine"}]}]},"other":1}`

func TestCodexInstallKeepsUserEntriesFirst(t *testing.T) {
	o := codexOpts(t)
	os.MkdirAll(filepath.Dir(o.HooksFile), 0o755)
	os.WriteFile(o.HooksFile, []byte(userHooks), 0o644)
	reg := codexReg(t)
	for i := 0; i < 2; i++ {
		if err := register.CodexInstall(reg, o); err != nil {
			t.Fatal(err)
		}
	}
	d := parseCodex(t, o.HooksFile)
	g := d.Hooks["PreToolUse"]
	if len(g) != 2 || g[0].Hooks[0].Command != "/usr/local/bin/mine" || g[0].Matcher != "Bash" || !strings.Contains(g[1].Hooks[0].Command, "hook run --agent codex") {
		t.Fatalf("PreToolUse = %+v", g)
	}
	if !strings.Contains(readFile(t, o.HooksFile), `"other": 1`) {
		t.Error("unknown top-level key lost")
	}
}

func TestCodexReportsForeignAndModified(t *testing.T) {
	o := codexOpts(t)
	reg := codexReg(t)
	if err := register.CodexInstall(reg, o); err != nil {
		t.Fatal(err)
	}
	res, err := register.CodexCheck(reg, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 14 {
		t.Fatalf("results = %d", len(res))
	}
	for _, r := range res {
		if r.State != register.CheckOK {
			t.Errorf("%s = %s, want ok (installed and trusted)", r.Event, r.State)
		}
	}
	// Edit a recorded entry; add a clued-launcher entry that is not recorded.
	b := readFile(t, o.HooksFile)
	var raw map[string]any
	json.Unmarshal([]byte(b), &raw)
	hooks := raw["hooks"].(map[string]any)
	stop := hooks["Stop"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
	stop["command"] = stop["command"].(string) + " --extra"
	foreign := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": register.Quote(o.Launcher) + " hook run --agent codex"}}}
	hooks["PostToolUse"] = append(hooks["PostToolUse"].([]any), foreign)
	out, _ := json.Marshal(raw)
	os.WriteFile(o.HooksFile, out, 0o644)
	res, _ = register.CodexCheck(reg, o)
	got := map[string][]register.CheckState{}
	for _, r := range res {
		got[r.Event] = append(got[r.Event], r.State)
	}
	if s := got["Stop"]; len(s) != 1 || s[0] != register.CheckModified {
		t.Errorf("Stop = %v", s)
	}
	has := func(ev string, st register.CheckState) bool {
		for _, s := range got[ev] {
			if s == st {
				return true
			}
		}
		return false
	}
	if !has("PostToolUse", register.CheckForeign) || !has("PostToolUse", register.CheckOK) {
		t.Errorf("PostToolUse = %v", got["PostToolUse"])
	}
}

func TestCodexCheckMissingAndOutdated(t *testing.T) {
	o := codexOpts(t)
	reg := codexReg(t)
	res, err := register.CodexCheck(reg, o)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.State != register.CheckMissing || r.Next == "" {
			t.Errorf("%+v", r)
		}
	}
	register.CodexInstall(reg, o)
	o2 := o
	o2.Launcher = filepath.Join(filepath.Dir(o.Launcher), "moved", "clued-hook")
	res, _ = register.CodexCheck(reg, o2)
	for _, r := range res {
		if r.State != register.CheckOutdated {
			t.Errorf("%+v", r)
		}
	}
}

func TestCodexWritesThroughSymlink(t *testing.T) {
	o := codexOpts(t)
	real := filepath.Join(t.TempDir(), "dotfiles-hooks.json")
	os.WriteFile(real, []byte(userHooks), 0o640)
	os.MkdirAll(filepath.Dir(o.HooksFile), 0o755)
	if err := os.Symlink(real, o.HooksFile); err != nil {
		t.Fatal(err)
	}
	if err := register.CodexInstall(codexReg(t), o); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(o.HooksFile); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("symlink replaced")
	}
	if !strings.Contains(readFile(t, real), "hook run --agent codex") {
		t.Error("target not written")
	}
	if fi, _ := os.Stat(real); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v", fi.Mode())
	}
}

func TestCodexLeavesOriginalOnFailure(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	o := codexOpts(t)
	os.MkdirAll(filepath.Dir(o.HooksFile), 0o755)
	os.WriteFile(o.HooksFile, []byte(userHooks), 0o644)
	os.Chmod(filepath.Dir(o.HooksFile), 0o555)
	defer os.Chmod(filepath.Dir(o.HooksFile), 0o755)
	err := register.CodexInstall(codexReg(t), o)
	if err == nil || !strings.Contains(err.Error(), o.HooksFile) {
		t.Fatalf("err = %v, want one naming %s", err, o.HooksFile)
	}
	if readFile(t, o.HooksFile) != userHooks {
		t.Error("original changed")
	}
	entries, _ := os.ReadDir(filepath.Dir(o.HooksFile))
	if len(entries) != 1 {
		t.Errorf("temp file left: %v", entries)
	}
}

func TestWriteFileSafelyNewFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.json")
	if err := register.WriteFileSafely(p, []byte("x")); err != nil || readFile(t, p) != "x" {
		t.Fatal(err)
	}
}

func TestCodexCommandsStableAcrossPluginRoots(t *testing.T) {
	reg := codexReg(t)
	base := t.TempDir()
	launcher := filepath.Join(base, "Jo Smith's data", "bin", "clued-hook")
	if err := os.MkdirAll(filepath.Dir(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	stub := "#!/bin/sh\nprintf '%s ' \"$@\" > \"$(dirname \"$0\")/args\"\n"
	if err := os.WriteFile(launcher, []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	var commands [2]map[string]string
	var hashes [2]map[string]string
	for i, root := range []string{"/plugins/clued", "/plugins/clued~g2"} {
		t.Setenv("CLAUDE_PLUGIN_ROOT", root)
		o := codexOpts(t)
		o.Launcher = launcher
		if err := register.CodexInstall(reg, o); err != nil {
			t.Fatal(err)
		}
		d := parseCodex(t, o.HooksFile)
		commands[i], hashes[i] = map[string]string{}, map[string]string{}
		for ev, g := range d.Hooks {
			c := g[0].Hooks[0].Command
			commands[i][ev] = c
			hashes[i][ev] = codex.DefinitionHash(ev, g[0].Matcher, c, g[0].Hooks[0].Timeout)
		}
	}
	for ev, c := range commands[0] {
		if commands[1][ev] != c || hashes[0][ev] != hashes[1][ev] {
			t.Errorf("%s differs across plugin roots", ev)
		}
	}
	cmd := commands[0]["Stop"]
	if out, err := exec.Command("sh", "-c", cmd).CombinedOutput(); err != nil {
		t.Fatalf("sh -c %q: %v %s", cmd, err, out)
	}
	if got := readFile(t, filepath.Join(filepath.Dir(launcher), "args")); got != "hook run --agent codex " {
		t.Errorf("stub args = %q", got)
	}
}

func TestCodexUninstallRemovesOnlyOurs(t *testing.T) {
	o := codexOpts(t)
	os.MkdirAll(filepath.Dir(o.HooksFile), 0o755)
	os.WriteFile(o.HooksFile, []byte(userHooks), 0o644)
	if err := register.CodexInstall(codexReg(t), o); err != nil {
		t.Fatal(err)
	}
	if err := register.CodexUninstall(o); err != nil {
		t.Fatal(err)
	}
	d := parseCodex(t, o.HooksFile)
	if len(d.Hooks) != 1 || len(d.Hooks["PreToolUse"]) != 1 || d.Hooks["PreToolUse"][0].Hooks[0].Command != "/usr/local/bin/mine" {
		t.Errorf("after uninstall: %s", readFile(t, o.HooksFile))
	}
	if _, err := os.Stat(o.RecordFile); !os.IsNotExist(err) {
		t.Error("record kept")
	}
	// Nothing of the user's: the file goes away.
	o2 := codexOpts(t)
	register.CodexInstall(codexReg(t), o2)
	if err := register.CodexUninstall(o2); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(o2.HooksFile); !os.IsNotExist(err) {
		t.Error("empty hooks file kept")
	}
	// No record: nothing to do.
	if err := register.CodexUninstall(codexOpts(t)); err != nil {
		t.Fatal(err)
	}
}

func recordOf(t *testing.T, o register.CodexOptions) (rec struct {
	HooksFile string `json:"hooksFile"`
	Entries   []struct {
		Event string `json:"event"`
		Group int    `json:"group"`
		Hash  string `json:"hash"`
	} `json:"entries"`
}) {
	t.Helper()
	if err := json.Unmarshal([]byte(readFile(t, o.RecordFile)), &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func cluedGroups(t *testing.T, o register.CodexOptions, ev string) int {
	t.Helper()
	n := 0
	for _, g := range parseCodex(t, o.HooksFile).Hooks[ev] {
		for _, h := range g.Hooks {
			if strings.HasSuffix(h.Command, "hook run --agent codex") {
				n++
			}
		}
	}
	return n
}

// No entry carries additionalContextLimit (review I-3): 2500 tokens is
// Codex's default, so writing it changes nothing but adds a hash input no
// recording has observed. The recorded hash is the plain definition hash.
func TestCodexEntriesCarryNoContextLimit(t *testing.T) {
	o := codexOpts(t)
	if err := register.CodexInstall(codexReg(t), o); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readFile(t, o.HooksFile), "additionalContextLimit") {
		t.Errorf("hooks.json carries additionalContextLimit:\n%s", readFile(t, o.HooksFile))
	}
	h := parseCodex(t, o.HooksFile).Hooks["SessionStart"][0].Hooks[0]
	want := codex.DefinitionHash("SessionStart", "", h.Command, h.Timeout)
	for _, e := range recordOf(t, o).Entries {
		if e.Event == "SessionStart" && e.Hash != want {
			t.Errorf("recorded hash %s, want %s", e.Hash, want)
		}
	}
}

func TestCodexRecordOfAnotherHooksFileIsRefused(t *testing.T) {
	o := codexOpts(t)
	reg := codexReg(t)
	if err := register.CodexInstall(reg, o); err != nil {
		t.Fatal(err)
	}
	o2 := o
	o2.HooksFile = filepath.Join(t.TempDir(), "hooks.json")
	if err := register.CodexInstall(reg, o2); err == nil {
		t.Error("install into a second file with the first one's record succeeded")
	}
	if _, err := os.Stat(o2.HooksFile); !os.IsNotExist(err) {
		t.Error("second file written")
	}
}

func TestCodexReinstallAfterAUserGroupBeforeOursWasDeleted(t *testing.T) {
	o := codexOpts(t)
	os.MkdirAll(filepath.Dir(o.HooksFile), 0o755)
	os.WriteFile(o.HooksFile, []byte(userHooks), 0o644)
	reg := codexReg(t)
	register.CodexInstall(reg, o)
	var raw map[string]any
	json.Unmarshal([]byte(readFile(t, o.HooksFile)), &raw)
	pre := raw["hooks"].(map[string]any)
	pre["PreToolUse"] = pre["PreToolUse"].([]any)[1:] // the user removed theirs
	out, _ := json.Marshal(raw)
	os.WriteFile(o.HooksFile, out, 0o644)
	if err := register.CodexInstall(reg, o); err != nil {
		t.Fatal(err)
	}
	if n := cluedGroups(t, o, "PreToolUse"); n != 1 {
		t.Errorf("clued groups = %d, want 1", n)
	}
	for _, r := range recordOf(t, o).Entries {
		if r.Event == "PreToolUse" && r.Group != 0 {
			t.Errorf("recorded group %d, want 0", r.Group)
		}
	}
}

func TestCodexReinstallWithoutARecordAdoptsOurGroups(t *testing.T) {
	o := codexOpts(t)
	reg := codexReg(t)
	register.CodexInstall(reg, o)
	before := readFile(t, o.HooksFile)
	os.Remove(o.RecordFile)
	if err := register.CodexInstall(reg, o); err != nil {
		t.Fatal(err)
	}
	if readFile(t, o.HooksFile) != before {
		t.Error("hooks.json changed: groups were duplicated")
	}
	if len(recordOf(t, o).Entries) != 14 {
		t.Error("record not rebuilt")
	}
}

func TestCodexTimeoutEditIsModifiedAndKept(t *testing.T) {
	o := codexOpts(t)
	reg := codexReg(t)
	register.CodexInstall(reg, o)
	edited := strings.Replace(readFile(t, o.HooksFile), `"timeout": 10`, `"timeout": 99`, -1)
	os.WriteFile(o.HooksFile, []byte(edited), 0o644)
	res, _ := register.CodexCheck(reg, o)
	for _, r := range res {
		if r.Event != "SessionEnd" && r.Event != "Interrupt" && r.State != register.CheckModified {
			t.Errorf("%s = %s, want modified", r.Event, r.State)
		}
	}
	if err := register.CodexInstall(reg, o); err != nil {
		t.Fatal(err)
	}
	if readFile(t, o.HooksFile) != edited {
		t.Error("install overwrote an edited entry")
	}
}

// A dangling symlink is refused, not replaced by a regular file: the rule is
// "a symlink is written through", and a link with no target cannot be
// (review M-9).
func TestWriteFileSafelyRefusesADanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "hooks.json")
	if err := os.Symlink(filepath.Join(dir, "missing", "hooks.json"), p); err != nil {
		t.Fatal(err)
	}
	err := register.WriteFileSafely(p, []byte("x"))
	if err == nil || !strings.Contains(err.Error(), "dangling symlink") || !strings.Contains(err.Error(), p) {
		t.Fatalf("err = %v", err)
	}
	if fi, err := os.Lstat(p); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v %v", fi, err)
	}
}
