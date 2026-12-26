package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/code"
	"github.com/robbiebyrd/clued/mind-palace/code/memcode"
	"github.com/robbiebyrd/clued/mind-palace/code/mongocode"
	"github.com/robbiebyrd/clued/mind-palace/codegraph"
	"github.com/robbiebyrd/clued/mind-palace/codegraph/falkor"
	"github.com/robbiebyrd/clued/mind-palace/codegraph/memgraph"
	"github.com/robbiebyrd/clued/mind-palace/codeindex"
	"github.com/robbiebyrd/clued/mind-palace/codeparse"
	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/codeapi"
	"github.com/robbiebyrd/clued/mind-palace/server/device"
	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// Environment variables `server run` falls back to when a flag is not set.
const (
	envServerAddr        = "CLUED_SERVER_ADDR"
	envServerTLSCert     = "CLUED_SERVER_TLS_CERT"
	envServerTLSKey      = "CLUED_SERVER_TLS_KEY"
	envServerBehindProxy = "CLUED_SERVER_BEHIND_PROXY"
	envServerCodeStore   = "CLUED_SERVER_CODE_STORE"
	defaultServerAddr    = "127.0.0.1:8443"
	// The event hub's caps (--events-ring, --events-ring-bytes, --events-queue).
	envServerEventsRing      = "CLUED_SERVER_EVENTS_RING"
	envServerEventsRingBytes = "CLUED_SERVER_EVENTS_RING_BYTES"
	envServerEventsQueue     = "CLUED_SERVER_EVENTS_QUEUE"
	// envServerEventsHealthStats turns on the hub's counters in /health.
	envServerEventsHealthStats = "CLUED_SERVER_EVENTS_HEALTH_STATS"
)

// The code stores `server run --code-store` accepts.
const (
	// codeStoreMongo keeps collected code in the session config's MongoDB
	// (mongoUrl, dbName), one set of collections per namespaced project.
	codeStoreMongo = "mongo"
	// codeStoreMemory keeps it in memory, one store per namespaced project.
	codeStoreMemory = "memory"
	// codeStoreOff serves no code routes: every one answers 404, which a
	// client takes as "this server collects no code".
	codeStoreOff = "off"
)

// runGraphMemory is the --graph value that keeps the code graph in memory
// (codegraph/memgraph), for tests and trials; a redis:// or rediss:// URL
// names a FalkorDB server.
const runGraphMemory = "memory"

// serverRunOptions is everything `server run` resolved from its flags, the
// environment and the defaults; runCluedServer takes it so tests start the
// server in-process.
type serverRunOptions struct {
	// Addr is the listen address (--addr, CLUED_SERVER_ADDR, 127.0.0.1:8443).
	Addr string
	// CertFile and KeyFile terminate TLS when both are set.
	CertFile string
	KeyFile  string
	// BehindProxy allows plain HTTP off loopback.
	BehindProxy bool
	// Tokens is the token file (--tokens, CLUED_SERVER_TOKENS, the default).
	Tokens string
	// ConfigPath is the plan and story config (--config; config.Load also
	// honours MIND_PALACE_CONFIG when it is empty).
	ConfigPath string
	// SessionConfig is the session config.json (--session-config);
	// CLUED_MONGO_URL and CLUED_DB_NAME still apply through session.LoadConfig.
	SessionConfig string
	// Store is "" for the configured stores or "memory" for in-memory
	// session and document stores (the test hook).
	Store string
	// CodeStore is the code store (--code-store, CLUED_SERVER_CODE_STORE):
	// "mongo", "memory" or "off"; "" is the session store's backend (memory
	// under --store memory, else mongo).
	CodeStore string
	// Graph is the code graph (--graph, CLUED_SERVER_GRAPH): a FalkorDB
	// redis:// or rediss:// URL, or "memory"; "" (or "off") leaves the
	// indexer and the graph read routes off. It needs a code store.
	Graph string
	// Events is the hub the clued server's transports and the code graph
	// indexer publish into (plan 0023); nil makes runCluedServer create
	// one. Tests inject their own to subscribe.
	Events events.Hub
	// HubOptions are the caps of the hub runCluedServer builds when Events
	// is nil (--events-ring, --events-ring-bytes, --events-queue and their
	// CLUED_SERVER_EVENTS_* variables; events.Default* otherwise).
	HubOptions events.HubOptions
	// EventsHealthStats adds the hub's counters to the unauthenticated
	// /health (--events-health-stats, CLUED_SERVER_EVENTS_HEALTH_STATS; off:
	// they sum every account's traffic).
	EventsHealthStats bool
	// Version is reported by /health and whoami.
	Version string
	// Ready, when non-nil, receives the bound address once listening.
	Ready chan<- string
}

// serverRunHook, when set by a test, sees (and may adjust) the resolved
// options before the server starts.
var serverRunHook func(*serverRunOptions)

// newEventsHub builds the server's one hub; tests replace it to see the
// options it is given.
var newEventsHub = events.NewHub

// newMemorySessionStore builds the session store for --store memory; tests
// replace it to observe or gate the store.
var newMemorySessionStore = func() session.Store { return memsession.New() }

// serverRunCmd is `server run`: the clued server, serving sessions, plans
// and stories over HTTPS behind bearer tokens.
func (a *App) serverRunCmd() *cobra.Command {
	var o serverRunOptions
	cmd := &cobra.Command{
		Use:   "run [--addr host:port] [--tls-cert file --tls-key file | --behind-proxy]",
		Short: "Run the clued server: sessions, plans and stories over HTTPS behind bearer tokens",
		Long: `Serves /health, /api/v1/whoami, the session transport under /api/v1/session,
the per-project store transport under /api/v1/projects, and, for the project
named by the X-Clued-Project header (or ?project=), the plan and story API
under /api/v1, the WebSocket at /ws and the MCP endpoint at /mcp; every route
but /health is behind the bearer tokens of the token file. TLS is terminated from
--tls-cert and --tls-key; plain HTTP is accepted only on a loopback address
or with --behind-proxy. Each flag falls back to its CLUED_SERVER_* variable.

Plans and stories use the storage of the mind-palace config (--config,
MIND_PALACE_CONFIG; a file store is not required), namespaced per project;
sessions use the MongoDB of the clued config (--session-config,
CLUED_MONGO_URL, CLUED_DB_NAME). Enrichment runs on the server.

--code-store (CLUED_SERVER_CODE_STORE) turns on the write-only code transport
under /api/v1/projects/{project}/code/: mongo keeps the collected code in the
session config's MongoDB, one set of collections per namespaced project;
memory keeps it in memory; off serves no code routes. The default is the
session store's backend.

--graph (CLUED_SERVER_GRAPH) names the code graph, a FalkorDB server as
redis://[user:password@]host:port (rediss:// for TLS), or memory: the
server then runs the code indexer over the code store and serves the typed,
token-capped graph read routes under /api/v1/projects/{project}/code/graph/.
Without it both are off.

--events-ring (CLUED_SERVER_EVENTS_RING, 10000) and --events-ring-bytes
(CLUED_SERVER_EVENTS_RING_BYTES, 33554432) cap the event hub's replay ring,
the events a client can resume over; --events-queue (CLUED_SERVER_EVENTS_QUEUE,
256) caps each stream's live queue, past which the stream reports a gap.
--events-health-stats (CLUED_SERVER_EVENTS_HEALTH_STATS) adds the hub's
counters to the unauthenticated /health; off by default, because on a shared
server they sum every account's traffic.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			o.Addr = firstNonEmpty(o.Addr, os.Getenv(envServerAddr), defaultServerAddr)
			o.CertFile = firstNonEmpty(o.CertFile, os.Getenv(envServerTLSCert))
			o.KeyFile = firstNonEmpty(o.KeyFile, os.Getenv(envServerTLSKey))
			if !cmd.Flags().Changed("behind-proxy") {
				o.BehindProxy = envBool(envServerBehindProxy)
			}
			o.Tokens = serverTokensPath(cmd)
			o.ConfigPath = a.configPath
			if o.Store != "" && o.Store != "memory" {
				return a.fail(&service.Error{Kind: service.KindBadRequest, Message: fmt.Sprintf("--store %q: only \"memory\" is accepted (leave it unset for the configured stores)", o.Store)})
			}
			o.CodeStore = defaultCodeStore(firstNonEmpty(o.CodeStore, os.Getenv(envServerCodeStore)), o.Store)
			if err := checkCodeStore(o.CodeStore); err != nil {
				return a.fail(&service.Error{Kind: service.KindBadRequest, Message: err.Error()})
			}
			o.Graph = firstNonEmpty(o.Graph, os.Getenv(serverGraphURLEnv))
			if !cmd.Flags().Changed("events-health-stats") {
				o.EventsHealthStats = envBool(envServerEventsHealthStats)
			}
			if err := resolveHubOptions(cmd, &o.HubOptions); err != nil {
				return a.fail(&service.Error{Kind: service.KindBadRequest, Message: err.Error()})
			}
			// The listening line is printed from a goroutine; closing ready on
			// return ends it when the server never came up.
			ready := make(chan string, 1)
			defer close(ready)
			o.Ready = ready
			if serverRunHook != nil {
				serverRunHook(&o)
			}
			go func() {
				if bound, ok := <-ready; ok {
					scheme := "http"
					if o.CertFile != "" && o.KeyFile != "" {
						scheme = "https"
					}
					fmt.Fprintf(a.Stderr, "clued server listening on %s://%s\n", scheme, bound)
				}
			}()
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return a.runCluedServer(ctx, o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.Addr, "addr", "", "listen address (default: $"+envServerAddr+", then "+defaultServerAddr+")")
	f.StringVar(&o.CertFile, "tls-cert", "", "TLS certificate file, PEM (default: $"+envServerTLSCert+")")
	f.StringVar(&o.KeyFile, "tls-key", "", "TLS private key file, PEM (default: $"+envServerTLSKey+")")
	f.BoolVar(&o.BehindProxy, "behind-proxy", false, "serve plain HTTP off loopback because a reverse proxy terminates TLS (default: $"+envServerBehindProxy+")")
	f.StringVar(&o.SessionConfig, "session-config", session.DefaultConfigPath(), "clued session config file (mongoUrl, dbName, enrichers)")
	f.StringVar(&o.Store, "store", "", "\"memory\" keeps sessions, plans and stories in memory (for tests)")
	f.StringVar(&o.CodeStore, "code-store", "", "code store: mongo, memory or off (default: $"+envServerCodeStore+", then the session store's backend)")
	f.StringVar(&o.Graph, "graph", "", "code graph: a FalkorDB redis:// URL, or memory; off without it (default: $"+serverGraphURLEnv+")")
	f.BoolVar(&o.EventsHealthStats, "events-health-stats", false, "report the event hub's counters in the unauthenticated /health; they sum every account's traffic ($"+envServerEventsHealthStats+" when not given)")
	f.StringVar(&o.Version, "version", remote.Version, "version reported by /health and /api/v1/whoami")
	f.IntVar(&o.HubOptions.RingEvents, "events-ring", events.DefaultRingEvents, "events the hub keeps for resume ($"+envServerEventsRing+" when not given)")
	f.Int64Var(&o.HubOptions.RingBytes, "events-ring-bytes", events.DefaultRingBytes, "bytes the hub keeps for resume ($"+envServerEventsRingBytes+" when not given)")
	f.IntVar(&o.HubOptions.QueueLen, "events-queue", events.DefaultQueueLen, "events queued per stream before it reports a gap ($"+envServerEventsQueue+" when not given)")
	return cmd
}

// resolveHubOptions applies the CLUED_SERVER_EVENTS_* variables to the hub
// caps whose flag was not given, and refuses a cap below 1.
func resolveHubOptions(cmd *cobra.Command, o *events.HubOptions) error {
	caps := []struct {
		flag, env string
		set       func(int64)
		get       func() int64
	}{
		{"events-ring", envServerEventsRing, func(v int64) { o.RingEvents = int(v) }, func() int64 { return int64(o.RingEvents) }},
		{"events-ring-bytes", envServerEventsRingBytes, func(v int64) { o.RingBytes = v }, func() int64 { return o.RingBytes }},
		{"events-queue", envServerEventsQueue, func(v int64) { o.QueueLen = int(v) }, func() int64 { return int64(o.QueueLen) }},
	}
	for _, c := range caps {
		if !cmd.Flags().Changed(c.flag) {
			if raw := strings.TrimSpace(os.Getenv(c.env)); raw != "" {
				v, err := strconv.ParseInt(raw, 10, 64)
				if err != nil || v < 1 {
					return fmt.Errorf("%s=%q: want a positive integer", c.env, raw)
				}
				c.set(v)
			}
		}
		if c.get() < 1 {
			return fmt.Errorf("--%s must be at least 1", c.flag)
		}
	}
	return nil
}

// firstNonEmpty returns the first non-empty value: flag, then env, then default.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// envBool reads a boolean variable: 1, t, true, y, yes and on (any case)
// are true; everything else, including unset, is false.
func envBool(name string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	if b, err := strconv.ParseBool(v); err == nil {
		return b
	}
	return v == "y" || v == "yes" || v == "on"
}

// runCluedServer opens the stores o names, composes the clued server and
// serves until ctx is done. The plain-HTTP rule is checked before anything
// is opened so a misconfiguration fails fast; errors are reported in the
// CLI envelope on stderr and returned.
func (a *App) runCluedServer(ctx context.Context, o serverRunOptions) error {
	listen := server.Listen{Addr: o.Addr, CertFile: o.CertFile, KeyFile: o.KeyFile, BehindProxy: o.BehindProxy}
	if err := listen.Check(); err != nil {
		return a.fail(&service.Error{Kind: service.KindBadRequest, Message: err.Error()})
	}
	logger := slog.New(slog.NewTextHandler(a.Stderr, nil))
	// The server publishes to its own hub, never to a local daemon.
	a.sess.noForward = true

	sessionCfg := session.LoadConfig(o.SessionConfig)
	// The server stores sessions itself. The session config is often this
	// machine's client config, which names a server (perhaps this one) in
	// remote mode; serving from it would relay every write to that server.
	sessionCfg.ServerURL, sessionCfg.ServerToken, sessionCfg.ServerCAFile = "", "", ""
	cfg, err := a.serverDocumentConfig(o)
	if err != nil {
		return a.fail(&service.Error{Kind: service.KindBadRequest, Message: err.Error()})
	}
	if err := checkCodeStore(defaultCodeStore(o.CodeStore, o.Store)); err != nil {
		return a.fail(&service.Error{Kind: service.KindBadRequest, Message: err.Error()})
	}
	graphs, err := openRunGraph(o.Graph, defaultCodeStore(o.CodeStore, o.Store))
	if err != nil {
		return a.fail(&service.Error{Kind: service.KindBadRequest, Message: err.Error()})
	}
	if graphs != nil {
		defer graphs.Close()
	}
	opener := projects.NewOpener(cfg.EnabledStorage(), cfg.Dirs())

	var sessions session.Store
	if o.Store == "memory" {
		sessions = newMemorySessionStore()
	} else {
		sessions, err = openServerSessionStore(ctx, sessionCfg)
		if err != nil {
			_ = opener.Close(ctx)
			return a.fail(&service.Error{Kind: kindConnect, Message: err.Error()})
		}
	}
	// One hub for the server's transports, the session lifecycle and the
	// indexer, so an event reaches the streams of every transport.
	hub := o.Events
	if hub == nil {
		hub = newEventsHub(o.HubOptions)
	}
	clean := originCleaner(sessions)
	// What clients send is redacted and excluded as the server's own config
	// says too, for clients that do not redact themselves; the session
	// events are published inside that, so they carry the redacted values.
	sessions = capturing(sessions, sessionCfg, hub)
	codeStores, err := openCodeStores(ctx, defaultCodeStore(o.CodeStore, o.Store), sessionCfg)
	if err != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = sessions.Close(closeCtx)
		_ = opener.Close(closeCtx)
		return a.fail(&service.Error{Kind: kindConnect, Message: err.Error()})
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := sessions.Close(closeCtx); err != nil {
			logger.Warn("closing the session store", "error", err)
		}
		if err := codeStores.Close(closeCtx); err != nil {
			logger.Warn("closing the code stores", "error", err)
		}
		if err := opener.Close(closeCtx); err != nil {
			logger.Warn("closing the project stores", "error", err)
		}
	}()
	if clean != nil {
		// Ended and waited for before the stores are closed above.
		cleanCtx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			if err := clean(cleanCtx); err != nil && cleanCtx.Err() == nil {
				logger.Warn("logins in stored repository addresses were not all taken out; the next start tries again", "error", err)
			}
		}()
		defer func() { stop(); <-done }()
	}

	var (
		graphOpts *codeapi.GraphOptions
		indexer   *codeindex.Service
	)
	if graphs != nil {
		var peek codeindex.CursorPeeker
		indexer, peek, err = newRunIndexer(codeStores, graphs, logger)
		if err != nil {
			return a.fail(&service.Error{Kind: service.KindBadRequest, Message: err.Error()})
		}
		indexer.SetEvents(hub, graphKeyRoute)
		codeStores.onCommit = indexer.Kick
		graphOpts = &codeapi.GraphOptions{Graphs: graphs, Indexed: func(ctx context.Context, key string) (int64, bool) {
			cur, _, err := peek.Peek(ctx, key)
			return cur.Seq, err == nil
		}}
	}

	tokens := auth.OpenTokenFile(o.Tokens)
	srv := server.NewClued(server.CluedOptions{
		Version:      o.Version,
		Tokens:       tokens,
		Sessions:     sessions,
		Open:         opener.Open,
		Config:       cfg,
		Enrichers:    session.Active(sessionCfg.DisabledEnrichers, sessionCfg.EnabledEnrichers),
		Adapters:     adapters.Default(),
		Logger:       logger,
		Device:       device.New(device.Options{Tokens: tokens}),
		Exchange:     tokens,
		ClientConfig: clientConfigFrom(sessionCfg, o.SessionConfig, time.Now()),
		Code:         codeStores.opener(),
		Graph:        graphOpts,
		Events:       hub,
		// Off unless asked: the counters sum every account's traffic.
		HealthEventStats: o.EventsHealthStats,
		// capturing has put linestore into the chain of sessions.
		TranscriptLines: true,
	})
	var indexing sync.WaitGroup
	indexCtx, stopIndexing := context.WithCancel(ctx)
	if indexer != nil {
		indexing.Add(2)
		go func() {
			defer indexing.Done()
			_ = indexer.Run(indexCtx)
		}()
		go func() {
			defer indexing.Done()
			_ = indexer.RunChecks(indexCtx, 0, true)
		}()
	}
	err = srv.Serve(ctx, listen, o.Ready)
	stopIndexing()
	indexing.Wait()
	if err != nil {
		return a.fail(&service.Error{Kind: service.KindStorage, Message: err.Error(), Cause: err})
	}
	return nil
}

// openRunGraph opens the code graph of --graph: nil for "" and "off",
// memgraph for "memory", FalkorDB for a redis:// or rediss:// URL (which it
// does not dial: an unreachable server makes the indexer back off and the
// read routes answer 503 unavailable). A graph needs a code store.
func openRunGraph(spec, codeStore string) (codegraph.Opener, error) {
	switch {
	case spec == "" || spec == codeStoreOff:
		return nil, nil
	case codeStore == codeStoreOff:
		return nil, errors.New("--graph needs a code store: --code-store off collects no code to index")
	case spec == runGraphMemory:
		return memgraph.New(), nil
	case strings.HasPrefix(spec, "redis://") || strings.HasPrefix(spec, "rediss://"):
		o, err := falkor.New(spec)
		if err != nil {
			// The URL may carry a password: name the step, not the value.
			return nil, errors.New("--graph: the FalkorDB URL is not a valid redis:// or rediss:// URL")
		}
		return o, nil
	}
	return nil, errors.New("--graph: a FalkorDB redis:// or rediss:// URL, memory or off is accepted")
}

// newRunIndexer builds the code indexer `server run --graph` runs, as the
// `server graph` commands do (graphIndexer: the FileApplier over the code
// stores and the graph) and on the same cursors and leases (the session
// database's code_index_cursors under --code-store mongo, else memory), so
// the commands and the server never index one project at once. It returns
// the cursors too, which the read routes peek at for progress.
func newRunIndexer(stores *codeStores, graphs codegraph.Opener, logger *slog.Logger) (*codeindex.Service, codeindex.CursorPeeker, error) {
	var cursors interface {
		codeindex.Cursors
		codeindex.CursorPeeker
	} = codeindex.NewMemCursors(nil)
	var cache codeparse.Cache
	if stores.db != nil {
		cursors = codeindex.NewMongoCursors(stores.db, "", nil)
		cache = newParseCache(context.Background(), stores.db, logger)
	}
	svc, err := graphIndexer(&graphEnv{Projects: stores.Projects, Code: stores.Open, Graphs: graphs, Cursors: cursors, Cache: cache}, logger)
	if err != nil {
		return nil, nil, err
	}
	return svc, cursors, nil
}

// graphKeyRoute is the route of a graph key on this server: the open-source
// server's key is the project slug itself (CluedOptions.NamespaceCtx is the
// identity), so the key is both namespace and project; a slug can hold "__",
// so nothing is parsed out of it. The events are shared, so the account is
// empty. A host with another namespace scheme (Clued Cloud) supplies its own
// codeindex.Options.Route.
func graphKeyRoute(key string) events.Route {
	return events.Route{Namespace: key, Project: key}
}

// kickingCodeStore asks the indexer to index its project after every
// commit, ahead of the indexer's poll.
type kickingCodeStore struct {
	code.Store
	key  string
	kick func(string)
}

// Commit implements code.Store.
func (s kickingCodeStore) Commit(ctx context.Context, c code.Change) (int64, error) {
	seq, err := s.Store.Commit(ctx, c)
	if err == nil {
		s.kick(s.key)
	}
	return seq, err
}

// RemoveWorktree implements code.Store.
func (s kickingCodeStore) RemoveWorktree(ctx context.Context, id string) error {
	err := s.Store.RemoveWorktree(ctx, id)
	if err == nil {
		s.kick(s.key)
	}
	return err
}

// clientConfigFrom serves the enricher settings of the server's session
// config, and its captureContent when set, as the client settings of GET
// /api/v1/me/config, dated by the config file's modification time (the
// start time without a file).
func clientConfigFrom(cfg session.Config, path string, started time.Time) func() (map[string]any, time.Time) {
	return func() (map[string]any, time.Time) {
		at := started
		if fi, err := os.Stat(path); err == nil {
			at = fi.ModTime()
		}
		out := map[string]any{
			"enabledEnrichers":  cfg.EnabledEnrichers,
			"disabledEnrichers": cfg.DisabledEnrichers,
		}
		if cfg.CaptureContent != nil {
			// The server's session store is wrapped by capturing, which
			// drops content when this is false; telling clients spares them
			// sending it.
			out["captureContent"] = *cfg.CaptureContent
		}
		return out, at
	}
}

// serverDocumentConfig is the plan and story configuration the server
// namespaces per project: the memory store under --store memory, else the
// configured one.
func (a *App) serverDocumentConfig(o serverRunOptions) (*config.Config, error) {
	if o.Store == "memory" {
		cfg := config.Default()
		cfg.Storage = []config.StorageDef{{Name: "memory", Kind: "memory"}}
		return cfg, nil
	}
	return loadServerConfig(o.ConfigPath)
}

// loadServerConfig loads the mind-palace config for the server, where a
// file store is not required (plans and stories may live in a database
// alone). config.Load validates with the client rule, so its validation
// failure is re-checked with config.AllowNoFileStore; read and parse
// failures (a nil config) stand.
func loadServerConfig(path string) (*config.Config, error) {
	cfg, err := config.Load(path)
	if err != nil {
		if cfg == nil {
			return nil, err
		}
		if err := config.Validate(cfg, config.AllowNoFileStore); err != nil {
			return nil, err
		}
	}
	if len(cfg.EnabledStorage()) == 0 {
		return nil, errors.New("no storage plugin is enabled in " + firstNonEmpty(cfg.Source, "the default configuration"))
	}
	return cfg, nil
}

// defaultCodeStore is the code store kind, or, when kind is "", the session
// store's backend: memory under --store memory, else mongo.
func defaultCodeStore(kind, store string) string {
	if kind != "" {
		return kind
	}
	if store == "memory" {
		return codeStoreMemory
	}
	return codeStoreMongo
}

// checkCodeStore refuses a code store kind `server run` does not know.
func checkCodeStore(kind string) error {
	switch kind {
	case codeStoreMongo, codeStoreMemory, codeStoreOff:
		return nil
	}
	return fmt.Errorf("--code-store %q: one of mongo, memory or off is accepted", kind)
}

// codeStores opens and caches one code store per namespaced project (the key
// CluedOptions.Code receives). The zero value, for --code-store off, opens
// nothing.
type codeStores struct {
	open  func(ctx context.Context, key string) (code.Store, error)
	close func(ctx context.Context) error
	// db is the MongoDB of --code-store mongo (nil otherwise), where the
	// indexer keeps its cursors.
	db *mongo.Database
	// onCommit, when set (--graph), is told the key of a store a commit
	// changed, so the indexer picks it up at once.
	onCommit func(key string)

	mu     sync.Mutex
	stores map[string]code.Store
}

// connectCodeMongo connects the MongoDB of --code-store mongo; tests replace
// it to observe the connection.
var connectCodeMongo = func(ctx context.Context, url string) (*mongo.Client, error) {
	client, err := mongo.Connect(options.Client().ApplyURI(url))
	if err != nil {
		return nil, err
	}
	if err := client.Ping(ctx, nil); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, err
	}
	return client, nil
}

// openCodeStores prepares the code stores of kind: none for off, memcode per
// project for memory, and for mongo one mongocode store per project in the
// session config's MongoDB (mongoUrl, dbName), its collections prefixed as
// server/projects stamps the mongodb store plugin's.
func openCodeStores(ctx context.Context, kind string, cfg session.Config) (*codeStores, error) {
	c := &codeStores{stores: map[string]code.Store{}}
	switch kind {
	case codeStoreOff:
	case codeStoreMemory:
		c.open = func(context.Context, string) (code.Store, error) { return memcode.New(), nil }
	case codeStoreMongo:
		client, err := connectCodeMongo(ctx, cfg.MongoURL)
		if err != nil {
			return nil, fmt.Errorf("code store: %w", err)
		}
		db := client.Database(cfg.DBName)
		c.open = func(ctx context.Context, key string) (code.Store, error) {
			return mongocode.Open(ctx, db, mongocode.ProjectPrefix("", key))
		}
		c.close = client.Disconnect
		c.db = db
	default:
		return nil, checkCodeStore(kind)
	}
	return c, nil
}

// opener is CluedOptions.Code: nil when no code store is configured, so the
// code routes answer 404.
func (c *codeStores) opener() func(ctx context.Context, key string) (code.Store, error) {
	if c.open == nil {
		return nil
	}
	return c.Open
}

// Open returns the code store of the namespaced project key, opening it on
// first use. A failed open is not cached, so the next request retries.
func (c *codeStores) Open(ctx context.Context, key string) (code.Store, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.stores[key]; ok {
		return s, nil
	}
	s, err := c.open(ctx, key)
	if err != nil {
		return nil, err
	}
	if c.onCommit != nil {
		s = kickingCodeStore{Store: s, key: key, kick: c.onCommit}
	}
	c.stores[key] = s
	return s, nil
}

// codeChangesSuffix ends the name of a project's change-log collection
// (mongocode's prefix is the key and "_").
const codeChangesSuffix = "_code_changes"

// Projects lists the namespaced projects that hold code, the indexer's
// Options.Projects: those opened since the server started, and under
// --code-store mongo every project with a change log in the database.
func (c *codeStores) Projects(ctx context.Context) ([]string, error) {
	c.mu.Lock()
	keys := make(map[string]bool, len(c.stores))
	for k := range c.stores {
		keys[k] = true
	}
	c.mu.Unlock()
	if c.db != nil {
		names, err := c.db.ListCollectionNames(ctx, bson.D{})
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			if k, ok := strings.CutSuffix(n, codeChangesSuffix); ok && codegraph.ValidKey(k) == nil {
				keys[k] = true
			}
		}
	}
	out := make([]string, 0, len(keys))
	for k := range keys {
		out = append(out, k)
	}
	slices.Sort(out)
	return out, nil
}

// Close releases the MongoDB connection of --code-store mongo.
func (c *codeStores) Close(ctx context.Context) error {
	if c.close == nil {
		return nil
	}
	return c.close(ctx)
}
