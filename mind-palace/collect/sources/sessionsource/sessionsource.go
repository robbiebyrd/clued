// Package sessionsource implements prime.SessionSource, prime.MemorySource,
// prime.TouchSource, prime.CheckSource, prime.BudgetSource,
// prime.PeerSource and prime.LinkSource over the captured session store: the most recent session
// captured for a working directory, with its most recent distinct Bash
// commands, the memory bundle (session/memory) of that directory's
// project, the sessions of its git origin that edited a branch's files,
// the build and test checks its sessions ran, the current session's and
// account's budget, the other agents working in its git origin, and the
// tickets, pull requests and documents its sessions are linked to.
package sessionsource

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
	"github.com/robbiebyrd/clued/mind-palace/session/memory"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

// Source looks up captured sessions for one account. The store is connected
// lazily on the first query and closed by Close.
type Source struct {
	connect   func(ctx context.Context) (session.Store, error)
	accountID string

	mu    sync.Mutex
	store session.Store
}

var (
	_ prime.SessionSource = (*Source)(nil)
	_ prime.MemorySource  = (*Source)(nil)
	_ prime.TouchSource   = (*Source)(nil)
	_ prime.CheckSource   = (*Source)(nil)
	_ prime.BudgetSource  = (*Source)(nil)
	_ prime.PeerSource    = (*Source)(nil)
	_ prime.LinkSource    = (*Source)(nil)
)

// now is the clock Budget reads today's start from, and Peers its window;
// tests replace it.
var now = time.Now

// New returns a source that connects with connect on first use and scopes
// every query to accountID.
func New(connect func(ctx context.Context) (session.Store, error), accountID string) *Source {
	return &Source{connect: connect, accountID: accountID}
}

// Current returns the most recent session whose project path or working
// directory is exactly cwd, or nil, nil when none was captured. An empty cwd
// yields nil, nil without touching the store. Against a server without
// agent events the snapshot has no commands and CommandsNote says why.
func (s *Source) Current(ctx context.Context, cwd string) (*prime.SessionSnapshot, error) {
	if cwd == "" {
		return nil, nil
	}
	st, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	svc := &query.Service{Store: st, AccountID: s.accountID}
	docs, err := svc.FindSessions(ctx, query.FindSessionsArgs{
		Query: "^" + regexp.QuoteMeta(cwd) + "$",
		Limit: 1,
	})
	if err != nil {
		return nil, err
	}
	if len(docs) == 0 {
		return nil, nil
	}
	id, _ := docs[0].String("session_id")
	if id == "" {
		return nil, nil
	}
	// The snapshot is the found session plus its top commands: two store
	// round trips after the find, where SessionContext makes about ten,
	// too many for the prime budget over a clued server.
	top, err := svc.TopCommands(ctx, id)
	note := ""
	if errors.Is(err, session.ErrAgentEventsUnsupported) {
		// The snapshot stands without its commands; the note says why.
		top, note, err = []string{}, err.Error(), nil
	}
	if err != nil {
		return nil, err
	}
	found := docs[0]
	model, _ := found.String("model")
	liveState, _ := found.String("live_state")
	hotness, _ := found.String("hotness")
	return &prime.SessionSnapshot{
		SessionID:    id,
		Model:        model,
		LiveState:    liveState,
		Hotness:      hotness,
		StartedAt:    timeOf(found, "started_at"),
		LastSeen:     timeOf(found, "last_seen"),
		TopCommands:  top,
		CommandsNote: note,
	}, nil
}

// Budget returns the context fill and cost of the session sessionID, the
// account's usage limits and today's usage since local midnight
// (query.Service.Budget). With no sessionID it takes the newest session
// whose project path or working directory is exactly cwd, as Current
// does; with neither, the budget has the account's numbers only.
func (s *Source) Budget(ctx context.Context, cwd, sessionID string) (ctxdata.Budget, error) {
	st, err := s.open(ctx)
	if err != nil {
		return ctxdata.Budget{}, err
	}
	svc := &query.Service{Store: st, AccountID: s.accountID, Now: now}
	if sessionID == "" && cwd != "" {
		docs, err := svc.FindSessions(ctx, query.FindSessionsArgs{Query: "^" + regexp.QuoteMeta(cwd) + "$", Limit: 1})
		if err != nil {
			return ctxdata.Budget{}, err
		}
		if len(docs) > 0 {
			sessionID, _ = docs[0].String("session_id")
		}
	}
	t := now()
	y, m, d := t.Date()
	r, err := svc.Budget(ctx, query.BudgetArgs{SessionID: sessionID, DayStart: time.Date(y, m, d, 0, 0, 0, 0, t.Location())})
	if err != nil {
		return ctxdata.Budget{}, err
	}
	return ctxdata.Budget{
		Model: r.Model, ContextPct: r.ContextPct, ContextSize: r.ContextSize, ContextTokens: r.ContextTokens,
		HasContext: r.HasContext, ContextAt: r.ContextAt, ContextFrom: r.ContextFrom,
		FiveHour: window(r.FiveHour), SevenDay: window(r.SevenDay), LimitsAt: r.LimitsAt,
		SessionCostUSD: r.SessionCostUSD, HasSessionCost: r.HasSessionCost, SessionCostFrom: r.SessionCostFrom,
		TodayCostUSD: r.TodayCostUSD, TodayPriced: r.TodayPriced, TodayTokens: r.TodayTokens, Unpriced: r.Unpriced,
	}, nil
}

// Peers returns the live agents of cwd's git origin, in any worktree or
// clone, seen within the window, other than the main thread of the session
// self (query.Service.Peers), and the paths self's main thread edited in
// the window. With no self it takes the newest session whose project path
// or working directory is exactly cwd, as Budget does; with neither,
// PeerSet.Self is "" and every live agent is listed. A cwd with no origin
// yields none without touching the store: without the origin nothing ties
// another worktree's sessions to this repository. Against a server without
// agent events it yields none with PeerSet.Note saying why, not an error.
func (s *Source) Peers(ctx context.Context, cwd, self string, within time.Duration) (prime.PeerSet, error) {
	out := prime.PeerSet{Self: self, Items: []ctxdata.Peer{}, SelfFiles: []string{}}
	if cwd == "" {
		return out, nil
	}
	origin := Origin(ctx, cwd)
	if origin == "" {
		return out, nil
	}
	st, err := s.open(ctx)
	if err != nil {
		return prime.PeerSet{}, err
	}
	svc := &query.Service{Store: st, AccountID: s.accountID, Now: now}
	if self == "" {
		docs, err := svc.FindSessions(ctx, query.FindSessionsArgs{Query: "^" + regexp.QuoteMeta(cwd) + "$", Limit: 1})
		if err != nil {
			return prime.PeerSet{}, err
		}
		if len(docs) > 0 {
			out.Self, _ = docs[0].String("session_id")
		}
	}
	r, err := svc.Peers(ctx, query.PeersArgs{GitOrigin: origin, Self: out.Self, Within: within})
	if errors.Is(err, session.ErrAgentEventsUnsupported) {
		// The store cannot list peers: no items, and the note says why.
		out.Note = err.Error()
		return out, nil
	}
	if err != nil {
		return prime.PeerSet{}, err
	}
	for _, p := range r.Items {
		out.Items = append(out.Items, ctxdata.Peer{
			SessionID: p.SessionID, AgentID: p.AgentID, AgentType: p.AgentType, Agent: p.Agent,
			Cwd: p.Cwd, ProjectPath: p.ProjectPath, StartedOn: p.StartedOn, LiveState: p.LiveState, Host: p.Host,
			LastSeen: p.LastSeen, Files: p.Files, Edited: p.Edited,
		})
	}
	out.SelfFiles = append(out.SelfFiles, r.SelfFiles...)
	return out, nil
}

// Links returns the links of the sessions that started on branch in cwd's
// git origin, in any worktree or clone, and of the session self; without a
// branch or an origin, those of self and the newest other session whose
// project path or working directory is exactly cwd (query.Service.WorkLinks).
func (s *Source) Links(ctx context.Context, cwd, branch, self string) ([]ctxdata.Link, error) {
	if cwd == "" {
		return nil, nil
	}
	st, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	args := query.WorkLinksArgs{Branch: branch, Dir: cwd, Self: self}
	if branch != "" {
		args.GitOrigin = Origin(ctx, cwd)
	}
	svc := &query.Service{Store: st, AccountID: s.accountID, Now: now}
	found, err := svc.WorkLinks(ctx, args)
	if err != nil {
		return nil, err
	}
	out := make([]ctxdata.Link, 0, len(found))
	for _, l := range found {
		out = append(out, ctxdata.Link{
			Kind: l.Kind, Provider: l.Provider, ID: l.ID, URL: l.URL, Title: l.Title, Source: l.Source,
			SessionID: l.SessionID, SeenAt: l.SeenAt,
		})
	}
	return out, nil
}

func window(w *query.LimitWindow) *ctxdata.LimitWindow {
	if w == nil {
		return nil
	}
	return &ctxdata.LimitWindow{UsedPct: w.UsedPct, ResetsAt: w.ResetsAt}
}

// Checks returns the newest run of each build and test check that the
// sessions whose working directory is exactly one of dirs ran in the last
// since (query.Service.Verification), newest first, with the files they
// edited after the oldest of those runs. dirs[0] is the tree a run's
// leading cd may not leave. No dirs yields empty lists without touching
// the store.
func (s *Source) Checks(ctx context.Context, dirs []string, since time.Duration) ([]ctxdata.CheckRun, []ctxdata.Edit, error) {
	if len(dirs) == 0 {
		return []ctxdata.CheckRun{}, []ctxdata.Edit{}, nil
	}
	st, err := s.open(ctx)
	if err != nil {
		return nil, nil, err
	}
	svc := &query.Service{Store: st, AccountID: s.accountID}
	v, err := svc.Verification(ctx, query.VerificationArgs{Dirs: dirs, Since: since})
	if err != nil {
		return nil, nil, err
	}
	runs := make([]ctxdata.CheckRun, 0, len(v.Runs))
	for _, r := range v.Runs {
		run := ctxdata.CheckRun{Command: r.Command, Status: r.Status, Cd: r.Cd, At: r.At, SessionID: r.SessionID}
		if r.ExitCode != nil {
			run.ExitCode, run.HasExitCode = *r.ExitCode, true
		}
		runs = append(runs, run)
	}
	edits := make([]ctxdata.Edit, 0, len(v.Edits))
	for _, e := range v.Edits {
		edits = append(edits, ctxdata.Edit{File: e.File, At: e.At})
	}
	return runs, edits, nil
}

// Origin looks up the git origin of a directory; tests replace it.
var Origin = gitinfo.Origin

// Bundle returns the memory bundle of cwd's project (memory.ProjectKey of
// its git origin and the path) within budgetTokens, the compact one when
// compact is set; a start bundle with budget left over ends with
// yesterday's digest, cut to fit. An empty cwd yields none without
// touching the store.
func (s *Source) Bundle(ctx context.Context, cwd string, budgetTokens int, compact bool) ([]prime.MemoryNote, error) {
	if cwd == "" {
		return []prime.MemoryNote{}, nil
	}
	st, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	mode := memory.BundleStart
	if compact {
		mode = memory.BundleCompact
	}
	svc := &memory.Service{Store: st, AccountID: s.accountID}
	bundle, err := svc.Bundle(ctx, memory.ProjectKey(Origin(ctx, cwd), cwd), budgetTokens, mode)
	if err != nil {
		return nil, err
	}
	notes := make([]prime.MemoryNote, 0, len(bundle)+1)
	used := 0
	for _, n := range bundle {
		used += len(n.Text)
		notes = append(notes, prime.MemoryNote{ID: n.ID, Kind: n.Kind, Day: n.Day, Text: n.Text, Legacy: n.Legacy, CreatedAt: n.CreatedAt})
	}
	if left := budgetTokens*memory.CharsPerToken - used; !compact && left >= minDigest {
		if d := s.yesterdaysDigest(ctx, &query.Service{Store: st, AccountID: s.accountID}); d != nil {
			d.Text = clip(d.Text, left)
			notes = append(notes, *d)
		}
	}
	return notes, nil
}

// Touches returns the sessions of cwd's git origin, in any worktree or
// clone, that touched any of paths (relative to the repository root) after
// since, the most recent first, at most ten. Each one's Files are the paths
// it touched, not its absolute file names. A cwd with no origin yields none
// without touching the store: without the origin nothing ties another
// worktree's sessions to this repository.
func (s *Source) Touches(ctx context.Context, cwd string, paths []string, since time.Time) ([]ctxdata.Touch, error) {
	if cwd == "" || len(paths) == 0 {
		return []ctxdata.Touch{}, nil
	}
	origin := Origin(ctx, cwd)
	if origin == "" {
		return []ctxdata.Touch{}, nil
	}
	st, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	svc := &query.Service{Store: st, AccountID: s.accountID}
	found, err := svc.BranchTouches(ctx, query.BranchTouchesArgs{GitOrigin: origin, Paths: paths, Since: since})
	if err != nil {
		return nil, err
	}
	out := make([]ctxdata.Touch, 0, len(found))
	for _, fs := range found {
		out = append(out, ctxdata.Touch{
			SessionID:  fs.SessionID,
			FirstTouch: fs.FirstTouch, LastTouch: fs.LastTouch,
			Files:      branchPaths(fs.Files, paths),
			LinesAdded: fs.LinesAdded, LinesRemoved: fs.LinesRemoved,
		})
	}
	return out, nil
}

// branchPaths maps the files a session touched, absolute in its own
// worktree, to the branch paths they are, sorted and without repeats: the
// longest path the file is, or ends in after a "/", compared without case as
// the query matched them. A file no path matches is kept as it is.
func branchPaths(files, paths []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, f := range files {
		best := ""
		for _, p := range paths {
			if len(p) > len(best) && (strings.EqualFold(f, p) || hasSuffixFold(f, "/"+p)) {
				best = p
			}
		}
		if best == "" {
			best = f
		}
		if !seen[best] {
			seen[best] = true
			out = append(out, best)
		}
	}
	sort.Strings(out)
	return out
}

func hasSuffixFold(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

// clip cuts text to at most n bytes at a rune boundary, marking the cut.
func clip(text string, n int) string {
	const mark = "…"
	if len(text) <= n {
		return text
	}
	cut := n - len(mark)
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + mark
}

// minDigest is the budget left over (in characters) a digest needs to be
// shown at all.
const minDigest = 200

// yesterdaysDigest is the digest `session digest` stored for yesterday
// (UTC), as a note of kind digest; nil when there is none (or the store
// fails: the digest is a bonus, not the section).
func (s *Source) yesterdaysDigest(ctx context.Context, svc *query.Service) *prime.MemoryNote {
	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly)
	hits, err := svc.SearchMemory(ctx, query.SearchMemoryArgs{Kind: "digest", Limit: 20})
	if err != nil {
		return nil
	}
	for _, h := range hits {
		if h.Day == yesterday && h.File == "digest/"+yesterday+".md" {
			return &prime.MemoryNote{Kind: h.Kind, Day: h.Day, Text: h.Text, CreatedAt: h.CreatedAt}
		}
	}
	return nil
}

// open connects once; a failed connect is retried on the next call.
func (s *Source) open(ctx context.Context) (session.Store, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store != nil {
		return s.store, nil
	}
	st, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	s.store = st
	return st, nil
}

// Close closes the store when one was connected; it is a no-op otherwise.
func (s *Source) Close(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store == nil {
		return nil
	}
	err := s.store.Close(ctx)
	s.store = nil
	return err
}

// timeOf reads a timestamp field that a store may hold as a time.Time, a
// *time.Time or an RFC3339 string; anything else is the zero time.
func timeOf(d session.Doc, key string) time.Time {
	switch v := d[key].(type) {
	case time.Time:
		return v
	case *time.Time:
		if v != nil {
			return *v
		}
	case string:
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			return t
		}
	}
	return time.Time{}
}
