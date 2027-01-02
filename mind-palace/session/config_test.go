package session

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
)

var configEnvKeys = []string{
	"CLUED_MONGO_URL", "CLUED_DB_NAME", "CLUED_PORT", "CLUED_PROJECTS_DIR",
	"CLUED_FILE_HISTORY_DIR", "CLUED_CLAUDE_APP_CONFIG_PATH", "CLUED_WAL_PATH",
	"CLUED_SERVER_URL", "CLUED_SERVER_TOKEN", "CLUED_SERVER_CA_FILE", "CLUED_SERVER_INSECURE",
	"CLUED_SERVER_KEY", "CLUED_CAPTURE_CONTENT", "CLUED_CAPTURE_LINKS", "CLUED_TICKET_PROJECTS", "CLUED_CODE_SYNC", "CLUED_CODE_SYNC_MAX_FILE_BYTES",
	"CLUED_MEMORY_ENGINE", "CLUED_MEMORY_BUDGET", "CLUED_PRIME_TEMPLATE", "CLUED_SOCKET_PATH", "CLUED_OTLP_PORT",
	"CLUED_PEER_GUARD", "CLUED_CODEX_CAPTURE", "CLUED_CODEX_SESSIONS_DIR", "CODEX_HOME",
	"CLUED_PLAN_REVIEW_REVIEWERS", "CLUED_PLAN_REVIEW_MODELS", "CLUED_PLAN_REVIEW_TIMEOUT_SECONDS",
	"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY",
	"CLUED_CLOUD_CONTEXT",
}

// cleanEnv unsets every CLUED_* variable for the test and restores them after.
func cleanEnv(t *testing.T) {
	t.Helper()
	for _, k := range configEnvKeys {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func writeConfig(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func home(t *testing.T) string {
	t.Helper()
	h, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestLoadConfigDefaults(t *testing.T) {
	cleanEnv(t)
	cfg := LoadConfig(filepath.Join(t.TempDir(), "nonexistent.json"))
	if cfg.Port != 8085 || cfg.DBName != "claude_sessions" {
		t.Fatalf("port/db = %d/%s", cfg.Port, cfg.DBName)
	}
	if cfg.MongoURL != "mongodb://localhost:27018" {
		t.Fatalf("MongoURL = %s", cfg.MongoURL)
	}
	if cfg.DisabledEnrichers == nil || len(cfg.DisabledEnrichers) != 0 {
		t.Fatalf("DisabledEnrichers = %#v, want empty non-nil", cfg.DisabledEnrichers)
	}
	if cfg.EnabledEnrichers == nil || len(cfg.EnabledEnrichers) != 0 {
		t.Fatalf("EnabledEnrichers = %#v, want empty non-nil", cfg.EnabledEnrichers)
	}
	h := home(t)
	if cfg.ProjectsDir != filepath.Join(h, ".claude", "projects") {
		t.Fatalf("ProjectsDir = %s", cfg.ProjectsDir)
	}
}

func TestLoadConfigFileOverridesDefaults(t *testing.T) {
	cleanEnv(t)
	p := writeConfig(t, t.TempDir(), "config.json", `{"port": 9999, "dbName": "my_db", "enabledEnrichers": ["privacy-redact"]}`)
	cfg := LoadConfig(p)
	if cfg.Port != 9999 || cfg.DBName != "my_db" {
		t.Fatalf("port/db = %d/%s", cfg.Port, cfg.DBName)
	}
	if len(cfg.EnabledEnrichers) != 1 || cfg.EnabledEnrichers[0] != "privacy-redact" {
		t.Fatalf("EnabledEnrichers = %#v", cfg.EnabledEnrichers)
	}
	if cfg.MongoURL != "mongodb://localhost:27018" {
		t.Fatalf("default MongoURL not preserved: %s", cfg.MongoURL)
	}
}

func TestLoadConfigWrongFieldTypeWarnsAndMeansDefaults(t *testing.T) {
	cleanEnv(t)
	logs := captureLog(t)
	p := writeConfig(t, t.TempDir(), "config.json", `{"port": "9999", "dbName": "my_db"}`)
	cfg := LoadConfig(p)
	if cfg.Port != 8085 || cfg.DBName != "claude_sessions" {
		t.Fatalf("port/db = %d/%s, want defaults", cfg.Port, cfg.DBName)
	}
	if got := logs.String(); !strings.Contains(got, p) || !strings.Contains(got, "port") {
		t.Errorf("log = %q, want a warning naming %s and the bad field", got, p)
	}
}

func TestLoadConfigUnparsableFileMeansDefaults(t *testing.T) {
	cleanEnv(t)
	logs := captureLog(t)
	p := writeConfig(t, t.TempDir(), "config.json", `{"port": 9999, "dbName": not json`)
	cfg := LoadConfig(p)
	if !strings.Contains(logs.String(), p) {
		t.Errorf("log = %q, want a warning naming %s", logs.String(), p)
	}
	if cfg.Port != 8085 || cfg.DBName != "claude_sessions" {
		t.Fatalf("port/db = %d/%s, want defaults", cfg.Port, cfg.DBName)
	}
}

func TestLoadConfigOTLPReceiver(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	cfg := LoadConfig(filepath.Join(dir, "config.json"))
	if cfg.OTLPPort != 8087 || cfg.OTLPEndpoint() != "https://127.0.0.1:8087" || cfg.OTLPCertDir != filepath.Join(dir, "otlp-tls") {
		t.Fatalf("defaults: port %d, endpoint %s, certs %s", cfg.OTLPPort, cfg.OTLPEndpoint(), cfg.OTLPCertDir)
	}
	p := writeConfig(t, dir, "config.json", `{"otlpPort": 9443}`)
	if cfg := LoadConfig(p); cfg.OTLPEndpoint() != "https://127.0.0.1:9443" {
		t.Errorf("otlpPort from the file: %s", cfg.OTLPEndpoint())
	}
	t.Setenv("CLUED_OTLP_PORT", "9444")
	if cfg := LoadConfig(p); cfg.OTLPPort != 9444 {
		t.Errorf("CLUED_OTLP_PORT: %d", cfg.OTLPPort)
	}
	t.Setenv("CLUED_OTLP_PORT", "-1")
	if cfg := LoadConfig(p); cfg.OTLPPort != 8087 {
		t.Errorf("an invalid port: %d, want the default", cfg.OTLPPort)
	}
	// The receiver never shares the plain port.
	t.Setenv("CLUED_OTLP_PORT", "")
	os.Unsetenv("CLUED_OTLP_PORT")
	if cfg := LoadConfig(writeConfig(t, dir, "same.json", `{"port": 9000, "otlpPort": 9000}`)); cfg.OTLPPort != 8087 {
		t.Errorf("otlpPort equal to port: %d, want 8087", cfg.OTLPPort)
	}
	if cfg := LoadConfig(writeConfig(t, dir, "same-default.json", `{"port": 8087}`)); cfg.OTLPPort != 8088 {
		t.Errorf("port 8087 with the default otlpPort: %d, want 8088", cfg.OTLPPort)
	}
}

func TestLoadConfigEnvOverridesFile(t *testing.T) {
	cleanEnv(t)
	p := writeConfig(t, t.TempDir(), "config.json", `{"port": 9999}`)
	t.Setenv("CLUED_PORT", "7777")
	t.Setenv("CLUED_DB_NAME", "env_db")
	cfg := LoadConfig(p)
	if cfg.Port != 7777 || cfg.DBName != "env_db" {
		t.Fatalf("port/db = %d/%s", cfg.Port, cfg.DBName)
	}
}

func TestLoadConfigEnvOverridesEachPath(t *testing.T) {
	cleanEnv(t)
	t.Setenv("CLUED_MONGO_URL", "mongodb://elsewhere:1")
	t.Setenv("CLUED_PROJECTS_DIR", "/custom/projects")
	t.Setenv("CLUED_FILE_HISTORY_DIR", "/custom/file-history")
	t.Setenv("CLUED_CLAUDE_APP_CONFIG_PATH", "/custom/path/config.json")
	cfg := LoadConfig(filepath.Join(t.TempDir(), "nonexistent.json"))
	if cfg.MongoURL != "mongodb://elsewhere:1" || cfg.ProjectsDir != "/custom/projects" ||
		cfg.FileHistoryDir != "/custom/file-history" || cfg.ClaudeAppConfigPath != "/custom/path/config.json" {
		t.Fatalf("env overrides not applied: %+v", cfg)
	}
}

func TestLoadConfigExpandsHome(t *testing.T) {
	cleanEnv(t)
	p := writeConfig(t, t.TempDir(), "config.json", `{
		"projectsDir": "~/.claude/projects",
		"mongoUrl": "~/mongo/local.db",
		"claudeAppConfigPath": "~/Library/Application Support/Claude/config.json",
		"fileHistoryDir": "~/.claude/file-history"
	}`)
	cfg := LoadConfig(p)
	h := home(t)
	for name, v := range map[string]string{
		"ProjectsDir": cfg.ProjectsDir, "MongoURL": cfg.MongoURL,
		"ClaudeAppConfigPath": cfg.ClaudeAppConfigPath, "FileHistoryDir": cfg.FileHistoryDir,
	} {
		if !strings.HasPrefix(v, h) || strings.Contains(v, "~") {
			t.Errorf("%s = %s, want ~ expanded to %s", name, v, h)
		}
	}
}

func TestLoadConfigDefaultsContainExpectedNames(t *testing.T) {
	cleanEnv(t)
	cfg := LoadConfig(filepath.Join(t.TempDir(), "nonexistent.json"))
	if !strings.Contains(cfg.ClaudeAppConfigPath, "Claude") || !strings.HasSuffix(cfg.ClaudeAppConfigPath, "config.json") {
		t.Fatalf("ClaudeAppConfigPath = %s", cfg.ClaudeAppConfigPath)
	}
	if !strings.Contains(cfg.FileHistoryDir, "file-history") || strings.Contains(cfg.FileHistoryDir, "~") {
		t.Fatalf("FileHistoryDir = %s", cfg.FileHistoryDir)
	}
}

func TestLoadConfigWalPathNextToConfigFile(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	cfg := LoadConfig(filepath.Join(dir, "subdir", "config.json"))
	if want := filepath.Join(dir, "subdir", "events.wal"); cfg.WalPath != want {
		t.Fatalf("WalPath = %s, want %s", cfg.WalPath, want)
	}
}

func TestLoadConfigWalPathEnvOverride(t *testing.T) {
	cleanEnv(t)
	t.Setenv("CLUED_WAL_PATH", "/custom/events.wal")
	cfg := LoadConfig(filepath.Join(t.TempDir(), "config.json"))
	if cfg.WalPath != "/custom/events.wal" {
		t.Fatalf("WalPath = %s", cfg.WalPath)
	}
}

// The file's walPath replaces the default, CLUED_WAL_PATH wins over both,
// and a leading ~/ is expanded in either.
func TestLoadConfigWalPathFromFile(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	load := func(value string) string {
		t.Helper()
		return LoadConfig(writeConfig(t, dir, "config.json", `{"walPath": `+strconv.Quote(value)+`}`)).WalPath
	}
	abs := filepath.Join(t.TempDir(), "wal", "events.wal")
	if got := load(abs); got != abs {
		t.Errorf("WalPath = %s, want the file's %s", got, abs)
	}
	if got, want := load("~/wal/events.wal"), filepath.Join(home(t), "wal", "events.wal"); got != want {
		t.Errorf("WalPath = %s, want %s", got, want)
	}
	// Empty is unset, and a relative path (it would resolve against each
	// process's own directory) is ignored, as socketPath's is.
	for _, value := range []string{"", "wal/events.wal"} {
		if got, want := load(value), filepath.Join(dir, "events.wal"); got != want {
			t.Errorf("walPath %q: WalPath = %s, want the default %s", value, got, want)
		}
	}
	t.Setenv("CLUED_WAL_PATH", "/env/events.wal")
	if got := load(abs); got != "/env/events.wal" {
		t.Errorf("WalPath = %s, want CLUED_WAL_PATH", got)
	}
	t.Setenv("CLUED_WAL_PATH", "~/env/events.wal")
	if got, want := load(abs), filepath.Join(home(t), "env", "events.wal"); got != want {
		t.Errorf("WalPath = %s, want %s", got, want)
	}
}

// A WAL kept elsewhere does not take the config folder's other files along.
func TestConfigDir(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	cfg := LoadConfig(writeConfig(t, dir, "config.json", `{"walPath": "/elsewhere/events.wal"}`))
	if got := cfg.Dir(); got != dir {
		t.Errorf("Dir = %s, want %s", got, dir)
	}
	if got := (Config{WalPath: "/x/events.wal"}).Dir(); got != "/x" {
		t.Errorf("Dir of a config with only a WalPath = %s, want /x", got)
	}
	if got, want := (Config{}).Dir(), filepath.Dir(DefaultConfigPath()); got != want {
		t.Errorf("Dir of the zero Config = %s, want %s", got, want)
	}
}

// The daemon socket sits next to the config file unless the file's
// socketPath or CLUED_SOCKET_PATH names another; Windows has none.
func TestLoadConfigSocketPath(t *testing.T) {
	cleanEnv(t)
	if !daemonsock.Supported() {
		if cfg := LoadConfig(filepath.Join(t.TempDir(), "config.json")); cfg.SocketPath != "" {
			t.Fatalf("SocketPath = %q on a system without the socket", cfg.SocketPath)
		}
		return
	}
	dir := t.TempDir()
	cfg := LoadConfig(filepath.Join(dir, "config.json"))
	if want := filepath.Join(dir, "daemon.sock"); cfg.SocketPath != want {
		t.Errorf("default SocketPath = %s, want %s", cfg.SocketPath, want)
	}
	if ep := cfg.DaemonEndpoint(); ep.Socket != cfg.SocketPath || ep.Port != cfg.Port {
		t.Errorf("DaemonEndpoint = %+v", ep)
	}
	p := writeConfig(t, dir, "config.json", `{"socketPath": "~/run/clued.sock"}`)
	if want := filepath.Join(home(t), "run", "clued.sock"); LoadConfig(p).SocketPath != want {
		t.Errorf("file SocketPath = %s, want %s", LoadConfig(p).SocketPath, want)
	}
	t.Setenv("CLUED_SOCKET_PATH", "/env/d.sock")
	if got := LoadConfig(p).SocketPath; got != "/env/d.sock" {
		t.Errorf("env SocketPath = %s", got)
	}
	// A relative path would resolve against each process's directory (the
	// hooks run in the project): it is ignored for the default, as the
	// hooks do.
	t.Setenv("CLUED_SOCKET_PATH", "run/d.sock")
	if got, want := LoadConfig(p).SocketPath, filepath.Join(dir, "daemon.sock"); got != want {
		t.Errorf("relative SocketPath = %s, want the default %s", got, want)
	}
}

func TestDefaultConfigPath(t *testing.T) {
	want := filepath.Join(home(t), ".claude", "plugins", "data", "clued", "config.json")
	if got := DefaultConfigPath(); got != want {
		t.Fatalf("DefaultConfigPath = %s, want %s", got, want)
	}
}

func TestLoadConfigServerFieldsDefaultEmptyAndNotRemote(t *testing.T) {
	cleanEnv(t)
	cfg := LoadConfig(filepath.Join(t.TempDir(), "nonexistent.json"))
	if cfg.ServerURL != "" || cfg.ServerToken != "" || cfg.ServerCAFile != "" || cfg.ServerInsecure {
		t.Fatalf("server fields not empty by default: %+v", cfg)
	}
	if cfg.Remote() {
		t.Fatal("Remote() = true with no serverUrl")
	}
}

func TestLoadConfigServerFieldsFromFile(t *testing.T) {
	cleanEnv(t)
	p := writeConfig(t, t.TempDir(), "config.json", `{
		"serverUrl": "https://clued.example.com",
		"serverToken": "secret-token",
		"serverCaFile": "/etc/clued/ca.pem",
		"serverInsecure": true
	}`)
	cfg := LoadConfig(p)
	if cfg.ServerURL != "https://clued.example.com" || cfg.ServerToken != "secret-token" ||
		cfg.ServerCAFile != "/etc/clued/ca.pem" || !cfg.ServerInsecure {
		t.Fatalf("server fields not read from file: %+v", cfg)
	}
	if !cfg.Remote() {
		t.Fatal("Remote() = false with serverUrl set")
	}
	if cfg.MongoURL != "mongodb://localhost:27018" || cfg.Port != 8085 {
		t.Fatalf("existing defaults changed: %+v", cfg)
	}
}

func TestLoadConfigServerEnvOverridesFile(t *testing.T) {
	cleanEnv(t)
	p := writeConfig(t, t.TempDir(), "config.json", `{
		"serverUrl": "https://file.example.com",
		"serverToken": "file-token",
		"serverCaFile": "/file/ca.pem",
		"serverInsecure": false
	}`)
	t.Setenv("CLUED_SERVER_URL", "https://env.example.com")
	t.Setenv("CLUED_SERVER_TOKEN", "env-token")
	t.Setenv("CLUED_SERVER_CA_FILE", "/env/ca.pem")
	t.Setenv("CLUED_SERVER_INSECURE", "1")
	cfg := LoadConfig(p)
	if cfg.ServerURL != "https://env.example.com" || cfg.ServerToken != "env-token" ||
		cfg.ServerCAFile != "/env/ca.pem" || !cfg.ServerInsecure {
		t.Fatalf("env overrides not applied: %+v", cfg)
	}
}

func TestLoadConfigServerEnvOnly(t *testing.T) {
	cleanEnv(t)
	t.Setenv("CLUED_SERVER_URL", "https://env.example.com")
	t.Setenv("CLUED_SERVER_TOKEN", "env-token")
	cfg := LoadConfig(filepath.Join(t.TempDir(), "nonexistent.json"))
	if cfg.ServerURL != "https://env.example.com" || cfg.ServerToken != "env-token" {
		t.Fatalf("env values not applied without a file: %+v", cfg)
	}
	if !cfg.Remote() {
		t.Fatal("Remote() = false with CLUED_SERVER_URL set")
	}
}

func TestLoadConfigServerInsecureEnvValues(t *testing.T) {
	cases := []struct {
		env  string
		file bool
		want bool
	}{
		{env: "1", want: true},
		{env: "true", want: true},
		{env: "TRUE", want: true},
		{env: "0", file: true, want: false},
		{env: "false", file: true, want: false},
		{env: "", file: true, want: true},
		{env: "", file: false, want: false},
		{env: "banana", file: true, want: true},
		{env: "banana", file: false, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.env+"/file="+strconv.FormatBool(tc.file), func(t *testing.T) {
			cleanEnv(t)
			p := writeConfig(t, t.TempDir(), "config.json", `{"serverInsecure": `+strconv.FormatBool(tc.file)+`}`)
			if tc.env != "" {
				t.Setenv("CLUED_SERVER_INSECURE", tc.env)
			}
			if cfg := LoadConfig(p); cfg.ServerInsecure != tc.want {
				t.Fatalf("ServerInsecure = %v, want %v", cfg.ServerInsecure, tc.want)
			}
		})
	}
}

func TestLoadConfigExpandsHomeInServerCAFile(t *testing.T) {
	cleanEnv(t)
	p := writeConfig(t, t.TempDir(), "config.json", `{"serverCaFile": "~/.clued/ca.pem"}`)
	cfg := LoadConfig(p)
	if want := filepath.Join(home(t), ".clued", "ca.pem"); cfg.ServerCAFile != want {
		t.Fatalf("ServerCAFile = %s, want %s", cfg.ServerCAFile, want)
	}
	t.Setenv("CLUED_SERVER_CA_FILE", "~/env/ca.pem")
	cfg = LoadConfig(p)
	if want := filepath.Join(home(t), "env", "ca.pem"); cfg.ServerCAFile != want {
		t.Fatalf("ServerCAFile from env = %s, want %s", cfg.ServerCAFile, want)
	}
}

// TestLoadConfigOldKeysOnlyLoadsIdentically is the compatibility gate: a
// config.json written before the server fields existed must load exactly as
// before, and Remote() must be false.
func TestLoadConfigOldKeysOnlyLoadsIdentically(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	p := writeConfig(t, dir, "config.json", `{
		"mongoUrl": "mongodb://db.example.com:27017",
		"dbName": "my_db",
		"port": 9001,
		"projectsDir": "/p/projects",
		"fileHistoryDir": "/p/file-history",
		"disabledEnrichers": ["a"],
		"enabledEnrichers": ["b"],
		"claudeAppConfigPath": "/p/claude/config.json",
		"devRepoPath": "/p/clued"
	}`)
	cfg := LoadConfig(p)
	want := Config{
		MongoURL:            "mongodb://db.example.com:27017",
		DBName:              "my_db",
		Port:                9001,
		ProjectsDir:         "/p/projects",
		FileHistoryDir:      "/p/file-history",
		DisabledEnrichers:   []string{"a"},
		EnabledEnrichers:    []string{"b"},
		ClaudeAppConfigPath: "/p/claude/config.json",
		WalPath:             filepath.Join(dir, "events.wal"),
		TokenCache:          filepath.Join(dir, "server-token.json"),
		// Keys added later take their defaults.
		SocketPath:           socketPath("", p, log.Printf),
		CodexSessionsDir:     filepath.Join(home(t), ".codex", "sessions"),
		OTLPPort:             8087,
		OTLPCertDir:          filepath.Join(dir, "otlp-tls"),
		CodeSyncMaxFileBytes: DefaultCodeSyncMaxFileBytes,
		Memory:               MemoryConfig{Engine: "extract", Model: "haiku", MaxRunsPerDay: 20, MinPrompts: 2, BudgetTokens: 1500},
		PlanReview:           PlanReview{Reviewers: []string{}, Models: map[string]string{}, Keys: PlanReviewKeys{}},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("LoadConfig = %+v\nwant        %+v", cfg, want)
	}
	if cfg.Remote() {
		t.Fatal("Remote() = true for a config with only the old keys")
	}
}

func TestConfigRemote(t *testing.T) {
	if (Config{}).Remote() {
		t.Fatal("Remote() = true on the zero Config")
	}
	if !(Config{ServerURL: "https://x"}).Remote() {
		t.Fatal("Remote() = false with ServerURL set")
	}
}

func TestLoadConfigCaptureContent(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	if cfg := LoadConfig(writeConfig(t, dir, "none.json", `{}`)); cfg.CaptureContent != nil || !cfg.CapturesContent() {
		t.Errorf("unset captureContent: %v, captures %v; want nil and true", cfg.CaptureContent, cfg.CapturesContent())
	}
	off := writeConfig(t, dir, "off.json", `{"captureContent": false}`)
	if cfg := LoadConfig(off); cfg.CaptureContent == nil || cfg.CapturesContent() {
		t.Errorf("captureContent false: captures %v, want false", cfg.CapturesContent())
	}
	if cfg := LoadConfig(writeConfig(t, dir, "on.json", `{"captureContent": true}`)); !cfg.CapturesContent() {
		t.Error("captureContent true: captures false")
	}
	t.Setenv("CLUED_CAPTURE_CONTENT", "true")
	if cfg := LoadConfig(off); !cfg.CapturesContent() {
		t.Error("CLUED_CAPTURE_CONTENT=true did not override the file")
	}
}

func TestLoadConfigCodeSyncDefaults(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	cfg := LoadConfig(writeConfig(t, dir, "config.json", `{"serverUrl": "https://clued.example"}`))
	if cfg.CodeSync != nil || cfg.CodeSyncEnabled() {
		t.Errorf("unset codeSync: %v, enabled %v; want nil and off", cfg.CodeSync, cfg.CodeSyncEnabled())
	}
	if cfg.CodeSyncMaxFileBytes != DefaultCodeSyncMaxFileBytes || DefaultCodeSyncMaxFileBytes != 1048576 {
		t.Errorf("codeSyncMaxFileBytes = %d, want 1048576", cfg.CodeSyncMaxFileBytes)
	}
	if cfg.CodeSyncExclude != nil {
		t.Errorf("codeSyncExclude = %v, want none", cfg.CodeSyncExclude)
	}
	// A non-positive cap in the file means the default.
	cfg = LoadConfig(writeConfig(t, dir, "zero.json", `{"codeSyncMaxFileBytes": -5}`))
	if cfg.CodeSyncMaxFileBytes != DefaultCodeSyncMaxFileBytes {
		t.Errorf("negative cap loaded as %d", cfg.CodeSyncMaxFileBytes)
	}
}

func TestLoadConfigCodeSyncFromFile(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	p := writeConfig(t, dir, "config.json", `{
		"serverUrl": "https://clued.example",
		"codeSync": true,
		"codeSyncMaxFileBytes": 2048,
		"codeSyncExclude": ["gen/**", "*.pb.go"]
	}`)
	cfg := LoadConfig(p)
	if !cfg.CodeSyncEnabled() {
		t.Error("codeSync true in remote mode: not enabled")
	}
	if cfg.CodeSyncMaxFileBytes != 2048 {
		t.Errorf("codeSyncMaxFileBytes = %d, want 2048", cfg.CodeSyncMaxFileBytes)
	}
	if !reflect.DeepEqual(cfg.CodeSyncExclude, []string{"gen/**", "*.pb.go"}) {
		t.Errorf("codeSyncExclude = %v", cfg.CodeSyncExclude)
	}
	off := LoadConfig(writeConfig(t, dir, "off.json", `{"serverUrl": "https://clued.example", "codeSync": false}`))
	if off.CodeSync == nil || off.CodeSyncEnabled() {
		t.Error("codeSync false: enabled")
	}
}

func TestLoadConfigCodeSyncEnv(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	p := writeConfig(t, dir, "config.json", `{"serverUrl": "https://clued.example", "codeSync": false, "codeSyncMaxFileBytes": 2048}`)
	t.Setenv("CLUED_CODE_SYNC", "true")
	t.Setenv("CLUED_CODE_SYNC_MAX_FILE_BYTES", "4096")
	cfg := LoadConfig(p)
	if !cfg.CodeSyncEnabled() || cfg.CodeSyncMaxFileBytes != 4096 {
		t.Errorf("env overrides: enabled %v, cap %d; want true and 4096", cfg.CodeSyncEnabled(), cfg.CodeSyncMaxFileBytes)
	}
	t.Setenv("CLUED_CODE_SYNC", "0")
	if cfg := LoadConfig(p); cfg.CodeSyncEnabled() {
		t.Error("CLUED_CODE_SYNC=0 did not turn code sync off")
	}
	// Unparsable values are ignored, as for the other overrides.
	t.Setenv("CLUED_CODE_SYNC", "maybe")
	t.Setenv("CLUED_CODE_SYNC_MAX_FILE_BYTES", "-1")
	if cfg := LoadConfig(p); cfg.CodeSyncEnabled() || cfg.CodeSyncMaxFileBytes != 2048 {
		t.Errorf("bad env values: enabled %v, cap %d; want the file's false and 2048", cfg.CodeSyncEnabled(), cfg.CodeSyncMaxFileBytes)
	}
}

func TestCodeSyncEnabled(t *testing.T) {
	on, off := true, false
	for _, tc := range []struct {
		name string
		cfg  Config
		want bool
	}{
		{"unset", Config{ServerURL: "https://x"}, false},
		{"off", Config{ServerURL: "https://x", CodeSync: &off}, false},
		{"on", Config{ServerURL: "https://x", CodeSync: &on}, true},
		{"on, captureContent unset", Config{ServerURL: "https://x", CodeSync: &on, CaptureContent: nil}, true},
		{"on, captureContent true", Config{ServerURL: "https://x", CodeSync: &on, CaptureContent: &on}, true},
		{"on, captureContent false", Config{ServerURL: "https://x", CodeSync: &on, CaptureContent: &off}, false},
		{"on, local mode", Config{CodeSync: &on}, false},
	} {
		if got := tc.cfg.CodeSyncEnabled(); got != tc.want {
			t.Errorf("%s: CodeSyncEnabled() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLoadConfigCaptureContentFalseTurnsCodeSyncOff(t *testing.T) {
	cleanEnv(t)
	p := writeConfig(t, t.TempDir(), "config.json", `{"serverUrl": "https://clued.example", "codeSync": true, "captureContent": false}`)
	if cfg := LoadConfig(p); cfg.CodeSyncEnabled() {
		t.Error("captureContent false left code sync on")
	}
	t.Setenv("CLUED_CAPTURE_CONTENT", "true")
	if cfg := LoadConfig(p); !cfg.CodeSyncEnabled() {
		t.Error("CLUED_CAPTURE_CONTENT=true: code sync still off")
	}
}

func TestValidPulledValue(t *testing.T) {
	for _, tc := range []struct {
		key  string
		v    any
		want bool
	}{
		{"captureContent", false, true},
		{"captureContent", "no", false},
		{"codeSync", true, true},
		{"codeSync", "yes", false},
		{"codeSync", 1.0, false},
		{"codeSyncMaxFileBytes", 2048.0, true},
		{"codeSyncMaxFileBytes", json.Number("2048"), true},
		{"codeSyncMaxFileBytes", 0.0, false},
		{"codeSyncMaxFileBytes", -1.0, false},
		{"codeSyncMaxFileBytes", 1.5, false},
		{"codeSyncMaxFileBytes", "2048", false},
		{"codeSyncMaxFileBytes", json.Number("1.5"), false},
		{"codeSyncExclude", []any{"gen/**", "*.pb.go"}, true},
		{"codeSyncExclude", []any{}, true},
		{"codeSyncExclude", []any{"gen/**", 3.0}, false},
		{"codeSyncExclude", "gen/**", false},
		{"excludePaths", "anything", true},
	} {
		if got := ValidPulledValue(tc.key, tc.v); got != tc.want {
			t.Errorf("ValidPulledValue(%q, %#v) = %v, want %v", tc.key, tc.v, got, tc.want)
		}
	}
	// What a valid pull writes loads back.
	doc, _ := json.Marshal(map[string]any{"codeSync": true, "codeSyncMaxFileBytes": 2048.0, "codeSyncExclude": []any{"gen/**"}})
	cleanEnv(t)
	cfg := LoadConfig(writeConfig(t, t.TempDir(), "config.json", string(doc)))
	if cfg.CodeSync == nil || !*cfg.CodeSync || cfg.CodeSyncMaxFileBytes != 2048 || len(cfg.CodeSyncExclude) != 1 {
		t.Errorf("pulled values loaded as %v %d %v", cfg.CodeSync, cfg.CodeSyncMaxFileBytes, cfg.CodeSyncExclude)
	}
}

func TestMemoryDefaults(t *testing.T) {
	cleanEnv(t)
	for _, k := range []string{"CLUED_MEMORY_ENGINE", "CLUED_MEMORY_BUDGET"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	want := MemoryConfig{Engine: "extract", Model: "haiku", MaxRunsPerDay: 20, MinPrompts: 2, BudgetTokens: 1500}
	if got := LoadConfig(filepath.Join(t.TempDir(), "missing.json")).Memory; !reflect.DeepEqual(got, want) {
		t.Errorf("defaults = %+v, want %+v", got, want)
	}
	dir := t.TempDir()
	p := writeConfig(t, dir, "config.json", `{"memory": {"engine": "claude", "maxRunsPerDay": 5, "exclude": ["~/secret"]}}`)
	got := LoadConfig(p).Memory
	if got.Engine != "claude" || got.MaxRunsPerDay != 5 || got.Model != "haiku" || got.MinPrompts != 2 || got.BudgetTokens != 1500 || len(got.Exclude) != 1 {
		t.Errorf("file = %+v", got)
	}
	t.Setenv("CLUED_MEMORY_ENGINE", "off")
	t.Setenv("CLUED_MEMORY_BUDGET", "800")
	got = LoadConfig(p).Memory
	if got.Engine != "off" || got.BudgetTokens != 800 {
		t.Errorf("env = %+v", got)
	}
	t.Setenv("CLUED_MEMORY_BUDGET", "lots")
	if got := LoadConfig(p).Memory; got.BudgetTokens != 1500 {
		t.Errorf("a bad budget keeps the default: %+v", got)
	}
}

func TestLoadConfigWithPutsTheLayerBetweenFileAndEnvironment(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	p := writeConfig(t, dir, "config.json", `{"serverUrl": "https://clued.example", "codeSync": false}`)
	on := true
	syncOn := func(c *Config) { c.CodeSync = &on }
	if !LoadConfigWith(p, syncOn).CodeSyncEnabled() {
		t.Error("a layer over codeSync false in the file: not enabled")
	}
	t.Setenv("CLUED_CODE_SYNC", "false")
	if LoadConfigWith(p, syncOn).CodeSyncEnabled() {
		t.Error("CLUED_CODE_SYNC=false did not win over the layer")
	}

	// What the layer sets is normalized as the same list in the file is.
	listed := writeConfig(t, dir, "projects.json", `{"ticketProjects": [" acme ", "", "Web"]}`)
	fromFile := LoadConfig(listed).TicketProjects
	fromLayer := LoadConfigWith(p, func(c *Config) { c.TicketProjects = []string{" acme ", "", "Web"} }).TicketProjects
	if want := []string{"ACME", "WEB"}; !reflect.DeepEqual(fromFile, want) || !reflect.DeepEqual(fromLayer, want) {
		t.Errorf("ticketProjects: file %v, layer %v; want %v", fromFile, fromLayer, want)
	}
}

func TestLoadConfigIsLoadConfigWithNoLayer(t *testing.T) {
	cleanEnv(t)
	p := writeConfig(t, t.TempDir(), "config.json", `{"port": 9001, "ticketProjects": ["acme"], "codeSync": true, "cloudContext": false}`)
	if got, want := LoadConfig(p), LoadConfigWith(p, nil); !reflect.DeepEqual(got, want) {
		t.Errorf("LoadConfig = %+v\nLoadConfigWith(nil) = %+v", got, want)
	}
}

func TestCloudContextIsOnUnlessSwitchedOff(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	if cfg := LoadConfig(writeConfig(t, dir, "none.json", `{}`)); cfg.CloudContext != nil || !cfg.CloudContextEnabled() {
		t.Errorf("unset cloudContext: %v, enabled %v; want nil and on", cfg.CloudContext, cfg.CloudContextEnabled())
	}
	off := writeConfig(t, dir, "off.json", `{"cloudContext": false}`)
	if LoadConfig(off).CloudContextEnabled() {
		t.Error("cloudContext false in the file: on")
	}
	t.Setenv("CLUED_CLOUD_CONTEXT", "true")
	if !LoadConfig(off).CloudContextEnabled() {
		t.Error("CLUED_CLOUD_CONTEXT=true did not override the file")
	}
	unset := writeConfig(t, dir, "unset.json", `{}`)
	for _, v := range []string{"false", "off", "no"} {
		t.Setenv("CLUED_CLOUD_CONTEXT", v)
		if LoadConfig(unset).CloudContextEnabled() {
			t.Errorf("CLUED_CLOUD_CONTEXT=%s over an unset key: on", v)
		}
	}
	t.Setenv("CLUED_CLOUD_CONTEXT", "maybe")
	if LoadConfig(off).CloudContextEnabled() || !LoadConfig(unset).CloudContextEnabled() {
		t.Error("an unreadable CLUED_CLOUD_CONTEXT did not leave the file's value")
	}
}

func TestNoCapture(t *testing.T) {
	t.Setenv(NoCaptureEnv, "1")
	if !NoCapture() {
		t.Error("CLUED_NO_CAPTURE=1 not seen")
	}
	t.Setenv(NoCaptureEnv, "0")
	if NoCapture() {
		t.Error("only 1 means no capture")
	}
}

func TestPrimeTemplateName(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	if got := LoadConfig(filepath.Join(dir, "none.json")).PrimeTemplateName(); got != "prime" {
		t.Errorf("default = %q", got)
	}
	p := writeConfig(t, dir, "config.json", `{"primeTemplate":"work"}`)
	if got := LoadConfig(p).PrimeTemplateName(); got != "work" {
		t.Errorf("from the file = %q", got)
	}
	t.Setenv("CLUED_PRIME_TEMPLATE", "git-brief")
	if got := LoadConfig(p).PrimeTemplateName(); got != "git-brief" {
		t.Errorf("env should win over the file, got %q", got)
	}
	for _, bad := range []string{"../etc/passwd", "Work", "a b", "-x", "a/b"} {
		t.Setenv("CLUED_PRIME_TEMPLATE", bad)
		if got := LoadConfig(p).PrimeTemplateName(); got != "prime" {
			t.Errorf("invalid name %q should mean prime, got %q", bad, got)
		}
	}
}

func TestPeerGuardEnabled(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	if !LoadConfig(filepath.Join(dir, "none.json")).PeerGuardEnabled() {
		t.Error("peerGuard should default to on")
	}
	off := writeConfig(t, dir, "off.json", `{"peerGuard":false}`)
	if LoadConfig(off).PeerGuardEnabled() {
		t.Error("peerGuard: false in the file should turn it off")
	}
	on := writeConfig(t, dir, "on.json", `{"peerGuard":true}`)
	for v, want := range map[string]bool{"off": false, "OFF": false, "no": false, "0": false, "false": false, "on": true, "1": true, "true": true, "yes": true} {
		t.Setenv("CLUED_PEER_GUARD", v)
		if got := LoadConfig(on).PeerGuardEnabled(); got != want {
			t.Errorf("CLUED_PEER_GUARD=%s over peerGuard: true = %v, want %v", v, got, want)
		}
		if got := LoadConfig(off).PeerGuardEnabled(); got != want {
			t.Errorf("CLUED_PEER_GUARD=%s over peerGuard: false = %v, want %v", v, got, want)
		}
	}
	t.Setenv("CLUED_PEER_GUARD", "maybe")
	if LoadConfig(off).PeerGuardEnabled() {
		t.Error("an unparseable CLUED_PEER_GUARD should leave the file's value")
	}
}

func TestLoadConfigCodexDefaults(t *testing.T) {
	cleanEnv(t)
	cfg := LoadConfig(filepath.Join(t.TempDir(), "nonexistent.json"))
	if cfg.CodexCapture {
		t.Fatal("CodexCapture defaults to true; capture is opt-in")
	}
	if want := filepath.Join(home(t), ".codex", "sessions"); cfg.CodexSessionsDir != want {
		t.Fatalf("CodexSessionsDir = %q, want %q", cfg.CodexSessionsDir, want)
	}
}

func TestLoadConfigCodexHomeHonoured(t *testing.T) {
	cleanEnv(t)
	t.Setenv("CODEX_HOME", "/opt/codex")
	cfg := LoadConfig(filepath.Join(t.TempDir(), "nonexistent.json"))
	if want := filepath.Join("/opt/codex", "sessions"); cfg.CodexSessionsDir != want {
		t.Fatalf("CodexSessionsDir = %q, want %q", cfg.CodexSessionsDir, want)
	}
	t.Setenv("CODEX_HOME", "~/elsewhere")
	cfg = LoadConfig(filepath.Join(t.TempDir(), "nonexistent.json"))
	if want := filepath.Join(home(t), "elsewhere", "sessions"); cfg.CodexSessionsDir != want {
		t.Fatalf("CodexSessionsDir = %q, want %q", cfg.CodexSessionsDir, want)
	}
}

// The daemon runs in another folder than the shell that set the variable, so a
// relative path is taken from the home folder, never from the working one.
func TestLoadConfigCodexFoldersAreNeverRelative(t *testing.T) {
	cleanEnv(t)
	for value, want := range map[string]string{"~": "", "codex": "codex", "./codex/": "codex", "~/codex": "codex", "a/../codex": "codex"} {
		t.Setenv("CODEX_HOME", value)
		cfg := LoadConfig(filepath.Join(t.TempDir(), "nonexistent.json"))
		if want := filepath.Join(home(t), want, "sessions"); cfg.CodexSessionsDir != want {
			t.Errorf("CODEX_HOME=%s: CodexSessionsDir = %q, want %q", value, cfg.CodexSessionsDir, want)
		}
		t.Setenv("CLUED_CODEX_SESSIONS_DIR", value)
		cfg = LoadConfig(filepath.Join(t.TempDir(), "nonexistent.json"))
		if want := filepath.Join(home(t), want); cfg.CodexSessionsDir != want {
			t.Errorf("CLUED_CODEX_SESSIONS_DIR=%s: CodexSessionsDir = %q, want %q", value, cfg.CodexSessionsDir, want)
		}
		t.Setenv("CLUED_CODEX_SESSIONS_DIR", "")
	}
}

func TestLoadConfigCodexFromFileAndEnv(t *testing.T) {
	cleanEnv(t)
	p := writeConfig(t, t.TempDir(), "config.json", `{"codexCapture": true, "codexSessionsDir": "~/rollouts"}`)
	cfg := LoadConfig(p)
	if !cfg.CodexCapture || cfg.CodexSessionsDir != filepath.Join(home(t), "rollouts") {
		t.Fatalf("file: %v %q", cfg.CodexCapture, cfg.CodexSessionsDir)
	}
	t.Setenv("CLUED_CODEX_CAPTURE", "false")
	t.Setenv("CLUED_CODEX_SESSIONS_DIR", "/env/sessions")
	cfg = LoadConfig(p)
	if cfg.CodexCapture || cfg.CodexSessionsDir != "/env/sessions" {
		t.Fatalf("env: %v %q", cfg.CodexCapture, cfg.CodexSessionsDir)
	}
	t.Setenv("CLUED_CODEX_CAPTURE", "1")
	if !LoadConfig(filepath.Join(t.TempDir(), "none.json")).CodexCapture {
		t.Fatal("CLUED_CODEX_CAPTURE=1 did not turn capture on")
	}
}

func TestLoadConfigCodexDefaultDoesNotTouchTheFolder(t *testing.T) {
	cleanEnv(t)
	codexHome := filepath.Join(t.TempDir(), "codex")
	t.Setenv("CODEX_HOME", codexHome)
	cfg := LoadConfig(filepath.Join(t.TempDir(), "nonexistent.json"))
	if cfg.CodexSessionsDir != filepath.Join(codexHome, "sessions") {
		t.Fatalf("CodexSessionsDir = %q", cfg.CodexSessionsDir)
	}
	if _, err := os.Stat(codexHome); !os.IsNotExist(err) {
		t.Fatalf("loading the config touched %s (err %v)", codexHome, err)
	}
}

func TestLoadConfigLinks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if cfg := LoadConfig(path); !cfg.CapturesLinks() || cfg.TicketProjects != nil {
		t.Errorf("defaults: %v %v", cfg.CapturesLinks(), cfg.TicketProjects)
	}
	if err := os.WriteFile(path, []byte(`{"ticketProjects":[" acme ",""],"captureContent":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg := LoadConfig(path); cfg.CapturesLinks() || !reflect.DeepEqual(cfg.TicketProjects, []string{"ACME"}) {
		t.Errorf("file: %v %v", cfg.CapturesLinks(), cfg.TicketProjects)
	}
	t.Setenv("CLUED_TICKET_PROJECTS", "ops, web")
	t.Setenv("CLUED_CAPTURE_CONTENT", "true")
	t.Setenv("CLUED_CAPTURE_LINKS", "false")
	if cfg := LoadConfig(path); cfg.CapturesLinks() || !reflect.DeepEqual(cfg.TicketProjects, []string{"OPS", "WEB"}) {
		t.Errorf("environment: %v %v", cfg.CapturesLinks(), cfg.TicketProjects)
	}
}
