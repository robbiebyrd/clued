package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/envprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/fsprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/ghprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/jsonprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/collect/snapshot"
	"github.com/robbiebyrd/clued/mind-palace/collect/sources/docsource"
	"github.com/robbiebyrd/clued/mind-palace/collect/sources/sessionsource"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/hostinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/ingest"
	"github.com/robbiebyrd/clued/mind-palace/session/otlptls"
	"github.com/robbiebyrd/clued/mind-palace/session/repocall"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionmcp"
)

// contextState holds the flags of the context group.
type contextState struct {
	root  string
	limit int
}

// contextRoot is the project directory the probes read, made absolute.
func (a *App) contextRoot() string {
	root := a.ctx.root
	if root == "" {
		root = "."
	}
	if abs, err := filepath.Abs(collect.ExpandHome(root)); err == nil {
		return abs
	}
	return root
}

// absPath is p made absolute against the working directory, p itself when
// that fails: a config path given relative must name the same file for a
// child process started elsewhere.
func absPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func (a *App) fsProbe() *fsprobe.Probe   { return &fsprobe.Probe{Root: a.contextRoot()} }
func (a *App) gitProbe() *gitprobe.Probe { return &gitprobe.Probe{Root: a.contextRoot()} }
func (a *App) ghProbe() *ghprobe.Probe   { return &ghprobe.Probe{Root: a.contextRoot()} }
func (a *App) envProbe() *envprobe.Probe { return &envprobe.Probe{Root: a.contextRoot()} }
func (a *App) jsonProbe() *jsonprobe.Probe {
	return &jsonprobe.Probe{Root: a.contextRoot()}
}

// primeCollector wires every probe and source for the given root. The
// returned function closes what was opened.
func (a *App) primeCollector(ctx context.Context, root string, opts prime.Options) (*prime.Collector, func()) {
	cfg := a.sessionConfig()
	accountID := session.AccountIDFor(cfg)
	c := &prime.Collector{
		Root:              root,
		FS:                &fsprobe.Probe{Root: root},
		Git:               &gitprobe.Probe{Root: root},
		GH:                &ghprobe.Probe{Root: root},
		Env:               &envprobe.Probe{Root: root},
		Host:              hostinfo.Read,
		AccountID:         func() string { return accountID },
		ConfigPath:        a.sess.configPath,
		DaemonPort:        cfg.Port,
		DaemonSocket:      cfg.SocketPath,
		DisabledEnrichers: cfg.DisabledEnrichers,
		EnabledEnrichers:  cfg.EnabledEnrichers,
		MemoryBudget:      cfg.Memory.BudgetTokens,
		SessionID:         currentSession(""),
		CodexHooks:        a.codexHooksState,
		Cloud:             func() *ctxdata.Cloud { return cloudShown(a.proc.ShownFor(ctx, root)) },
	}
	if a.sess.configPath != "" {
		c.ConfigDir = filepath.Dir(absPath(a.sess.configPath))
	}
	if client, ok := remote.FromConfig(cfg); ok {
		c.Server = client
		c.StoreTimeout = prime.RemoteStoreTimeout
		c.Graph = sessionmcp.ImpactGraph(client, root)
	}
	var closers []func()
	if !opts.NoStore {
		// Every lookup has a deadline: a MongoDB that is not running must
		// not cost the whole of it.
		storeCfg := cfg
		storeCfg.MongoFailFast = true
		src := sessionsource.New(func(ctx context.Context) (session.Store, error) { return readingStore(ctx, storeCfg) }, accountID)
		c.Sessions = src
		c.Memory = src
		c.Touches = src
		c.Checks = src
		c.Limits = src
		c.Peers = src
		c.Links = src
		closers = append(closers, func() { _ = src.Close(context.Background()) })
	}
	if !opts.NoDocs {
		docs := docsource.OpenLazy(root)
		c.Docs = docs
		closers = append(closers, func() { _ = docs.Close() })
	}
	return c, func() {
		for _, f := range closers {
			f()
		}
	}
}

// cloudShown is s for the context collector, nil on a machine that is not linked.
func cloudShown(s repocall.Shown, linked bool) *ctxdata.Cloud {
	if !linked {
		return nil
	}
	c := &ctxdata.Cloud{
		Author: s.Author, Workspace: s.Workspace, Line: s.Line,
		FetchedAt: s.FetchedAt, Unreached: s.Unreached, Capture: s.Capture, Reason: s.Reason,
	}
	for _, note := range s.Notes {
		c.Notes = append(c.Notes, ctxdata.CloudNote(note))
	}
	for _, change := range s.Changed {
		c.Changed = append(c.Changed, ctxdata.CloudChange(change))
	}
	return c
}

// currentSession is the current session the context sources read
// (ctxsource.Deps.SessionID): CLAUDE_SESSION_ID when set, else fallback
// (the hook input's session id, or the session `context render` was
// given), else "", which lets each source take the newest session
// captured in its directory.
func currentSession(fallback string) func() string {
	return func() string {
		if env := os.Getenv("CLAUDE_SESSION_ID"); env != "" {
			return env
		}
		return fallback
	}
}

// contextCmd builds the `context` group: probes that answer one plain-text
// question each and the composite `prime` report. Every probe prints its
// answer on stdout and exits 0, mapping failures to sentinels.
func (a *App) contextCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "context",
		Short: "Collect plain-text context about the working directory for skills",
		Long: `Probes answer one question each with a single plain-text answer and always
exit 0; failures print a sentinel (yes/no, none, 0, unknown, not a git repo,
[FALLBACK: ...]). "prime" prints the composite report that primes a session;
"render" fills a context template.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				a.answer("unknown subcommand: " + args[0])
				return nil
			}
			return cmd.Help()
		},
	}
	pf := c.PersistentFlags()
	pf.StringVar(&a.ctx.root, "root", "", "project directory (default: the working directory)")
	pf.IntVar(&a.ctx.limit, "limit", 0, "keep only the first N lines of the answer")
	pf.StringVar(&a.sess.configPath, "config", session.DefaultConfigPath(), "clued config file")

	c.AddCommand(
		a.probe("file-exists <path>", "Is there a regular file at path? (yes/no)", 1, func(ctx context.Context, args []string) string {
			return a.fsProbe().FileExists(args[0])
		}),
		a.probe("dir-exists <path>", "Is there a directory at path? (yes/no)", 1, func(ctx context.Context, args []string) string {
			return a.fsProbe().DirExists(args[0])
		}),
		a.probe("count-files <glob>...", "Number of files matching the globs (** supported)", 1, func(ctx context.Context, args []string) string {
			return a.fsProbe().CountFiles(args)
		}),
		a.probe("list-files <glob>...", "Files matching the globs, one per line (none when empty)", 1, func(ctx context.Context, args []string) string {
			return a.fsProbe().ListFiles(args, a.ctx.limit)
		}),
		a.fileHeadCmd(),
		a.probe("count-lines <path>", "Number of newline characters in the file (0 when unreadable)", 1, func(ctx context.Context, args []string) string {
			return a.fsProbe().CountLines(args[0])
		}),
		a.findFilesCmd(),
		a.probe("count-files-with-content <glob> <regexp>", "Number of files matching the glob whose content matches the regexp", 2, func(ctx context.Context, args []string) string {
			return a.fsProbe().CountFilesWithContent(args[0], args[1])
		}),
		a.probe("pwd", "The absolute project directory", 0, func(ctx context.Context, args []string) string {
			return a.fsProbe().Pwd()
		}),

		a.passthroughCmd("git", "Run a read-only git command (log, status, diff, show, ...); anything else is refused", func(ctx context.Context, args []string, limit int) string {
			return a.gitProbe().Git(ctx, args, limit)
		}),
		a.probe("git-is-clean", "Is the working tree clean? (yes/no)", 0, func(ctx context.Context, args []string) string {
			return a.gitProbe().IsClean(ctx)
		}),
		a.probe("git-commits-since-tag", "Commits since the latest tag (unknown without tags)", 0, func(ctx context.Context, args []string) string {
			return a.gitProbe().CommitsSinceTag(ctx)
		}),
		a.probe("git-origin", "URL of the origin remote (none when absent)", 0, func(ctx context.Context, args []string) string {
			return orNone(a.gitProbe().Origin(ctx))
		}),
		a.probe("git-branch", "The checked-out branch (none on a detached HEAD or outside a repository)", 0, func(ctx context.Context, args []string) string {
			return orNone(a.gitProbe().Branch(ctx))
		}),
		a.probe("git-default-branch", "The base branch: origin/HEAD, then main, then master (none when absent)", 0, func(ctx context.Context, args []string) string {
			return orNone(a.gitProbe().DefaultBranch(ctx))
		}),

		a.passthroughCmd("gh", "Run a read-only gh command (pr/issue/run list|view|checks, api GET, ...); anything else is refused", func(ctx context.Context, args []string, limit int) string {
			return a.ghProbe().GH(ctx, args, limit)
		}),
		a.probe("gh-pr-for-branch", "The open pull request for the current branch as #number: title (none when absent)", 0, func(ctx context.Context, args []string) string {
			return a.ghProbe().PRForBranch(ctx, a.gitProbe().Branch(ctx))
		}),

		a.probe("json-field <file> <dot.path>", "A value from a JSON file (objects as compact JSON, none when absent)", 2, func(ctx context.Context, args []string) string {
			return a.jsonProbe().Field(args[0], args[1])
		}),
		a.probe("json-count <file> <dot.path>", "Length of the array or number of keys of the object at the path", 2, func(ctx context.Context, args []string) string {
			return a.jsonProbe().Count(args[0], args[1])
		}),
		a.probe("json-count-where <file> <dot.path> <key> <value>", "Number of array items whose key equals value", 4, func(ctx context.Context, args []string) string {
			return a.jsonProbe().CountWhere(args[0], args[1], args[2], args[3])
		}),
		a.probe("json-count-with-key <file> <key>", "Number of objects anywhere in the file that contain the key", 2, func(ctx context.Context, args []string) string {
			return a.jsonProbe().CountWithKey(args[0], args[1])
		}),
		a.probe("mcp-configured <keyword>", "Is an MCP server mentioning the keyword configured? (configured/not configured)", 1, func(ctx context.Context, args []string) string {
			return a.jsonProbe().MCPConfigured(args[0])
		}),

		a.probe("command-exists <name>", "Path of the command on PATH (empty when absent)", 1, func(ctx context.Context, args []string) string {
			return a.envProbe().CommandExists(args[0])
		}),
		a.probe("detect-stack", "Languages by marker file: Go TS Rust Java C# Python (unknown when none)", 0, func(ctx context.Context, args []string) string {
			return a.envProbe().DetectStack()
		}),
		a.probe("detect-coverage", "Coverage files present (none found when absent)", 0, func(ctx context.Context, args []string) string {
			return a.envProbe().DetectCoverage()
		}),
		a.probe("detect-frontend", "Is there a package.json or tsconfig.json? (yes/no)", 0, func(ctx context.Context, args []string) string {
			return a.envProbe().DetectFrontend()
		}),
		a.probe("detect-css-framework", "CSS framework named in package.json (unknown when none)", 0, func(ctx context.Context, args []string) string {
			return a.envProbe().DetectCSSFramework()
		}),
		a.probe("detect-build-tool", "Build system and toolchain versions (no build tool detected when none)", 0, func(ctx context.Context, args []string) string {
			return a.envProbe().DetectBuildTool(ctx)
		}),
		a.detectPortCmd(),

		a.probe("host", "This machine: hostname user platform/arch release", 0, func(ctx context.Context, args []string) string {
			return prime.HostLine(hostinfo.Read())
		}),
		a.probe("account", "The Claude account id clued stores sessions under (unknown when unavailable)", 0, func(ctx context.Context, args []string) string {
			return session.AccountIDFor(a.sessionConfig())
		}),
		a.probe("project-path", "The ~/.claude/projects directory name of the project directory", 0, func(ctx context.Context, args []string) string {
			return session.EncodeProjectPath(filepath.ToSlash(a.contextRoot()))
		}),
		a.probe("daemon-status", "Is the clued daemon answering on its socket, and is its TCP port served? (healthy/not running)", 0, func(ctx context.Context, args []string) string {
			cfg := a.sessionConfig()
			return daemonStatus(ctx, cfg.DaemonEndpoint(), cfg.OTLPPort)
		}),
		a.probe("session", "The most recent captured session for the project directory, with its top commands", 0, func(ctx context.Context, args []string) string {
			cfg := a.sessionConfig()
			src := sessionsource.New(func(ctx context.Context) (session.Store, error) { return readingStore(ctx, cfg) }, session.AccountIDFor(cfg))
			defer func() { _ = src.Close(context.Background()) }()
			timeout := prime.StoreTimeout
			if cfg.Remote() {
				timeout = prime.RemoteStoreTimeout
			}
			ctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			snap, err := src.Current(ctx, filepath.ToSlash(a.contextRoot()))
			if err != nil {
				return prime.StoreFailure(err)
			}
			return prime.SessionBody(snap)
		}),
		a.primeCmd(),
		a.renderCmd(),
		a.templatesCmd(),
		a.refreshCmd(),
		a.dataCmd(),
	)
	return c
}

// answer prints one probe answer.
func (a *App) answer(s string) {
	fmt.Fprintln(a.Stdout, s)
}

func orNone(s string) string {
	if s == "" {
		return collect.None
	}
	return s
}

// probe builds a subcommand that prints fn's answer and always exits 0.
// Missing arguments print the fallback instead of a usage error.
func (a *App) probe(use, short string, minArgs int, fn func(ctx context.Context, args []string) string) *cobra.Command {
	name := strings.Fields(use)[0]
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) < minArgs {
				a.answer(collect.Fallback(name, args))
				return nil
			}
			a.answer(collect.Truncate(fn(cmd.Context(), args), a.ctx.limit))
			return nil
		},
	}
}

// passthroughCmd builds `git`/`gh`: cobra flag parsing is off so the tool's
// own flags pass through untouched; --limit, --root and --config are picked
// out by hand.
func (a *App) passthroughCmd(name, short string, fn func(ctx context.Context, args []string, limit int) string) *cobra.Command {
	return &cobra.Command{
		Use:                name + " <args>...",
		Short:              short,
		Args:               cobra.ArbitraryArgs,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			args, limitStr := extractFlag(args, "--limit")
			args, root := extractFlag(args, "--root")
			args, configPath := extractFlag(args, "--config")
			if root != "" {
				a.ctx.root = root
			}
			if configPath != "" {
				a.sess.configPath = absPath(configPath)
			}
			limit := a.ctx.limit
			if limitStr != "" {
				limit = collect.ParseLimit(limitStr)
			}
			a.answer(fn(cmd.Context(), args, limit))
			return nil
		},
	}
}

// extractFlag removes the first `--flag value` or `--flag=value` from args
// and returns the remaining args with the value ("" when absent).
func extractFlag(args []string, flag string) ([]string, string) {
	for i, arg := range args {
		if arg == flag && i+1 < len(args) {
			return append(append([]string{}, args[:i]...), args[i+2:]...), args[i+1]
		}
		if strings.HasPrefix(arg, flag+"=") {
			return append(append([]string{}, args[:i]...), args[i+1:]...), strings.TrimPrefix(arg, flag+"=")
		}
	}
	return args, ""
}

func (a *App) fileHeadCmd() *cobra.Command {
	var lines int
	c := a.probe("file-head <path>", "The first lines of a file (default 10; no <file> when unreadable)", 1, func(ctx context.Context, args []string) string {
		return a.fsProbe().FileHead(args[0], lines)
	})
	c.Flags().IntVar(&lines, "lines", 10, "number of lines")
	return c
}

func (a *App) findFilesCmd() *cobra.Command {
	var names []string
	var maxDepth int
	var count bool
	c := a.probe("find-files [dir]", "Files under dir (default .) matching the --name patterns, hidden directories skipped", 0, func(ctx context.Context, args []string) string {
		dir := "."
		if len(args) > 0 {
			dir = args[0]
		}
		return a.fsProbe().FindFiles(dir, names, maxDepth, a.ctx.limit, count)
	})
	c.Flags().StringArrayVar(&names, "name", nil, "name pattern such as '*.go' (repeatable)")
	c.Flags().IntVar(&maxDepth, "maxdepth", 0, "maximum depth, 1 = direct children (0 = unlimited)")
	c.Flags().BoolVar(&count, "count", false, "print the number of matches instead of the list")
	return c
}

func (a *App) detectPortCmd() *cobra.Command {
	return a.probe("detect-port <port>...", "The first of the ports something listens on at 127.0.0.1 (not detected when none)", 0, func(ctx context.Context, args []string) string {
		var ports []int
		for _, arg := range args {
			if n, err := strconv.Atoi(arg); err == nil {
				ports = append(ports, n)
			}
		}
		return a.envProbe().DetectPort(ports)
	})
}

func (a *App) primeCmd() *cobra.Command {
	var opts prime.Options
	var noSnapshot bool
	c := &cobra.Command{
		Use:   "prime",
		Short: "The composite report: ENV, CLUED, FILES, BRANCH, LOG, DIFF-STAT, STORIES, PLANS, SESSION, LINKS, CLOUD NOTES, MEMORY, BUILD",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			root := a.contextRoot()
			collector, closeAll := a.primeCollector(ctx, root, opts)
			defer closeAll()
			result := collector.CollectResult(ctx, opts)
			if !noSnapshot {
				if err := a.postSnapshot(ctx, root, result); err != nil {
					fmt.Fprintf(a.Stderr, "clued: context snapshot not stored: %v\n", err)
				}
			}
			a.answer(result.Report.String())
			return nil
		},
	}
	c.Flags().BoolVar(&opts.NoStore, "no-store", false, "skip the SESSION lookup in MongoDB")
	c.Flags().BoolVar(&opts.NoDocs, "no-docs", false, "skip the STORIES and PLANS sections")
	c.Flags().BoolVar(&noSnapshot, "no-snapshot", false, "do not post the report to the daemon as a ContextCollected event")
	return c
}

// daemonStatus is the daemon-status probe's line: healthy or not running,
// with where it was asked (the socket; the port on Windows) and, from a
// daemon that says so, whether its TCP port is served (another process may
// hold it: capture goes on, the editors' event routes not) and whether its
// OTLP receiver (Claude Code's telemetry, HTTPS on otlpPort) is.
func daemonStatus(ctx context.Context, ep daemonsock.Endpoint, otlpPort int) string {
	st := ep.Status(ctx)
	var otlp string
	switch st.OTLP {
	case daemonsock.TCPListening:
		otlp = "; OTLP " + otlptls.Endpoint(otlpPort)
	case daemonsock.TCPUnavailable:
		otlp = fmt.Sprintf("; OTLP port %d unavailable, held by another process: Claude Code's telemetry is off (the process cannot read it)", otlpPort)
	case daemonsock.OTLPOff:
		otlp = "; OTLP off: its certificate could not be made ready (see the daemon log)"
	}
	if ep.TCP() {
		if st.OK {
			return fmt.Sprintf("healthy (port %d%s)", ep.Port, otlp)
		}
		return fmt.Sprintf("not running (port %d)", ep.Port)
	}
	if !st.OK {
		return fmt.Sprintf("not running (socket %s)", ep.Socket)
	}
	switch st.TCP {
	case daemonsock.TCPUnavailable:
		return fmt.Sprintf("healthy (socket %s; port %d unavailable, held by another process: the editors' live events are off%s)", ep.Socket, ep.Port, otlp)
	case daemonsock.TCPListening:
		return fmt.Sprintf("healthy (socket %s; port %d%s)", ep.Socket, ep.Port, otlp)
	}
	return fmt.Sprintf("healthy (socket %s%s)", ep.Socket, otlp)
}

// PostSnapshot stores a prime report through the daemon when one is
// running; a daemon that is down is not an error. The event is attached to
// the session named by CLAUDE_SESSION_ID, else to the one the SESSION
// section found, else to none.
func PostSnapshot(ctx context.Context, ep daemonsock.Endpoint, root string, result prime.Result) error {
	if !prime.DaemonHealthy(ctx, ep) {
		return nil
	}
	return snapshot.Post(ctx, ep, snapshotEvent(root, result))
}

// snapshotEvent is the ContextCollected event of a prime report, attached
// to the session named by CLAUDE_SESSION_ID, else to the one the SESSION
// section found, else to none.
func snapshotEvent(root string, result prime.Result) snapshot.Event {
	sessionID := os.Getenv("CLAUDE_SESSION_ID")
	if sessionID == "" {
		sessionID = result.SessionID
	}
	return snapshot.Event{SessionID: sessionID, Cwd: filepath.ToSlash(root), Report: result.Report}
}

// postSnapshot stores a prime report where the session capture lives:
// through the remote store when a server is configured and accepts the
// token (an unreachable server is not an error, like a daemon that is
// down), through the daemon otherwise (PostSnapshot).
func (a *App) postSnapshot(ctx context.Context, root string, result prime.Result) error {
	cfg := a.sessionConfig()
	if !cfg.Remote() {
		return PostSnapshot(ctx, cfg.DaemonEndpoint(), root, result)
	}
	client, err := remote.FromConfigE(cfg)
	if err != nil {
		return err
	}
	if !prime.ServerHealthy(ctx, client) {
		return nil
	}
	if err := a.proc.Settle(ctx, root); err != nil {
		return err
	}
	cfg = a.sessionConfig()
	defer a.closeSessionStore()
	store, err := a.sessionStore(ctx)
	if err != nil {
		return err
	}
	svc := &ingest.Service{Store: store, AccountID: session.AccountIDFor(cfg), Host: hostinfo.Read(), WALPath: cfg.WalPath,
		MayStore: a.mayStore(cfg, store)}
	err = snapshot.Insert(ctx, svc, snapshotEvent(root, result))
	if errors.Is(err, snapshot.ErrNoSession) || errors.Is(err, codex.ErrExcluded) {
		return nil // no session to attach the report to, or an excluded one: nothing to store
	}
	return err
}
