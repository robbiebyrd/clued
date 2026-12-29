// Package daemon is the long-running ingest process the hook run --background posts to.
// It stores hook events, tails session transcripts and artifacts, replays the
// write-ahead log, runs the enrichment loop and keeps the context cache of
// active projects warm.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/httpapi"
	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/backfill"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/enrich"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/ingest"
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/modeltrack"
	"github.com/robbiebyrd/clued/mind-palace/session/otel"
	"github.com/robbiebyrd/clued/mind-palace/session/otlp"
	"github.com/robbiebyrd/clued/mind-palace/session/otlptls"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/sidecar"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

const (
	defaultEnrichInterval   = 5 * time.Second
	defaultWALFlushInterval = 60 * time.Second
	readHeaderTimeout       = 10 * time.Second
	shutdownTimeout         = 5 * time.Second
	defaultTCPRetry         = 30 * time.Second
	defaultStoreTimeout     = 10 * time.Second
	defaultOTelDelay        = 5 * time.Second
	maxBodyBytes            = 16 << 20
)

// ErrAddrInUse is returned (wrapped) by Run when the listen address is taken,
// which means another daemon is already serving.
var ErrAddrInUse = errors.New("address already in use")

// Options configures a Daemon. Zero intervals select the defaults (enrichment
// every 5 s, WAL flush every 60 s, store calls bounded to 10 s); Git may be nil to skip git lookups.
type Options struct {
	Config    session.Config
	Store     session.Store
	Enrichers []session.Enricher
	// Adapters are the agents' hook adapters. With them, and a store that is
	// not remote (Config.Remote), Run starts the agent_event fill job
	// (agentstore.Filler) beside the enrichment loop: its first pass runs in
	// its own goroutine, so it never delays the socket, /health or the
	// enrichment loop. Nil starts no fill.
	Adapters         map[string]agenthook.Adapter
	AccountID        string
	Host             session.HostInfo
	Git              backfill.GitInfo
	Logger           *slog.Logger
	Tail             tail.Options
	EnrichInterval   time.Duration
	WALFlushInterval time.Duration
	StoreTimeout     time.Duration
	// OTel, when set, receives each session's trace once its SessionEnd is
	// stored, OTelDelay later (default 5 s) so the tailer has pushed the
	// last transcript lines.
	OTel      *otel.Exporter
	OTelDelay time.Duration
	// Events, when set, is the hub the daemon's session store publishes to
	// (sessionevents.Wrap), served to loopback clients on PathWS and
	// PathEvents with tickets from PathTicket. Without it those routes are
	// not served.
	Events events.Hub
	// EventsTokenPath is the bearer token file of the event routes
	// (<config dir>/events.token): created by New when missing (32 random
	// bytes in hex, mode 0600) and tightened to 0600 when wider. It is read
	// on every check, so replacing it ends the old token and its tickets.
	// The publish-only token of POST PathPublish lives next to it
	// (PublishTokenPath), made ready the same way.
	EventsTokenPath string
	// Warm, when set, is called in the background for the directory of a
	// hook event's session, the cwd its transcript (the session's file under
	// the projects directory) names last, and again every WarmInterval
	// (default 60 s) while one of its sessions is open and had an event in
	// the last 30 minutes. Only a directory of the daemon's user, reached
	// through no other user's symlink, is warmed. Warm must return when ctx
	// ends.
	Warm         func(ctx context.Context, root string)
	WarmInterval time.Duration
	// CleanOrigins, when set, is called once when Run starts, in the
	// background: it takes the logins out of the repository addresses that an
	// earlier version stored. A failure is logged. It must return when ctx
	// ends.
	CleanOrigins func(ctx context.Context) error
	// Socket, when set, is the Unix socket local clients use
	// (<config dir>/daemon.sock, daemonsock): Run listens on it first
	// (openSocket) and serves there the capture routes (GET /health, POST
	// /event, POST PathPublish) and the event routes, while the TCP address
	// refuses the capture routes (403), so no capture data ever goes to a
	// port another local user could have bound while the daemon was down.
	// The TCP address is then optional: held by another process, the
	// daemon warns and serves the socket alone. Empty (Windows) serves
	// everything on TCP, which is then required.
	Socket string
	// SocketFolder is the folder Run may create and tighten to 0700 for the
	// socket: the default config folder, clued's own, and only that one (the
	// CLI leaves it empty for a --config file). A socket elsewhere needs an
	// owner-only folder of the user's as it is.
	SocketFolder string
	// LockWait bounds how long Run waits for a one-daemon lock that another
	// process holds while nothing answers on the socket: an old daemon
	// still shutting down (its socket gone, its writes in flight), as when
	// session-start restarts it. Default: the old daemon's own shutdown
	// bound (shutdownTimeout plus StoreTimeout). A socket that answers is a
	// running daemon and refuses at once.
	LockWait time.Duration
	// TCPRetry is how often Run tries the TCP address (with Socket) or the
	// OTLP address again while another process holds it (default 30 s), so
	// OTLP and the event routes return once it lets go.
	TCPRetry time.Duration
	// OTLPAddr, when set, is the loopback address of the OTLP receiver:
	// Claude Code's OTLP/HTTP export (otlp.PathLogs, otlp.PathMetrics)
	// served over TLS with the certificate under OTLPCertDir
	// (session/otlptls), which the exporter checks against the clued CA, so
	// a process that binds the address while the daemon is down cannot
	// complete the handshake and receives no record. The TCP address then
	// refuses OTLP (403 naming the HTTPS address, logged at most once an
	// hour), so a stale plain-HTTP setting fails where it can be seen.
	// Held by another process, the address is tried again every TCPRetry;
	// a certificate that cannot be made ready turns the receiver off
	// (logged); neither stops capture. Empty: OTLP is served on the TCP
	// address (embedders and tests).
	OTLPAddr string
	// OTLPCertDir is the receiver's certificate folder (otlptls.Ensure;
	// <config dir>/otlp-tls). Required with OTLPAddr.
	OTLPCertDir string
}

// Daemon ingests hook events and session files into a session.Store. The
// event bookkeeping (session upsert, git fill, touch, stamping and the WAL)
// is the ingest service's; the daemon adds the HTTP endpoint, the transcript
// and artifact tailers and the periodic loops.
type Daemon struct {
	opts   Options
	log    *slog.Logger
	ingest *ingest.Service
	ctx    context.Context // ends on shutdown; scopes background store writes and git lookups
	cancel context.CancelFunc
	bg     sync.WaitGroup // background goroutines (session bookkeeping)

	mu      sync.Mutex
	tracked map[string]struct{} // sessions whose tailers were considered
	stops   []func()            // tailers and watchers
	closed  bool

	now         func() time.Time
	ownedByUser func(os.FileInfo) bool
	trustedLink func(os.FileInfo) bool
	warmRoots   map[string]map[string]time.Time // directory -> session -> last event
	warming     map[string]struct{}             // directories with a Warm call running
	// Transcript checks: the latest waiting event per session (oldest
	// session first), the event being checked per session, and how many
	// checkers run.
	pendingChecks map[string]*warmEvent
	checkOrder    []string
	checking      map[string]*warmEvent
	checkers      int
	ended         []string     // the sessions that ended last, oldest first
	events        *eventSocket // nil without Options.Events
	// tcpState is what GET /health reports in daemonsock.TCPHeader once Run
	// has tried the TCP address; empty before.
	tcpState atomic.Value // string
	// otlpState is what GET /health reports in daemonsock.OTLPHeader once
	// Run has tried the OTLP address (with Options.OTLPAddr); empty before.
	otlpState atomic.Value // string
	// plainOTLPWarned is when a plain-HTTP OTLP export was last logged
	// (Unix nanoseconds).
	plainOTLPWarned atomic.Int64
	codex           *codexWatch       // nil without Config.CodexCapture
	codexGone       sync.Map          // the sessions that codexLeft logged
	codexWhole      sync.Map          // codexGate.whole
	folderRule      *codex.FolderRule // of excludePaths, with its places; for notePatterns
	patternsNoted   sync.Map          // those places that it logged
	codexHeld       sync.Map          // the sessions that codexWaits logged
	codexGate       *codexGate        // nil without Config.ExcludePaths
	folderEvents    *exclusion.Events // of Claude Code; nil without excludePaths
	codexEvents     *exclusion.Events // of Codex; the same
	transcripts     *transcriptGate   // nil for a store that excludes no folder
}

// New builds a Daemon. With Options.Events it makes the event token file
// and the publish-only token file next to it ready (EnsureEventsToken; a
// failure is reported by Run); nothing else happens until Run (or Handler)
// is used.
func New(opts Options) *Daemon {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.EnrichInterval <= 0 {
		opts.EnrichInterval = defaultEnrichInterval
	}
	if opts.WALFlushInterval <= 0 {
		opts.WALFlushInterval = defaultWALFlushInterval
	}
	if opts.StoreTimeout <= 0 {
		opts.StoreTimeout = defaultStoreTimeout
	}
	if opts.WarmInterval <= 0 {
		opts.WarmInterval = defaultWarmInterval
	}
	if opts.LockWait <= 0 {
		opts.LockWait = shutdownTimeout + opts.StoreTimeout
	}
	if opts.TCPRetry <= 0 {
		opts.TCPRetry = defaultTCPRetry
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &Daemon{
		opts: opts, log: opts.Logger, ctx: ctx, cancel: cancel, tracked: map[string]struct{}{},
		now: time.Now, ownedByUser: ownedByCurrentUser, trustedLink: ownedByUserOrRoot,
		warmRoots: map[string]map[string]time.Time{}, warming: map[string]struct{}{},
		pendingChecks: map[string]*warmEvent{}, checking: map[string]*warmEvent{},
	}
	if opts.Events != nil {
		d.events = newEventSocket(opts.Events, opts.EventsTokenPath, opts.AccountID)
	}
	d.ingest = &ingest.Service{
		Store:     opts.Store,
		AccountID: opts.AccountID,
		Host:      opts.Host,
		Git:       opts.Git,
		Logger:    opts.Logger,
		WALPath:   opts.Config.WalPath,
		Timeout:   opts.StoreTimeout,
		Remote:    opts.Config.Remote(),
		Links:     links.ScannerFor(opts.Config),
		// Session bookkeeping runs on tracked goroutines under the daemon's
		// own context, so a slow store never stalls a hook and shutdown waits
		// for the writes in flight.
		Detach: func(run func(ctx context.Context)) { d.background(func() { run(d.ctx) }) },
	}
	d.folderEvents, d.codexEvents = exclusion.NewEvents(opts.Config), exclusion.NewCodexEvents(opts.Config)
	if opts.Config.CodexCapture && opts.Config.CodexSessionsDir != "" {
		d.codex = d.newCodexWatch()
	}
	if d.codexGate = d.newCodexGate(); d.codexGate != nil {
		d.ingest.MayStore = d.codexGate.mayStore
	}
	d.folderRule = redact.FolderRule(opts.Config.ExcludePaths)
	if d.transcripts = d.newTranscriptGate(); d.transcripts != nil {
		codexs := d.ingest.MayStore
		d.ingest.MayStore = func(ctx context.Context, event session.Doc) error {
			d.notePatterns()
			if codexs != nil {
				if err := codexs(ctx, event); err != nil {
					if errors.Is(err, errCodexUntold) {
						d.transcripts.keep(event)
					}
					return err
				}
			}
			return d.transcripts.mayStore(ctx, event)
		}
	}
	return d
}

// notePatterns logs once for each pattern of excludePaths that does not resolve.
func (d *Daemon) notePatterns() {
	for _, at := range strings.Fields(d.folderRule.Now()) {
		if _, known := d.patternsNoted.LoadOrStore(at, true); !known {
			d.log.Warn("a pattern of excludePaths counts by its written name only until its file system says where its symlinks lead", "pattern", "excludePaths["+at+"]")
		}
	}
}

// Handler serves the daemon's TCP address: GET /health and, without
// Options.OTLPAddr, Claude Code's OTLP/HTTP logs and metrics at
// otlp.PathLogs and otlp.PathMetrics, stored for the sessions the daemon
// captured (with it they answer 403: OTLPHandler serves them over TLS).
// With Options.Events it also serves the
// event routes (PathWS, PathEvents, PathTicket) to loopback clients; they
// have their own Origin rule, and every other route refuses any request
// carrying an Origin. POST /event and POST PathPublish (with
// Options.Events), the capture routes, are served here only without
// Options.Socket (Windows); with it they answer 403 and are served on the
// socket alone (SocketHandler). So is GET daemonsock.PathStatus, which has no
// token and so answers only a loopback client that asks for a loopback host.
func (d *Daemon) Handler() http.Handler { return d.handler(false) }

// SocketHandler serves the daemon's Unix socket (Options.Socket): GET
// /health, GET daemonsock.PathStatus, POST /event and, with Options.Events, POST PathPublish and the
// event routes (PathWS, PathEvents, PathTicket), so the daemon's own
// clients never send a token to the TCP port. Only this user can open the
// socket, so the tokens it still requires are defence in depth. OTLP and
// every other route are 404.
func (d *Daemon) SocketHandler() http.Handler { return d.handler(true) }

// OTLPHandler serves the OTLP receiver (Options.OTLPAddr, over TLS):
// Claude Code's OTLP/HTTP logs and metrics at otlp.PathLogs and
// otlp.PathMetrics, stored for the sessions the daemon captured under its
// account. A request carrying an Origin (a browser) is refused; every
// other route is 404.
func (d *Daemon) OTLPHandler() http.Handler {
	telemetry := d.telemetry()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Origin") != "":
			w.WriteHeader(http.StatusForbidden)
		case isOTLPPath(r.URL.Path):
			telemetry.ServeHTTP(w, r)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func isOTLPPath(p string) bool { return p == otlp.PathLogs || p == otlp.PathMetrics }

// telemetry is the OTLP handler storing under the daemon's account.
func (d *Daemon) telemetry() http.Handler {
	accountID := d.opts.AccountID
	store := d.opts.Store
	if d.transcripts != nil {
		store = gatedTelemetry{store, d.transcripts}
	}
	return otlp.Handler(otlp.Options{
		Store:   store,
		Logger:  d.log,
		Account: func(*http.Request) (string, bool) { return accountID, true },
	})
}

// refusePlainOTLP answers an OTLP export that came to the plain TCP
// address while the receiver is served over TLS: 403 naming the HTTPS
// address, and a warning at most once an hour.
func (d *Daemon) refusePlainOTLP(w http.ResponseWriter) {
	receiver := "https://" + d.opts.OTLPAddr
	now, last := d.now().UnixNano(), d.plainOTLPWarned.Load()
	if (last == 0 || now-last >= int64(time.Hour)) && d.plainOTLPWarned.CompareAndSwap(last, now) {
		d.log.Warn("refused an OTLP export over plain HTTP: Claude Code's telemetry is taken over HTTPS only; its OTEL_EXPORTER_OTLP_ENDPOINT is stale (run /clued-setup again, or hooks/otlp-settings --on)", "receiver", receiver)
	}
	httpapi.WriteError(w, http.StatusForbidden, "forbidden", "the daemon takes Claude Code's OTLP export over HTTPS only, at "+receiver+" trusting the clued CA: run /clued-setup again")
}

func (d *Daemon) handler(socket bool) http.Handler {
	telemetry := d.telemetry()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d.events != nil && isEventPath(r.URL.Path) {
			d.events.serve(w, r, socket)
			return
		}
		// Browsers always send Origin on cross-origin POSTs; the hook's curl never does.
		if r.Header.Get("Origin") != "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		capture := r.URL.Path == "/event" || r.URL.Path == daemonsock.PathStatus || (r.URL.Path == PathPublish && d.events != nil)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			if state, _ := d.tcpState.Load().(string); state != "" {
				w.Header().Set(daemonsock.TCPHeader, state)
			}
			if state, _ := d.otlpState.Load().(string); state != "" {
				w.Header().Set(daemonsock.OTLPHeader, state)
			}
			if len(d.codexReport().HooksMissing) > 0 {
				w.Header().Set(daemonsock.CodexHooksHeader, daemonsock.CodexHooksMissing)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		case capture && !socket && d.opts.Socket != "":
			httpapi.WriteError(w, http.StatusForbidden, "forbidden", "the daemon takes capture data on its Unix socket only")
		case r.Method == http.MethodPost && r.URL.Path == "/event":
			d.handleEvent(w, r)
		case r.Method == http.MethodGet && r.URL.Path == daemonsock.PathStatus && !socket && !(loopback(r) && loopbackHost(r.Host)):
			// A browser sends no Origin with a GET to the page's own name,
			// and that name can lead here.
			httpapi.WriteError(w, http.StatusForbidden, "forbidden", "the daemon's status route answers this machine only, at a loopback address")
		case r.Method == http.MethodGet && r.URL.Path == daemonsock.PathStatus:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(daemonsock.Report{Codex: d.codexReport()})
		case r.URL.Path == PathPublish && d.events != nil:
			d.handlePublish(w, r, socket)
		case !socket && isOTLPPath(r.URL.Path) && d.opts.OTLPAddr != "":
			d.refusePlainOTLP(w)
		case !socket && isOTLPPath(r.URL.Path):
			telemetry.ServeHTTP(w, r)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func (d *Daemon) handleEvent(w http.ResponseWriter, r *http.Request) {
	var body session.Doc
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		status := http.StatusBadRequest
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, err.Error(), status)
		return
	}
	if body == nil {
		http.Error(w, "event must be a JSON object", http.StatusBadRequest)
		return
	}
	// Store calls outlive the request: a client that hangs up must not turn a
	// committed write into a WAL duplicate. A rejected insert is in the WAL
	// (and logged) by the time Handle returns, so the hook is answered ok.
	tr, err := d.ingest.Handle(context.WithoutCancel(r.Context()), body)
	if tr.SessionID != "" {
		untold := errors.Is(err, errTranscriptUntold) || errors.Is(err, errCodexUntold)
		switch {
		case d.codexEvent(body, tr.SessionID): // the watch has its files
		case !untold:
			d.trackSession(tr.SessionID, tr.TranscriptPath)
		case d.transcripts != nil:
			d.transcripts.tailLater(body, tr.SessionID, tr.TranscriptPath, errors.Is(err, errCodexUntold))
		}
		if tr.Event != nil && tr.Event.Kind == agenthook.KindSessionEnd && d.opts.OTel != nil {
			d.exportTrace(tr.SessionID)
		}
	}
	d.noteEvent(tr.Event)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// handlePublish answers POST PathPublish: the events a local writer outside
// the daemon (the stdio MCP tools, the session commands) published after
// writing to the store itself, republished to the daemon's hub without
// storing anything. Socket or loopback clients only (like /event), never
// with an Origin, which the handler refused already, and with the
// publish-only token
// (PublishTokenPath), so another user of the host cannot inject events into
// the daemon's stream and a writer never holds the token that reads it. The whole body is checked before
// anything is published: each event routed to the daemon's own account by
// events.Forwarded, its project a valid slug and its session one path
// element.
func (d *Daemon) handlePublish(w http.ResponseWriter, r *http.Request, socket bool) {
	if !socket && !loopback(r) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden", "the daemon's publish route answers loopback clients only")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		httpapi.WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
		return
	}
	if !d.events.publisher(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, events.MaxPublishBytes)
	var body events.PublishRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			httpapi.WriteError(w, http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("request body exceeds %d bytes", events.MaxPublishBytes))
			return
		}
		httpapi.WriteError(w, http.StatusBadRequest, service.KindBadRequest, "the body must be {\"events\": [CloudEvent…]}: "+err.Error())
		return
	}
	if body.Events == nil {
		httpapi.WriteError(w, http.StatusBadRequest, service.KindBadRequest, "the body must be {\"events\": [CloudEvent…]}")
		return
	}
	out := make([]events.CloudEvent, 0, len(body.Events))
	for i, posted := range body.Events {
		ev, err := events.Forwarded(posted, d.opts.AccountID)
		switch {
		case err != nil:
		case ev.Project != "" && !projects.ValidSlug(ev.Project):
			err = errors.New("invalid cluedproject")
		case ev.Session != "" && (!filepath.IsLocal(ev.Session) || filepath.Base(ev.Session) != ev.Session):
			err = errors.New("invalid cluedsession")
		}
		if err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, service.KindBadRequest, fmt.Sprintf("event %d: %v", i, err))
			return
		}
		out = append(out, ev)
	}
	for _, ev := range out {
		d.opts.Events.Publish(ev)
	}
	httpapi.WriteResult(w, http.StatusOK, map[string]any{"published": len(out)})
}

// exportTrace sends the session's trace in the background; a collector that
// is down costs a line in the log, never a hook.
func (d *Daemon) exportTrace(sessionID string) {
	delay := d.opts.OTelDelay
	if delay <= 0 {
		delay = defaultOTelDelay
	}
	d.bg.Add(1)
	go func() {
		defer d.bg.Done()
		select {
		case <-time.After(delay):
		case <-d.ctx.Done():
			return
		}
		if d.hasLeft(sessionID) { // its end waited, and was told meanwhile
			return
		}
		ctx, cancel := context.WithTimeout(d.ctx, 30*time.Second)
		defer cancel()
		sent, err := d.opts.OTel.ExportSession(ctx, d.opts.Store, d.opts.AccountID, sessionID)
		if err != nil {
			d.log.Warn("OpenTelemetry export failed", "session", sessionID, "error", err)
			return
		}
		d.log.Info("OpenTelemetry trace sent", "session", sessionID, "trace", sent.Trace, "spans", sent.Spans)
	}()
}

func (d *Daemon) appendWAL(ev session.Doc) error {
	return d.ingest.AppendWAL(ev)
}

func (d *Daemon) flushWAL(ctx context.Context) {
	if err := d.ingest.FlushWAL(ctx); err != nil {
		d.log.Warn("WAL flush failed", "err", err)
	}
	if d.transcripts != nil {
		d.transcripts.tailTold() // now that the events that waited are stored
	}
}

// trackSession starts capturing a session's transcript and artifacts the
// first time the daemon sees it.
func (d *Daemon) trackSession(sessionID, transcriptPath string) {
	// Both checks are spelled out here (rather than behind helpers) so the
	// values that reach the file system are visibly validated at the point of
	// use: a session id must be a single local path element, and a transcript
	// must be an absolute path under the projects directory. The ingest
	// service has already warned about an unsafe session id.
	if !filepath.IsLocal(sessionID) || filepath.Base(sessionID) != sessionID {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	if _, seen := d.tracked[sessionID]; seen {
		return
	}
	d.tracked[sessionID] = struct{}{}
	if transcriptPath == "" {
		return
	}
	// Clean resolves any ".." segments, so a prefix check against the
	// projects directory is enough to keep the tailed path inside it.
	path := filepath.Clean(transcriptPath) // as transcriptFile has it
	if !filepath.IsAbs(path) || !strings.HasPrefix(path, projectsPrefix(d.opts.Config.ProjectsDir)) {
		d.log.Warn("transcript_path is outside the projects directory; not tailed", "session_id", sessionID, "transcript_path", transcriptPath)
		return
	}
	d.stops = append(d.stops, d.tailTranscript(sessionID, path))
	sessionDir := filepath.Join(filepath.Dir(path), sessionID)
	fileHistory := filepath.Join(d.opts.Config.FileHistoryDir, sessionID)
	d.stops = append(d.stops, tail.WatchArtifacts(sessionID, sessionDir, fileHistory, d.opts.AccountID, &d.opts.Host, d.opts.Store, d.opts.Tail))
}

// projectsPrefix is the cleaned projects directory with a trailing separator,
// so that a sibling such as "<root>-evil" does not match. An empty root yields
// a prefix no absolute path has.
func projectsPrefix(root string) string {
	if root == "" {
		return "\x00"
	}
	root = filepath.Clean(root)
	if strings.HasSuffix(root, string(filepath.Separator)) {
		return root
	}
	return root + string(filepath.Separator)
}

// background runs fn on a tracked goroutine unless the daemon is shutting down.
func (d *Daemon) background(fn func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	d.bg.Add(1)
	go func() {
		defer d.bg.Done()
		fn()
	}()
}

// tailTranscript stores each transcript line under {session_id, seq}, so a
// restart or backfill that sees the same lines does not duplicate them.
func (d *Daemon) tailTranscript(sessionID, path string) (stop func()) {
	seq := 0
	model := "" // the model the lines last named, so each change is recorded once
	meta := &sidecar.Tracker{}
	return tail.TailFile(path, func(raw string) {
		if seq == 0 {
			// A title is written once, and only a stored session takes it.
			d.ingest.AwaitStored(d.ctx, sessionID)
		}
		var line any
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			line = map[string]any{"raw": raw}
		}
		lines := []session.TranscriptLine{{
			SessionID: sessionID, Seq: seq, Line: line, AccountID: d.opts.AccountID, Host: &d.opts.Host,
		}}
		tooLarge, err := linebatch.Refused(d.opts.Store.UpsertTranscriptLines(d.ctx, lines))
		if len(tooLarge) > 0 {
			d.log.Warn("transcript line too large to store, nested too deep or with a key the store does not take; skipped", "session_id", sessionID, "seq", seq)
		}
		seq++
		if err != nil && d.ctx.Err() == nil {
			d.log.Error("store transcript line failed", "session_id", sessionID, "err", err)
		}
		if err != nil {
			return
		}
		if model, err = modeltrack.Lines(d.ctx, d.opts.Store, d.opts.AccountID, lines, model); err != nil && d.ctx.Err() == nil {
			d.log.Error("record session model failed", "session_id", sessionID, "err", err)
		}
		if err := meta.Lines(d.ctx, d.opts.Store, d.opts.AccountID, sessionID, lines); err != nil && d.ctx.Err() == nil {
			d.log.Error("record session metadata failed", "session_id", sessionID, "err", err)
		}
	}, d.opts.Tail)
}

// retryListen tries addr again every Options.TCPRetry until it binds or
// ctx ends; once bound it stores TCPListening in state (reported on GET
// /health), logs back (failed tries are not logged: the warning Run gave
// stands for them) and serves there, sending serve's result to serveErr.
// A bind that races Run's shutdown is harmless: Serve on a shut-down
// server closes the listener and returns http.ErrServerClosed.
func (d *Daemon) retryListen(ctx context.Context, addr string, state *atomic.Value, back string, serve func(net.Listener) error, serveErr chan<- error) {
	ticker := time.NewTicker(d.opts.TCPRetry)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			continue
		}
		state.Store(daemonsock.TCPListening)
		d.log.Info(back, "addr", addr)
		serveErr <- serve(ln)
		return
	}
}

// openOTLP makes the OTLP receiver ready (Options.OTLPAddr): its
// certificate, then its address. It returns the certificate source (nil
// when the receiver is off) and the listener (nil when another process
// holds the address: the caller retries), and records the state for GET
// /health. Neither failure is an error: capture goes on.
func (d *Daemon) openOTLP() (*otlptls.Source, net.Listener) {
	src, err := otlptls.NewSource(d.opts.OTLPCertDir, d.now)
	if err != nil {
		d.otlpState.Store(daemonsock.OTLPOff)
		d.log.Error("Claude Code's OTLP receiver is off: its certificate could not be made ready", "dir", d.opts.OTLPCertDir, "err", err)
		return nil, nil
	}
	ln, err := net.Listen("tcp", d.opts.OTLPAddr)
	if err != nil {
		d.otlpState.Store(daemonsock.TCPUnavailable)
		d.log.Warn("the daemon's OTLP receiver address is not available (another process may hold it; it cannot read Claude Code's export without the clued key): Claude Code's OTLP export is off until it is free (tried again periodically)", "addr", d.opts.OTLPAddr, "retry", d.opts.TCPRetry, "err", err)
		return src, nil
	}
	d.otlpState.Store(daemonsock.TCPListening)
	return src, ln
}

// shutdown stops every tailer, watcher and background goroutine. It is idempotent.
func (d *Daemon) shutdown() {
	d.mu.Lock()
	d.closed = true
	stops := d.stops
	d.stops = nil
	d.mu.Unlock()
	d.cancel()
	if d.events != nil {
		d.events.end()
	}
	for _, stop := range stops {
		stop()
	}
	d.bg.Wait()
}

// Run serves until ctx ends: it flushes the WAL (now and periodically), runs
// the enrichment loop and the HTTP servers, then stops everything it
// started. It returns an error before listening when Options.Events is set
// and its token file could not be made ready.
//
// With Options.Socket the socket comes first (openSocket): its one-daemon
// lock makes a second daemon return an error wrapping ErrAddrInUse, and a
// socket that cannot be made ready is an error with nothing served. Then
// addr: when another process holds it, the daemon logs a warning, reports
// TCPUnavailable on GET /health and serves the socket alone, so a process
// squatting the port never stops capture, and tries addr again every
// Options.TCPRetry until it binds (retryTCP). Without a socket, addr
// already bound is ErrAddrInUse.
func (d *Daemon) Run(ctx context.Context, addr string) error {
	if d.events != nil && d.events.tokenErr != nil {
		return d.events.tokenErr
	}
	var sockLn net.Listener
	if d.opts.Socket != "" {
		// openSocket runs first, before any goroutine of the daemon's:
		// bindPrivate sets the process's umask for the bind, which is safe
		// only while nothing else creates files or starts commands.
		var release func()
		var err error
		if sockLn, release, err = d.openSocket(ctx, d.opts.Socket); err != nil {
			if ctx.Err() != nil {
				return nil // stopped while waiting for an old daemon's lock
			}
			return err
		}
		// Released after the listener is closed (deferred calls run last
		// in, first out; the servers' shutdown closes the listener).
		defer release()
	}
	ln, err := net.Listen("tcp", addr)
	switch {
	case err == nil:
		d.tcpState.Store(daemonsock.TCPListening)
	case sockLn != nil:
		d.tcpState.Store(daemonsock.TCPUnavailable)
		d.log.Warn("the daemon's TCP address is not available (another process may hold it): capture continues on the socket; Claude Code's OTLP export and the editors' event routes are off until it is free (tried again periodically)", "addr", addr, "socket", d.opts.Socket, "retry", d.opts.TCPRetry, "err", err)
		ln = nil
	case errors.Is(err, syscall.EADDRINUSE):
		return fmt.Errorf("%w: %s", ErrAddrInUse, addr)
	default:
		return err
	}
	var otlpSrc *otlptls.Source
	var otlpLn net.Listener
	if d.opts.OTLPAddr != "" {
		otlpSrc, otlpLn = d.openOTLP()
	}
	stopCodex := d.watchCodexRoot()
	d.mu.Lock()
	d.stops = append(d.stops, stopCodex)
	d.mu.Unlock()

	var loops sync.WaitGroup
	if d.opts.CleanOrigins != nil {
		loops.Add(1)
		go func() {
			defer loops.Done()
			if err := d.opts.CleanOrigins(ctx); err != nil && ctx.Err() == nil {
				d.log.Warn("logins in stored repository addresses were not all taken out; the next start tries again", "err", err)
			}
		}()
	}
	if d.opts.Warm != nil {
		loops.Add(1)
		go func() {
			defer loops.Done()
			d.warmLoop(ctx)
		}()
	}
	if d.opts.Adapters != nil && !d.opts.Config.Remote() {
		loops.Add(1)
		filler := &agentstore.Filler{Store: d.opts.Store, Adapters: d.opts.Adapters, Logger: d.log}
		go func() {
			defer loops.Done()
			filler.Run(ctx)
		}()
	}
	if c := exclusion.NewCleaner(d.opts.Config, d.opts.Config.Dir()); c != nil {
		loops.Add(1)
		go func() {
			defer loops.Done()
			d.cleanMarkers(ctx, c)
		}()
	}
	loops.Add(2)
	go func() {
		defer loops.Done()
		// The first replay runs beside the servers, for as long as it takes:
		// a hook that is not answered in two seconds buffers its event, which
		// is then stored twice. It comes after the listening (the lock, or the
		// port without a socket), so that a second daemon that will not run
		// replays nothing.
		d.flushWAL(ctx)
		ticker := time.NewTicker(d.opts.WALFlushInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				d.flushWAL(ctx)
			}
		}
	}()
	go func() {
		defer loops.Done()
		enrich.Loop(ctx, d.opts.Store, d.opts.Enrichers, d.opts.EnrichInterval, d.log)
	}()

	srv := &http.Server{Handler: d.Handler(), ReadHeaderTimeout: readHeaderTimeout}
	if d.events != nil {
		// Event streams never go idle: Shutdown ends them first rather than
		// wait for them (it does not track the hijacked WebSockets at all).
		srv.RegisterOnShutdown(d.events.end)
	}
	serveErr := make(chan error, 3)
	if ln != nil {
		go func() { serveErr <- srv.Serve(ln) }()
	} else if sockLn != nil {
		loops.Add(1)
		go func() {
			defer loops.Done()
			d.retryListen(ctx, addr, &d.tcpState, "the daemon's TCP address is listening again: the editors' event routes are back", srv.Serve, serveErr)
		}()
	}
	var otlpSrv *http.Server
	if otlpSrc != nil {
		otlpSrv = &http.Server{
			Handler: d.OTLPHandler(), TLSConfig: otlpSrc.TLSConfig(), ReadHeaderTimeout: readHeaderTimeout,
			// Failed handshakes (a client that does not trust the clued
			// CA) are not worth the daemon log.
			ErrorLog: slog.NewLogLogger(d.log.Handler(), slog.LevelDebug),
		}
		serveTLS := func(l net.Listener) error { return otlpSrv.ServeTLS(l, "", "") }
		if otlpLn != nil {
			go func() { serveErr <- serveTLS(otlpLn) }()
		} else {
			loops.Add(1)
			go func() {
				defer loops.Done()
				d.retryListen(ctx, d.opts.OTLPAddr, &d.otlpState, "the daemon's OTLP receiver is listening again: Claude Code's OTLP export is back", serveTLS, serveErr)
			}()
		}
	}
	var sockSrv *http.Server
	if sockLn != nil {
		sockSrv = &http.Server{Handler: d.SocketHandler(), ReadHeaderTimeout: readHeaderTimeout}
		if d.events != nil {
			sockSrv.RegisterOnShutdown(d.events.end)
		}
		go func() { serveErr <- sockSrv.Serve(sockLn) }()
	}

	var result error
	select {
	case <-ctx.Done():
	case result = <-serveErr:
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if sockSrv != nil {
		// Closing the listener removes the socket file.
		if err := sockSrv.Shutdown(shutCtx); err != nil && result == nil {
			result = err
		}
	}
	if err := srv.Shutdown(shutCtx); err != nil && result == nil {
		result = err
	}
	if otlpSrv != nil {
		if err := otlpSrv.Shutdown(shutCtx); err != nil && result == nil {
			result = err
		}
	}
	d.shutdown()
	loops.Wait()
	if result != nil && !errors.Is(result, http.ErrServerClosed) {
		return result
	}
	return nil
}
