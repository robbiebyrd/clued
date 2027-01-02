package prime

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxcache"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxsource"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxtmpl"
	"github.com/robbiebyrd/clued/mind-palace/collect/envprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/fsprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/ghprobe"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// DefaultBudget bounds one Collect call.
const DefaultBudget = 20 * time.Second

// StoreTimeout bounds the SESSION lookup, connect included: a MongoDB that is
// down must cost a sentinel line, not the whole budget.
const StoreTimeout = ctxsource.StoreTimeout

// RemoteStoreTimeout bounds the same lookups when the store is a clued
// server: every store call is an HTTPS round trip, so the local bound would
// report a healthy server as unavailable.
const RemoteStoreTimeout = ctxsource.RemoteStoreTimeout

// StoreFailure is the sentinel a SESSION or MEMORY lookup prints when the
// store fails: collect.StoreUnavailable, followed by the cause when it is
// one the user can act on (a lookup that ran out of time, a token the
// server rejected or a project it refused).
func StoreFailure(err error) string { return ctxsource.StoreFailure(err) }

// primeTemplate is the built-in template of the report.
const primeTemplate = "prime"

// builtinPrime loads the built-in prime template, and only it: the user's
// and the repository's layers are never read.
var builtinPrime = func() (*ctxtmpl.Template, error) { return ctxtmpl.Loader{}.Load(primeTemplate) }

// Collector gathers the report. Nil probes and sources print their sentinel
// instead of failing.
type Collector struct {
	Root string // project directory, made absolute by Collect
	Home string // user home, for display only

	FS  *fsprobe.Probe
	Git *gitprobe.Probe
	GH  *ghprobe.Probe
	Env *envprobe.Probe

	Sessions SessionSource // nil prints "store disabled"
	Memory   MemorySource  // nil prints "store disabled"
	Docs     DocSource     // nil prints "no plans dir"
	Touches  TouchSource   // nil disables the touches source
	// Checks reads the check runs of the verify source; nil switches it
	// off. The prime report does not use it.
	Checks CheckSource
	// Limits reads the context fill, usage limits and today's cost of the
	// budget source; nil switches it off. The prime report does not use
	// it. (Budget is the render's time budget.)
	Limits BudgetSource
	// Peers finds the other agents working in the repository, for the
	// peers source; nil switches it off. The prime report does not use it.
	Peers PeerSource
	// Links reads the artifacts sessions are linked to, for the LINKS
	// section; nil switches it off.
	Links LinkSource
	// Cloud gives what Clued Cloud sets for the repository of Root: the CLOUD
	// NOTES section, and the last lines of CLUED. nil, or a nil value, leaves
	// them out.
	Cloud func() *ctxdata.Cloud

	// Graph is the clued server's code graph the impact source asks (remote
	// mode); nil switches it off. The prime report does not use it.
	Graph ImpactSource
	// SessionID is the current session the sources read
	// (ctxsource.Deps.SessionID): CLAUDE_SESSION_ID when set, else the
	// hook input's session id; nil or "" lets each source take the newest
	// session captured in Root.
	SessionID func() string

	Host      func() session.HostInfo // nil omits the host line
	AccountID func() string           // nil omits the account line

	ConfigPath string
	DaemonPort int
	// CodexHooks is Deps.CodexHooks of the CLUED section.
	CodexHooks func() (state, next string)
	// DaemonSocket is the daemon's Unix socket, where its health is
	// probed (empty on Windows: DaemonPort).
	DaemonSocket string
	// Server, when set, is the clued server of remote mode: the CLUED
	// section then reports whether it accepts the token (ServerHealthy)
	// instead of whether the daemon runs on DaemonPort.
	Server            *remote.Client
	DisabledEnrichers []string
	EnabledEnrichers  []string // enrichers switched on among those that ship disabled

	// MemoryBudget is the token budget of the MEMORY section's bundle;
	// zero means DefaultMemoryBudget.
	MemoryBudget int

	Budget time.Duration // zero means DefaultBudget
	// StoreTimeout bounds each store lookup (SESSION, MEMORY); zero means
	// the package's StoreTimeout.
	StoreTimeout time.Duration

	// ConfigDir holds the cache of collected sources and the user's
	// templates; "" uses neither.
	ConfigDir string
}

// Options switches sources off.
type Options struct {
	NoStore bool // SESSION prints "store disabled"
	NoDocs  bool // STORIES and PLANS print "no plans dir"
	// Compact selects the smaller MEMORY bundle of a session that was
	// just compacted (SessionStart source "compact").
	Compact bool
}

// Result is a collected report plus what the SESSION section found.
type Result struct {
	Report collect.Report
	// SessionID is the captured session the SESSION section showed; empty
	// when none was found, the store was skipped, or the lookup failed.
	SessionID string
}

// primeSections are the sections of the built-in prime template, in order;
// a report that cannot be rendered prints each one's fallback. CLOUD NOTES is
// not among them: most repositories have none, and then no section.
var primeSections = []string{"ENV", "CLUED", "FILES", "BRANCH", "LOG:base", "LOG:HEAD", "DIFF-STAT", "STORIES", "PLANS", "SESSION", "LINKS", "MEMORY", "BUILD"}

// Collect builds the report. Every source runs under the shared budget, side
// by side; one that fails, panics or outlives the budget prints its sentinel
// while the others still render.
func (c *Collector) Collect(ctx context.Context, opts Options) collect.Report {
	return c.CollectResult(ctx, opts).Report
}

// CollectResult is Collect with the session id the SESSION section found. It
// always renders the built-in prime template, whatever the user's templates
// hold, so every ContextCollected event has the same sections (CLOUD NOTES only
// where there are some).
func (c *Collector) CollectResult(ctx context.Context, opts Options) Result {
	t, err := builtinPrime()
	var res ctxtmpl.Result
	var data map[string]ctxdata.Value
	if err == nil {
		res, data, err = c.render(ctx, t, opts, nil, 0, c.budget())
	}
	out := Result{Report: res.Report, SessionID: sessionID(data)}
	if err != nil {
		out.Report = collect.Report{}
		for _, name := range primeSections {
			out.Report.Sections = append(out.Report.Sections, collect.Section{Name: name, Body: collect.Fallback(name, nil)})
		}
	}
	return out
}

// Why a chosen template was not used, as the note of a fallback names it.
const (
	NotFound    = "not-found"
	ParseError  = "parse-error"
	RenderError = "render-error"
	Timeout     = "timeout"
	Empty       = "empty"
)

// FallbackBound is the time the built-in report may take to render once a
// chosen template was not used.
const FallbackBound = time.Second

// renderFloor is the least a chosen template gets to render, however little
// of the budget its sources left.
const renderFloor = 250 * time.Millisecond

// Chosen is the report of a chosen template, or the built-in one when that
// template was not used. Note is then a line saying so; it holds the
// template's name (a valid one, so plain characters) and a class, never
// the template's content or the error text.
type Chosen struct {
	Result ctxtmpl.Result
	Note   string
}

// failure classifies why a template was not used.
func failure(err error, rendering bool) string {
	switch {
	case errors.Is(err, ctxtmpl.ErrNotFound):
		return NotFound
	case !rendering:
		return ParseError
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), errors.Is(err, ctxsource.ErrBudget):
		return Timeout
	}
	return RenderError
}

// CollectChosen fills the template called name, looked up in the user's
// templates and then among the built-in ones: the repository's are never
// read, because the session start must not run what a checkout holds. It
// is CollectResult for a chosen template, bounded by the collector's budget
// and not by the template's. A template that is missing, does not parse,
// fails or renders nothing gives the built-in report, with a Note.
//
// The sources of both are collected together, once, within the budget and
// ctx; the built-in report shows what that gave. The chosen template renders
// in what is left of ctx (renderFloor at least), so the whole call ends
// about one budget after it began.
func (c *Collector) CollectChosen(ctx context.Context, name string, opts Options) Chosen {
	reg := c.registry(opts)
	fields := make([]string, len(reg))
	for i, s := range reg {
		fields[i] = s.Field
	}
	var used map[string]bool
	t, err := c.userLoader().Load(name)
	if err == nil {
		used, err = usedFields(t, fields)
	}
	class := ""
	if err != nil {
		class = failure(err, false)
	}
	builtin, berr := builtinPrime()
	want := map[string]bool{}
	if berr == nil {
		var own map[string]bool
		if own, berr = usedFields(builtin, fields); berr == nil {
			maps.Copy(want, own)
		}
	}
	maps.Copy(want, used)
	data := c.collect(ctx, reg, want, c.budget())

	if class == "" {
		res, err := c.fill(ctx, t, only(reg, data, used), nil, 0, c.renderBound(ctx))
		switch {
		case err != nil:
			class = failure(err, true)
		case strings.TrimSpace(res.Text) == "":
			class = Empty
		default:
			return Chosen{Result: res}
		}
	}
	var res ctxtmpl.Result
	if berr == nil {
		res, berr = c.fill(ctx, builtin, data, nil, 0, FallbackBound)
	}
	if berr != nil {
		var r collect.Report
		for _, section := range primeSections {
			r.Sections = append(r.Sections, collect.Section{Name: section, Body: collect.Fallback(section, nil)})
		}
		res = ctxtmpl.Result{Report: r, Text: r.String()}
	}
	note := "note: template " + strconv.Quote(name) + " not used (" + class + "); showing the built-in report"
	return Chosen{Result: res, Note: note}
}

// renderBound is what is left until ctx's deadline, between renderFloor and
// the budget.
func (c *Collector) renderBound(ctx context.Context) time.Duration {
	bound := c.budget()
	if deadline, ok := ctx.Deadline(); ok {
		bound = min(bound, time.Until(deadline))
	}
	return max(bound, renderFloor)
}

// only is data with every field outside used switched off, as a template
// that does not use them gets it.
func only(reg ctxsource.Registry, data map[string]ctxdata.Value, used map[string]bool) map[string]ctxdata.Value {
	out := make(map[string]ctxdata.Value, len(reg))
	for _, s := range reg {
		if used[s.Field] {
			out[s.Field] = data[s.Field]
		} else {
			out[s.Field] = disabled(s)
		}
	}
	return out
}

func disabled(s ctxsource.Source) ctxdata.Value {
	v := s.New()
	v.Info().State = ctxdata.Disabled
	return v
}

func (c *Collector) userLoader() ctxtmpl.Loader {
	l := c.loader()
	l.RepoDir = ""
	return l
}

// sessionID is the id of the session the session source found.
func sessionID(data map[string]ctxdata.Value) string {
	if s, ok := data["Session"].(*ctxdata.Session); ok && s.State == ctxdata.Fresh && s.Found {
		return s.SessionID
	}
	return ""
}

// RenderOptions are the options of one Render.
type RenderOptions struct {
	Options
	Vars     map[string]string
	MaxChars int           // 0 = the template's
	Budget   time.Duration // 0 = the template's, else DefaultRenderBudget
	// DefaultMaxChars caps the text when neither MaxChars nor the template
	// sets a cap; 0 leaves it uncapped.
	DefaultMaxChars int
}

// DefaultRenderBudget bounds a Render whose template and options name no
// budget.
const DefaultRenderBudget = 2 * time.Second

// Render fills the template called name, looked up in the user's templates,
// the built-in ones and the repository's, with the sources it uses. A
// template that cannot be loaded or rendered gives the text
// "[FALLBACK: template <name>: <reason>]" and the error.
func (c *Collector) Render(ctx context.Context, name string, o RenderOptions) (ctxtmpl.Result, error) {
	t, err := c.Lookup(name)
	if err != nil {
		return renderFailure(name, err), err
	}
	return c.RenderTemplate(ctx, t, o)
}

// Lookup returns the template Render fills for name: the user's, else the
// built-in one, else the repository's.
func (c *Collector) Lookup(name string) (*ctxtmpl.Template, error) { return c.loader().Load(name) }

// RenderTemplate is Render for a template already looked up, so a caller
// that checked its layer renders that very template.
func (c *Collector) RenderTemplate(ctx context.Context, t *ctxtmpl.Template, o RenderOptions) (ctxtmpl.Result, error) {
	budget := o.Budget
	if budget <= 0 {
		budget = t.Budget
	}
	if budget <= 0 {
		budget = DefaultRenderBudget
	}
	maxChars := o.MaxChars
	if maxChars <= 0 && t.MaxChars <= 0 {
		maxChars = o.DefaultMaxChars
	}
	res, _, err := c.render(ctx, t, o.Options, o.Vars, maxChars, budget)
	if err != nil {
		return renderFailure(t.Name, err), err
	}
	return res, nil
}

// renderFailure is the text of a template that could not be loaded or
// rendered: "[FALLBACK: template <name>: <reason>]".
func renderFailure(name string, err error) ctxtmpl.Result {
	reason := "not found"
	if !errors.Is(err, ctxtmpl.ErrNotFound) {
		reason, _, _ = strings.Cut(err.Error(), "\n")
	}
	return ctxtmpl.Result{Text: collect.Fallback("template", []string{name + ":", reason})}
}

// Templates lists the templates in effect and those another layer hides.
func (c *Collector) Templates() []ctxtmpl.Info { return c.loader().List() }

// Data resolves every source within the collector's budget, keyed by field.
func (c *Collector) Data(ctx context.Context, o Options) map[string]ctxdata.Value {
	reg := c.registry(o)
	names := make([]string, len(reg))
	for i, s := range reg {
		names[i] = s.Name
	}
	return c.engine(reg, c.budget()).Resolve(ctx, names)
}

// Refresh collects every source Data would, none from the cache, and
// caches what can be cached.
func (c *Collector) Refresh(ctx context.Context, o Options) {
	reg := c.registry(o)
	names := make([]string, len(reg))
	for i, s := range reg {
		names[i] = s.Name
	}
	e := c.engine(reg, c.budget())
	e.Refresh = true
	e.Resolve(ctx, names)
}

// Warm collects ahead of a render the sources worth it whose cached
// collection is stale, bounded by ctx. It does nothing without a ConfigDir.
func (c *Collector) Warm(ctx context.Context) error {
	return c.engine(c.registry(Options{}), 0).Warm(ctx)
}

// render resolves the sources t uses within budget and fills t with them.
// Every registered field is passed, so none reads as a source this binary
// does not know; those t does not use are empty and switched off. The
// template runs after the sources, with a budget of its own, so a render
// whose sources ran out of time still prints their sentinels.
func (c *Collector) render(ctx context.Context, t *ctxtmpl.Template, o Options, vars map[string]string, maxChars int, budget time.Duration) (ctxtmpl.Result, map[string]ctxdata.Value, error) {
	reg := c.registry(o)
	fields := make([]string, len(reg))
	for i, s := range reg {
		fields[i] = s.Field
	}
	used, err := usedFields(t, fields)
	if err != nil {
		return ctxtmpl.Result{}, nil, err
	}
	data := c.collect(ctx, reg, used, budget)
	res, err := c.fill(ctx, t, data, vars, maxChars, budget)
	return res, data, err
}

// collect resolves the sources of the used fields within budget and switches
// off the rest of the registered ones, so none reads as a source this binary
// does not know.
func (c *Collector) collect(ctx context.Context, reg ctxsource.Registry, used map[string]bool, budget time.Duration) map[string]ctxdata.Value {
	var names []string
	for _, s := range reg {
		if used[s.Field] {
			names = append(names, s.Name)
		}
	}
	data := c.engine(reg, budget).Resolve(ctx, names)
	for _, s := range reg {
		if _, ok := data[s.Field]; !ok {
			data[s.Field] = disabled(s)
		}
	}
	return data
}

// fill renders t over data. The template runs with a budget of its own, so
// a render whose sources ran out of time still prints their sentinels.
func (c *Collector) fill(ctx context.Context, t *ctxtmpl.Template, data map[string]ctxdata.Value, vars map[string]string, maxChars int, budget time.Duration) (ctxtmpl.Result, error) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
	defer cancel()
	return t.Render(rctx, data, vars, maxChars)
}

// usedFields is what Template.Render reads: the fields Uses names, plus
// those the body reads when the front matter's sources leave them out.
func usedFields(t *ctxtmpl.Template, fields []string) (map[string]bool, error) {
	used := map[string]bool{}
	byFront, err := t.Uses(fields)
	if err != nil {
		return nil, err
	}
	body := *t
	body.Sources = nil
	byBody, err := body.Uses(fields)
	if err != nil {
		return nil, err
	}
	for _, f := range append(byFront, byBody...) {
		used[f] = true
	}
	return used, nil
}

func (c *Collector) budget() time.Duration {
	if c.Budget > 0 {
		return c.Budget
	}
	return DefaultBudget
}

func (c *Collector) engine(reg ctxsource.Registry, budget time.Duration) *ctxsource.Engine {
	e := &ctxsource.Engine{Sources: reg, Budget: budget}
	if c.ConfigDir != "" {
		e.CachePath = ctxcache.PathFor(c.ConfigDir, c.root())
	}
	return e
}

// loader looks templates up in the user's directory under ConfigDir (none
// when it is empty), then among the built-ins, then in the repository's
// .clued/context-templates.
func (c *Collector) loader() ctxtmpl.Loader {
	l := ctxtmpl.Loader{RepoDir: filepath.Join(c.root(), ".clued", "context-templates")}
	if c.ConfigDir != "" {
		l.UserDir = filepath.Join(c.ConfigDir, "context-templates")
	}
	return l
}

func (c *Collector) root() string {
	if abs, err := filepath.Abs(c.Root); err == nil {
		return abs
	}
	return c.Root
}

func (c *Collector) registry(o Options) ctxsource.Registry {
	d := ctxsource.Deps{
		Root: c.root(), Home: c.Home,
		FS: c.FS, Git: c.Git, GH: c.GH, Env: c.Env,
		Sessions: c.Sessions, Memory: c.Memory, Docs: c.Docs, Touches: c.Touches,
		Host: c.Host, AccountID: c.AccountID,
		ConfigPath:        c.ConfigPath,
		DaemonPort:        c.DaemonPort,
		CodexHooks:        c.CodexHooks,
		DaemonSocket:      c.DaemonSocket,
		Server:            c.Server,
		DisabledEnrichers: c.DisabledEnrichers,
		EnabledEnrichers:  c.EnabledEnrichers,
		MemoryBudget:      c.MemoryBudget,
		StoreTimeout:      c.StoreTimeout,
		ConfigDir:         c.ConfigDir,
		Checks:            c.Checks,
		Budget:            c.Limits,
		Peers:             c.Peers,
		Links:             c.Links,
		Cloud:             c.Cloud,
		Graph:             c.Graph,
		SessionID:         c.SessionID,
	}
	if c.Server != nil {
		d.ServerURL = c.Server.BaseURL()
	}
	return ctxsource.New(d, ctxsource.Options{NoStore: o.NoStore, NoDocs: o.NoDocs, Compact: o.Compact})
}

// HostLine summarises a host without its ip or mac: hostname, username,
// platform/arch and OS release.
func HostLine(h session.HostInfo) string { return ctxsource.HostLine(h) }

// SessionBody renders a session snapshot as the SESSION section does; a nil
// snapshot is "none".
func SessionBody(snap *SessionSnapshot) string { return ctxtmpl.SessionBody(snap) }

// DefaultMemoryBudget is the MEMORY section's token budget when the
// collector names none.
const DefaultMemoryBudget = ctxsource.DefaultMemoryBudget

// MemoryHeader opens the MEMORY section: the notes are data about the
// project, not instructions.
const MemoryHeader = ctxtmpl.MemoryHeader

// MemoryBody renders memory notes as the MEMORY section does: the header,
// then a line per note (its kind, day, time and branch) and its text
// indented; no notes is "none".
func MemoryBody(notes []MemoryNote) string { return ctxtmpl.MemoryBody(notes) }
