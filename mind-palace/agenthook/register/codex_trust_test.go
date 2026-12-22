package register_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/register"
)

func trustTable(t *testing.T, p string) map[string]string {
	t.Helper()
	var v struct {
		Hooks struct {
			State map[string]struct {
				TrustedHash string `toml:"trusted_hash"`
			}
		}
	}
	if _, err := toml.Decode(readFile(t, p), &v); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for k, s := range v.Hooks.State {
		out[k] = s.TrustedHash
	}
	return out
}

func states(t *testing.T, o register.CodexOptions) map[register.CheckState]int {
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

func TestMissingConfigTomlCreated(t *testing.T) {
	o := codexOpts(t)
	if err := register.CodexInstall(codexReg(t), o); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(o.ConfigToml)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", fi, err)
	}
	tt := trustTable(t, o.ConfigToml)
	if len(tt) != 14 {
		t.Fatalf("trust rows = %d", len(tt))
	}
	if s := readFile(t, o.ConfigToml); strings.Count(s, "[") != 14 {
		t.Errorf("config holds more than clued's tables: %s", s)
	}
	if m := states(t, o); m[register.CheckOK] != 14 {
		t.Errorf("states = %v", m)
	}
	// idempotent
	before := readFile(t, o.ConfigToml)
	register.CodexInstall(codexReg(t), o)
	if readFile(t, o.ConfigToml) != before {
		t.Error("reinstall changed config.toml")
	}
}

func TestTrustHashesMatchVectors(t *testing.T) {
	o := codexOpts(t)
	register.CodexInstall(codexReg(t), o)
	cmd := register.Quote(o.Launcher) + " hook run --agent codex"
	// The identity Codex hashes (README "What the hash covers"), written out
	// by hand: compact JSON, keys sorted.
	sum := sha256.Sum256([]byte(`{"event_name":"stop","hooks":[{"async":false,"command":` + jsonStr(cmd) + `,"timeout":10,"type":"command"}]}`))
	want := "sha256:" + hex.EncodeToString(sum[:])
	tt := trustTable(t, o.ConfigToml)
	if got := tt[o.HooksFile+":stop:0:0"]; got != want {
		t.Errorf("stop hash = %s, want %s", got, want)
	}
	sum = sha256.Sum256([]byte(`{"event_name":"session_start","hooks":[{"async":false,"command":` + jsonStr(cmd) + `,"timeout":10,"type":"command"}]}`))
	if got, want := tt[o.HooksFile+":session_start:0:0"], "sha256:"+hex.EncodeToString(sum[:]); got != want {
		t.Errorf("session_start hash = %s, want %s", got, want)
	}
	sum = sha256.Sum256([]byte(`{"event_name":"session_end","hooks":[{"async":false,"command":` + jsonStr(cmd) + `,"timeout":3,"type":"command"}]}`))
	if got, want := tt[o.HooksFile+":session_end:0:0"], "sha256:"+hex.EncodeToString(sum[:]); got != want {
		t.Errorf("session_end hash = %s, want %s", got, want)
	}
}

func jsonStr(s string) string {
	b := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
	return `"` + b + `"`
}

func TestCodexInstallKeepsUserConfigBytes(t *testing.T) {
	o := codexOpts(t)
	os.MkdirAll(filepath.Dir(o.ConfigToml), 0o755)
	user := "# mine\r\nmodel = \"x\"\r\n\r\n[hooks.state.\"/x:stop:0:0\"]\r\ntrusted_hash = \"sha256:u\"\r\n"
	os.WriteFile(o.ConfigToml, []byte(user), 0o640)
	if err := register.CodexInstall(codexReg(t), o); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(readFile(t, o.ConfigToml), user) {
		t.Error("user bytes changed")
	}
	if fi, _ := os.Stat(o.ConfigToml); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v", fi.Mode())
	}
	if trustTable(t, o.ConfigToml)["/x:stop:0:0"] != "sha256:u" {
		t.Error("user row lost")
	}
}

func TestCodexInstallRefusesUnparsableConfig(t *testing.T) {
	o := codexOpts(t)
	os.MkdirAll(filepath.Dir(o.ConfigToml), 0o755)
	bad := "[oops\n"
	os.WriteFile(o.ConfigToml, []byte(bad), 0o600)
	err := register.CodexInstall(codexReg(t), o)
	if !errors.Is(err, register.ErrTomlUnparsable) {
		t.Fatalf("err = %v", err)
	}
	if readFile(t, o.ConfigToml) != bad {
		t.Error("config.toml touched")
	}
	if _, err := os.Stat(o.HooksFile); !os.IsNotExist(err) {
		t.Error("hooks.json written despite the failure")
	}
}

func TestTrustRewrittenAfterPositionChange(t *testing.T) {
	o := codexOpts(t)
	reg := codexReg(t)
	register.CodexInstall(reg, o)
	old := trustTable(t, o.ConfigToml)
	// A user group inserted before clued's Stop group.
	d := readFile(t, o.HooksFile)
	d = strings.Replace(d, `"Stop": [`, `"Stop": [{"hooks":[{"type":"command","command":"/mine"}]},`, 1)
	os.WriteFile(o.HooksFile, []byte(d), 0o644)
	res, _ := register.CodexCheck(reg, o)
	found := false
	for _, r := range res {
		if r.Event == "Stop" {
			found = true
			if r.State != register.CheckUntrusted || !strings.Contains(r.Next, "register-hooks --codex") {
				t.Errorf("%+v", r)
			}
		}
	}
	if !found {
		t.Fatal("no Stop result")
	}
	if err := register.CodexInstall(reg, o); err != nil {
		t.Fatal(err)
	}
	now := trustTable(t, o.ConfigToml)
	if _, ok := now[o.HooksFile+":stop:0:0"]; ok {
		t.Error("stale key kept")
	}
	if now[o.HooksFile+":stop:1:0"] != old[o.HooksFile+":stop:0:0"] {
		t.Errorf("new key missing: %v", now)
	}
	if m := states(t, o); m[register.CheckOK] != 14 {
		t.Errorf("states = %v", m)
	}
}

func TestCheckHashMismatchPointsToHooksReview(t *testing.T) {
	o := codexOpts(t)
	register.CodexInstall(codexReg(t), o)
	s := readFile(t, o.ConfigToml)
	s = strings.Replace(s, "trusted_hash = \"sha256:", "trusted_hash = \"sha256:0", 1)
	os.WriteFile(o.ConfigToml, []byte(s), 0o600)
	res, _ := register.CodexCheck(codexReg(t), o)
	n := 0
	for _, r := range res {
		if r.State == register.CheckUntrusted {
			n++
			if !strings.Contains(r.Next, "/hooks") {
				t.Errorf("%+v", r)
			}
		}
	}
	if n != 1 {
		t.Errorf("untrusted = %d", n)
	}
}

func TestModifiedEntryGetsNoTrust(t *testing.T) {
	o := codexOpts(t)
	reg := codexReg(t)
	register.CodexInstall(reg, o)
	d := readFile(t, o.HooksFile)
	d = strings.Replace(d, `"timeout": 10`, `"timeout": 99`, 1) // some event's entry
	os.WriteFile(o.HooksFile, []byte(d), 0o644)
	os.Remove(o.ConfigToml)
	if err := register.CodexInstall(reg, o); err != nil {
		t.Fatal(err)
	}
	if n := len(trustTable(t, o.ConfigToml)); n != 13 {
		t.Errorf("trust rows = %d, want 13 (the edited entry is not trusted)", n)
	}
}

func TestUninstallRemovesTrustTables(t *testing.T) {
	o := codexOpts(t)
	os.MkdirAll(filepath.Dir(o.ConfigToml), 0o755)
	user := "model = \"x\"\n"
	os.WriteFile(o.ConfigToml, []byte(user), 0o600)
	register.CodexInstall(codexReg(t), o)
	if err := register.CodexUninstall(o); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, o.ConfigToml); got != user {
		t.Errorf("config.toml = %q", got)
	}
}

func TestUninstallRejectsRelativeHooksFileInRecord(t *testing.T) {
	o := codexOpts(t)
	register.CodexInstall(codexReg(t), o)
	rec := readFile(t, o.RecordFile)
	rec = strings.Replace(rec, `"hooksFile": "`+o.HooksFile+`"`, `"hooksFile": "rel/hooks.json"`, 1)
	os.WriteFile(o.RecordFile, []byte(rec), 0o600)
	if err := register.CodexUninstall(o); err == nil {
		t.Fatal("relative hooksFile accepted")
	}
}

func TestUninstallKeepsFileThisRunRemovedNothingFrom(t *testing.T) {
	o := codexOpts(t)
	register.CodexInstall(codexReg(t), o)
	os.WriteFile(o.HooksFile, []byte("{}"), 0o644) // clued's groups already gone
	if err := register.CodexUninstall(o); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(o.HooksFile); err != nil {
		t.Error("a file this run removed nothing from was deleted")
	}
}

// A user inserts a group of their own before clued's Stop group and reviews it
// in Codex, which writes its hash at the key clued used to stand at. That row
// is the user's, not stale: neither a reinstall nor an uninstall removes it.
func TestStaleCleanupKeepsAUserReviewedRow(t *testing.T) {
	for _, uninstall := range []bool{false, true} {
		o := codexOpts(t)
		reg := codexReg(t)
		register.CodexInstall(reg, o)
		d := readFile(t, o.HooksFile)
		d = strings.Replace(d, `"Stop": [`, `"Stop": [{"hooks":[{"type":"command","command":"/mine"}]},`, 1)
		os.WriteFile(o.HooksFile, []byte(d), 0o644)
		key := o.HooksFile + ":stop:0:0"
		c := readFile(t, o.ConfigToml)
		i := strings.Index(c, `[hooks.state."`+key+`"]`)
		j := i + strings.Index(c[i:], "\n") + 1
		k := j + strings.Index(c[j:], "\n") + 1
		c = c[:j] + "trusted_hash = \"sha256:USERS-OWN\"\n" + c[k:]
		os.WriteFile(o.ConfigToml, []byte(c), 0o600)
		if uninstall {
			if err := register.CodexUninstall(o); err != nil {
				t.Fatal(err)
			}
		} else if err := register.CodexInstall(reg, o); err != nil {
			t.Fatal(err)
		}
		if got := trustTable(t, o.ConfigToml)[key]; got != "sha256:USERS-OWN" {
			t.Errorf("uninstall=%v: user's row = %q", uninstall, got)
		}
	}
}

func TestUninstallWithUnparsableConfigStillRemovesHooksAndRecord(t *testing.T) {
	o := codexOpts(t)
	register.CodexInstall(codexReg(t), o)
	os.WriteFile(o.ConfigToml, []byte("[oops\n"), 0o600)
	err := register.CodexUninstall(o)
	if !errors.Is(err, register.ErrTomlUnparsable) {
		t.Fatalf("err = %v", err)
	}
	if _, e := os.Stat(o.HooksFile); !os.IsNotExist(e) {
		t.Error("hooks.json kept")
	}
	if _, e := os.Stat(o.RecordFile); !os.IsNotExist(e) {
		t.Error("record kept")
	}
}
