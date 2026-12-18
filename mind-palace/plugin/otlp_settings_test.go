package plugin_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
// over HTTPS and keeps every other entry. NODE_EXTRA_CA_CERTS is not
// written: Claude Code's exporter does not read it from settings.json, so
// the CA goes into the system's trust store instead (left alone here).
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
	}
	if len(got) != len(want) {
		t.Errorf("env = %v, want %v", got, want)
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
	if !strings.Contains(r.stdout, "CLUED_OTLP_TRUST=off") {
		t.Errorf("stdout = %q, want the skipped trust store named", r.stdout)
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
	if got["OTEL_EXPORTER_OTLP_ENDPOINT"] != "https://127.0.0.1:8087" || got["OTEL_EXPORTER_OTLP_CERTIFICATE"] != otlpCA(home) {
		t.Errorf("not moved to HTTPS: %v", got)
	}
	if got["OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"] != "https://127.0.0.1:8087/v1/logs" {
		t.Errorf("the plain logs endpoint was not moved with its path: %v", got)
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
// endpoint still moves to HTTPS, without the CA variables: with telemetry on,
// removing it would send the logs over plain HTTP to OTel's default
// localhost:4318, while an HTTPS endpoint with no trusted CA fails closed.
func TestOTLPSettingsMovesAStaleEndpointItHasNoCertificateFor(t *testing.T) {
	home, env := otlpHome(t, `{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_ENDPOINT":"http://127.0.0.1:8085","FOO":"bar"}}`, false)
	if r := runScript(t, hook(t, "otlp-settings"), "", env); r.code != 0 || !strings.Contains(r.stderr, "certificate") {
		t.Fatalf("otlp-settings: %+v", r)
	}
	_, got := readOTLPSettings(t, home)
	want := map[string]string{
		"CLAUDE_CODE_ENABLE_TELEMETRY": "1",
		"OTEL_LOGS_EXPORTER":           "otlp",
		"OTEL_EXPORTER_OTLP_ENDPOINT":  "https://127.0.0.1:8087",
		"FOO":                          "bar",
	}
	if len(got) != len(want) {
		t.Errorf("env = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

// A NODE_EXTRA_CA_CERTS that names another file (a corporate proxy's CA) is
// the user's: --on keeps it and says nothing about it (the clued CA goes to
// the system's trust store, which Claude Code reads alongside it). One that
// names the clued CA (what clued 1.2.37 wrote) is removed.
func TestOTLPSettingsOnKeepsAnotherExtraCAFileAndDropsClueds(t *testing.T) {
	home, env := otlpHome(t, `{"env":{"NODE_EXTRA_CA_CERTS":"/etc/ssl/corp.pem"}}`, true)
	r := runScript(t, hook(t, "otlp-settings"), "", env, "--on")
	if r.code != 0 || strings.Contains(r.stderr, "corp.pem") {
		t.Fatalf("otlp-settings --on: %+v", r)
	}
	if _, got := readOTLPSettings(t, home); got["NODE_EXTRA_CA_CERTS"] != "/etc/ssl/corp.pem" || got["OTEL_EXPORTER_OTLP_ENDPOINT"] != "https://127.0.0.1:8087" {
		t.Errorf("env = %v, want the user's file kept", got)
	}

	home, env = otlpHome(t, "", true)
	seed := `{"env":{"NODE_EXTRA_CA_CERTS":"` + otlpCA(home) + `","OTEL_EXPORTER_OTLP_ENDPOINT":"https://127.0.0.1:8087"}}`
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := runScript(t, hook(t, "otlp-settings"), "", env, "--on"); r.code != 0 {
		t.Fatalf("otlp-settings --on: %+v", r)
	}
	if _, got := readOTLPSettings(t, home); got["NODE_EXTRA_CA_CERTS"] != "" {
		t.Errorf("NODE_EXTRA_CA_CERTS = %q, want the clued one removed", got["NODE_EXTRA_CA_CERTS"])
	}
	// --off puts nothing back: clued wrote it.
	if r := runScript(t, hook(t, "otlp-settings"), "", env, "--off"); r.code != 0 {
		t.Fatalf("otlp-settings --off: %+v", r)
	}
	if _, got := readOTLPSettings(t, home); len(got) != 0 {
		t.Errorf("env after --off = %v", got)
	}
}

// At session start (--keep) a NODE_EXTRA_CA_CERTS naming the clued CA is
// removed even with nothing stale: it is useless to the exporter and could
// shadow a proxy's CA file exported in the shell.
func TestOTLPSettingsKeepDropsTheCluedExtraCA(t *testing.T) {
	home, env := otlpHome(t, "", false)
	seed := `{"env":{"NODE_EXTRA_CA_CERTS":"` + otlpCA(home) + `","OTEL_EXPORTER_OTLP_ENDPOINT":"https://127.0.0.1:8087","FOO":"bar"}}`
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := runOTLPSettings(t, env); r.code != 0 {
		t.Fatalf("otlp-settings: %+v", r)
	}
	_, got := readOTLPSettings(t, home)
	if len(got) != 2 || got["FOO"] != "bar" || got["OTEL_EXPORTER_OTLP_ENDPOINT"] != "https://127.0.0.1:8087" {
		t.Errorf("env = %v, want only the clued NODE_EXTRA_CA_CERTS removed", got)
	}
}

// --off and the uninstall hook remove what --on wrote, leave the user's own
// entries, and the uninstall hook removes the certificate folder even with
// --keep-config.
func TestUninstallRemovesTheTelemetrySettingsAndTheCertificate(t *testing.T) {
	home, env := otlpHome(t, `{"env":{"FOO":"bar","OTEL_METRICS_EXPORTER":"console"}}`, true)
	if r := runScript(t, hook(t, "otlp-settings"), "", env, "--on"); r.code != 0 {
		t.Fatalf("otlp-settings --on: %+v", r)
	}
	r := runScript(t, hook(t, "uninstall"), "", append(env, "CLUED_PORT="+closedPort(t)), "--keep-config")
	if r.code != 0 {
		t.Fatalf("uninstall: %+v", r)
	}
	_, got := readOTLPSettings(t, home)
	if len(got) != 2 || got["FOO"] != "bar" || got["OTEL_METRICS_EXPORTER"] != "console" {
		t.Errorf("env after uninstall = %v, want only the user's entries", got)
	}
	mustNotExist(t, filepath.Dir(otlpCA(home)), "the certificate folder")
	for _, want := range []string{"removed Claude Code's telemetry settings", "removed the OTLP receiver's certificate"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q: %q", want, r.stdout)
		}
	}
}

// writeOTLPConfig replaces the home's config.json.
func writeOTLPConfig(t *testing.T, home, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, ".claude/plugins/data/clued/config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runOTLPSettings(t *testing.T, env []string, args ...string) result {
	t.Helper()
	return runScript(t, hook(t, "otlp-settings"), "", env, args...)
}

// --keep never removes a stale endpoint, whatever CLAUDE_CODE_ENABLE_TELEMETRY
// says where the hook runs: the switch may be on only in another launch
// context (a terminal's shell, managed settings), and a session started
// without it must not leave the next one exporting in plain HTTP to
// localhost:4318 (review r5 Q1, Q2). The stale key moves to HTTPS, with the
// CA variables in local mode with a certificate; a dormant HTTPS endpoint is
// harmless.
func TestOTLPSettingsKeepMovesAStaleEndpointWhateverTheSwitch(t *testing.T) {
	for name, tc := range map[string]struct{ seed, key, want string }{
		"switch off": {`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"0","OTEL_EXPORTER_OTLP_ENDPOINT":"http://127.0.0.1:8085"}}`,
			"OTEL_EXPORTER_OTLP_ENDPOINT", "https://127.0.0.1:8087"},
		"switch unset": {`{"env":{"OTEL_EXPORTER_OTLP_ENDPOINT":"http://127.0.0.1:8085"}}`,
			"OTEL_EXPORTER_OTLP_ENDPOINT", "https://127.0.0.1:8087"},
		// Q1: the switch is on only in a terminal's shell, and this session
		// started without it.
		"switch unset, OTEL_LOGS_EXPORTER=otlp": {`{"env":{"OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"http://localhost:8085/v1/logs"}}`,
			"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", "https://127.0.0.1:8087/v1/logs"},
	} {
		t.Run(name, func(t *testing.T) {
			home, env := otlpHome(t, tc.seed, true)
			if r := runOTLPSettings(t, env); r.code != 0 || strings.Contains(r.stderr, "removed") {
				t.Fatalf("otlp-settings: %+v", r)
			}
			_, got := readOTLPSettings(t, home)
			if got[tc.key] != tc.want {
				t.Errorf("%s = %q, want %q (env %v)", tc.key, got[tc.key], tc.want, got)
			}
			if _, set := got["NODE_EXTRA_CA_CERTS"]; set {
				t.Errorf("NODE_EXTRA_CA_CERTS = %q, want it unset", got["NODE_EXTRA_CA_CERTS"])
			}
			cert := "OTEL_EXPORTER_OTLP_CERTIFICATE"
			if tc.key == "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT" {
				cert = "OTEL_EXPORTER_OTLP_LOGS_CERTIFICATE"
			}
			if got[cert] != otlpCA(home) {
				t.Errorf("%s = %q, want the clued CA", cert, got[cert])
			}
			var before struct{ Env map[string]string }
			_ = json.Unmarshal([]byte(tc.seed), &before)
			for k, v := range before.Env {
				if k != tc.key && got[k] != v {
					t.Errorf("%s = %q, want %q kept", k, got[k], v)
				}
			}
		})
	}
}

// Scenario B of the review: the user's own collector endpoint is never
// overwritten; only the stale logs endpoint moves, keeping its /v1/logs
// path, and the CA goes into the logs-only certificate variable.
func TestOTLPSettingsKeepMovesOnlyTheStaleKey(t *testing.T) {
	seed := `{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_METRICS_EXPORTER":"otlp","OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_PROTOCOL":"grpc","OTEL_EXPORTER_OTLP_ENDPOINT":"https://corp.example:4318","OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"http://127.0.0.1:8085/v1/logs"}}`
	home, env := otlpHome(t, seed, true)
	if r := runOTLPSettings(t, env); r.code != 0 {
		t.Fatalf("otlp-settings: %+v", r)
	}
	_, got := readOTLPSettings(t, home)
	want := map[string]string{
		"CLAUDE_CODE_ENABLE_TELEMETRY":        "1",
		"OTEL_METRICS_EXPORTER":               "otlp",
		"OTEL_LOGS_EXPORTER":                  "otlp",
		"OTEL_EXPORTER_OTLP_PROTOCOL":         "grpc",
		"OTEL_EXPORTER_OTLP_ENDPOINT":         "https://corp.example:4318",
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":    "https://127.0.0.1:8087/v1/logs",
		"OTEL_EXPORTER_OTLP_LOGS_CERTIFICATE": otlpCA(home),
	}
	if len(got) != len(want) {
		t.Errorf("env = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

// In remote mode no daemon runs, but a stale endpoint is still moved to the
// HTTPS port, without the CA variables (it fails closed), never dropped:
// without an endpoint Claude Code would export in plain HTTP to
// localhost:4318 whenever telemetry is on.
func TestOTLPSettingsKeepFailsClosedInRemoteMode(t *testing.T) {
	for name, tc := range map[string]struct {
		seed string
		want map[string]string
	}{
		"telemetry on": {
			`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"otlp","OTEL_METRICS_EXPORTER":"none","OTEL_EXPORTER_OTLP_PROTOCOL":"http/json","OTEL_EXPORTER_OTLP_ENDPOINT":"http://127.0.0.1:8085"}}`,
			map[string]string{"CLAUDE_CODE_ENABLE_TELEMETRY": "1", "OTEL_LOGS_EXPORTER": "otlp", "OTEL_METRICS_EXPORTER": "none", "OTEL_EXPORTER_OTLP_PROTOCOL": "http/json", "OTEL_EXPORTER_OTLP_ENDPOINT": "https://127.0.0.1:8087"},
		},
		"logs endpoint": {
			`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"true","OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"http://localhost:8085/v1/logs"}}`,
			map[string]string{"CLAUDE_CODE_ENABLE_TELEMETRY": "true", "OTEL_LOGS_EXPORTER": "otlp", "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT": "https://127.0.0.1:8087/v1/logs"},
		},
		"telemetry off": {
			`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"0","OTEL_EXPORTER_OTLP_ENDPOINT":"http://localhost:8085/"}}`,
			map[string]string{"CLAUDE_CODE_ENABLE_TELEMETRY": "0", "OTEL_EXPORTER_OTLP_ENDPOINT": "https://127.0.0.1:8087"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			home, env := otlpHome(t, tc.seed, true)
			writeOTLPConfig(t, home, `{"serverUrl":"https://clued.example.test"}`)
			if r := runOTLPSettings(t, env); r.code != 0 || !strings.Contains(r.stderr, "remote mode") {
				t.Fatalf("otlp-settings: %+v", r)
			}
			_, got := readOTLPSettings(t, home)
			if len(got) != len(tc.want) {
				t.Errorf("env = %v, want %v", got, tc.want)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q", k, got[k], v)
				}
			}
			mustNotExist(t, otlpCA(home), "a certificate")
		})
	}
}

// --on next to a user's own collector routes only the logs to the daemon.
func TestOTLPSettingsOnKeepsTheUsersCollector(t *testing.T) {
	home, env := otlpHome(t, `{"env":{"OTEL_EXPORTER_OTLP_ENDPOINT":"https://corp.example:4317","OTEL_EXPORTER_OTLP_PROTOCOL":"grpc","OTEL_LOGS_EXPORTER":"console"}}`, true)
	if r := runOTLPSettings(t, env, "--on"); r.code != 0 {
		t.Fatalf("otlp-settings --on: %+v", r)
	}
	_, got := readOTLPSettings(t, home)
	for k, v := range map[string]string{
		"OTEL_EXPORTER_OTLP_ENDPOINT":         "https://corp.example:4317",
		"OTEL_EXPORTER_OTLP_PROTOCOL":         "grpc",
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":    "https://127.0.0.1:8087/v1/logs",
		"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL":    "http/json",
		"OTEL_EXPORTER_OTLP_LOGS_CERTIFICATE": otlpCA(home),
		"OTEL_LOGS_EXPORTER":                  "console,otlp",
	} {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if _, ok := got["OTEL_EXPORTER_OTLP_CERTIFICATE"]; ok {
		t.Error("the generic certificate variable would pin the user's gRPC collector to the clued CA")
	}
	// A logs endpoint of the user's own is refused, not overwritten.
	home, env = otlpHome(t, `{"env":{"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"https://logs.example/v1/logs"}}`, true)
	if r := runOTLPSettings(t, env, "--on"); r.code == 0 || !strings.Contains(r.stderr, "https://logs.example/v1/logs") {
		t.Fatalf("otlp-settings --on over the user's logs endpoint: %+v", r)
	}
	if _, got := readOTLPSettings(t, home); got["OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"] != "https://logs.example/v1/logs" || len(got) != 1 {
		t.Errorf("env = %v", got)
	}
}

// --off puts back what --on changed and removes only what clued wrote.
func TestOTLPSettingsOffRestoresTheUsersValues(t *testing.T) {
	seed := `{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"console","OTEL_METRICS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_METRICS_ENDPOINT":"https://m.example"}}`
	home, env := otlpHome(t, seed, true)
	if r := runOTLPSettings(t, env, "--on"); r.code != 0 {
		t.Fatalf("--on: %+v", r)
	}
	if r := runOTLPSettings(t, env, "--off"); r.code != 0 {
		t.Fatalf("--off: %+v", r)
	}
	_, got := readOTLPSettings(t, home)
	var before struct{ Env map[string]string }
	_ = json.Unmarshal([]byte(seed), &before)
	if len(got) != len(before.Env) {
		t.Errorf("env = %v, want %v", got, before.Env)
	}
	for k, v := range before.Env {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

// The CA variables are recognised in any path form (Windows writes
// C:\Users\…, bash sees /c/Users/…).
func TestOTLPSettingsOffRemovesTheCAInAnyPathForm(t *testing.T) {
	seed := `{"env":{"NODE_EXTRA_CA_CERTS":"C:\\Users\\x\\.claude\\plugins\\data\\clued\\otlp-tls\\ca.pem","OTEL_EXPORTER_OTLP_CERTIFICATE":"C:/Users/x/.claude/plugins/data/clued/otlp-tls/ca.pem","OTEL_EXPORTER_OTLP_ENDPOINT":"https://127.0.0.1:8087","FOO":"bar"}}`
	home, env := otlpHome(t, seed, false)
	if r := runOTLPSettings(t, env, "--off"); r.code != 0 {
		t.Fatalf("--off: %+v", r)
	}
	if _, got := readOTLPSettings(t, home); len(got) != 1 || got["FOO"] != "bar" {
		t.Errorf("env = %v, want only FOO", got)
	}
}

// settings.json keeps its mode and its symlink, and a failing jq leaves
// neither a changed file nor a temp file.
func TestOTLPSettingsWritesKeepModeAndSymlink(t *testing.T) {
	home, env := otlpHome(t, "", true)
	real := filepath.Join(home, "dotfiles", "settings.json")
	if err := os.MkdirAll(filepath.Dir(real), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte(`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_EXPORTER_OTLP_ENDPOINT":"http://127.0.0.1:8085"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, ".claude", "settings.json")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	for _, script := range []string{"otlp-settings", "register-hooks"} {
		if r := runScript(t, hook(t, script), "", append(env, "CLAUDE_PLUGIN_DATA="+filepath.Join(home, "data"))); r.code != 0 {
			t.Fatalf("%s: %+v", script, r)
		}
		if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s replaced the symlink: %v %v", script, info, err)
		}
		if info, _ := os.Stat(real); info.Mode().Perm() != 0o600 {
			t.Errorf("%s left mode %#o, want 0600", script, info.Mode().Perm())
		}
	}
	if _, got := readOTLPSettings(t, home); got["OTEL_EXPORTER_OTLP_ENDPOINT"] != "https://127.0.0.1:8087" {
		t.Errorf("not written through the link: %v", got)
	}
	if err := os.WriteFile(real, []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--on"}, {"--off"}} {
		runOTLPSettings(t, env, args...)
	}
	runScript(t, hook(t, "register-hooks"), "", append(env, "CLAUDE_PLUGIN_DATA="+filepath.Join(home, "data")))
	if b, _ := os.ReadFile(real); string(b) != `{not json` {
		t.Errorf("an unparsable settings file was changed: %q", b)
	}
	for _, dir := range []string{filepath.Dir(real), filepath.Dir(link)} {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if strings.Contains(e.Name(), ".tmp") {
				t.Errorf("temp file left behind: %s", filepath.Join(dir, e.Name()))
			}
		}
	}
}

// With the telemetry on and the clued CA in no trust store Claude Code
// reads, check-setup says so at session start; a NODE_EXTRA_CA_CERTS file
// in Claude Code's environment that holds the CA counts as trusted.
func TestCheckSetupWarnsWhileTheCluedCAIsNotTrusted(t *testing.T) {
	home, env := otlpHome(t, `{}`, true)
	if r := runOTLPSettings(t, env, "--on"); r.code != 0 {
		t.Fatalf("--on: %+v", r)
	}
	// --check only reads the system store; a CA made a moment ago is not in it.
	check := append(slices.Clip(env), "CLUED_OTLP_TRUST=on")
	r := runScript(t, hook(t, "check-setup"), "", check)
	if msg := systemMessage(t, r); !strings.Contains(msg, "trust store does not accept") || !strings.Contains(msg, "otlp-settings") {
		t.Errorf("check-setup = %q, want the untrusted CA reported", msg)
	}
	// Claude Code started with a NODE_EXTRA_CA_CERTS file holding the CA.
	bundle := filepath.Join(t.TempDir(), "bundle.pem")
	ca, _ := os.ReadFile(otlpCA(home))
	if err := os.WriteFile(bundle, append([]byte("-----BEGIN CERTIFICATE-----\nQUJD\n-----END CERTIFICATE-----\n"), ca...), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := runScript(t, hook(t, "check-setup"), "", append(check, "NODE_EXTRA_CA_CERTS="+bundle)); strings.Contains(r.stdout, "trust store") {
		t.Errorf("check-setup still warns: %q", r.stdout)
	}
	// CLUED_OTLP_TRUST=off: the user trusts it another way.
	if r := runScript(t, hook(t, "check-setup"), "", env); strings.Contains(r.stdout, "trust store") {
		t.Errorf("check-setup warns with CLUED_OTLP_TRUST=off: %q", r.stdout)
	}
}

// --off after the session-start migration (no record) leaves no OTLP
// exporter without an endpoint: the export would go over plain HTTP to
// localhost:4318. otlp leaves OTEL_LOGS_EXPORTER (and a metrics exporter
// that used the generic endpoint); the user's other exporters and
// endpoints stay.
func TestOTLPSettingsOffLeavesNoExporterWithoutAnEndpoint(t *testing.T) {
	for name, tc := range map[string]struct {
		seed string
		want map[string]string
	}{
		"documented config": {
			`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"otlp","OTEL_METRICS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_PROTOCOL":"http/json","OTEL_EXPORTER_OTLP_ENDPOINT":"http://127.0.0.1:8085"}}`,
			map[string]string{"CLAUDE_CODE_ENABLE_TELEMETRY": "1", "OTEL_EXPORTER_OTLP_PROTOCOL": "http/json"},
		},
		"other exporters and endpoints kept": {
			`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"console,otlp","OTEL_METRICS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_METRICS_ENDPOINT":"https://m.example","OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"http://127.0.0.1:8085/v1/logs"}}`,
			map[string]string{"CLAUDE_CODE_ENABLE_TELEMETRY": "1", "OTEL_LOGS_EXPORTER": "console", "OTEL_METRICS_EXPORTER": "otlp", "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT": "https://m.example"},
		},
		"the user's generic endpoint kept": {
			`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_ENDPOINT":"https://corp.example:4318","OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"http://127.0.0.1:8085/v1/logs"}}`,
			map[string]string{"CLAUDE_CODE_ENABLE_TELEMETRY": "1", "OTEL_LOGS_EXPORTER": "otlp", "OTEL_EXPORTER_OTLP_ENDPOINT": "https://corp.example:4318"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			home, env := otlpHome(t, tc.seed, true)
			if r := runOTLPSettings(t, env); r.code != 0 {
				t.Fatalf("--keep: %+v", r)
			}
			if r := runOTLPSettings(t, env, "--off"); r.code != 0 {
				t.Fatalf("--off: %+v", r)
			}
			_, got := readOTLPSettings(t, home)
			if len(got) != len(tc.want) {
				t.Errorf("env = %v, want %v", got, tc.want)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

// A settings file that cannot be written is reported as such, not as a
// removal (review m1).
func TestOTLPSettingsKeepSaysWhenItCannotUpdate(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only folder")
	}
	home, env := otlpHome(t, "", true)
	dir := filepath.Join(home, "ro")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	seed := `{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"0","OTEL_EXPORTER_OTLP_ENDPOINT":"http://127.0.0.1:8085"}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "settings.json"), filepath.Join(home, ".claude", "settings.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	r := runOTLPSettings(t, env)
	if r.code != 0 || strings.Contains(r.stderr, "removed") || !strings.Contains(r.stderr, "could not update") {
		t.Fatalf("otlp-settings on a read-only settings file: %+v", r)
	}
}

// --off keeps the record when it could not apply it, and a record that does
// not parse is read as empty rather than stopping --off (review m2).
func TestOTLPSettingsOffKeepsTheRecordItCouldNotApply(t *testing.T) {
	home, env := otlpHome(t, `{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"0"}}`, true)
	if r := runOTLPSettings(t, env, "--on"); r.code != 0 {
		t.Fatalf("--on: %+v", r)
	}
	record := filepath.Join(home, ".claude/plugins/data/clued/otlp-settings.json")
	settings := filepath.Join(home, ".claude", "settings.json")
	good, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	runOTLPSettings(t, env, "--off")
	if _, err := os.Stat(record); err != nil {
		t.Fatalf("the record went with a settings file --off could not read: %v", err)
	}
	if err := os.WriteFile(settings, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := runOTLPSettings(t, env, "--off"); r.code != 0 {
		t.Fatalf("--off: %+v", r)
	}
	if _, got := readOTLPSettings(t, home); len(got) != 1 || got["CLAUDE_CODE_ENABLE_TELEMETRY"] != "0" {
		t.Errorf("env = %v, want the user's CLAUDE_CODE_ENABLE_TELEMETRY=0 back", got)
	}
	mustNotExist(t, record, "the record")

	// An empty record: --off still removes clued's settings.
	if r := runOTLPSettings(t, env, "--on"); r.code != 0 {
		t.Fatalf("--on: %+v", r)
	}
	if err := os.WriteFile(record, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := runOTLPSettings(t, env, "--off"); r.code != 0 {
		t.Fatalf("--off: %+v", r)
	}
	if _, got := readOTLPSettings(t, home); got["OTEL_EXPORTER_OTLP_ENDPOINT"] != "" || got["NODE_EXTRA_CA_CERTS"] != "" {
		t.Errorf("env = %v, want clued's endpoint and CA gone", got)
	}
}

// A failed rename leaves no temp file behind and is reported as a failure
// (review m3).
func TestSettingsWriteCleansUpAFailedRename(t *testing.T) {
	home, env := otlpHome(t, `{"env":{"FOO":"bar"}}`, true)
	bin := filepath.Join(home, "fakebin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "mv"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for i, e := range env {
		if strings.HasPrefix(e, "PATH=") {
			env[i] = "PATH=" + bin + ":" + strings.TrimPrefix(e, "PATH=")
		}
	}
	if r := runOTLPSettings(t, env, "--on"); r.code == 0 {
		t.Errorf("--on reported success with the settings not written: %+v", r)
	}
	entries, _ := os.ReadDir(filepath.Join(home, ".claude"))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Errorf("temp file left behind: %s", e.Name())
		}
	}
}

// --off settles each signal once the record is applied: otlp left in an
// exporter with no endpoint goes, whoever set it, the user's own bare otlp
// from before --on included (it fails closed). Review r2 P1: the user edits
// the exporter --on made; r3 P3: --on runs again after that edit.
func TestOTLPSettingsOffLeavesNoOtlpWithoutAnEndpoint(t *testing.T) {
	for name, tc := range map[string]struct {
		seed    string
		onAgain bool
	}{
		"edited after --on":               {`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"console"}}`, false},
		"edited after --on, --on again":   {`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"console"}}`, true},
		"the user's own otlp before --on": {`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"console","OTEL_TRACES_EXPORTER":"otlp"}}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			home, env := otlpHome(t, tc.seed, true)
			if r := runOTLPSettings(t, env, "--on"); r.code != 0 {
				t.Fatalf("--on: %+v", r)
			}
			settings := filepath.Join(home, ".claude", "settings.json")
			b, err := os.ReadFile(settings)
			if err != nil {
				t.Fatal(err)
			}
			// The user drops console from the exporter --on made console,otlp.
			edited := strings.Replace(string(b), `"console,otlp"`, `"otlp"`, 1)
			if edited == string(b) {
				t.Fatalf("--on did not write console,otlp: %s", b)
			}
			if err := os.WriteFile(settings, []byte(edited), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.onAgain {
				if r := runOTLPSettings(t, env, "--on"); r.code != 0 {
					t.Fatalf("--on again: %+v", r)
				}
			}
			if r := runOTLPSettings(t, env, "--off"); r.code != 0 {
				t.Fatalf("--off: %+v", r)
			}
			_, got := readOTLPSettings(t, home)
			want := map[string]string{"CLAUDE_CODE_ENABLE_TELEMETRY": "1"}
			if len(got) != len(want) {
				t.Errorf("env = %v, want %v", got, want)
			}
			for k, v := range want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

// read_record prints {} when there is no record, in bash 3.2 too (macOS's
// /bin/bash), where "${r:-{\}}" kept the backslash (review r2 P2). The
// function is taken from the hook as it is and run with jq failing, with
// this bash and, when CLUED_TEST_BASH32 names a bash 3.2 binary, with it.
func TestOTLPSettingsReadRecordDefaultsToAnEmptyObject(t *testing.T) {
	script := `eval "$(sed -n '/^read_record()/,/^}/p' "$1")"; RECORD=/nonexistent; jq() { return 1; }; read_record`
	src := hook(t, "otlp-settings")
	check := func(t *testing.T, name string, args ...string) {
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		if err != nil || string(out) != "{}" {
			t.Errorf("%s: read_record = %q (%v), want {}", name, out, err)
		}
	}
	check(t, "bash", "bash", "-c", script, "bash", src)
	if b := os.Getenv("CLUED_TEST_BASH32"); b != "" {
		check(t, b, b, "-c", script, "bash", src)
	} else {
		t.Log("CLUED_TEST_BASH32 is not set: checked with this bash only")
	}
}

// Only the signals whose endpoint --off removed are settled: a user's own
// bare otlp (their collector on localhost:4318) for a signal clued never
// gave an endpoint survives, while the logs that lost clued's logs endpoint
// stop.
func TestOTLPSettingsOffLeavesSignalsCluedNeverServed(t *testing.T) {
	home, env := otlpHome(t, `{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_METRICS_EXPORTER":"otlp","OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"http://127.0.0.1:8085/v1/logs"}}`, true)
	if r := runOTLPSettings(t, env); r.code != 0 {
		t.Fatalf("--keep: %+v", r)
	}
	if _, got := readOTLPSettings(t, home); got["OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"] != "https://127.0.0.1:8087/v1/logs" {
		t.Fatalf("the migration did not move the logs endpoint: %v", got)
	}
	if r := runOTLPSettings(t, env, "--off"); r.code != 0 {
		t.Fatalf("--off: %+v", r)
	}
	_, got := readOTLPSettings(t, home)
	want := map[string]string{"CLAUDE_CODE_ENABLE_TELEMETRY": "1", "OTEL_METRICS_EXPORTER": "otlp"}
	if len(got) != len(want) {
		t.Errorf("env = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

// No exporter value means "off": with CLAUDE_CODE_ENABLE_TELEMETRY on,
// OTEL_LOGS_EXPORTER=none still leaves the metrics exporter using the
// generic endpoint, so a stale one moves to HTTPS (review r4 K1) instead of
// going and sending the metrics in plain HTTP to localhost:4318.
func TestOTLPSettingsKeepMovesAStaleEndpointWhileAnyExporterUsesIt(t *testing.T) {
	seed := `{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"none","OTEL_METRICS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_ENDPOINT":"http://127.0.0.1:8085"}}`
	home, env := otlpHome(t, seed, true)
	if r := runOTLPSettings(t, env); r.code != 0 {
		t.Fatalf("otlp-settings: %+v", r)
	}
	_, got := readOTLPSettings(t, home)
	for k, v := range map[string]string{
		"CLAUDE_CODE_ENABLE_TELEMETRY": "1",
		"OTEL_LOGS_EXPORTER":           "none",
		"OTEL_METRICS_EXPORTER":        "otlp",
		"OTEL_EXPORTER_OTLP_ENDPOINT":  "https://127.0.0.1:8087",
	} {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	// Telemetry on in Claude Code's environment, not in settings: the same.
	home, env = otlpHome(t, `{"env":{"OTEL_METRICS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_ENDPOINT":"http://127.0.0.1:8085"}}`, true, "CLAUDE_CODE_ENABLE_TELEMETRY=1")
	if r := runOTLPSettings(t, env); r.code != 0 {
		t.Fatalf("otlp-settings: %+v", r)
	}
	if _, got := readOTLPSettings(t, home); got["OTEL_EXPORTER_OTLP_ENDPOINT"] != "https://127.0.0.1:8087" {
		t.Errorf("env = %v, want the endpoint moved to HTTPS", got)
	}
}
