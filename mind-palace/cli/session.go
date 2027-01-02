package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/register"
	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/mcprepo"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/backfill"
	"github.com/robbiebyrd/clued/mind-palace/session/catchup"
	"github.com/robbiebyrd/clued/mind-palace/session/daemon"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/hostinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/memory"
	"github.com/robbiebyrd/clued/mind-palace/session/mongosession"
	"github.com/robbiebyrd/clued/mind-palace/session/otel"
	"github.com/robbiebyrd/clued/mind-palace/session/otlptls"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/remotesession"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/session/restore"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionevents"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionmcp"
)

// openSessionStore connects the session store: the remote adapter when the
// config names a server (serverUrl / CLUED_SERVER_URL), the local MongoDB
// otherwise. A server URL the remote client refuses, such as plain http://
// off loopback without serverInsecure, is the error. Tests replace it with
// an in-memory store.
var openSessionStore = func(ctx context.Context, cfg session.Config) (session.Store, error) {
	client, err := remote.FromConfigE(cfg)
	if err != nil {
		return nil, err
	}
	if client != nil {
		return remotesession.New(client), nil
	}
	return openMongoSessionStore(ctx, cfg)
}

// openMongoSessionStore connects the local MongoDB store, one person's:
// their documents follow them from "unknown" to a login and between logins
// (mongosession.WithRestamp). The remote-mode test replaces it to prove it
// is never reached.
var openMongoSessionStore = func(ctx context.Context, cfg session.Config) (session.Store, error) {
	s := mongosession.New(cfg, mongosession.WithRestamp())
	return s, s.Connect(ctx)
}

// openServerSessionStore connects the MongoDB store `server run` serves to
// many accounts, where no write changes another account's documents. Tests
// replace it with an in-memory store.
var openServerSessionStore = func(ctx context.Context, cfg session.Config) (session.Store, error) {
	s := mongosession.New(cfg)
	return s, s.Connect(ctx)
}

// stdioTransport is the transport the MCP commands serve on; tests replace it
// with an in-memory one.
var stdioTransport = func() mcp.Transport { return &mcp.StdioTransport{} }

// sessionState is what the session commands share within one process: the
// --config path, the loaded config and the connected store.
type sessionState struct {
	configPath string
	// cfg is set in a hook, and by settle.
	cfg   *session.Config
	store session.Store
	// opened is store without what capturing wraps around it.
	opened session.Store
	// repo is what Clued Cloud sets for the repository that cfg is for, nil when
	// cfg is the machine's (loadMachineConfig).
	repo *repoState
	// foldersErr is reposettings.ErrFoldersUnknown when cfg lacks the folders that Clued
	// Cloud excludes in other repositories, because their file cannot be read.
	foldersErr error
	// untold says that the step before the listeners could not tell the repository of a
	// hook's event, on a linked machine (beforeListeners).
	untold bool
	// hookSession is the session of the hook that this process is, "" for none (repoProblem).
	hookSession string
	// unkept is the answers of the server that could not be written (repoStore).
	unkept reposettings.Unkept
	// repos is the stores for data of other repositories than the event's (storeFor).
	repos repoStores
	// command is the configuration of a process that is no hook, until settle sets cfg.
	command commandRepo
	// refresh is shared by the calls of an MCP server.
	refresh *repoRefresh
	// noRefresh keeps this process from starting the refresh of a stale copy: it is that
	// refresh (startRepoRefresh), or a command that is documented to contact nobody or to
	// read only what is on this machine.
	noRefresh bool
	// cleanOrigins is the opened store's, when it has one (originCleaner).
	cleanOrigins func(context.Context) error
	// pub, when set before the store is opened, receives the session
	// lifecycle events of what the store captures (the daemon's hub).
	pub events.Publisher
	// noForward keeps a command that publishes to a hub of its own
	// (`server run`) from forwarding to the daemon.
	noForward bool
	// fwdMu guards fwd, the forwarder to the daemon's /publish, started on
	// first use and flushed when the command exits (App.close).
	fwdMu sync.Mutex
	fwd   *events.HTTPPublisher
}

// sessionConfig is the capture configuration. In a hook run it is that of the event's
// repository (beforeListeners), in a command that stores that of the repository it stores
// for (settle), and in every other process that of the working directory's, as it is now
// (commandConfig).
func (a *App) sessionConfig() session.Config {
	if a.sess.cfg != nil {
		return *a.sess.cfg
	}
	return a.commandConfig()
}

// loadMachineConfig sets the configuration of a process that has no repository: the
// machine's own, on a linked machine with the folders that Clued Cloud excludes in any
// of its checkouts. Without these foldersErr is set, which the caller tells.
func (a *App) loadMachineConfig() {
	cfg, err := a.machineConfig()
	a.sess.cfg, a.sess.foldersErr = &cfg, err
}

// machineConfig is the configuration of loadMachineConfig. The error is foldersErr.
func (a *App) machineConfig() (session.Config, error) {
	cfg := a.ownSessionConfig()
	id, linked := reposettings.IdentityOf(cfg)
	if !linked {
		return cfg, nil
	}
	folders, err := a.repoStore().Folders(id)
	cfg.ExcludePaths = reposettings.JoinFolders(cfg.ExcludePaths, folders)
	return cfg, err
}

// ownSessionConfig is the machine's own configuration as it is now, without anything
// that Clued Cloud sets for a repository.
func (a *App) ownSessionConfig() session.Config {
	return session.LoadConfig(a.sess.configPath)
}

// sessionStore connects the session store once per process, wrapped so
// that what is captured is redacted and excluded as the config says.
func (a *App) sessionStore(ctx context.Context) (session.Store, error) {
	if a.sess.store == nil {
		store, err := openSessionStore(ctx, a.sessionConfig())
		if err != nil {
			return nil, err
		}
		a.sess.cleanOrigins = originCleaner(store)
		a.sess.opened, a.sess.store = store, a.capturing(store, a.sessionConfig())
	}
	return a.sess.store, nil
}

// capturing wraps a store that this machine writes to, as cfg says.
func (a *App) capturing(store session.Store, cfg session.Config) session.Store {
	return capturing(store, cfg, a.sessionPublisher(cfg), redact.OnePerson(), redact.LocalFolders())
}

// originCleaner is the job of a start that takes the logins out of the
// repository addresses an earlier version stored: the MongoDB store's, asked
// for before capturing wraps it. A server cleans its own records, so the remote
// store has none and the answer is nil.
func originCleaner(store session.Store) func(context.Context) error {
	if c, ok := store.(interface{ CleanOrigins(context.Context) error }); ok {
		return c.CleanOrigins
	}
	return nil
}

// sessionPublisher is the publisher capturing gives a store the command
// opens: the hub the command set (the daemon's); in local mode, for every
// other command but `server run`, a forwarder to the local daemon's
// /publish, since those commands write to MongoDB directly; nothing in
// remote mode, where the server publishes what it stores.
func (a *App) sessionPublisher(cfg session.Config) events.Publisher {
	if a.sess.pub != nil {
		return a.sess.pub
	}
	if a.sess.noForward || cfg.Remote() {
		return nil
	}
	a.sess.fwdMu.Lock()
	defer a.sess.fwdMu.Unlock()
	if a.sess.fwd == nil {
		// The daemon's publish-only token, read per post; never the stream
		// token (events.token), which reads the account's events and must
		// not go to whatever listens on the port when the daemon is down.
		// The daemon's Unix socket carries the batches (its TCP port on
		// Windows only): a socket that is missing means the daemon is down,
		// and the batch counts as failed.
		tokenPath := daemon.PublishTokenPath(eventsTokenPath(cfg))
		opts := events.HTTPPublisherOptions{
			Token: func() (string, bool) { return daemon.ReadEventsToken(tokenPath) },
		}
		client, base, err := cfg.DaemonEndpoint().Client(forwardTimeout)
		if err != nil {
			// No socket configured: nothing to forward to.
			return nil
		}
		opts.Client = client
		a.sess.fwd = events.NewHTTPPublisher(base+daemon.PathPublish, opts)
	}
	return a.sess.fwd
}

// forwardTimeout bounds one post of the forwarder.
const forwardTimeout = 2 * time.Second

// closeForwarder flushes the forwarder, if one was started (at most 500 ms).
func (a *App) closeForwarder() {
	a.sess.fwdMu.Lock()
	fwd := a.sess.fwd
	a.sess.fwd = nil
	a.sess.fwdMu.Unlock()
	if fwd != nil {
		_ = fwd.Close(context.Background())
	}
}

// capturing wraps store with the config's redaction and exclusion
// (redact.FromConfig); a pattern that does not compile is reported on the
// log and skipped. With a publisher the store first gets the session
// lifecycle decorator, inside the redaction, so the events carry the
// redacted values; a nil publisher (remote mode) skips it. The daemon and
// `server run` pass their event hub, the other commands
// App.sessionPublisher's. opts are the redacting store's: every caller but
// `server run`, which serves many accounts of other machines, passes
// redact.OnePerson and redact.LocalFolders.
//
// Between the two, linestore.Wrap stores the neutral record of each
// transcript line beside it. It MUST stay inside the redacting store: the
// record is made from the masked line. In remote mode the record is
// computed and not sent; the server computes its own.
//
// The outermost layer is agentstore.Wrap, which fills `agent_event` on every
// hook event. It MUST stay outside the redacting store: the projection reads
// tool_input, which metadata-only capture strips, and the redactor then drops
// (metadata-only) or masks (secrets) agent_event.tool.command along with the
// rest of the document. Moved inside, a metadata-only capture would lose the
// files of a Codex apply_patch, and the shell command would be stored unredacted.
func capturing(store session.Store, cfg session.Config, pub events.Publisher, opts ...redact.Option) session.Store {
	wrapped, err := redact.FromConfig(linestore.Wrap(sessionevents.Wrap(store, pub, sessionevents.Options{})), cfg, append(opts, redact.Links(links.MaskStored))...)
	if err != nil {
		log.Printf("clued: %v", err)
	}
	return agentstore.Wrap(wrapped, adapters.Default())
}

// readingStore connects a store that is only read, for the context sources. It
// has the config's masking as the store that capturing wraps does, because
// readers go by it (links.Of). A pattern that does not compile is reported
// where the store is written, not in every report.
func readingStore(ctx context.Context, cfg session.Config) (session.Store, error) {
	store, err := openSessionStore(ctx, cfg)
	if err != nil {
		return nil, err
	}
	masks, _ := redact.AtCapture(cfg)
	return redact.Wrap(store, masks, nil), nil
}

// sessionTools builds the session MCP tools; the store is connected on the
// first tool call, so serving them never needs the database to be reachable.
func (a *App) sessionTools() *sessionmcp.Tools {
	cfg := a.sessionConfig()
	var mu sync.Mutex
	var opened session.Store
	connect := func(ctx context.Context) (session.Store, error) {
		store, err := openSessionStore(ctx, cfg)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		defer mu.Unlock()
		opened = store
		return a.capturing(store, cfg), nil
	}
	tools := sessionmcp.New(cfg, connect, session.AccountIDFor(cfg))
	tools.Current = a.sessionConfig
	tools.MayStore = a.mayStore(cfg, nil) // a snapshot names its folder
	if id, linked := reposettings.IdentityOf(cfg); linked {
		tools.Storing = a.storingCalls(id, func() session.Store {
			mu.Lock()
			defer mu.Unlock()
			return opened
		})
		tools.MayStore = func(ctx context.Context, event session.Doc) error {
			if may := a.mayStore(a.sessionConfig(), nil); may != nil {
				return may(ctx, event)
			}
			return nil
		}
	}
	if a.sess.configPath != "" {
		tools.ConfigPath = absPath(a.sess.configPath)
	}
	// Started inside a Codex plugin cache, the working directory's project
	// is the plugin's copy: each call names its own (mcprepo).
	tools.CodeUnprobed = a.repoResolver().InPluginCache(workingDir())
	return tools
}

// repoResolver is the resolver of the stdio MCP servers' tool calls
// (mcprepo): the call's _meta, else this process's working directory.
func (a *App) repoResolver() *mcprepo.Resolver {
	return &mcprepo.Resolver{Getwd: processDir}
}

// repairPluginRoot points the Codex hook launcher at the plugin folder Codex
// started this MCP server from, when the one it names is gone (a Codex plugin
// update removes the old version's folder). Both stdio servers call it at
// start, since either may be disabled; it is idempotent. Best-effort: a
// problem is a note on stderr, where the agent logs its MCP servers.
func (a *App) repairPluginRoot(repo *mcprepo.Resolver) {
	root := repo.CodexPluginRoot()
	if root == "" {
		return
	}
	if _, err := register.RepairPluginRoot(register.CodexOptions{}, root); err != nil {
		fmt.Fprintf(a.Stderr, "clued: could not repair the Codex hooks' plugin-root: %v\n", err)
	}
}

// closeSessionStore disconnects the store if one was opened.
func (a *App) closeSessionStore() {
	if a.sess.store != nil {
		_ = a.sess.store.Close(context.Background())
		a.sess.store, a.sess.opened = nil, nil
		a.sess.repos.mu.Lock()
		defer a.sess.repos.mu.Unlock()
		for _, r := range a.sess.repos.folders {
			if r.repo != nil {
				r.repo.store = nil // it is over the one that is closed
			}
		}
	}
}

// sessionCmd builds the `session` group. Add further subcommands to the
// list below.
func (a *App) sessionCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "session",
		Short: "Query, restore and backfill captured Claude Code sessions",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return a.sessionBadRequest(fmt.Sprintf("unknown session command %q; see `%s --help`", args[0], cmd.CommandPath()))
			}
			return cmd.Help()
		},
	}
	c.PersistentFlags().StringVar(&a.sess.configPath, "config", session.DefaultConfigPath(), "clued config file")
	c.AddCommand(
		a.sessionFindCmd(), a.sessionSearchCommandsCmd(), a.sessionSearchCmd(), a.sessionUsageCmd(), a.sessionForgetCmd(), a.sessionExportCmd(), a.sessionImportCmd(), a.sessionOTelExportCmd(), a.sessionContextCmd(), a.sessionFullCmd(), a.sessionLinksCmd(),
		a.sessionTranscriptCmd(), a.sessionRestoreCmd(), a.sessionBackfillCmd(),
		a.sessionDaemonCmd(), a.sessionStatusCmd(), a.sessionMCPCmd(), a.sessionWhoamiCmd(), a.sessionOTLPEnvCmd(), a.sessionOTLPTrustCmd(),
		a.sessionSearchMemoryCmd(), a.sessionLimitsCmd(), a.sessionActivitiesCmd(), a.sessionReportCmd(), a.sessionDigestCmd(), a.sessionMemoryCmd(), a.sessionMemoryIngestCmd(),
		a.sessionMigrateCmd(), a.sessionLoginCmd(), a.sessionLogoutCmd(), a.sessionConfigPullCmd(), a.sessionRepoSettingsCmd(), a.sessionCodeSyncCmd(),
	)
	return c
}

func (a *App) sessionSearchMemoryCmd() *cobra.Command {
	var args query.SearchMemoryArgs
	c := &cobra.Command{
		Use:   "search-memory [pattern] [--kind k] [--project key] [--include-private] [--session id] [--git-origin re] [--project-path re] [--limit n]",
		Short: "Search clued's memory (session notes, roll-ups, notes, handoffs, pinned notes, digests, legacy claude-remember records), newest first",
		Args:  cobra.MaximumNArgs(1),
	}
	run := a.sessionAction(func(ctx context.Context, _ session.Store, svc *query.Service) (any, error) {
		return svc.SearchMemory(ctx, args)
	})
	c.RunE = func(cmd *cobra.Command, positional []string) error {
		if len(positional) == 1 {
			args.Pattern = positional[0]
		}
		if err := a.validated(
			checkRegex("pattern", args.Pattern), checkRegex("--git-origin", args.GitOrigin),
			checkRegex("--project-path", args.ProjectPath), checkNotNegative("--limit", args.Limit),
		); err != nil {
			return err
		}
		return run(cmd, positional)
	}
	f := c.Flags()
	f.StringVar(&args.Kind, "kind", "", "only this kind of record: "+strings.Join(append(append([]string{}, memory.NativeKinds...), memory.LegacyKinds...), ", ")+", digest")
	f.StringVar(&args.Project, "project", "", "only the native records of this project key")
	f.BoolVar(&args.IncludePrivate, "include-private", false, "include private notes")
	f.StringVar(&args.SessionID, "session", "", "only this session")
	f.StringVar(&args.GitOrigin, "git-origin", "", "only sessions whose git origin matches this regular expression")
	f.StringVar(&args.ProjectPath, "project-path", "", "only sessions whose project path matches this regular expression")
	f.IntVar(&args.Limit, "limit", 0, "maximum records (default 20, at most 500)")
	return c
}

// sessionMemoryIngestCmd is the retired `session memory-ingest`: clued
// has its own memory and no longer reads claude-remember. It stays one
// release as a hidden no-op that accepts any flags and exits 0, so a
// claude-remember listener an older clued installed (and that the
// session-start hook has not removed yet) never fails inside
// claude-remember.
func (a *App) sessionMemoryIngestCmd() *cobra.Command {
	return &cobra.Command{
		Use:                "memory-ingest",
		Short:              "Retired: does nothing (clued has its own memory; see `session memory`)",
		Hidden:             true,
		DisableFlagParsing: true,
		RunE:               func(*cobra.Command, []string) error { return nil },
	}
}

// sessionLimitsCmd is `session limits`: the LimitsSampled events of Claude
// Code's status line and Codex's session files, newest first.
func (a *App) sessionLimitsCmd() *cobra.Command {
	var args query.LimitsArgs
	c := &cobra.Command{
		Use:   "limits [--session id] [--git-origin re] [--project-path re] [--since t] [--limit n]",
		Short: "Show the context-window and usage-limit samples from Claude Code's status line and Codex's session files (LimitsSampled events), newest first",
		Args:  cobra.NoArgs,
	}
	run := a.sessionAction(func(ctx context.Context, _ session.Store, svc *query.Service) (any, error) {
		return svc.Limits(ctx, args)
	})
	c.RunE = func(cmd *cobra.Command, positional []string) error {
		if err := a.validated(
			checkRegex("--git-origin", args.GitOrigin), checkRegex("--project-path", args.ProjectPath),
			checkNotNegative("--limit", args.Limit),
		); err != nil {
			return err
		}
		return run(cmd, positional)
	}
	f := c.Flags()
	f.StringVar(&args.SessionID, "session", "", "only this session")
	f.StringVar(&args.GitOrigin, "git-origin", "", "only sessions whose git origin matches this regular expression")
	f.StringVar(&args.ProjectPath, "project-path", "", "only sessions whose project path matches this regular expression")
	f.StringVar(&args.Since, "since", "", "only samples after this RFC 3339 time, or within this duration back from now (e.g. 24h)")
	f.IntVar(&args.Limit, "limit", 0, "maximum samples (default 20, at most 500)")
	return c
}

// sessionActivitiesCmd is `session activities`: the timeline the
// activity-kind enricher labelled, what the get_activities tool returns.
func (a *App) sessionActivitiesCmd() *cobra.Command {
	var args query.ActivitiesArgs
	c := &cobra.Command{
		Use:   "activities [--session id] [--git-origin re] [--project-path re] [--kind k]… [--since t] [--include-rejected] [--limit n]",
		Short: "Show what the agent did (prompts, replies, thoughts, commands, edits, reads, tasks, commits), newest first, repeats collapsed",
		Args:  cobra.NoArgs,
	}
	run := a.sessionAction(func(ctx context.Context, _ session.Store, svc *query.Service) (any, error) {
		return svc.Activities(ctx, args)
	})
	c.RunE = func(cmd *cobra.Command, positional []string) error {
		if err := a.validated(
			checkRegex("--git-origin", args.GitOrigin), checkRegex("--project-path", args.ProjectPath),
			checkNotNegative("--limit", args.Limit),
		); err != nil {
			return err
		}
		return run(cmd, positional)
	}
	f := c.Flags()
	f.StringVar(&args.SessionID, "session", "", "only this session")
	f.StringVar(&args.GitOrigin, "git-origin", "", "only sessions whose git origin matches this regular expression")
	f.StringVar(&args.ProjectPath, "project-path", "", "only sessions whose project path matches this regular expression")
	f.StringArrayVar(&args.Kinds, "kind", nil, "only this activity kind (user, response, thinking, bash, commit, edit, read, task, tool, result, compaction, api_error, turn, other, state); repeatable")
	f.StringVar(&args.Since, "since", "", "only lines after this RFC 3339 time, or within this duration back from now (e.g. 24h)")
	f.BoolVar(&args.IncludeRejected, "include-rejected", false, "keep the tool calls the harness refused to run, and their results")
	f.IntVar(&args.Limit, "limit", 0, "maximum lines read before repeats are collapsed (default 50, at most 500)")
	return c
}

func (a *App) sessionBadRequest(msg string) error {
	return a.fail(&service.Error{Kind: service.KindBadRequest, Message: msg})
}

// sessionFail reports a session error: a missing session is NotFound, anything
// else a storage error.
func (a *App) sessionFail(err error) error {
	kindName := service.KindStorage
	if errors.Is(err, session.ErrNotFound) {
		kindName = service.KindNotFound
	}
	return a.fail(&service.Error{Kind: kindName, Message: err.Error()})
}

// sessionAction runs fn against the connected store and the account's query
// service, prints its result in the ok envelope, and closes the store.
func (a *App) sessionAction(fn func(ctx context.Context, store session.Store, svc *query.Service) (any, error)) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		defer a.closeSessionStore()
		store, err := a.sessionStore(cmd.Context())
		if err != nil {
			return a.sessionFail(err)
		}
		cfg := a.sessionConfig()
		svc := &query.Service{Store: store, AccountID: session.AccountIDFor(cfg), Prices: cfg.ModelPrices}
		result, err := fn(cmd.Context(), store, svc)
		if err != nil {
			return a.sessionFail(err)
		}
		a.print(a.Stdout, map[string]any{"ok": true, "result": session.JSONTimes(result)})
		return nil
	}
}

// checkRegex rejects a pattern the stores could not compile.
func checkRegex(flag, pattern string) error {
	if _, err := regexp.Compile(pattern); err != nil {
		return fmt.Errorf("%s is not a valid regular expression: %w", flag, err)
	}
	return nil
}

// checkNotNegative rejects a negative count flag.
func checkNotNegative(flag string, n int) error {
	if n < 0 {
		return fmt.Errorf("%s must not be negative, got %d", flag, n)
	}
	return nil
}

// validated prints a BadRequest for the first non-nil check error.
func (a *App) validated(checks ...error) error {
	for _, err := range checks {
		if err != nil {
			return a.sessionBadRequest(err.Error())
		}
	}
	return nil
}

func (a *App) sessionFindCmd() *cobra.Command {
	var args query.FindSessionsArgs
	c := &cobra.Command{
		Use:   "find [--project-path re] [--git-origin re] [--query re] [--title re] [--live-state s] [--hotness h] [--agent a] [--limit n]",
		Short: "Find sessions by project path, git origin, text, live state or hotness, newest first",
		Args:  cobra.NoArgs,
	}
	run := a.sessionAction(func(ctx context.Context, _ session.Store, svc *query.Service) (any, error) {
		return svc.FindSessions(ctx, args)
	})
	c.RunE = func(cmd *cobra.Command, _ []string) error {
		if err := a.validated(
			checkRegex("--project-path", args.ProjectPath), checkRegex("--git-origin", args.GitOrigin),
			checkRegex("--query", args.Query), checkRegex("--title", args.Title), checkNotNegative("--limit", args.Limit),
			query.CheckAgent(args.Agent),
		); err != nil {
			return err
		}
		return run(cmd, nil)
	}
	f := c.Flags()
	f.StringVar(&args.ProjectPath, "project-path", "", "regular expression matching the project path")
	f.StringVar(&args.GitOrigin, "git-origin", "", "regular expression matching the git origin")
	f.StringVar(&args.Query, "query", "", "regular expression matching the project path or working directory")
	f.StringVar(&args.Title, "title", "", "regular expression matching the session's title")
	f.StringVar(&args.LiveState, "live-state", "", "only sessions in this live state: working, waiting or ended")
	f.StringVar(&args.Hotness, "hotness", "", "only sessions last active within this grade: hot (30 minutes), warm (an hour), cool (earlier today, UTC) or cold")
	f.StringVar(&args.Agent, "agent", "", "only sessions of this agent: claude-code or codex")
	f.IntVar(&args.Limit, "limit", 0, "maximum sessions (default 10, at most 500)")
	return c
}

func (a *App) sessionSearchCommandsCmd() *cobra.Command {
	var args query.SearchCommandsArgs
	c := &cobra.Command{
		Use:   "search-commands <pattern> [--session id] [--git-origin re] [--include-rejected] [--limit n]",
		Short: "Search the Bash commands run in sessions, newest first",
		Args:  cobra.ExactArgs(1),
	}
	run := a.sessionAction(func(ctx context.Context, _ session.Store, svc *query.Service) (any, error) {
		return svc.SearchCommands(ctx, args)
	})
	c.RunE = func(cmd *cobra.Command, positional []string) error {
		args.Pattern = positional[0]
		if err := a.validated(
			checkRegex("pattern", args.Pattern), checkRegex("--git-origin", args.GitOrigin),
			checkNotNegative("--limit", args.Limit),
		); err != nil {
			return err
		}
		return run(cmd, positional)
	}
	f := c.Flags()
	f.StringVar(&args.SessionID, "session", "", "only this session")
	f.StringVar(&args.GitOrigin, "git-origin", "", "only sessions whose git origin matches this regular expression")
	f.BoolVar(&args.IncludeRejected, "include-rejected", false, "keep the commands the harness refused to run")
	f.IntVar(&args.Limit, "limit", 0, "maximum commands (default 20, at most 500)")
	return c
}

func (a *App) sessionExportCmd() *cobra.Command {
	var o export.Options
	var since string
	c := &cobra.Command{
		Use:   "export [--session id]... [--project re] [--since day] [--format md|html|jsonl|zip] [--out path] [--force] [--raw]",
		Short: "Write sessions to Markdown, HTML, the agent's JSONL or a zip",
		Long: `Writes the account's sessions to a file: one session as Markdown (md), a
self-contained HTML page (html) or the agent's JSONL (jsonl), or any
number as a zip holding, per session, session.json (what session import
reads back), the JSONL and the Markdown. Sessions are named by --session,
else matched by --project and --since. The export is redacted with the
capture rules and redactPatterns unless --raw. The file is written with
mode 0600 and never replaces another unless --force. Codex lines are written
with their exact text; those without one are written as decoded and counted
in lines_without_original, which is there only then.`,
		Args: cobra.NoArgs,
	}
	run := a.sessionAction(func(ctx context.Context, store session.Store, svc *query.Service) (any, error) {
		cfg := a.sessionConfig()
		o.RedactPatterns, o.Prices = cfg.RedactPatterns, cfg.ModelPrices
		return export.Run(ctx, store, svc.AccountID, o)
	})
	c.RunE = func(cmd *cobra.Command, positional []string) error {
		if err := a.validated(checkRegex("--project", o.ProjectPathRe)); err != nil {
			return err
		}
		if !export.ValidFormat(o.Format) {
			return a.sessionBadRequest(fmt.Sprintf("--format %q is not md, html, jsonl or zip", o.Format))
		}
		if since != "" {
			at, err := (query.ForgetArgs{Before: since}).BeforeTime()
			if err != nil {
				return a.sessionBadRequest("--since: " + err.Error())
			}
			o.Since = at
		}
		return run(cmd, positional)
	}
	f := c.Flags()
	f.StringSliceVar(&o.SessionIDs, "session", nil, "export this session (repeatable)")
	f.StringVar(&o.ProjectPathRe, "project", "", "export sessions whose project path matches this regular expression")
	f.StringVar(&since, "since", "", "export sessions last seen on or after this day (YYYY-MM-DD, UTC) or RFC 3339 time")
	f.StringVar(&o.Format, "format", export.Markdown, "md, html, jsonl or zip")
	f.StringVar(&o.Out, "out", "", "file to write (default <session id>.<format>, or clued-sessions-<day>.zip)")
	f.BoolVar(&o.Force, "force", false, "replace the file when it exists")
	f.BoolVar(&o.Raw, "raw", false, "do not redact the export")
	return c
}

func (a *App) sessionOTelExportCmd() *cobra.Command {
	var ids []string
	var project, since string
	c := &cobra.Command{
		Use:   "otel-export [--session id]... [--project re] [--since day]",
		Short: "Send sessions to the OpenTelemetry collector as traces",
		Long: `Sends each session's trace (a span for the session, each prompt turn, tool
use and subagent, with token usage) to otelEndpoint as OTLP/HTTP JSON. The
daemon and the relay do this when a session ends; this command sends
older sessions or resends after an outage. Spans sent before are skipped
(the state is under <config dir>/otel).`,
		Args: cobra.NoArgs,
	}
	strictest := func(context.Context) error { // the sessions can be of every project
		id, linked := reposettings.IdentityOf(a.ownSessionConfig())
		if !linked {
			return nil
		}
		return a.settleStrictest(id)
	}
	run := a.storingAction(strictest, func(ctx context.Context, store session.Store, svc *query.Service) (any, error) {
		cfg := a.sessionConfig()
		exp := otel.New(cfg)
		if exp == nil {
			return nil, errors.New("no otelEndpoint is configured")
		}
		if len(ids) == 0 {
			found, err := svc.FindSessions(ctx, query.FindSessionsArgs{ProjectPath: project, Limit: 500})
			if err != nil {
				return nil, err
			}
			cutoff, _ := (query.ForgetArgs{Before: since}).BeforeTime()
			for _, d := range found {
				if seen, _ := d["last_seen"].(time.Time); !cutoff.IsZero() && seen.Before(cutoff) {
					continue
				}
				if id, _ := d.String("session_id"); id != "" {
					ids = append(ids, id)
				}
			}
		}
		out := []otel.Sent{}
		for _, id := range ids {
			sent, err := exp.ExportSession(ctx, store, svc.AccountID, id)
			if err != nil {
				return nil, err
			}
			out = append(out, sent)
		}
		return out, nil
	})
	c.RunE = func(cmd *cobra.Command, positional []string) error {
		if err := a.validated(checkRegex("--project", project)); err != nil {
			return err
		}
		if _, err := (query.ForgetArgs{Before: since}).BeforeTime(); err != nil {
			return a.sessionBadRequest("--since: " + err.Error())
		}
		if a.sessionConfig().OTelEndpoint == "" {
			return a.sessionBadRequest("no otelEndpoint is configured (set it in the config file or CLUED_OTEL_ENDPOINT)")
		}
		return run(cmd, positional)
	}
	f := c.Flags()
	f.StringSliceVar(&ids, "session", nil, "send this session (repeatable)")
	f.StringVar(&project, "project", "", "send sessions whose project path matches this regular expression")
	f.StringVar(&since, "since", "", "send sessions last seen on or after this day (YYYY-MM-DD, UTC) or RFC 3339 time")
	return c
}

func (a *App) sessionImportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "import <file.jsonl|export.zip>",
		Short: "Read a JSONL transcript or a zip export back into the store",
		Long: `Reads a Claude Code JSONL transcript (the session id from the file name or
its lines, the project from their cwd) or a zip written by session export
into the store, under this machine's account. A Codex session is read only
from a zip: its JSONL is refused, and nothing is written. Lines and blobs are
upserted, so importing twice changes nothing; hook events are imported only
for a session the store did not hold.
What is imported is redacted and excluded as capture is (redactAtCapture,
excludePaths). A session the store does not take, because it is excluded or,
on a server, stored under another account, is left out whole and counted in
left_out, which is there only then. It is excluded when its record, a line of
its transcript or of a subagent, or a hook event names an excluded folder, or
when a hook event did while it was captured here; that is told before anything
of it is stored, and what is stored of it stays. A session of which it cannot
be told is not imported: it is in failed, or for a JSONL the error. The folders
of a session from another machine count by their names only, symlinks not
followed, and so does every folder on the network. A line too large to store
is skipped and counted in too_large, which is there only then.
A session of a zip that cannot be imported is named in failed, with its file
in the zip and the reason, and the others are still imported. When every
session would fail (the store does not answer, or refuses the login), the
import stops, and not_tried counts the sessions that are left. In both cases
the result has "ok": false, and the exit code is 10.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.storingAction(a.settleHere, func(ctx context.Context, store session.Store, svc *query.Service) (any, error) {
				// Imported hook events can hold memory records: the memory is
				// marked stale once for the import, also when it fails part way.
				var mu sync.Mutex
				var wrote, deleted bool
				watch := func(store session.Store) session.Store {
					return memory.Watch(store, func(d bool) {
						mu.Lock()
						wrote, deleted = true, deleted || d
						mu.Unlock()
					})
				}
				defer func() {
					if wrote {
						a.memoryChanged(deleted)
					}
				}()
				var known []export.Known
				if k := a.knownExcluded(); k != nil {
					known = append(known, k)
				}
				stores, _ := a.storesByFolder()
				got, err := export.ImportByFolder(ctx, watch(store), watchedStores(stores, watch), svc.AccountID, args[0], known...)
				if got.LeftOut > 0 {
					warnings(a.Stderr).Warn("import left out sessions that are excluded or stored under another account", "sessions", got.LeftOut, "first_session_id", got.FirstLeftOut)
				}
				if len(got.Failed) > 0 || got.NotTried > 0 {
					a.print(a.Stdout, map[string]any{"ok": false, "result": got})
				}
				return got, err
			})(cmd, args)
		},
	}
}

// warnings is a log of what is wrong with single files or sessions; the counts are the
// result of the command.
func warnings(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelWarn}))
}

// knownExcluded is what the hooks or the daemon found of a session of either agent, a
// folder that only an event named among it; nil without excludePaths.
func (a *App) knownExcluded() export.Known {
	cfg := a.sessionConfig()
	claude := a.claudeExclusion()
	if claude == nil {
		return nil
	}
	codexEvents := exclusion.NewCodexEvents(cfg)
	return func(agent, sessionID string) error {
		if agent != session.AgentCodex {
			if err := claude.Known(sessionID); err != nil {
				return err
			}
		}
		if agent == session.AgentCodex || agent == "" {
			if excluded, err := codexEvents.Known(sessionID); err != nil {
				return err
			} else if excluded {
				return codex.ErrExcluded
			}
		}
		return nil
	}
}

// claudeExclusion is knownExcluded's for the sessions of Claude Code.
func (a *App) claudeExclusion() *catchup.Exclusion {
	return relayExclusion(a.sessionConfig(), filepath.Dir(absPath(a.sess.configPath)), nil, &problems{})
}

func (a *App) sessionForgetCmd() *cobra.Command {
	var args query.ForgetArgs
	c := &cobra.Command{
		Use:   "forget [--session id]... [--project re] [--before day] [--limit n]",
		Short: "Delete captured sessions and everything stored for them",
		Long: `Deletes the account's sessions that match every criterion given (at least
one is required) from the store, local MongoDB or the clued server, with
their hook events, transcript and subagent lines and blobs. Claude Code's
own transcript files are not touched. It cannot be undone.`,
		Args: cobra.NoArgs,
	}
	run := a.sessionAction(func(ctx context.Context, store session.Store, svc *query.Service) (any, error) {
		// A session's memory records go with it.
		svc.Store = memory.Watch(store, a.memoryChanged)
		return svc.Forget(ctx, args)
	})
	c.RunE = func(cmd *cobra.Command, positional []string) error {
		if err := a.validated(checkRegex("--project", args.ProjectPath)); err != nil {
			return err
		}
		if len(args.SessionIDs) == 0 && args.ProjectPath == "" && args.Before == "" {
			return a.sessionBadRequest(query.ErrNothingToForget.Error())
		}
		if _, err := (query.ForgetArgs{Before: args.Before}).BeforeTime(); err != nil {
			return a.sessionBadRequest(err.Error())
		}
		return run(cmd, positional)
	}
	f := c.Flags()
	f.StringSliceVar(&args.SessionIDs, "session", nil, "forget this session (repeatable)")
	f.StringVar(&args.ProjectPath, "project", "", "forget sessions whose project path matches this regular expression")
	f.StringVar(&args.Before, "before", "", "forget sessions last seen before this day (YYYY-MM-DD, UTC) or RFC 3339 time")
	f.IntVar(&args.Limit, "limit", 0, "with --project or --before, forget at most this many sessions, the oldest first (more: true when others match)")
	return c
}

func (a *App) sessionUsageCmd() *cobra.Command {
	var args query.UsageArgs
	c := &cobra.Command{
		Use:   "usage [--by session|model|day] [--session id] [--git-origin re] [--project re] [--since day] [--until day] [--limit n]",
		Short: "Token usage and estimated cost by session, model or day",
		Args:  cobra.NoArgs,
	}
	run := a.sessionAction(func(ctx context.Context, _ session.Store, svc *query.Service) (any, error) {
		return svc.Usage(ctx, args)
	})
	c.RunE = func(cmd *cobra.Command, positional []string) error {
		if err := a.validated(
			checkRegex("--git-origin", args.GitOrigin), checkRegex("--project", args.ProjectPath),
			checkNotNegative("--limit", args.Limit),
		); err != nil {
			return err
		}
		return run(cmd, positional)
	}
	f := c.Flags()
	f.StringVar(&args.GroupBy, "by", "", "group by session (default), model or day")
	f.StringVar(&args.SessionID, "session", "", "only this session")
	f.StringVar(&args.GitOrigin, "git-origin", "", "only sessions whose git origin matches this regular expression")
	f.StringVar(&args.ProjectPath, "project", "", "only sessions whose project path matches this regular expression")
	f.StringVar(&args.Since, "since", "", "first day to count (YYYY-MM-DD, UTC)")
	f.StringVar(&args.Until, "until", "", "last day to count (YYYY-MM-DD, UTC)")
	f.IntVar(&args.Limit, "limit", 0, "maximum groups (default 50, at most 500)")
	return c
}

func (a *App) sessionSearchCmd() *cobra.Command {
	var args query.SearchTranscriptsArgs
	c := &cobra.Command{
		Use:   "search <words…> [--session id] [--git-origin re] [--project re] [--limit n]",
		Short: "Search what was said in sessions by words, best match first",
		Args:  cobra.MinimumNArgs(1),
	}
	run := a.sessionAction(func(ctx context.Context, _ session.Store, svc *query.Service) (any, error) {
		return svc.SearchTranscripts(ctx, args)
	})
	c.RunE = func(cmd *cobra.Command, positional []string) error {
		args.Query = strings.Join(positional, " ")
		if err := a.validated(
			checkRegex("--git-origin", args.GitOrigin), checkRegex("--project", args.ProjectPath),
			checkNotNegative("--limit", args.Limit),
		); err != nil {
			return err
		}
		return run(cmd, positional)
	}
	f := c.Flags()
	f.StringVar(&args.SessionID, "session", "", "only this session")
	f.StringVar(&args.GitOrigin, "git-origin", "", "only sessions whose git origin matches this regular expression")
	f.StringVar(&args.ProjectPath, "project", "", "only sessions whose project path matches this regular expression")
	f.IntVar(&args.Limit, "limit", 0, "maximum lines (default 20, at most 500)")
	return c
}

func (a *App) sessionContextCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "context <session>",
		Short: "Show a session's metadata, recent commands and first and last transcript lines",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.sessionAction(func(ctx context.Context, _ session.Store, svc *query.Service) (any, error) {
				return svc.SessionContext(ctx, args[0])
			})(cmd, args)
		},
	}
}

func (a *App) sessionFullCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "full <session>",
		Short: "Show a session joined with its transcript, subagents, blobs and hook events",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.sessionAction(func(ctx context.Context, _ session.Store, svc *query.Service) (any, error) {
				return svc.FullSession(ctx, args[0])
			})(cmd, args)
		},
	}
}

func (a *App) sessionTranscriptCmd() *cobra.Command {
	var args query.ReadTranscriptArgs
	c := &cobra.Command{
		Use:   "transcript <session> [--offset n] [--limit n]",
		Short: "Read a session's transcript lines",
		Args:  cobra.ExactArgs(1),
	}
	run := a.sessionAction(func(ctx context.Context, _ session.Store, svc *query.Service) (any, error) {
		return svc.ReadTranscript(ctx, args, nil)
	})
	c.RunE = func(cmd *cobra.Command, positional []string) error {
		args.SessionID = positional[0]
		if err := a.validated(checkNotNegative("--offset", args.Offset), checkNotNegative("--limit", args.Limit)); err != nil {
			return err
		}
		return run(cmd, positional)
	}
	f := c.Flags()
	f.IntVar(&args.Offset, "offset", 0, "first line to read")
	f.IntVar(&args.Limit, "limit", 0, "maximum lines (default 200, at most 500)")
	return c
}

func (a *App) sessionRestoreCmd() *cobra.Command {
	var args restore.Args
	var codexDir string
	c := &cobra.Command{
		Use:   "restore <session> [--project-path p] [--projects-dir d] [--codex-sessions-dir d]",
		Short: "Rebuild a session's files for Claude Code, or a Codex session's rollout files",
		Long: `Write a captured session back to this machine. The session's agent decides
which files these are.

For a Claude Code session: the transcript, the subagents' transcripts, the
tool-result blobs and the file-history backups.

For a Codex session: every rollout file of it and of its subagents, line by
line as Codex wrote it, and each file it was forked from that is not on this
machine. They go to codexSessionsDir, or the folder of --codex-sessions-dir;
codexCapture need not be on. The result names the files and the command that
opens the session, "codex resume <id>". An existing file is never replaced,
and when one file cannot be restored as it was, none is written. Text that was
masked at capture stays masked, and the result has a notice.`,
		Args: cobra.ExactArgs(1),
	}
	run := a.sessionAction(func(ctx context.Context, store session.Store, svc *query.Service) (any, error) {
		cfg := a.sessionConfig()
		args.DefaultProjectsDir, args.CodexSessionsDir = cfg.ProjectsDir, cfg.CodexSessionsDir
		if codexDir != "" {
			dir, err := filepath.Abs(codexDir)
			if err != nil {
				return nil, err
			}
			args.CodexSessionsDir = dir
		}
		return restore.Session(ctx, store, svc.AccountID, args, cfg.FileHistoryDir)
	})
	c.RunE = func(cmd *cobra.Command, positional []string) error {
		// An interrupted restore of a Codex session takes back what it wrote.
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		cmd.SetContext(ctx)
		args.SessionID = positional[0]
		return run(cmd, positional)
	}
	f := c.Flags()
	f.StringVar(&args.ProjectPath, "project-path", "", "for a Claude Code session: the project directory to restore into (default: the session's own)")
	f.StringVar(&args.ProjectsDir, "projects-dir", "", "for a Claude Code session: the projects directory (default from the config)")
	f.StringVar(&codexDir, "codex-sessions-dir", "", "for a Codex session: the sessions folder (default codexSessionsDir from the config)")
	return c
}

func (a *App) sessionBackfillCmd() *cobra.Command {
	var fromCodex bool
	c := &cobra.Command{
		Use:   "backfill [--codex]",
		Short: "Load the transcripts under the Claude projects directory, or with --codex Codex's, into the store",
		Long: `Upserts every session under projectsDir with its transcript lines, under
this machine's account, and prints the counts: sessions, lines and left_out.
A session the store does not take, because it is excluded (excludePaths) or,
on a server, stored under another account, is left out whole and counted in
left_out. It is excluded when its transcript or that of a subagent names an
excluded folder, or when a hook event named one; what is stored of it
stays. When a file cannot be read that says so, the session is not stored in
this run, and counted in untold. A line too large to store is skipped and
counted in too_large. Both are there only when they are not zero.

With --codex it loads Codex's rollout files under codexSessionsDir instead,
and nothing of Claude Code: run both commands for both. It works with
codexCapture off, and beside a daemon that captures the same folder. Lines
that are stored already are not written again. It prints the folder
(sessions_dir), the files found, the sessions, lines and subagent_lines it
wrote, left_out, compressed (.jsonl.zst files, which are not read), and
stopped, which names each file that is not stored, or not to its end, and
each folder that cannot be read, with the reason. too_large, unfinished
(files without a whole first line) and not_tried (files that were left when
the store did not answer) are there only when they are not zero. A server that does not keep Codex's lines
is refused before anything is sent.`,
		Args: cobra.NoArgs,
		RunE: a.storingAction(a.settleHere, func(ctx context.Context, store session.Store, svc *query.Service) (any, error) {
			cfg := a.sessionConfig()
			stores, refused := a.storesByFolder()
			git := func(ctx context.Context, dir string) (string, string) {
				return gitinfo.Origin(ctx, dir), gitinfo.Branch(ctx, dir)
			}
			logger := warnings(a.Stderr)
			if fromCodex {
				if cfg.Remote() {
					client, err := remote.FromConfigE(cfg)
					if err == nil {
						err = remotesession.RequireTranscriptLines(ctx, client, "importing Codex sessions")
					}
					if err != nil {
						return nil, err
					}
				}
				host := hostinfo.Read()
				stats, err := backfill.RunCodex(ctx, &codex.Capture{
					Store: store, StoreFor: stores, AccountID: svc.AccountID, Host: &host, Root: codex.Root(cfg.CodexSessionsDir),
					Git: git, Excluded: redact.FolderRule(cfg.ExcludePaths),
					Known: exclusion.NewCodexEvents(cfg).Known,
				}, logger)
				return a.loaded(struct {
					SessionsDir string `json:"sessions_dir"`
					backfill.CodexStats
				}{cfg.CodexSessionsDir, stats}, err, refused)
			}
			var known []backfill.Known
			if e := a.claudeExclusion(); e != nil {
				known = append(known, e.Known)
			}
			stats, err := backfill.RunByFolder(ctx, store, stores, cfg.ProjectsDir, svc.AccountID, git, logger, known...)
			counts := map[string]int{"sessions": stats.Sessions, "lines": stats.Lines, "left_out": stats.LeftOut}
			if stats.TooLarge > 0 {
				counts["too_large"] = stats.TooLarge
			}
			if stats.Untold > 0 {
				counts["untold"] = stats.Untold
			}
			return a.loaded(counts, err, refused)
		}),
	}
	c.Flags().BoolVar(&fromCodex, "codex", false, "load Codex's sessions (codexSessionsDir) instead of Claude Code's")
	return c
}

func (a *App) sessionWhoamiCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Ask the configured clued server who the token is: name, account, projects, server version",
		Long: `Calls GET /api/v1/whoami on the server named by serverUrl (CLUED_SERVER_URL)
with the configured token and prints the principal it resolves to, with
the assignee (provider:handle) the server suggests for claims when it has
one (a clued cloud). project is the one the plan and story tools use in
the working directory: remote.project of mind-palace.config.yaml, else the
git origin, else the name of the folder. It is left out, with a note on
stderr, when that configuration does not load, or when git does not
answer in time or fails (it refuses the owner of the folder, say). The
command fails when no server is configured (BadRequest), when the
token is rejected or the server cannot be reached (StorageError), which is
what check-setup and /clued-setup use as the connectivity probe.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg := a.sessionConfig()
			client, err := remote.FromConfigE(cfg)
			if err != nil {
				return a.sessionFail(err)
			}
			if client == nil {
				return a.sessionBadRequest(fmt.Sprintf("no server configured: set serverUrl in %s (or CLUED_SERVER_URL)", a.sess.configPath))
			}
			p, err := prime.Whoami(cmd.Context(), client)
			if err != nil {
				return a.sessionFail(err)
			}
			res := map[string]any{
				"name": p.Name, "account_id": p.AccountID, "projects": p.Projects, "version": p.Version, "server": client.BaseURL(),
			}
			if p.Assignee != "" {
				res["assignee"] = p.Assignee
			}
			dir := workingDir()
			var project clientcfg.Project
			repo, err := a.loadConfigIn(dir)
			if err == nil {
				project = clientcfg.ResolveProject(cmd.Context(), dir, repo.Remote.Project)
				err = project.OriginErr
			}
			if err != nil {
				fmt.Fprintf(a.Stderr, "mind-palace: whoami names no project: %v\n", err)
			} else {
				res["project"] = project.Slug
			}
			a.print(a.Stdout, map[string]any{"ok": true, "result": res})
			return nil
		},
	}
}

// KindConnect is the error kind of a failed store connection; it has no
// dedicated exit code, so the process exits 1.
const kindConnect = "ConnectError"

func (a *App) sessionDaemonCmd() *cobra.Command {
	var addr string
	c := &cobra.Command{
		Use:   "daemon [--addr host:port]",
		Short: "Run the capture daemon that receives hook events and tails session files",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			defer a.closeSessionStore()
			cfg := a.sessionConfig()
			if _, linked := reposettings.IdentityOf(cfg); linked {
				// It would send what it finds of every folder under the settings of one.
				return a.sessionBadRequest("the daemon does not run on a machine that is linked to a clued server: there the hooks send the sessions")
			}
			if addr == "" {
				addr = fmt.Sprintf("127.0.0.1:%d", cfg.Port)
			}
			// What the daemon captures is published to its hub and served on
			// its loopback event routes (/ws, /api/v1/events).
			hub := events.NewHub(events.HubOptions{})
			a.sess.pub = hub
			store, err := a.sessionStore(cmd.Context())
			if err != nil {
				return a.fail(&service.Error{Kind: kindConnect, Message: err.Error()})
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			logger := slog.New(slog.NewTextHandler(a.Stderr, nil))
			d := daemon.New(daemon.Options{
				Config:    cfg,
				Store:     store,
				Enrichers: session.Active(cfg.DisabledEnrichers, cfg.EnabledEnrichers),
				Adapters:  adapters.Default(),
				AccountID: session.AccountIDFor(cfg),
				Host:      hostinfo.Read(),
				Git: func(ctx context.Context, dir string) (string, string) {
					return gitinfo.Origin(ctx, dir), gitinfo.Branch(ctx, dir)
				},
				Logger:          logger,
				OTel:            otel.New(cfg),
				Warm:            a.daemonWarm(logger),
				CleanOrigins:    a.sess.cleanOrigins,
				Events:          hub,
				EventsTokenPath: eventsTokenPath(cfg),
				Socket:          cfg.SocketPath,
				// Claude Code's telemetry comes over HTTPS on its own
				// port, never to the plain one (session/otlptls).
				OTLPAddr:    fmt.Sprintf("127.0.0.1:%d", cfg.OTLPPort),
				OTLPCertDir: cfg.OTLPCertDir,
				// The default config folder is clued's own: the daemon may
				// make it owner-only for the socket. A --config folder, like
				// any other, is the user's and must be owner-only already.
				SocketFolder: defaultConfigFolder(a.sess.configPath),
			})
			// daemon.Run does not report the address it bound, so the configured one is printed.
			if cfg.SocketPath != "" {
				fmt.Fprintf(a.Stderr, "clued daemon listening on http://%s and on %s (capture); OTLP on %s\n", addr, cfg.SocketPath, cfg.OTLPEndpoint())
			} else {
				fmt.Fprintf(a.Stderr, "clued daemon listening on http://%s; OTLP on %s\n", addr, cfg.OTLPEndpoint())
			}
			err = d.Run(ctx, addr)
			if n := linestore.Noted(); len(n) > 0 {
				logger.Info("transcript lines stored but not fully read, by agent and type", "lines", n)
			}
			switch {
			case errors.Is(err, daemon.ErrAddrInUse):
				if cfg.SocketPath != "" {
					// The lock or the socket: another daemon of this user's.
					fmt.Fprintf(a.Stderr, "%s (%s)\n", daemon.AlreadyRunning, strings.TrimPrefix(err.Error(), daemon.ErrAddrInUse.Error()+": "))
				} else {
					fmt.Fprintf(a.Stderr, "%s on %s\n", daemon.AlreadyRunning, addr)
				}
				return nil
			case err != nil:
				return a.sessionFail(err)
			}
			return nil
		},
	}
	c.Flags().StringVar(&addr, "addr", "", "listen address (default 127.0.0.1:<port from the clued config>)")
	return c
}

// sessionStatusCmd is `session status`: what the running daemon says of its
// capture. It opens no store.
func (a *App) sessionStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show how the daemon's capture of Codex sessions goes: sessions without hook events and files not stored further",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a.sess.noRefresh = true // it asks the daemon alone
			cfg := a.sessionConfig()
			report, err := cfg.DaemonEndpoint().Report(cmd.Context())
			down := errors.Is(err, daemonsock.ErrDown)
			if err != nil && !down {
				return a.sessionFail(err)
			}
			if down { // what a daemon started now would do
				report.Codex = daemonsock.CodexReport{Capture: cfg.CodexCapture, HooksMissing: []string{}, Stopped: []daemonsock.CodexStopped{}}
				if cfg.CodexCapture {
					report.Codex.SessionsDir = cfg.CodexSessionsDir
				}
			}
			result := struct {
				Running bool                   `json:"running"`
				Codex   daemonsock.CodexReport `json:"codex"`
			}{!down, report.Codex}
			a.print(a.Stdout, map[string]any{"ok": true, "result": session.JSONTimes(result)})
			return nil
		},
	}
}

func (a *App) sessionOTLPEnvCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "otlp-env",
		Short: "Make the daemon's OTLP receiver certificate ready and print the environment that points Claude Code's telemetry at it",
		Long: `Creates (or keeps) the per-user CA and the receiver's certificate under
<config dir>/otlp-tls (a 0700 folder; keys 0600; renewed 30 days before
they end) and prints the receiver's endpoint (https://127.0.0.1:<otlpPort>),
the CA file, and the env block for Claude Code's settings:
CLAUDE_CODE_ENABLE_TELEMETRY, OTEL_LOGS_EXPORTER, OTEL_EXPORTER_OTLP_PROTOCOL,
OTEL_EXPORTER_OTLP_ENDPOINT and the CA as OTEL_EXPORTER_OTLP_CERTIFICATE.
hooks/otlp-settings --on (what /clued-setup runs) writes it into settings.json
and runs session otlp-trust, since Claude Code's exporter trusts the CA only
from the system's trust store (or a NODE_EXTRA_CA_CERTS it starts with).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg := a.sessionConfig()
			b, err := otlptls.Ensure(cfg.OTLPCertDir, time.Now())
			if err != nil {
				return a.sessionFail(err)
			}
			ca := otlptls.CAPath(cfg.OTLPCertDir)
			a.print(a.Stdout, map[string]any{"ok": true, "result": map[string]any{
				"endpoint": cfg.OTLPEndpoint(), "ca": ca, "cert_dir": cfg.OTLPCertDir,
				"expires": b.Leaf.NotAfter.UTC(), "env": otlptls.Env(cfg.OTLPEndpoint(), ca),
			}})
			return nil
		},
	}
}

// defaultConfigFolder is the default config file's folder, absolute, when
// path (the --config value) is empty or names that file; otherwise empty.
func defaultConfigFolder(path string) string {
	def := absPath(session.DefaultConfigPath())
	if path != "" && filepath.Clean(absPath(path)) != filepath.Clean(def) {
		return ""
	}
	return filepath.Dir(def)
}

// daemonWarm is the daemon's cache warming: it collects the stale parts of
// root's context cache. The daemon bounds ctx.
func (a *App) daemonWarm(log *slog.Logger) func(ctx context.Context, root string) {
	return func(ctx context.Context, root string) {
		// Plans and stories are never cached, so their store is not opened.
		collector, closeAll := a.primeCollector(ctx, root, prime.Options{NoDocs: true})
		defer closeAll()
		// A warming cut short by shutdown is not a failure.
		if err := collector.Warm(ctx); err != nil && !errors.Is(ctx.Err(), context.Canceled) {
			log.Warn("context warm failed", "err", err)
		}
	}
}

func (a *App) sessionMCPCmd() *cobra.Command {
	var prefix string
	c := &cobra.Command{
		Use:   "mcp [--mcp-tool-prefix p]",
		Short: "Serve only the session tools over stdio",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			// The repository of each tool call: the directory the call's
			// _meta names (Codex, which sends codex/sandbox-state to a
			// server that advertises it), else this working directory.
			srv := mcp.NewServer(&mcp.Implementation{Name: "clued", Version: sessionmcp.Version}, &mcp.ServerOptions{Instructions: sessionmcp.Instructions, Capabilities: mcprepo.Capabilities()})
			repo := a.repoResolver()
			a.repairPluginRoot(repo)
			repo.Install(srv)
			a.sessionTools().AddTools(srv, prefix)
			if err := srv.Run(ctx, stdioTransport()); err != nil && !errors.Is(err, context.Canceled) {
				return a.sessionFail(err)
			}
			return nil
		},
	}
	c.Flags().StringVar(&prefix, "mcp-tool-prefix", "", "prefix for MCP tool names")
	return c
}
