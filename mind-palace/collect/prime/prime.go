package prime

import (
	"context"
	"errors"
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

	Host      func() session.HostInfo // nil omits the host line
	AccountID func() string           // nil omits the account line

	ConfigPath string
	DaemonPort int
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
// a report that cannot be rendered prints each one's fallback.
var primeSections = []string{"ENV", "CLUED", "FILES", "BRANCH", "LOG:base", "LOG:HEAD", "DIFF-STAT", "STORIES", "PLANS", "SESSION", "MEMORY", "BUILD"}

// Collect builds the report. Every source runs under the shared budget, side
// by side; one that fails, panics or outlives the budget prints its sentinel
// while the others still render.
func (c *Collector) Collect(ctx context.Context, opts Options) collect.Report {
	return c.CollectResult(ctx, opts).Report
}

// CollectResult is Collect with the session id the SESSION section found. It
// always renders the built-in prime template, whatever the user's templates
// hold, so every ContextCollected event has the same sections.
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

// FallbackBound is the time the built-in report may take once a chosen
// template failed to render: the attempt may have used the whole budget,
// and the report is still owed.
const FallbackBound = time.Second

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
// fails or renders nothing gives the built-in report over the sources the
// attempt already collected (only those the report needs on top are
// collected, within FallbackBound; a template that does not load has
// collected nothing, and the report gets the whole budget), with a Note.
func (c *Collector) CollectChosen(ctx context.Context, name string, opts Options) Chosen {
	var data map[string]ctxdata.Value
	class := ""
	t, err := c.userLoader().Load(name)
	if err != nil {
		class = failure(err, false)
	} else {
		var res ctxtmpl.Result
		if data, err = c.resolve(ctx, t, opts, c.budget(), nil); err != nil {
			class = failure(err, false)
		} else if res, err = c.fill(ctx, t, data, nil, 0, c.budget()); err != nil {
			class = failure(err, true)
		} else if strings.TrimSpace(res.Text) == "" {
			class = Empty
		} else {
			return Chosen{Result: res}
		}
	}
	note := "note: template " + strconv.Quote(name) + " not used (" + class + "); showing the built-in report"
	res := c.builtinOver(context.WithoutCancel(ctx), opts, data)
	return Chosen{Result: res, Note: note}
}

// builtinOver renders the built-in prime template over data, collecting
// what it still lacks within FallbackBound; with no data at all (the chosen
// template never loaded) this is the only collection, and has the whole
// budget. Without the template it prints each section's fallback.
func (c *Collector) builtinOver(ctx context.Context, opts Options, data map[string]ctxdata.Value) ctxtmpl.Result {
	t, err := builtinPrime()
	var res ctxtmpl.Result
	bound := FallbackBound
	if data == nil {
		bound = c.budget()
	}
	if err == nil {
		if data, err = c.resolve(ctx, t, opts, bound, data); err == nil {
			res, err = c.fill(ctx, t, data, nil, 0, bound)
		}
	}
	if err != nil {
		var r collect.Report
		for _, name := range primeSections {
			r.Sections = append(r.Sections, collect.Section{Name: name, Body: collect.Fallback(name, nil)})
		}
		res = ctxtmpl.Result{Report: r, Text: r.String()}
	}
	return res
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
}

// DefaultRenderBudget bounds a Render whose template and options name no
// budget.
const DefaultRenderBudget = 2 * time.Second

// Render fills the template called name, looked up in the user's templates,
// the built-in ones and the repository's, with the sources it uses. A
// template that cannot be loaded or rendered gives the text
// "[FALLBACK: template <name>: <reason>]" and the error.
func (c *Collector) Render(ctx context.Context, name string, o RenderOptions) (ctxtmpl.Result, error) {
	t, err := c.loader().Load(name)
	if err == nil {
		budget := o.Budget
		if budget <= 0 {
			budget = t.Budget
		}
		if budget <= 0 {
			budget = DefaultRenderBudget
		}
		var res ctxtmpl.Result
		if res, _, err = c.render(ctx, t, o.Options, o.Vars, o.MaxChars, budget); err == nil {
			return res, nil
		}
	}
	reason := "not found"
	if !errors.Is(err, ctxtmpl.ErrNotFound) {
		reason, _, _ = strings.Cut(err.Error(), "\n")
	}
	return ctxtmpl.Result{Text: collect.Fallback("template", []string{name + ":", reason})}, err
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

// render resolves the sources t uses within budget and fills t with them.
// Every registered field is passed, so none reads as a source this binary
// does not know; those t does not use are empty and switched off. The
// template runs after the sources, with a budget of its own, so a render
// whose sources ran out of time still prints their sentinels.
func (c *Collector) render(ctx context.Context, t *ctxtmpl.Template, o Options, vars map[string]string, maxChars int, budget time.Duration) (ctxtmpl.Result, map[string]ctxdata.Value, error) {
	data, err := c.resolve(ctx, t, o, budget, nil)
	if err != nil {
		return ctxtmpl.Result{}, nil, err
	}
	res, err := c.fill(ctx, t, data, vars, maxChars, budget)
	return res, data, err
}

// resolve collects the sources t uses within budget. A source that have
// already holds fresh is not collected again (one that came out unavailable
// is, since the budget that failed it may be gone); the rest of the
// registered fields are switched off, so none reads as a source this
// binary does not know.
func (c *Collector) resolve(ctx context.Context, t *ctxtmpl.Template, o Options, budget time.Duration, have map[string]ctxdata.Value) (map[string]ctxdata.Value, error) {
	reg := c.registry(o)
	fields := make([]string, len(reg))
	for i, s := range reg {
		fields[i] = s.Field
	}
	used, err := usedFields(t, fields)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, s := range reg {
		if v := have[s.Field]; used[s.Field] && (v == nil || v.Info().State != ctxdata.Fresh) {
			names = append(names, s.Name)
		}
	}
	data := c.engine(reg, budget).Resolve(ctx, names)
	if data == nil {
		data = map[string]ctxdata.Value{}
	}
	for f, v := range have {
		if _, ok := data[f]; !ok {
			data[f] = v
		}
	}
	for _, s := range reg {
		if _, ok := data[s.Field]; !ok {
			v := s.New()
			v.Info().State = ctxdata.Disabled
			data[s.Field] = v
		}
	}
	return data, nil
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
		Sessions: c.Sessions, Memory: c.Memory, Docs: c.Docs,
		Host: c.Host, AccountID: c.AccountID,
		ConfigPath:        c.ConfigPath,
		DaemonPort:        c.DaemonPort,
		Server:            c.Server,
		DisabledEnrichers: c.DisabledEnrichers,
		EnabledEnrichers:  c.EnabledEnrichers,
		MemoryBudget:      c.MemoryBudget,
		StoreTimeout:      c.StoreTimeout,
		ConfigDir:         c.ConfigDir,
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
