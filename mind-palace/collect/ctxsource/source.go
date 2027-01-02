// Package ctxsource is the registry of context sources: for each kind of
// context (the environment, the git state, the pull request, the plans, ...)
// how to collect it, and the freshness rule that says when a cached
// collection may be used again. The registry only describes sources; the
// engine decides which of them run.
package ctxsource

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/code/remotecode"
	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/envprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/fsprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/ghprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server/codeapi"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// StoreTimeout bounds the SESSION lookup, connect included: a MongoDB that is
// down must cost a sentinel line, not the whole budget.
const StoreTimeout = 2 * time.Second * timescale.Factor

// RemoteStoreTimeout bounds the same lookups when the store is a clued
// server: every store call is an HTTPS round trip, so the local bound would
// report a healthy server as unavailable.
const RemoteStoreTimeout = 6 * time.Second * timescale.Factor

// DefaultMemoryBudget is the MEMORY section's token budget when the deps
// name none.
const DefaultMemoryBudget = 1500

// ErrBudget is the error the engine gives a source whose collection the
// render budget cut short.
var ErrBudget = errors.New("render budget exhausted")

// ErrPanic is the error the engine gives a source whose collection panicked.
var ErrPanic = errors.New("panic")

// StoreFailure is the sentinel a SESSION or MEMORY lookup prints when the
// store fails: collect.StoreUnavailable, followed by the cause when it is
// one the user can act on (a lookup that ran out of time, a token the
// server rejected or a project it refused).
func StoreFailure(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return collect.StoreUnavailable + " (timeout)"
	case errors.Is(err, remote.ErrUnauthorized):
		return collect.StoreUnavailable + " (unauthorized)"
	case errors.Is(err, remote.ErrForbidden):
		return collect.StoreUnavailable + " (forbidden)"
	}
	return collect.StoreUnavailable
}

// HostLine summarises a host without its ip or mac: hostname, username,
// platform/arch and OS release.
func HostLine(h session.HostInfo) string {
	return fmt.Sprintf("%s %s %s/%s %s", orNone(h.Hostname), orNone(h.Username), h.Platform, h.Arch, orNone(h.OSRelease))
}

func orNone(s string) string {
	if s == "" {
		return collect.None
	}
	return s
}

// SessionSource looks up captured sessions. Current returns nil, nil when no
// session was captured for cwd.
type SessionSource interface {
	Current(ctx context.Context, cwd string) (*ctxdata.SessionSnapshot, error)
}

// MemorySource reads the memory bundle of a working directory's project:
// the notes to inject, in order, within budgetTokens (estimated at four
// characters a token), the smaller bundle after a compaction when compact
// is set. It returns an empty slice when the project has no memory.
type MemorySource interface {
	Bundle(ctx context.Context, cwd string, budgetTokens int, compact bool) ([]ctxdata.MemoryNote, error)
}

// TouchSource finds the captured sessions that edited a branch's files. It
// is a port of its own, not a SessionSource method, so fakes of
// SessionSource keep compiling. Touches returns the sessions of cwd's git
// origin, in any worktree, that touched any of paths (relative to the
// repository root) after since, the most recent first; an empty slice when
// cwd has no origin.
type TouchSource interface {
	Touches(ctx context.Context, cwd string, paths []string, since time.Time) ([]ctxdata.Touch, error)
}

// ErrNoDocs is what a DocSource that opens the project's documents on first
// use returns when the project has none, or they cannot be opened: the
// sources then answer as they do without a DocSource.
var ErrNoDocs = errors.New("the project has no plans or stories")

// DocSource reads the plans and stories mind-palace holds for a project.
type DocSource interface {
	// ActiveStories lists stories in pending, ready or in_progress status, by id.
	ActiveStories(ctx context.Context) ([]ctxdata.DocSummary, error)
	// ActivePlans lists in_progress plans first, then ready ones, each by id.
	ActivePlans(ctx context.Context) ([]ctxdata.DocSummary, error)
	// PlanContent returns the Markdown content of one plan.
	PlanContent(ctx context.Context, id string) (string, error)
}

// DocLookup finds plans and stories by id. It is optional: the changes
// source asks the Deps.Docs value for it by type assertion, so a DocSource
// without it still serves the STORIES and PLANS sections.
type DocLookup interface {
	// Summaries returns the documents of kind ("plan" or "story") among
	// ids, in any status, archived included; an id it does not hold is left
	// out.
	Summaries(ctx context.Context, kind string, ids []string) ([]ctxdata.DocSummary, error)
}

// CheckSource reads the build and test checks the captured sessions ran.
// It is optional and separate from SessionSource, so a session source
// without it still serves the SESSION section; nil switches the verify
// source off.
type CheckSource interface {
	// Checks returns the newest run of each check the sessions whose
	// working directory is exactly one of dirs ran in the last since,
	// newest first, and the files those sessions edited after the oldest
	// of them, newest first. dirs[0] is the tree a run's cd may not leave.
	Checks(ctx context.Context, dirs []string, since time.Duration) ([]ctxdata.CheckRun, []ctxdata.Edit, error)
}

// BudgetSource reads the budget source's numbers. It is optional and
// separate from SessionSource; nil switches the budget source off.
type BudgetSource interface {
	// Budget returns the context fill and cost of the session sessionID
	// (when "", of the newest session captured with cwd as its working
	// directory), the account's usage limits and today's (local) usage.
	// No status-line sample is a value with every Has flag false, not an
	// error.
	Budget(ctx context.Context, cwd, sessionID string) (ctxdata.Budget, error)
}

// PeerSet is what a PeerSource found: the other live agents, the paths
// the current session's main thread wrote or edited in the window (the
// same path rule as a peer's Files), and Self, the session it took as the
// current one ("" when it found none).
type PeerSet struct {
	Self      string
	Items     []ctxdata.Peer
	SelfFiles []string
	// Note says why Items is empty although peers may exist: the store
	// cannot list them (a server without agent events). "" otherwise.
	Note string
}

// PeerSource finds the other agents working in a repository. It is
// optional and separate from SessionSource; nil switches the peers source
// off.
type PeerSource interface {
	// Peers returns the live agents of cwd's git origin seen within the
	// window, other than the main thread of the session self (when "", of
	// the newest session captured with cwd as its working directory), the
	// one seen most recently first. Overlap is left empty. A cwd with no
	// origin has no peers.
	Peers(ctx context.Context, cwd, self string, within time.Duration) (PeerSet, error)
}

// LinkSource reads the artifacts sessions are linked to. It is optional and
// separate from SessionSource; nil switches the links source off.
type LinkSource interface {
	// Links returns the links of the sessions that started on branch in
	// cwd's git origin, and of the session self; without a branch or an
	// origin, those of self and the newest other session of cwd.
	Links(ctx context.Context, cwd, branch, self string) ([]ctxdata.Link, error)
}

// ImpactSource asks the code graph which symbols a set of changed line
// ranges touches and which callers each has outside the changed files
// (graph/impact); *remotecode.Store implements it. It is set only in
// remote mode; nil switches the impact source off.
type ImpactSource interface {
	Impact(ctx context.Context, body codeapi.ImpactBody) (remotecode.ImpactResult, error)
}

var _ ImpactSource = (*remotecode.Store)(nil)

// LazyGraph is an ImpactSource that opens its client on first use, so
// wiring one costs nothing (no git call for the project's slug) when no
// render reads the impact source. A failure to open is that call's error;
// the next call tries again.
func LazyGraph(open func(context.Context) (ImpactSource, error)) ImpactSource {
	return &lazyGraph{open: open}
}

type lazyGraph struct {
	mu    sync.Mutex
	open  func(context.Context) (ImpactSource, error)
	graph ImpactSource
}

func (l *lazyGraph) Impact(ctx context.Context, body codeapi.ImpactBody) (remotecode.ImpactResult, error) {
	l.mu.Lock()
	g := l.graph
	if g == nil {
		var err error
		if g, err = l.open(ctx); err != nil {
			l.mu.Unlock()
			return remotecode.ImpactResult{}, err
		}
		l.graph = g
	}
	l.mu.Unlock()
	return g.Impact(ctx, body)
}

// Rule says when a cached collection of a source may be used again.
type Rule struct {
	// Always: never use the cache; collect on every render.
	Always bool
	// MaxAge bounds the age of a usable cached collection; 0 is no limit.
	MaxAge time.Duration
	// Fingerprint summarises what the collection depends on; a cached
	// collection is usable only while the sum is unchanged. ok == false
	// means the state could not be read with certainty, so the source must
	// be collected. nil means the source has no fingerprint.
	Fingerprint func(ctx context.Context) (sum string, ok bool)
}

// Source is one kind of context.
type Source struct {
	Name, Field string // "git", "Git"
	Warm        bool   // refreshed ahead of a render when the session starts
	Rule        Rule
	Timeout     time.Duration // 0 = the render budget
	// New returns an empty value of the source's type.
	New func() ctxdata.Value
	// Collect gathers the value. A source that is switched off, or has
	// nothing to read here, returns a Disabled value and a nil error; a
	// failure is an error and no value.
	Collect func(ctx context.Context) (ctxdata.Value, error)
	// Sentinel is the text for the source when it could not be collected:
	// err is the failure, or ErrBudget. One source can feed several report
	// sections, and a section may print its own fallback instead (the
	// template prints Fallback("<section>") for LOG and DIFF-STAT when Git
	// is not fresh).
	Sentinel func(err error) string
}

// Registry is the list of sources, in report order.
type Registry []Source

// ByName finds a source by its Name.
func (r Registry) ByName(name string) (Source, bool) {
	for _, s := range r {
		if s.Name == name {
			return s, true
		}
	}
	return Source{}, false
}

// Deps is what the sources read from. A nil probe or port switches its
// source off.
type Deps struct {
	Root string // project directory, made absolute by New
	Home string // user home, for display only

	FS  *fsprobe.Probe
	Git *gitprobe.Probe
	GH  *ghprobe.Probe
	Env *envprobe.Probe

	Sessions SessionSource
	Memory   MemorySource
	Docs     DocSource // a DocLookup too lists the changed documents in Changes
	// Touches finds the sessions that edited the branch; nil disables the
	// touches source.
	Touches TouchSource

	// Checks reads the check runs the verify source shows; nil switches
	// it off.
	Checks CheckSource

	// Budget reads the context fill, usage limits and today's cost the
	// budget source shows; nil switches it off.
	Budget BudgetSource

	// Peers finds the other agents working in the repository the peers
	// source shows; nil switches it off.
	Peers PeerSource
	// Links reads the artifacts sessions are linked to, for the links
	// source; nil switches it off.
	Links LinkSource
	// Cloud gives what Clued Cloud sets for the repository, for the cloud
	// source; nil, or a nil value, switches it off.
	Cloud func() *ctxdata.Cloud
	// Graph is the clued server's code graph, which the impact source
	// asks; nil (local mode) switches it off.
	Graph ImpactSource

	// SessionID is the current session: CLAUDE_SESSION_ID when set, else
	// the session id of the hook input (the prime hook), else "" (`context
	// render` and render_context pass the session the template reads,
	// --session or vars.session, which default to CLAUDE_SESSION_ID). With
	// "" a source that needs it takes the newest session captured in Root.
	// nil is "".
	SessionID func() string

	Host      func() session.HostInfo // nil omits the host
	AccountID func() string           // nil omits the account

	ConfigPath string
	DaemonPort int
	// CodexHooks reports the state of clued's Codex hook entries and the next
	// step; nil or an empty state leaves the CLUED section's codex line out.
	CodexHooks func() (state, next string)
	// DaemonSocket is the daemon's Unix socket (session.Config.SocketPath),
	// where its health is probed; empty on Windows, where DaemonPort is.
	DaemonSocket string
	// Server, when set, is the clued server of remote mode: the CLUED
	// source then reports whether it accepts the token instead of whether
	// the daemon runs on DaemonPort.
	Server            *remote.Client
	DisabledEnrichers []string
	EnabledEnrichers  []string

	// MemoryBudget is the token budget of the memory bundle; zero means
	// DefaultMemoryBudget.
	MemoryBudget int
	// StoreTimeout bounds each store lookup (session, memory); zero means
	// StoreTimeout.
	StoreTimeout time.Duration

	ConfigDir string // the plugin's config directory, where stamps live
	ServerURL string // the clued server's URL; "" in local mode
}

// Options switches sources off.
type Options struct {
	NoStore bool // session, memory and touches are Disabled
	NoDocs  bool // stories and plans are Disabled
	// Compact selects the smaller memory bundle of a session that was just
	// compacted.
	Compact bool
}

func (d Deps) storeTimeout() time.Duration {
	if d.StoreTimeout > 0 {
		return d.StoreTimeout
	}
	return StoreTimeout
}

func (d Deps) memoryBudget() int {
	if d.MemoryBudget > 0 {
		return d.MemoryBudget
	}
	return DefaultMemoryBudget
}

func (d Deps) sessionID() string {
	if d.SessionID == nil {
		return ""
	}
	return d.SessionID()
}

func (d Deps) account() string {
	if d.AccountID == nil {
		return ""
	}
	return d.AccountID()
}
