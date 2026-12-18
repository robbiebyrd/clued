package cli

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/otlptls"
)

func runOTLPTrust(t *testing.T, config string, args ...string) map[string]any {
	t.Helper()
	r := runSessionConfig(t, config, append([]string{"otlp-trust"}, args...)...)
	res, _ := sessionResult(t, r).(map[string]any)
	return res
}

// fakeOTLPVerify replaces the system-store check with ok.
func fakeOTLPVerify(t *testing.T, ok bool) *[]string {
	t.Helper()
	var dirs []string
	saved := otlpVerify
	t.Cleanup(func() { otlpVerify = saved })
	otlpVerify = func(dir string) error {
		dirs = append(dirs, dir)
		if ok {
			return nil
		}
		return errors.New("x509: certificate signed by unknown authority")
	}
	return &dirs
}

// otlp-trust makes the certificate, installs the CA in the system store
// only (Claude Code reads no browser database), under a name of its own,
// and reports whether the receiver now verifies.
func TestSessionOTLPTrustInstallsTheCAInTheSystemStore(t *testing.T) {
	sessionEnv(t, memsession.New())
	freeOTLPPort(t)
	config := filepath.Join(privateDir(t), "config.json")
	ca := otlptls.CAPath(filepath.Join(filepath.Dir(config), otlptls.DirName))

	ran := fakeTrust(t, false, false)
	fakeOTLPVerify(t, false)
	res := runOTLPTrust(t, config)
	pending, _ := res["pending"].([]any)
	if len(pending) != 1 || !strings.HasPrefix(pending[0].(string), "sudo install -m 0644 "+ca+" /usr/local/share/ca-certificates/clued-otlp-ca-") {
		t.Fatalf("pending = %v", res["pending"])
	}
	if strings.Contains(strings.Join(*ran, "\n"), "certutil") {
		t.Errorf("a browser database was changed: %v", *ran)
	}
	if res["trusted"] != false || res["trust_error"] == "" {
		t.Errorf("trusted = %v (%v), want false with a reason", res["trusted"], res["trust_error"])
	}

	// With passwordless sudo the step runs and the receiver verifies.
	ran = fakeTrust(t, false, true)
	dirs := fakeOTLPVerify(t, true)
	res = runOTLPTrust(t, config)
	if pending, _ := res["pending"].([]any); len(pending) != 0 || res["trusted"] != true {
		t.Errorf("with sudo: pending %v, trusted %v", res["pending"], res["trusted"])
	}
	if !strings.Contains(strings.Join(*ran, "\n"), "sudo -n update-ca-certificates") {
		t.Errorf("ran %v", *ran)
	}
	if len(*dirs) != 1 || (*dirs)[0] != filepath.Dir(ca) {
		t.Errorf("verified %v, want the receiver's folder", *dirs)
	}

	// --check changes nothing; --remove takes the file out.
	ran = fakeTrust(t, true, false)
	res = runOTLPTrust(t, config, "--check")
	if len(*ran) != 0 || res["trusted"] != true {
		t.Errorf("--check ran %v, trusted %v", *ran, res["trusted"])
	}
	res = runOTLPTrust(t, config, "--remove")
	if res["removed"] != true || res["trusted"] != nil || !strings.Contains(strings.Join(*ran, "\n"), "rm -f /usr/local/share/ca-certificates/clued-otlp-ca-") {
		t.Errorf("--remove: %v ran %v", res, *ran)
	}
}

// --remove with no certificate made is a no-op that succeeds (uninstall
// runs it on every machine).
func TestSessionOTLPTrustRemoveWithoutACertificate(t *testing.T) {
	sessionEnv(t, memsession.New())
	config := filepath.Join(privateDir(t), "config.json")
	ran := fakeTrust(t, true, false)
	res := runOTLPTrust(t, config, "--remove")
	if len(*ran) != 0 {
		t.Errorf("ran %v", *ran)
	}
	raw, _ := json.Marshal(res)
	if !strings.Contains(string(raw), `"steps":[]`) {
		t.Errorf("result = %s", raw)
	}
}
