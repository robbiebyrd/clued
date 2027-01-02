package session

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/otlptls"
)

// Config is the capture configuration. The JSON names match the config file
// the plugin has always read.
type Config struct {
	MongoURL string `json:"mongoUrl"`
	DBName   string `json:"dbName"`
	// MongoFailFast gives up on a MongoDB as soon as every host of MongoURL
	// refused the connection, for a caller that would otherwise wait out a
	// deadline for it (mongosession.Store.Connect). No file or variable
	// sets it.
	MongoFailFast       bool     `json:"-"`
	Port                int      `json:"port"`
	ProjectsDir         string   `json:"projectsDir"`
	FileHistoryDir      string   `json:"fileHistoryDir"`
	DisabledEnrichers   []string `json:"disabledEnrichers"`
	EnabledEnrichers    []string `json:"enabledEnrichers"`
	ClaudeAppConfigPath string   `json:"claudeAppConfigPath"`
	// WalPath is the write-ahead log: events.wal next to the config file
	// unless the file's walPath or CLUED_WAL_PATH names another. A relative
	// walPath is ignored, as SocketPath's is; the daemon refuses a relative
	// CLUED_WAL_PATH.
	WalPath string `json:"walPath"`
	// SocketPath is the daemon's Unix socket, where local clients (the
	// hooks, `hook status`, the prime snapshot, the /publish forwarder)
	// send capture data: <config dir>/daemon.sock unless the file's
	// socketPath or CLUED_SOCKET_PATH names another (absolute or ~/…; a
	// relative one is ignored). It is
	// always empty on Windows, where the daemon's TCP port is used
	// (daemonsock.Supported).
	SocketPath string `json:"socketPath,omitempty"`
	// OTLPPort is the daemon's HTTPS port on 127.0.0.1 for Claude Code's
	// OpenTelemetry export (otlpPort, CLUED_OTLP_PORT; 8087 by default):
	// the export cannot use the socket, so it goes over TLS with the
	// certificate under OTLPCertDir, and the exporter refuses whoever else
	// binds the port (session/otlptls).
	OTLPPort int `json:"otlpPort"`
	// OTLPCertDir is the folder of that certificate and its CA
	// (<config dir>/otlp-tls); not read from the file.
	OTLPCertDir string `json:"-"`

	// ServerURL switches the plugin into remote mode: when set, sessions,
	// plans and stories are sent to a clued server over HTTPS instead of a
	// local MongoDB (see Remote). ServerToken is the bearer token the server
	// minted; ServerCAFile is an optional PEM bundle that is trusted in
	// addition to the system roots (a private CA); ServerInsecure allows a
	// plain http:// ServerURL on a host that is not loopback.
	// StatusLine turns on the status-line sampler: register-hooks then
	// installs `mind-palace hook status` as Claude Code's status line,
	// which posts LimitsSampled events (CLUED_STATUS_LINE).
	StatusLine bool `json:"statusLine"`

	// CodexCapture (codexCapture, CLUED_CODEX_CAPTURE; off by default) has
	// the lines of Codex's rollout files stored: by the daemon, or in remote
	// mode by the hook relay. Codex's hook events are captured through `hook
	// install --agent codex` whatever it says. While it is off nothing in
	// CodexSessionsDir is opened or listed, but by `session backfill --codex`.
	// CodexSessionsDir is where Codex keeps its rollouts (codexSessionsDir,
	// CLUED_CODEX_SESSIONS_DIR; $CODEX_HOME/sessions, CODEX_HOME defaulting to
	// ~/.codex). A leading ~ is expanded, and a relative path is below the home
	// folder. Resolving it only builds the path; it never stats or creates it.
	CodexCapture     bool   `json:"codexCapture"`
	CodexSessionsDir string `json:"codexSessionsDir"`

	ServerURL      string `json:"serverUrl"`
	ServerToken    string `json:"serverToken"`
	ServerCAFile   string `json:"serverCaFile"`
	ServerInsecure bool   `json:"serverInsecure"`
	// ServerKey is an environment key (CLUED_SERVER_KEY): with no
	// ServerToken, the client trades it at the server's token exchange for
	// a short-lived token, cached in TokenCache and renewed before it
	// expires. A Claude Code cloud environment keeps it in its settings.
	ServerKey string `json:"serverKey,omitempty"`
	// TokenCache is where an exchanged token is kept (server-token.json
	// next to the config file); not read from the file.
	TokenCache string `json:"-"`

	// PrimeOnStart, when false, stops the prime hook from adding the prime
	// report to new, resumed, cleared and compacted sessions; unset means
	// on. CLUED_PRIME_ON_START (a boolean) overrides it.
	PrimeOnStart *bool `json:"primeOnStart,omitempty"`

	// PrimeTemplate names the context template the prime hook renders at
	// session start (a user template of that name replaces a built-in one;
	// the repository's are never used); unset means "prime".
	// CLUED_PRIME_TEMPLATE overrides it.
	PrimeTemplate string `json:"primeTemplate,omitempty"`

	// PeerGuard, when false, stops the peer guard from warning before an
	// edit to a file another live agent of the repository edited in the
	// last 30 minutes; unset means on. CLUED_PEER_GUARD overrides it: a
	// boolean, or on or off.
	PeerGuard *bool `json:"peerGuard,omitempty"`

	// CloudContext, when false, keeps the guidance and the notes that Clued
	// Cloud holds for a repository out of this user's sessions; unset means
	// on. The repository's settings and the notice of a loosened one do not
	// depend on it. CLUED_CLOUD_CONTEXT overrides it: a boolean, or on or
	// off.
	CloudContext *bool `json:"cloudContext,omitempty"`

	// ModelPrices adds or overrides model prices (US dollars per million
	// input and output tokens, by model id prefix) for the usage cost
	// estimates; see DefaultModelPrices.
	ModelPrices map[string]ModelPrice `json:"modelPrices,omitempty"`

	// RedactAtCapture masks credentials and <private>…</private> spans in
	// everything captured before it is written (session/redact); unset
	// means off, so configurations written before it keep their behaviour,
	// and /clued-setup writes it on. CLUED_REDACT_AT_CAPTURE overrides it.
	// RedactPatterns are extra regular expressions masked with it.
	RedactAtCapture *bool    `json:"redactAtCapture,omitempty"`
	RedactPatterns  []string `json:"redactPatterns,omitempty"`
	// ExcludePaths are globs over a session's cwd and project path (a
	// directory and everything below it); such sessions are never stored.
	ExcludePaths []string `json:"excludePaths,omitempty"`
	// CaptureContent, when false, makes capture metadata-only: transcript
	// lines, subagent lines and artifact files are not sent and hook events
	// lose their content (session.WithoutContent) before they leave the
	// machine; sessions, hook event names, tools, file paths, timestamps,
	// models and limit samples are still captured. Unset means true. In
	// remote mode it is the server's hint: `session config-pull` copies the
	// server's captureContent here (and removes it when the server sends
	// none), so a server that captures metadata only (a clued cloud
	// workspace on zero retention) is not sent content it would drop. The
	// server enforces its policy either way. CLUED_CAPTURE_CONTENT (a
	// boolean) overrides it.
	CaptureContent *bool `json:"captureContent,omitempty"`

	// CaptureLinks, when false, stops the detection of the tickets, pull
	// requests and documents that prompts and commands name (session/links);
	// unset means on. Those the user adds are stored whatever it says.
	// CLUED_CAPTURE_LINKS (a boolean) overrides it.
	CaptureLinks *bool `json:"captureLinks,omitempty"`
	// TicketProjects are the ticket projects (ACME of ACME-123) whose bare
	// keys count as tickets; without any, every key does that is not a known
	// other name (UTF-8). CLUED_TICKET_PROJECTS (comma-separated) overrides it.
	TicketProjects []string `json:"ticketProjects,omitempty"`

	// CodeSync turns on code collection (session/codesync): in remote mode,
	// the files of each worktree a session works in are mirrored to the
	// server. Unset means off; CLUED_CODE_SYNC (a boolean) overrides it, and
	// a repository's `codeSync: false` in mind-palace.config.yaml opts that
	// repository out. CodeSyncMaxFileBytes caps the content uploaded per
	// file (CLUED_CODE_SYNC_MAX_FILE_BYTES; DefaultCodeSyncMaxFileBytes when
	// unset or not positive), and CodeSyncExclude are extra globs, relative
	// to the worktree root, whose files are never uploaded. A server or
	// clued cloud may set all three through `session config-pull`.
	CodeSync             *bool    `json:"codeSync,omitempty"`
	CodeSyncMaxFileBytes int64    `json:"codeSyncMaxFileBytes,omitempty"`
	CodeSyncExclude      []string `json:"codeSyncExclude,omitempty"`

	// RetentionDays, when positive, has MongoDB delete captured documents
	// that many days after they were stored (a TTL index on created_at,
	// last_seen for sessions).
	RetentionDays int `json:"retentionDays,omitempty"`

	// OTelEndpoint, when set, is the OTLP/HTTP collector (e.g.
	// http://localhost:4318) each session's trace is sent to when it ends
	// (session/otel); CLUED_OTEL_ENDPOINT overrides it. OTelHeaders are sent
	// with every request (an Authorization header); they are secrets and
	// never logged.
	OTelEndpoint string            `json:"otelEndpoint,omitempty"`
	OTelHeaders  map[string]string `json:"otelHeaders,omitempty"`

	// Memory configures native memory (session/memory); the key is
	// "memory".
	Memory MemoryConfig `json:"memory"`

	// PlanReview configures the review of plans by other models. It holds
	// API keys, which it never prints.
	PlanReview PlanReview `json:"planReview"`
}

// The memory engines: extract (free, deterministic, the default), claude
// (the user's own `claude -p`), hosted (a clued cloud's allowance, then
// the user's own key, then extract) and off (no memory runs).
const (
	MemoryEngineExtract = "extract"
	MemoryEngineClaude  = "claude"
	MemoryEngineHosted  = "hosted"
	MemoryEngineOff     = "off"
)

// MemoryEngines lists the engine names in the order /clued-setup offers
// them.
var MemoryEngines = []string{MemoryEngineExtract, MemoryEngineClaude, MemoryEngineHosted, MemoryEngineOff}

// MemoryConfig is the "memory" block of the config file. Engine is
// overridden by CLUED_MEMORY_ENGINE and BudgetTokens by
// CLUED_MEMORY_BUDGET; Exclude are project path globs (excludePaths
// syntax) whose sessions get no memory.
type MemoryConfig struct {
	Engine        string   `json:"engine,omitempty"`
	Model         string   `json:"model,omitempty"`
	MaxRunsPerDay int      `json:"maxRunsPerDay,omitempty"`
	MinPrompts    int      `json:"minPrompts,omitempty"`
	BudgetTokens  int      `json:"budgetTokens,omitempty"`
	Exclude       []string `json:"exclude,omitempty"`
}

// DefaultCodeSyncMaxFileBytes is the content cap per file of code sync
// (1 MiB); larger files are recorded by size only.
const DefaultCodeSyncMaxFileBytes int64 = 1 << 20

// Defaults of the memory block.
const (
	DefaultMemoryModel         = "haiku"
	DefaultMemoryMaxRunsPerDay = 20
	DefaultMemoryMinPrompts    = 2
	DefaultMemoryBudgetTokens  = 1500
)

// NoCaptureEnv is the variable every memory engine run sets
// (CLUED_NO_CAPTURE=1): the hooks of that `claude -p` capture, relay and
// prime nothing, so an engine's own run never becomes a session.
const NoCaptureEnv = "CLUED_NO_CAPTURE"

// RunSettingsEnv is the variable that tells such a run on a linked machine by which
// settings of Clued Cloud its parent goes (CLUED_RUN_SETTINGS, JSON): what the run itself
// remembers goes by the same. It holds no credential.
const RunSettingsEnv = "CLUED_RUN_SETTINGS"

// NoCapture reports whether this process runs inside a memory engine run.
func NoCapture() bool { return os.Getenv(NoCaptureEnv) == "1" }

// MemoryOffEnv set to "off" in a session's environment (CLUED_MEMORY=off)
// keeps that session out of memory.
const MemoryOffEnv = "CLUED_MEMORY"

// RedactsAtCapture reports whether captured data is redacted before it is
// written.
func (c Config) RedactsAtCapture() bool { return c.RedactAtCapture != nil && *c.RedactAtCapture }

// CapturesContent reports whether capture keeps content (transcript lines,
// artifact files, the content of hook events), which is the default.
func (c Config) CapturesContent() bool { return c.CaptureContent == nil || *c.CaptureContent }

// CapturesLinks reports whether the artifacts a session names are detected:
// they are content, so not when capture is metadata-only.
func (c Config) CapturesLinks() bool {
	return (c.CaptureLinks == nil || *c.CaptureLinks) && c.CapturesContent()
}

// CodeSyncEnabled reports whether code sync may run on this machine: it
// is opted in (CodeSync set and true), the plugin is in remote mode, and
// capture keeps content (captureContent false turns it off). A
// repository's own opt-out (config.Config.CodeSyncAllowed) is checked
// separately.
func (c Config) CodeSyncEnabled() bool {
	return c.CodeSync != nil && *c.CodeSync && c.Remote() && c.CapturesContent()
}

// PrimesOnStart reports whether sessions start with the prime report.
func (c Config) PrimesOnStart() bool { return c.PrimeOnStart == nil || *c.PrimeOnStart }

// PeerGuardEnabled reports whether the peer guard may warn.
func (c Config) PeerGuardEnabled() bool { return c.PeerGuard == nil || *c.PeerGuard }

// CloudContextEnabled reports whether the guidance and the notes of Clued
// Cloud may enter a session.
func (c Config) CloudContextEnabled() bool { return c.CloudContext == nil || *c.CloudContext }

// Remote reports whether the plugin runs in remote mode, which is the case
// exactly when a server URL is configured.
func (c Config) Remote() bool {
	return c.ServerURL != ""
}

func userHome() string {
	h, _ := os.UserHomeDir()
	return h
}

// DefaultPrimeTemplate is the built-in template of the session-start report.
const DefaultPrimeTemplate = "prime"

// templateNameRE is the name rule of context templates (collect/ctxtmpl keeps
// the same one; a test in cli checks the two agree).
var templateNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// PrimeTemplateName is the template the prime hook renders: PrimeTemplate, or
// "prime" when it is unset or not a valid template name.
func (c Config) PrimeTemplateName() string {
	if c.PrimeTemplate == "" || !templateNameRE.MatchString(c.PrimeTemplate) {
		return DefaultPrimeTemplate
	}
	return c.PrimeTemplate
}

// DefaultConfigPath is ~/.claude/plugins/data/clued/config.json.
func DefaultConfigPath() string {
	return filepath.Join(userHome(), ".claude", "plugins", "data", "clued", "config.json")
}

func defaultConfig() Config {
	h := userHome()
	return Config{
		MongoURL:            "mongodb://localhost:27018",
		DBName:              "claude_sessions",
		Port:                8085,
		OTLPPort:            otlptls.DefaultPort,
		ProjectsDir:         filepath.Join(h, ".claude", "projects"),
		FileHistoryDir:      filepath.Join(h, ".claude", "file-history"),
		CodexSessionsDir:    filepath.Join(codexHome(), "sessions"),
		DisabledEnrichers:   []string{},
		EnabledEnrichers:    []string{},
		ClaudeAppConfigPath: filepath.Join(h, "Library", "Application Support", "Claude", "config.json"),
		Memory: MemoryConfig{
			Engine: MemoryEngineExtract, Model: DefaultMemoryModel, MaxRunsPerDay: DefaultMemoryMaxRunsPerDay,
			MinPrompts: DefaultMemoryMinPrompts, BudgetTokens: DefaultMemoryBudgetTokens,
		},
	}
}

// codexHome is Codex's own folder: $CODEX_HOME (~/ expanded), else ~/.codex.
// It only builds the path.
func codexHome() string {
	if v := os.Getenv("CODEX_HOME"); v != "" {
		return inHome(v)
	}
	return filepath.Join(userHome(), ".codex")
}

// inHome is path with a leading ~ expanded, and a relative one below the home
// folder: the daemon works in another folder than the shell the path is from.
func inHome(path string) string {
	if path == "~" {
		return userHome()
	}
	if path = expandHome(path); path != "" && !filepath.IsAbs(path) {
		return filepath.Join(userHome(), path)
	}
	return path
}

func expandHome(val string) string {
	if rest, ok := strings.CutPrefix(val, "~/"); ok {
		return filepath.Join(userHome(), rest)
	}
	return val
}

// LoadConfig is LoadConfigWith without a layer.
func LoadConfig(path string) Config { return LoadConfigWith(path, nil) }

// LoadConfigWith builds the configuration from defaults, then the JSON file at
// path, then layer (nil for none), then the CLUED_* environment variables, and
// expands a leading ~/. So what layer sets wins over the file and loses to a
// variable, and is normalized as the file's values are. It never fails: an
// absent file means defaults, and an unparsable one means defaults plus a
// warning on the log.
func LoadConfigWith(path string, layer func(*Config)) Config {
	return loadConfig(path, layer, log.Printf)
}

// LoadConfigAgain is LoadConfigWith without its warnings, for a caller that loaded the file
// before.
func LoadConfigAgain(path string, layer func(*Config)) Config {
	return loadConfig(path, layer, func(string, ...any) {})
}

func loadConfig(path string, layer func(*Config), warn func(format string, args ...any)) Config {
	cfg := defaultConfig()
	if raw, err := os.ReadFile(path); err == nil {
		fromFile := cfg
		if err := json.Unmarshal(raw, &fromFile); err != nil {
			warn("clued: ignoring config file %s, using defaults: %v", path, err)
		} else {
			cfg = fromFile
		}
	}
	if cfg.DisabledEnrichers == nil {
		cfg.DisabledEnrichers = []string{}
	}
	if cfg.EnabledEnrichers == nil {
		cfg.EnabledEnrichers = []string{}
	}
	if layer != nil {
		layer(&cfg)
	}

	setFromEnv(&cfg.MongoURL, "CLUED_MONGO_URL")
	setFromEnv(&cfg.DBName, "CLUED_DB_NAME")
	setFromEnv(&cfg.ProjectsDir, "CLUED_PROJECTS_DIR")
	setFromEnv(&cfg.FileHistoryDir, "CLUED_FILE_HISTORY_DIR")
	setFromEnv(&cfg.ClaudeAppConfigPath, "CLUED_CLAUDE_APP_CONFIG_PATH")
	if v := os.Getenv("CLUED_PORT"); v != "" {
		if port, err := strconv.Atoi(v); err == nil {
			cfg.Port = port
		}
	}
	if v := os.Getenv("CLUED_OTLP_PORT"); v != "" {
		if port, err := strconv.Atoi(v); err == nil {
			cfg.OTLPPort = port
		}
	}
	if cfg.OTLPPort <= 0 || cfg.OTLPPort > 65535 {
		cfg.OTLPPort = otlptls.DefaultPort
	}
	if cfg.OTLPPort == cfg.Port {
		// The receiver on the plain port would retry its own address
		// forever: it takes the default, or the next port when the plain
		// port is the default.
		want := otlptls.DefaultPort
		if cfg.Port == want {
			want++
		}
		warn("clued: otlpPort %d is the daemon's port; the OTLP receiver uses %d", cfg.OTLPPort, want)
		cfg.OTLPPort = want
	}
	if v := os.Getenv("CLUED_STATUS_LINE"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			cfg.StatusLine = b
		}
	}
	if v := os.Getenv("CLUED_CODEX_CAPTURE"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			cfg.CodexCapture = b
		}
	}
	setFromEnv(&cfg.CodexSessionsDir, "CLUED_CODEX_SESSIONS_DIR")
	setFromEnv(&cfg.ServerURL, "CLUED_SERVER_URL")
	setFromEnv(&cfg.ServerToken, "CLUED_SERVER_TOKEN")
	setFromEnv(&cfg.ServerCAFile, "CLUED_SERVER_CA_FILE")
	setFromEnv(&cfg.ServerKey, "CLUED_SERVER_KEY")
	setFromEnv(&cfg.PrimeTemplate, "CLUED_PRIME_TEMPLATE")
	if v := os.Getenv("CLUED_SERVER_INSECURE"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			cfg.ServerInsecure = b
		}
	}
	if v := os.Getenv("CLUED_PRIME_ON_START"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			cfg.PrimeOnStart = &b
		}
	}
	if v := os.Getenv("CLUED_PEER_GUARD"); v != "" {
		if b, ok := parseSwitch(v); ok {
			cfg.PeerGuard = &b
		}
	}
	if v := os.Getenv("CLUED_CLOUD_CONTEXT"); v != "" {
		if b, ok := parseSwitch(v); ok {
			cfg.CloudContext = &b
		}
	}
	if v := os.Getenv("CLUED_CAPTURE_CONTENT"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			cfg.CaptureContent = &b
		}
	}
	if v := os.Getenv("CLUED_CAPTURE_LINKS"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			cfg.CaptureLinks = &b
		}
	}
	if v := os.Getenv("CLUED_TICKET_PROJECTS"); v != "" {
		cfg.TicketProjects = strings.Split(v, ",")
	}
	cfg.TicketProjects = ticketProjects(cfg.TicketProjects)
	if v := os.Getenv("CLUED_CODE_SYNC"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			cfg.CodeSync = &b
		}
	}
	if v := os.Getenv("CLUED_CODE_SYNC_MAX_FILE_BYTES"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.CodeSyncMaxFileBytes = n
		}
	}
	if cfg.CodeSyncMaxFileBytes <= 0 {
		cfg.CodeSyncMaxFileBytes = DefaultCodeSyncMaxFileBytes
	}
	setFromEnv(&cfg.OTelEndpoint, "CLUED_OTEL_ENDPOINT")
	if v := os.Getenv("CLUED_REDACT_AT_CAPTURE"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			cfg.RedactAtCapture = &b
		}
	}

	setFromEnv(&cfg.Memory.Engine, "CLUED_MEMORY_ENGINE")
	if v := os.Getenv("CLUED_MEMORY_BUDGET"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.Memory.BudgetTokens = n
		}
	}
	cfg.Memory = cfg.Memory.withDefaults()
	cfg.PlanReview = cfg.PlanReview.resolved()

	cfg.ProjectsDir = expandHome(cfg.ProjectsDir)
	cfg.FileHistoryDir = expandHome(cfg.FileHistoryDir)
	cfg.CodexSessionsDir = inHome(cfg.CodexSessionsDir)
	cfg.MongoURL = expandHome(cfg.MongoURL)
	cfg.ClaudeAppConfigPath = expandHome(cfg.ClaudeAppConfigPath)
	cfg.ServerCAFile = expandHome(cfg.ServerCAFile)

	if v := os.Getenv("CLUED_WAL_PATH"); v != "" {
		cfg.WalPath = expandHome(v)
	} else {
		cfg.WalPath = walPath(cfg.WalPath, path, warn)
	}
	cfg.TokenCache = filepath.Join(filepath.Dir(path), "server-token.json")
	cfg.OTLPCertDir = otlptls.Dir(path)
	if abs, err := filepath.Abs(cfg.OTLPCertDir); err == nil {
		cfg.OTLPCertDir = abs
	}
	setFromEnv(&cfg.SocketPath, "CLUED_SOCKET_PATH")
	cfg.SocketPath = socketPath(cfg.SocketPath, path, warn)
	return cfg
}

// ticketProjects is the configured list in upper case, without blanks.
func ticketProjects(configured []string) []string {
	var out []string
	for _, p := range configured {
		if p = strings.ToUpper(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// walPath is the write-ahead log of a config file at configPath: the file's
// walPath (absolute, or ~/ expanded) or events.wal next to the file. A
// relative one is ignored with a warning, for the reason socketPath gives,
// as hooks/event-relay does.
func walPath(configured, configPath string, warn func(format string, args ...any)) string {
	p := expandHome(configured)
	if p != "" && !filepath.IsAbs(p) {
		warn("clued: ignoring walPath %q: not an absolute path or ~/…; using the default", configured)
		p = ""
	}
	if p == "" {
		p = filepath.Join(filepath.Dir(configPath), "events.wal")
	}
	return p
}

// Dir is the folder of the config file, where the plugin keeps its state;
// the write-ahead log may be elsewhere. A Config LoadConfig did not build
// falls back to the WAL's folder, then to the default config folder.
func (c Config) Dir() string {
	for _, p := range []string{c.TokenCache, c.WalPath} {
		if p != "" {
			return filepath.Dir(p)
		}
	}
	return filepath.Dir(DefaultConfigPath())
}

// socketPath is the daemon socket of a config file at configPath: the
// configured path (absolute, or ~/ expanded) or daemon.sock next to the
// file; none on Windows. A relative configured path would resolve against
// each process's own directory (the hooks run in the project), so it is
// ignored with a warning and the default is used, as the hooks do.
func socketPath(configured, configPath string, warn func(format string, args ...any)) string {
	if !daemonsock.Supported() {
		return ""
	}
	p := expandHome(configured)
	if p != "" && !filepath.IsAbs(p) {
		warn("clued: ignoring socketPath %q: not an absolute path or ~/…; using the default", configured)
		p = ""
	}
	if p == "" {
		p = filepath.Join(filepath.Dir(configPath), daemonsock.FileName)
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
	}
	return filepath.Clean(p)
}

// OTLPEndpoint is the daemon's OTLP receiver for Claude Code's
// OTEL_EXPORTER_OTLP_ENDPOINT: https://127.0.0.1:<OTLPPort>.
func (c Config) OTLPEndpoint() string { return otlptls.Endpoint(c.OTLPPort) }

// DaemonEndpoint is where local clients reach the daemon: its socket, or
// (Windows) its TCP port.
func (c Config) DaemonEndpoint() daemonsock.Endpoint {
	return daemonsock.Endpoint{Socket: c.SocketPath, Port: c.Port}
}

// parseSwitch reads an on/off variable: a boolean strconv.ParseBool
// accepts, or on, off, yes or no in any case.
func parseSwitch(v string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "yes":
		return true, true
	case "off", "no":
		return false, true
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	return b, err == nil
}

func setFromEnv(dst *string, name string) {
	if v := os.Getenv(name); v != "" {
		*dst = v
	}
}

// withDefaults fills the fields a config file left empty or zero.
func (m MemoryConfig) withDefaults() MemoryConfig {
	if m.Engine == "" {
		m.Engine = MemoryEngineExtract
	}
	if m.Model == "" {
		m.Model = DefaultMemoryModel
	}
	if m.MaxRunsPerDay == 0 {
		m.MaxRunsPerDay = DefaultMemoryMaxRunsPerDay
	}
	if m.MinPrompts <= 0 {
		m.MinPrompts = DefaultMemoryMinPrompts
	}
	if m.BudgetTokens <= 0 {
		m.BudgetTokens = DefaultMemoryBudgetTokens
	}
	return m
}

// ValidPulledValue reports whether v, decoded from JSON, is a value
// config.json may hold under key, so `session config-pull` never writes a
// value that would make the file unparsable: captureContent and codeSync
// are booleans, codeSyncMaxFileBytes a positive whole number and
// codeSyncExclude a list of strings. Other keys are not checked here.
func ValidPulledValue(key string, v any) bool {
	switch key {
	case "captureContent", "codeSync":
		_, ok := v.(bool)
		return ok
	case "codeSyncMaxFileBytes":
		switch n := v.(type) {
		case float64:
			return n > 0 && n <= 1<<53 && n == float64(int64(n))
		case json.Number:
			i, err := n.Int64()
			return err == nil && i > 0
		}
		return false
	case "codeSyncExclude":
		list, ok := v.([]any)
		if !ok {
			return false
		}
		for _, item := range list {
			if _, ok := item.(string); !ok {
				return false
			}
		}
		return true
	}
	return true
}
