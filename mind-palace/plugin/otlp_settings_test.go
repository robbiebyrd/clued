package plugin_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// otlpHome is a home with a local-mode config.json (the default ports) and
// a settings.json seeded with seed, and the environment hooks run with
// there: the built binary on PATH, no release download.
func otlpHome(t *testing.T, seed string, withBinary bool, extra ...string) (home string, env []string) {
	t.Helper()
	requireJq(t)
	home = t.TempDir()
	data := filepath.Join(home, ".claude/plugins/data/clued")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "config.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if seed != "" {
		if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(seed), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	path := "/usr/bin:/bin"
	if withBinary {
		path = binaryDir(t) + ":" + path
	}
	env = append([]string{"HOME=" + home, "PATH=" + path, "CLUED_RELEASE_URL=off"}, extra...)
	return home, env
}

func readOTLPSettings(t *testing.T, home string) (raw string, env map[string]string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Env map[string]string `json:"env"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return string(b), s.Env
}

func otlpCA(home string) string {
	return filepath.Join(home, ".claude/plugins/data/clued/otlp-tls/ca.pem")
}

// --on (what /clued-setup runs) points Claude Code's export at the daemon
// over HTTPS, trusting the clued CA, and keeps every other entry.
func TestOTLPSettingsOnWritesTheHTTPSReceiver(t *testing.T) {
	home, env := otlpHome(t, `{"model":"opus","env":{"FOO":"bar"},"permissions":{"allow":[]}}`, true)
	r := runScript(t, hook(t, "otlp-settings"), "", env, "--on")
	if r.code != 0 {
		t.Fatalf("otlp-settings --on: %+v", r)
	}
	raw, got := readOTLPSettings(t, home)
	ca := otlpCA(home)
	want := map[string]string{
		"FOO":                            "bar",
		"CLAUDE_CODE_ENABLE_TELEMETRY":   "1",
		"OTEL_LOGS_EXPORTER":             "otlp",
		"OTEL_EXPORTER_OTLP_PROTOCOL":    "http/json",
		"OTEL_EXPORTER_OTLP_ENDPOINT":    "https://127.0.0.1:8087",
		"OTEL_EXPORTER_OTLP_CERTIFICATE": ca,
		"NODE_EXTRA_CA_CERTS":            ca,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("env %s = %q, want %q", k, got[k], v)
		}
	}
	if _, err := os.Stat(ca); err != nil {
		t.Errorf("the CA was not made: %v", err)
	}
	if !strings.HasPrefix(raw, "{\n  \"model\"") || !strings.Contains(raw, `"permissions"`) {
		t.Errorf("other entries were not kept in place:\n%s", raw)
	}
}

// At every session start register-hooks moves an endpoint at the daemon's
// plain port to the HTTPS receiver; an http/protobuf protocol stays.
func TestRegisterHooksMovesAStalePlainEndpointToHTTPS(t *testing.T) {
	seed := `{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_PROTOCOL":"http/protobuf","OTEL_EXPORTER_OTLP_ENDPOINT":"http://127.0.0.1:8085","OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"http://localhost:8085/"}}`
	home, env := otlpHome(t, seed, true, "CLAUDE_PLUGIN_DATA="+filepath.Join(t.TempDir(), "data"))
	r := runScript(t, hook(t, "register-hooks"), "", env, "--quiet")
	if r.code != 0 {
		t.Fatalf("register-hooks: %+v", r)
	}
	_, got := readOTLPSettings(t, home)
	if got["OTEL_EXPORTER_OTLP_ENDPOINT"] != "https://127.0.0.1:8087" || got["NODE_EXTRA_CA_CERTS"] != otlpCA(home) {
		t.Errorf("not moved to HTTPS: %v", got)
	}
	if _, ok := got["OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"]; ok {
		t.Errorf("the plain logs endpoint stayed: %v", got)
	}
	if got["OTEL_EXPORTER_OTLP_PROTOCOL"] != "http/protobuf" {
		t.Errorf("protocol = %q, want http/protobuf kept", got["OTEL_EXPORTER_OTLP_PROTOCOL"])
	}
	if !strings.Contains(r.stderr, "moved Claude Code's telemetry") {
		t.Errorf("stderr = %q, want the move reported", r.stderr)
	}
}

// Without a stale endpoint register-hooks leaves the telemetry settings
// alone (and makes no certificate).
func TestRegisterHooksLeavesOtherTelemetrySettingsAlone(t *testing.T) {
	seed := `{"env":{"OTEL_EXPORTER_OTLP_ENDPOINT":"http://collector.example:4318","OTEL_LOGS_EXPORTER":"otlp"}}`
	home, env := otlpHome(t, seed, false, "CLAUDE_PLUGIN_DATA="+filepath.Join(t.TempDir(), "data"))
	if r := runScript(t, hook(t, "register-hooks"), "", env, "--quiet"); r.code != 0 {
		t.Fatalf("register-hooks: %+v", r)
	}
	_, got := readOTLPSettings(t, home)
	if got["OTEL_EXPORTER_OTLP_ENDPOINT"] != "http://collector.example:4318" || len(got) != 2 {
		t.Errorf("settings changed: %v", got)
	}
	mustNotExist(t, otlpCA(home), "a certificate")
}

// When the certificate cannot be made (no binary here), a stale plain
// endpoint is removed rather than left to leak.
func TestOTLPSettingsDropsAStaleEndpointItCannotMove(t *testing.T) {
	home, env := otlpHome(t, `{"env":{"OTEL_EXPORTER_OTLP_ENDPOINT":"http://127.0.0.1:8085","FOO":"bar"}}`, false)
	if r := runScript(t, hook(t, "otlp-settings"), "", env); r.code != 0 || !strings.Contains(r.stderr, "removed Claude Code's telemetry endpoint") {
		t.Fatalf("otlp-settings: %+v", r)
	}
	_, got := readOTLPSettings(t, home)
	if _, ok := got["OTEL_EXPORTER_OTLP_ENDPOINT"]; ok || got["FOO"] != "bar" {
		t.Errorf("env = %v, want the plain endpoint gone and FOO kept", got)
	}
}

// A NODE_EXTRA_CA_CERTS that names another file (a corporate proxy's CA) is
// kept: Claude Code reads one file, and replacing it would break its API
// traffic. The user is told to add the clued CA to it.
func TestOTLPSettingsKeepsAnotherExtraCAFile(t *testing.T) {
	for name, tc := range map[string]struct{ seed, extra string }{
		"in settings":        {seed: `{"env":{"NODE_EXTRA_CA_CERTS":"/etc/ssl/corp.pem"}}`},
		"in the environment": {seed: `{}`, extra: "NODE_EXTRA_CA_CERTS=/etc/ssl/corp.pem"},
	} {
		t.Run(name, func(t *testing.T) {
			var extra []string
			if tc.extra != "" {
				extra = append(extra, tc.extra)
			}
			home, env := otlpHome(t, tc.seed, true, extra...)
			r := runScript(t, hook(t, "otlp-settings"), "", env, "--on")
			if r.code != 0 || !strings.Contains(r.stderr, "/etc/ssl/corp.pem") || !strings.Contains(r.stderr, otlpCA(home)) {
				t.Fatalf("otlp-settings --on: %+v", r)
			}
			_, got := readOTLPSettings(t, home)
			if v, set := got["NODE_EXTRA_CA_CERTS"]; (tc.extra == "" && v != "/etc/ssl/corp.pem") || (tc.extra != "" && set) {
				t.Errorf("NODE_EXTRA_CA_CERTS = %q (set %v), want the user's left as it was", v, set)
			}
			if got["OTEL_EXPORTER_OTLP_ENDPOINT"] != "https://127.0.0.1:8087" || got["OTEL_EXPORTER_OTLP_CERTIFICATE"] != otlpCA(home) {
				t.Errorf("env = %v", got)
			}
		})
	}
}

// --off and the uninstall hook remove what --on wrote, leave the user's own
// entries, and the uninstall hook removes the certificate folder even with
// --keep-config.
func TestUninstallRemovesTheTelemetrySettingsAndTheCertificate(t *testing.T) {
	home, env := otlpHome(t, `{"env":{"FOO":"bar","OTEL_METRICS_EXPORTER":"otlp"}}`, true)
	if r := runScript(t, hook(t, "otlp-settings"), "", env, "--on"); r.code != 0 {
		t.Fatalf("otlp-settings --on: %+v", r)
	}
	r := runScript(t, hook(t, "uninstall"), "", append(env, "CLUED_PORT="+closedPort(t)), "--keep-config")
	if r.code != 0 {
		t.Fatalf("uninstall: %+v", r)
	}
	_, got := readOTLPSettings(t, home)
	if len(got) != 2 || got["FOO"] != "bar" || got["OTEL_METRICS_EXPORTER"] != "otlp" {
		t.Errorf("env after uninstall = %v, want only the user's entries", got)
	}
	mustNotExist(t, filepath.Dir(otlpCA(home)), "the certificate folder")
	for _, want := range []string{"removed Claude Code's telemetry settings", "removed the OTLP receiver's certificate"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q: %q", want, r.stdout)
		}
	}
}
