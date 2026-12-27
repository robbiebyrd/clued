// Package remotesession is the session.Store adapter over a clued server: one
// HTTP call per port method to the routes server/sessionapi serves, through
// the shared remote.Client; only FullSession makes several, so that none grows
// with the session. The query service, restore, backfill and the
// session MCP tools run unchanged on it, so a client needs no MongoDB.
//
// The server acts as the token's principal: it stamps every write with that
// account and scopes every read by it, so the accountID arguments and the
// AccountID fields of the queries are sent but have no effect there. The
// enrichment methods are not served (enrichment runs on the server) and
// return session.ErrUnsupported; Close is a no-op. A not_found answer is
// session.ErrNotFound and a 413 wraps session.ErrTooLarge, or is a
// session.LinesTooLarge when it is known which lines are too large to store;
// every other failure is the remote package's error.
//
// Results come back as JSON, so the adapter restores what the local stores
// return natively: the time fields created_at, last_seen, started_at, model_changed_at, model_late_at, at and
// enrichments.<name>_failed.at become time.Time, seq and host.uid become int,
// and the joined lists of a full session become []session.Doc. Transcript
// content (line, tool_input) is left exactly as stored.
package remotesession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
)

// MaxLines is the largest transcript or subagent line batch one request
// carries; the server's sessionapi.DefaultMaxLines. Larger batches are split,
// and so are those above linebatch.MaxBytes.
const MaxLines = linebatch.MaxLines

// prefix is sessionapi.Prefix, the root every route is under.
const prefix = "/api/v1/session"

// replayHeader is sessionapi.ReplayHeader: a write made under
// session.WithReplay sends it as "1".
const replayHeader = "X-Clued-Replay"

// ErrNoAgentSupport is what Capabilities returns when the server answers 404
// for the capabilities route: it predates the agent field and would drop it
// silently, so a client must not capture another agent's sessions into it.
var ErrNoAgentSupport = errors.New("no session capabilities route (the server is older than this client, or the URL is wrong)")

// Capabilities asks the server what its session API supports, with the
// client's token. Only a 404 is ErrNoAgentSupport; every other failure is
// the remote package's error.
func Capabilities(ctx context.Context, c *remote.Client) (session.Capabilities, error) {
	var out session.Capabilities
	err := c.Do(ctx, "GET", prefix+"/capabilities", nil, &out)
	if err == nil {
		return out, nil
	}
	if isMissing(err) {
		return session.Capabilities{}, fmt.Errorf("%w: GET %s%s answered 404", ErrNoAgentSupport, c.BaseURL(), prefix+"/capabilities")
	}
	return session.Capabilities{}, err
}

// isMissing reports whether err is a 404: an older server answers its
// not_found envelope for a route it lacks, and anything in front of it may
// answer a bare 404.
func isMissing(err error) bool {
	var re *remote.Error
	return remote.IsNotFound(err) || errors.Is(err, session.ErrNotFound) || (errors.As(err, &re) && re.Status == http.StatusNotFound)
}

// What a server can lack (ErrServerTooOld.Lacks).
const (
	agentEvents     = "agent events"
	transcriptLines = "transcript lines of other agents"
)

// ErrServerTooOld is what a call returns when the capabilities of the server
// do not carry what it needs: FileEvents and BashEvents need typed
// agent-event rows (agentEvents); a write of another agent's lines and
// OriginalLines need a server that keeps such lines (transcriptLines).
// Feature names what was asked for, Lacks what the server is without, and
// ClientVersion is this client's release.
type ErrServerTooOld struct {
	URL, ServerVersion, ClientVersion, Feature, Lacks string
}

func (e *ErrServerTooOld) Error() string {
	v := e.ServerVersion
	if v == "" {
		v = "a version without " + e.Lacks
	}
	return fmt.Sprintf("the clued server at %s runs %s; %s needs a server from release %s or later — upgrade the server", e.URL, v, e.Feature, e.ClientVersion)
}

// Is makes errors.Is(err, session.ErrAgentEventsUnsupported) true for a
// server without agent events, so callers outside this package recognise it.
func (e *ErrServerTooOld) Is(target error) bool {
	return target == session.ErrAgentEventsUnsupported && e.Lacks == agentEvents
}

// Store is the remote adapter; build it with New.
type Store struct {
	c *remote.Client

	// capsMu guards the capabilities answer; capsKnown is set only for a
	// definitive answer (a response, or ErrNoAgentSupport), never for a
	// transport or context error.
	capsMu    sync.Mutex
	capsKnown bool
	caps      session.Capabilities
	capsErr   error
}

var _ session.Store = (*Store)(nil)

// New returns the store that calls the server c talks to.
func New(c *remote.Client) session.Store { return &Store{c: c} }

// requireAgentEvents asks the server's capabilities until it gets a
// definitive answer, then keeps it for the store's life. A transport or
// context error goes to that caller and the next call asks again. A server
// without agentEvents is refused.
func (s *Store) requireAgentEvents(ctx context.Context, feature string) error {
	s.capsMu.Lock()
	if !s.capsKnown {
		caps, err := Capabilities(ctx, s.c)
		if err != nil && !errors.Is(err, ErrNoAgentSupport) {
			s.capsMu.Unlock()
			return err
		}
		s.caps, s.capsErr, s.capsKnown = caps, err, true
	}
	caps, err := s.caps, s.capsErr
	s.capsMu.Unlock()
	if err != nil || caps.AgentEvents < session.AgentEventsVersion {
		return s.tooOld(caps, feature, agentEvents)
	}
	return nil
}

func (s *Store) tooOld(caps session.Capabilities, feature, lacks string) error {
	return &ErrServerTooOld{URL: s.c.BaseURL(), ServerVersion: releaseName(caps.Version), ClientVersion: remote.Version, Feature: feature, Lacks: lacks}
}

// requireTranscriptLines refuses a server that does not keep the lines of
// other agents than Claude Code. Only a yes is remembered: a daemon runs for
// days, and has to see that its server was upgraded. An answer that only an
// older server gives takes the yes back (forgetTranscriptLines).
func (s *Store) requireTranscriptLines(ctx context.Context, feature string) error {
	s.capsMu.Lock()
	known := s.caps.TranscriptLines >= session.TranscriptLinesVersion
	s.capsMu.Unlock()
	if known {
		return nil
	}
	caps, err := Capabilities(ctx, s.c)
	if err != nil && !errors.Is(err, ErrNoAgentSupport) {
		return err
	}
	if caps.TranscriptLines < session.TranscriptLinesVersion {
		return s.tooOld(caps, feature, transcriptLines)
	}
	s.capsMu.Lock()
	s.caps, s.capsErr, s.capsKnown = caps, nil, true
	s.capsMu.Unlock()
	return nil
}

// RequireTranscriptLines is ErrServerTooOld when the server does not keep the
// lines of other agents than Claude Code, for a command to stop before it
// sends anything. feature names what needs them.
func RequireTranscriptLines(ctx context.Context, c *remote.Client, feature string) error {
	return (&Store{c: c}).requireTranscriptLines(ctx, feature)
}

// forgetTranscriptLines makes the next call that needs the capability ask for
// it again: an older server has answered, after a rollback or while a deploy
// is under way.
func (s *Store) forgetTranscriptLines() {
	s.capsMu.Lock()
	s.caps.TranscriptLines = 0
	s.capsMu.Unlock()
}

// releaseLike is a short release name: 1, 1.2 or 1.2.3, an optional v, an
// optional pre-release or build suffix of at most 32 characters.
var releaseLike = regexp.MustCompile(`^v?[0-9]+(\.[0-9]+){0,2}([-+][A-Za-z0-9.+-]{0,32})?$`)

// releaseName is the server's version when it is a short release name and
// "" (unknown) otherwise: ErrServerTooOld's text reaches what a model reads
// (the prime report, the session context's notes), so whatever else a
// server answers is never repeated.
func releaseName(v string) string {
	if len(v) > 64 || !releaseLike.MatchString(v) {
		return ""
	}
	return v
}

// do sends one request and maps the outcome to the port's sentinels.
// A write made under session.WithReplay carries replayHeader.
func (s *Store) do(ctx context.Context, method, path string, in, out any) error {
	var h http.Header
	if session.IsReplay(ctx) {
		h = http.Header{replayHeader: {"1"}}
	}
	return sentinel(s.c.DoHeader(ctx, method, path, h, in, out))
}

// sentinel maps an error of the client to the port's.
func sentinel(err error) error {
	switch {
	case err == nil:
		return nil
	case remote.IsNotFound(err):
		return session.ErrNotFound
	case errors.Is(err, remote.ErrTooLarge):
		return fmt.Errorf("%w: %w", session.ErrTooLarge, err)
	}
	return err
}

// sessionPath is prefix/sessions/<id>[suffix] with the id escaped as one
// path element.
func sessionPath(id, suffix string) string {
	return prefix + "/sessions/" + url.PathEscape(id) + suffix
}

// withSession is prefix<path>?session=<id>.
func withSession(path, id string) string {
	return prefix + path + "?session=" + url.QueryEscape(id)
}

// --- sessions ---

// UpsertSession sends the session as it is. A server that predates the
// agent field (no capabilities route) drops agent and keeps the rest, so
// another agent's session is still recorded there, listed as Claude
// Code's until the server is upgraded and session migrate session-agents
// relabels it; CheckAgentOnce is how a writer says so once.
func (s *Store) UpsertSession(ctx context.Context, in session.Session) error {
	return s.do(ctx, "PUT", prefix+"/sessions", in, nil)
}

func (s *Store) TouchSession(ctx context.Context, _ string, sessionID string, at time.Time) error {
	return s.do(ctx, "POST", sessionPath(sessionID, "/touch"), map[string]any{"at": at}, nil)
}

// SetGitInfoIfMissing sends nothing for an empty origin: there is nothing to
// write, and the server would refuse the request.
func (s *Store) SetGitInfoIfMissing(ctx context.Context, _, sessionID, origin, branch string) error {
	if origin == "" {
		return nil
	}
	return s.do(ctx, "POST", sessionPath(sessionID, "/git"), map[string]string{"origin": origin, "branch": branch}, nil)
}

func (s *Store) SetModel(ctx context.Context, _ string, sessionID, model string, at time.Time) (string, bool, error) {
	return s.setModel(ctx, sessionID, model, map[string]any{"model": model, "at": at})
}

// SetModelIfNewest sends if_newest, which a server from before it ignores:
// there it is SetModel, so that a caller has to judge the time itself too.
func (s *Store) SetModelIfNewest(ctx context.Context, _ string, sessionID, model string, at time.Time) (string, bool, error) {
	return s.setModel(ctx, sessionID, model, map[string]any{"model": model, "at": at, "if_newest": true})
}

func (s *Store) setModel(ctx context.Context, sessionID, model string, body map[string]any) (string, bool, error) {
	if model == "" {
		return "", false, nil
	}
	var out struct {
		Previous string `json:"previous"`
		Changed  bool   `json:"changed"`
	}
	if err := s.do(ctx, "POST", sessionPath(sessionID, "/model"), body, &out); err != nil {
		return "", false, err
	}
	return out.Previous, out.Changed, nil
}

func (s *Store) SetSessionMeta(ctx context.Context, _ string, sessionID string, fields session.Doc) error {
	if len(fields) == 0 {
		return nil
	}
	err := s.do(ctx, "POST", sessionPath(sessionID, "/meta"), map[string]any{"fields": fields}, nil)
	var refused *remote.Error
	if errors.As(err, &refused) && refused.Status == http.StatusBadRequest && (fields[session.LinksField] != nil || fields[session.UserLinksField] != nil) {
		// The writers make only fields that the server's check takes, so it
		// is one that does not know them.
		return fmt.Errorf("%w: %w", session.ErrLinksUnsupported, err)
	}
	return err
}

func (s *Store) SetLiveState(ctx context.Context, _ string, sessionID, state, reason string, at time.Time) (string, bool, error) {
	if state == "" {
		return "", false, nil
	}
	var out struct {
		Previous string `json:"previous"`
		Changed  bool   `json:"changed"`
	}
	if err := s.do(ctx, "POST", sessionPath(sessionID, "/state"), map[string]any{"state": state, "reason": reason, "at": at}, &out); err != nil {
		return "", false, err
	}
	return out.Previous, out.Changed, nil
}

func (s *Store) StateChanges(ctx context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	return s.docs(ctx, "POST", prefix+"/state-changes", q)
}

func (s *Store) RejectedToolUses(ctx context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	return s.docs(ctx, "POST", prefix+"/rejected-tool-uses", q)
}

func (s *Store) LastModelBefore(ctx context.Context, _, sessionID string, seq int, at time.Time) (string, error) {
	var model string
	body := map[string]any{"session_id": sessionID, "seq": seq}
	if !at.IsZero() {
		body["at"] = at
	}
	if err := s.do(ctx, "POST", prefix+"/transcript-lines/last-model", body, &model); err != nil {
		return "", err
	}
	return model, nil
}

func (s *Store) GetSession(ctx context.Context, _ string, sessionID string) (session.Doc, error) {
	var d session.Doc
	if err := s.do(ctx, "GET", sessionPath(sessionID, ""), nil, &d); err != nil {
		return nil, err
	}
	return normalizeDoc(d), nil
}

func (s *Store) FindSessions(ctx context.Context, q session.SessionQuery) ([]session.Doc, error) {
	return s.docs(ctx, "POST", prefix+"/sessions/find", q)
}

// FullSession puts the document together from requests that do not grow with
// the session: its lines, its hook events and each subagent's lines one after
// the other. Only a server from before HookEvents is asked for all of it at
// once, when the hook events are wanted, which it serves in no other way.
func (s *Store) FullSession(ctx context.Context, accountID, sessionID string, lists ...string) (session.Doc, error) {
	if len(lists) == 0 {
		lists = session.FullLists
	}
	wants := func(list string) bool { return slices.Contains(lists, list) }
	joined := session.Doc{}
	if wants(session.ListHookEvents) {
		events, err := collect(func(fn partFunc) error { return s.eachHookEvents(ctx, sessionID, fn) })
		if errors.Is(err, session.ErrUnsupported) {
			return s.inOneAnswer(ctx, sessionID, "", lists)
		}
		if err != nil {
			return nil, err
		}
		joined[session.ListHookEvents] = events
	}
	var full session.Doc
	var err error
	if wants(session.ListBlobs) { // their own route sends the content too
		full, err = s.inOneAnswer(ctx, sessionID, "?lists="+session.ListBlobs, []string{session.ListBlobs})
	} else {
		full, err = s.GetSession(ctx, accountID, sessionID)
	}
	if err != nil {
		return nil, err
	}
	if wants(session.ListTranscript) {
		joined[session.ListTranscript], err = collect(func(fn partFunc) error { return s.eachTranscriptLine(ctx, sessionID, fn) })
		if err != nil {
			return nil, err
		}
	}
	if wants(session.ListSubagents) {
		joined[session.ListSubagents], err = collect(func(fn partFunc) error { return s.eachSubagentLine(ctx, accountID, sessionID, fn) })
		if err != nil {
			return nil, err
		}
	}
	maps.Copy(full, joined)
	return full, nil
}

// partFunc takes a part of a list, as session.Store.EachPart gives it.
type partFunc = func(at int, docs []session.Doc) error

// collect is the list whose parts read gives.
func collect(read func(fn partFunc) error) ([]session.Doc, error) {
	all := []session.Doc{}
	err := read(func(at int, docs []session.Doc) error {
		all = append(all[:at], docs...)
		return nil
	})
	return all, err
}

// EachPart asks for lines and hook events page by page. The lines of one
// subagent, the blobs, and what an older server has only in the full session
// come in one answer, which is decoded as it arrives.
func (s *Store) EachPart(ctx context.Context, accountID, sessionID, list string, fn func(at int, docs []session.Doc) error) error {
	switch list {
	case session.ListTranscript:
		return s.eachTranscriptLine(ctx, sessionID, fn)
	case session.ListSubagents:
		return s.eachSubagentLine(ctx, accountID, sessionID, fn)
	case session.ListBlobs:
		parts := session.NewParts(fn)
		if err := s.stream(ctx, "POST", prefix+"/blobs/query", map[string]string{"session_id": sessionID}, "", parts.Add); err != nil {
			return err
		}
		return parts.Flush()
	case session.ListHookEvents:
		given := false
		err := s.eachHookEvents(ctx, sessionID, func(at int, docs []session.Doc) error {
			given = true
			return fn(at, docs)
		})
		if !given && errors.Is(err, session.ErrUnsupported) {
			return s.eachOfFull(ctx, sessionID, list, fn)
		}
		return err
	}
	return fmt.Errorf("%q is no list of a session", list)
}

// eachOfFull gives one list of the full session, which is one answer. A server
// that does not know the lists of a query sends the others too; they are
// skipped.
func (s *Store) eachOfFull(ctx context.Context, sessionID, list string, fn partFunc) error {
	parts := session.NewParts(fn)
	if err := s.stream(ctx, "GET", sessionPath(sessionID, "/full")+"?lists="+list, nil, list, parts.Add); err != nil {
		return err
	}
	return parts.Flush()
}

// stream gives the documents of a request whose answer has no parts one by one
// (remote.Each), with their sizes.
func (s *Store) stream(ctx context.Context, method, path string, in any, key string, fn func(d session.Doc, size int) error) error {
	return sentinel(remote.Each(remote.WithTimeout(ctx, wholeTimeout), s.c, method, path, in, key, func(d session.Doc, size int) error {
		if d == nil {
			return nil
		}
		return fn(normalizeDoc(d), size)
	}))
}

// inOneAnswer is the full session with lists as one answer. A server that does
// not know the lists of a query sends every list; the others are dropped.
func (s *Store) inOneAnswer(ctx context.Context, sessionID, query string, lists []string) (session.Doc, error) {
	var d session.Doc
	if err := s.do(remote.WithTimeout(ctx, wholeTimeout), "GET", sessionPath(sessionID, "/full")+query, nil, &d); err != nil {
		return nil, err
	}
	for _, list := range session.FullLists {
		if !slices.Contains(lists, list) {
			delete(d, list)
		}
	}
	return normalizeFull(d), nil
}

// wholeTimeout is the time a request may take whose answer has no parts: the
// lines of one subagent, the blobs of a session, a full session, and a page of
// a single line or hook event.
const wholeTimeout = 5 * time.Minute

// pageLines is the most lines or hook events one request asks for.
const pageLines = 500

// pager says how many lines or hook events the next request asks for. Lines
// can be long and a connection slow: a page that does not come within the
// client's time limit is asked for again smaller, and when pages come quickly
// they grow again.
type pager struct {
	s         *Store
	sessionID string
	limit     int
}

// page asks for a page with get. The steps down are few, 500, 22 and 1,
// because each costs a time limit. The last one has all the time it needs, so
// first the session alone is asked for: a server that does not send that
// either has stopped answering.
func (p *pager) page(ctx context.Context, get func(ctx context.Context, limit int) error) error {
	timeout := p.s.c.Timeout
	if timeout <= 0 {
		timeout = remote.DefaultTimeout
	}
	for {
		start, within := time.Now(), ctx
		if p.limit == 1 {
			within = remote.WithTimeout(ctx, wholeTimeout)
		}
		err := get(within, p.limit)
		if err == nil {
			if time.Since(start) < timeout/4 { // twice as many come in time too
				p.limit = min(p.limit*2, pageLines)
			}
			return nil
		}
		if p.limit == 1 || ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		if p.limit = max(p.limit/22, 1); p.limit == 1 {
			if _, err := p.s.GetSession(ctx, "", p.sessionID); errors.Is(err, context.DeadlineExceeded) {
				return err
			}
		}
	}
}

// maxStepsBack is how often eachTranscriptLine goes back before it asks for
// all lines in one answer. One change far up in a very long transcript takes
// four steps.
const maxStepsBack = 10

// eachTranscriptLine reads the lines page by page. An offset counts the lines
// the store has at that moment, so every page starts with the last line of the
// one before. When it does not, lines came in or went away further up: the
// last ones read are dropped, more each time, and read again.
func (s *Store) eachTranscriptLine(ctx context.Context, sessionID string, fn partFunc) error {
	var seqs []any // of the lines read and not dropped
	given := 0     // how many lines fn has
	give := func(lines []session.Doc) error {
		at := len(seqs)
		if len(lines) == 0 && at == given {
			return nil
		}
		for _, l := range lines {
			seqs = append(seqs, l["seq"])
			session.JoinedLine(l)
		}
		given = len(seqs)
		return fn(at, lines)
	}
	p, drop := pager{s, sessionID, pageLines}, pageLines
	for steps := 0; steps < maxStepsBack; {
		q := session.LineQuery{SessionID: sessionID}
		overlap := min(len(seqs), 1)
		q.Offset = len(seqs) - overlap
		var page []session.Doc
		err := p.page(ctx, func(ctx context.Context, limit int) (err error) {
			q.Limit = limit + overlap
			page, err = s.TranscriptLines(ctx, q)
			return err
		})
		if err != nil {
			return err
		}
		if overlap > 0 && (len(page) == 0 || page[0]["seq"] != seqs[q.Offset]) {
			seqs = seqs[:max(len(seqs)-drop, 0)]
			drop *= 8
			steps++
			continue
		}
		drop = pageLines
		if err := give(page[overlap:]); err != nil {
			return err
		}
		if len(page) < q.Limit {
			return nil
		}
	}
	seqs = seqs[:0]
	if err := give(nil); err != nil {
		return err
	}
	return s.eachOfFull(ctx, sessionID, session.ListTranscript, fn)
}

// eachSubagentLine reads the lines of one subagent after the other. A subagent
// whose id the server takes from no client, which another program stored, is
// only in the full session.
func (s *Store) eachSubagentLine(ctx context.Context, accountID, sessionID string, fn partFunc) error {
	ids, err := s.SubagentIDs(ctx, accountID, sessionID)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(ids, func(id string) bool { return !session.SafeID(id) }) {
		return s.eachOfFull(ctx, sessionID, session.ListSubagents, fn)
	}
	parts := session.NewParts(fn)
	for _, id := range ids {
		body := map[string]string{"session_id": sessionID, "subagent_id": id}
		err := s.stream(ctx, "POST", prefix+"/subagent-lines/query", body, "", func(l session.Doc, size int) error {
			return parts.Add(session.JoinedLine(l), size)
		})
		if err != nil {
			return err
		}
	}
	return parts.Flush()
}

func (s *Store) eachHookEvents(ctx context.Context, sessionID string, fn partFunc) error {
	q, p := session.HookEventQuery{SessionID: sessionID}, pager{s, sessionID, pageLines}
	for at := 0; ; {
		var page session.HookEventPage
		err := p.page(ctx, func(ctx context.Context, limit int) (err error) {
			q.Limit = limit
			page, err = s.HookEvents(ctx, q)
			return err
		})
		if err != nil {
			return err
		}
		if len(page.Events) > 0 {
			if err := fn(at, page.Events); err != nil {
				return err
			}
		}
		if page.Next == "" {
			return nil
		}
		if page.Next == q.After {
			return fmt.Errorf("the clued server at %s gives the same page of hook events again", s.c.BaseURL())
		}
		at += len(page.Events)
		q.After = page.Next
	}
}

// --- hook events ---

// InsertHookEvent is a session.ErrTooLarge only for an event that is refused
// for good: the server names it, or the request for it would pass what any
// server takes, and is then not sent. Any other 413 (a proxy's, a server's own
// lower limit) says nothing of the event itself, so it is a plain error and
// the event waits.
func (s *Store) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	body := []session.Doc{ev}
	if raw, err := json.Marshal(body); err == nil && len(raw) > linebatch.MaxRequest {
		return fmt.Errorf("%w: a hook event of %d bytes", session.ErrTooLarge, len(raw))
	}
	err := s.do(ctx, "POST", prefix+"/hook-events", body, nil)
	var detail *remote.Error
	if errors.Is(err, session.ErrTooLarge) && errors.As(err, &detail) && !slices.Equal(detail.Problems, []string{"0"}) {
		return fmt.Errorf("%w: %w", remote.ErrTooLarge, detail)
	}
	return err
}

// HookEvents is session.ErrUnsupported on a server from before the route, a
// 404: an unknown session is an empty page.
func (s *Store) HookEvents(ctx context.Context, q session.HookEventQuery) (session.HookEventPage, error) {
	var page session.HookEventPage
	err := s.do(ctx, "POST", prefix+"/hook-events/query", q, &page)
	if isMissing(err) {
		return session.HookEventPage{}, session.ErrUnsupported
	}
	if err != nil {
		return session.HookEventPage{}, err
	}
	page.Events = normalizeDocs(page.Events)
	return page, nil
}

func (s *Store) HookEventIDsByToolUse(ctx context.Context, _, sessionID string, toolUseIDs []string) ([]string, error) {
	if toolUseIDs == nil {
		toolUseIDs = []string{}
	}
	body := map[string]any{"session_id": sessionID, "tool_use_ids": toolUseIDs}
	return s.strList(ctx, "POST", prefix+"/hook-events/by-tool-use", body)
}

// HookEventsWithout and SetHookEventFieldIfAbsent have no route: the fill of
// agent_event runs where the store is local.
func (s *Store) HookEventsWithout(context.Context, string, any, int) ([]session.Doc, error) {
	return nil, session.ErrUnsupported
}

func (s *Store) SetHookEventFieldIfAbsent(context.Context, any, string, any) (bool, error) {
	return false, session.ErrUnsupported
}

// AgentEventSessions has no route either: session migrate session-agents
// runs where the store is.
func (s *Store) AgentEventSessions(context.Context, string) ([]session.SessionRef, error) {
	return nil, session.ErrUnsupported
}

// HasHookEvent has no route: the daemon asks, where the store is local.
func (s *Store) HasHookEvent(context.Context, string, string, string) (bool, error) {
	return false, session.ErrUnsupported
}

func (s *Store) BashEvents(ctx context.Context, q session.CommandQuery) ([]session.CommandRow, error) {
	if err := s.requireAgentEvents(ctx, "command search"); err != nil {
		return nil, err
	}
	out := []session.CommandRow{}
	if err := s.do(ctx, "POST", prefix+"/bash-events", q, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []session.CommandRow{}
	}
	return out, nil
}

func (s *Store) MemoryEvents(ctx context.Context, q session.MemoryQuery) ([]session.Doc, error) {
	return s.docs(ctx, "POST", prefix+"/memory-events", q)
}

// Complete asks a clued cloud for one memory completion (the hosted
// memory engine, memory.HostedClient): POST /memory-complete with the
// prompt and the model, answered with the text and its cost. A plain
// clued server does not serve it (ErrNotFound), and the memory run falls
// back to the free engine.
func (s *Store) Complete(ctx context.Context, prompt, model string) (string, float64, error) {
	var out struct {
		Text    string  `json:"text"`
		CostUSD float64 `json:"cost_usd"`
	}
	in := map[string]string{"prompt": prompt, "model": model}
	if err := s.do(ctx, "POST", prefix+"/memory-complete", in, &out); err != nil {
		return "", 0, err
	}
	return out.Text, out.CostUSD, nil
}

// DeleteMemory asks the server to delete the token's account's memory
// records by id or hash. A delete that selects nothing is not sent.
func (s *Store) DeleteMemory(ctx context.Context, q session.MemoryDelete) (int, error) {
	if q.Empty() {
		return 0, nil
	}
	var out struct {
		Deleted int `json:"deleted"`
	}
	if err := s.do(ctx, "POST", prefix+"/memory-delete", q, &out); err != nil {
		return 0, err
	}
	return out.Deleted, nil
}

func (s *Store) FileEvents(ctx context.Context, q session.FileQuery) ([]session.FileRow, error) {
	if err := s.requireAgentEvents(ctx, "file history and peers"); err != nil {
		return nil, err
	}
	out := []session.FileRow{}
	if err := s.do(ctx, "POST", prefix+"/file-events", q, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []session.FileRow{}
	}
	return out, nil
}

func (s *Store) ErrorLines(ctx context.Context, q session.ErrorQuery) ([]session.Doc, error) {
	return s.docs(ctx, "POST", prefix+"/error-lines", q)
}

func (s *Store) Activities(ctx context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	return s.docs(ctx, "POST", prefix+"/activities", q)
}

func (s *Store) SearchTranscripts(ctx context.Context, q session.TextQuery) ([]session.Doc, error) {
	return s.docs(ctx, "POST", prefix+"/transcript-search", q)
}

func (s *Store) UsageTotals(ctx context.Context, q session.UsageQuery) ([]session.UsageTotal, error) {
	var out []session.UsageTotal
	if err := s.do(ctx, "POST", prefix+"/usage-totals", q, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []session.UsageTotal{}
	}
	return out, nil
}

func (s *Store) LimitSamples(ctx context.Context, q session.LimitQuery) ([]session.Doc, error) {
	return s.docs(ctx, "POST", prefix+"/limit-samples", q)
}

// --- transcript, subagent lines and blobs ---

// UpsertTranscriptLines sends the lines in the batches of linebatch.Split, in
// order, stopping at the first failure. Lines that are too large to store do
// not stop it: the other batches are sent too, and the session.LinesTooLarge
// at the end names the lines of all of them. Those are the lines the server
// names, a line refused on its own without an original text, and a line that
// no server takes (linebatch.TooLong), which is not sent. A line whose request
// would be too long goes without its original text (linebatch.Trim). Lines of another agent than Claude Code go only to a
// server that keeps them: for one that does not, nothing of the call is sent
// and the error is an ErrServerTooOld. An answer that does not say that each
// original text sent with them arrived, also when none was sent, is
// session.ErrOriginalsNotStored.
func (s *Store) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	return putLines(ctx, s, "/transcript-lines", lines, func(l session.TranscriptLine) sent { return sent{l.Seq, l.Agent, l.Original} })
}

// putLines sends lines in batches.
func putLines[T session.TranscriptLine | session.SubagentLine](ctx context.Context, s *Store, path string, lines []T, of func(T) sent) error {
	for _, l := range lines {
		if err := s.requireFor(ctx, of(l)); err != nil {
			return err
		}
	}
	lines = slices.Clone(lines)
	for i, l := range lines {
		lines[i] = linebatch.Trim(l)
	}
	var tooLarge []int
	for _, batch := range linebatch.Split(lines) {
		if len(batch) == 1 && linebatch.TooLong(batch[0]) {
			tooLarge = append(tooLarge, of(batch[0]).seq)
			continue
		}
		all := make([]sent, len(batch))
		for i, l := range batch {
			all[i] = of(l)
		}
		refused, err := linebatch.Refused(s.putBatch(ctx, path, batch, all...))
		if err != nil {
			return err
		}
		tooLarge = append(tooLarge, refused...)
	}
	if len(tooLarge) > 0 {
		return session.LinesTooLarge{Seqs: tooLarge}
	}
	return nil
}

// sent is what decides how a line is sent, and its number.
type sent struct {
	seq             int
	agent, original string
}

// needsServer reports whether a server without transcriptLines would not keep
// the line whole: it would read another agent's line as Claude Code's, or drop
// the original text.
func (l sent) needsServer() bool {
	return l.original != "" || (l.agent != "" && l.agent != session.AgentClaudeCode)
}

// requireFor refuses a line that the server would not keep whole.
func (s *Store) requireFor(ctx context.Context, l sent) error {
	if !l.needsServer() {
		return nil
	}
	return s.requireTranscriptLines(ctx, "storing the transcript lines of another agent")
}

// putBatch sends the lines as one request with that body. A server from before
// the originals drops them and the agent without a word, and one can still
// answer after the capability was seen, while a deploy is under way: only the
// number in the answer tells that a newer one got the lines, so it has to be
// there also when no line has an original. An answer that names lines as too
// large comes from a newer one still, and needs no number.
func (s *Store) putBatch(ctx context.Context, path string, body any, lines ...sent) error {
	if !slices.ContainsFunc(lines, sent.needsServer) {
		return named(s.do(ctx, "PUT", prefix+path, body, nil), lines)
	}
	var ack struct {
		Originals *int `json:"originals"`
	}
	if err := s.do(ctx, "PUT", prefix+path, body, &ack); err != nil {
		return named(err, lines)
	}
	if ack.Originals == nil {
		s.forgetTranscriptLines()
		return fmt.Errorf("%w: the clued server at %s does not say how many it got, as a version without %s", session.ErrOriginalsNotStored, s.c.BaseURL(), transcriptLines)
	}
	originals := 0
	for _, l := range lines {
		if l.original != "" {
			originals++
		}
	}
	if *ack.Originals != originals {
		return fmt.Errorf("%w: the clued server at %s got %d of %d", session.ErrOriginalsNotStored, s.c.BaseURL(), *ack.Originals, originals)
	}
	return nil
}

// named is err, or the session.LinesTooLarge it stands for: a 413 whose
// problems are the numbers of lines that were sent. Any other 413 is about the
// request as a whole. That tells which line it was only for one sent alone, and
// is the last word on it when it had no original text: without one, the same
// request would be sent again.
func named(err error, lines []sent) error {
	if !errors.Is(err, session.ErrTooLarge) {
		return err
	}
	if seqs := refusedSeqs(err, lines); len(seqs) > 0 {
		return session.LinesTooLarge{Seqs: seqs}
	}
	if len(lines) == 1 && lines[0].original == "" {
		return session.LinesTooLarge{Seqs: []int{lines[0].seq}}
	}
	return err
}

// refusedSeqs is the lines the answer names, or none unless all it names are
// numbers of lines that were sent.
func refusedSeqs(err error, lines []sent) []int {
	var detail *remote.Error
	if !errors.As(err, &detail) {
		return nil
	}
	seqs := make([]int, len(detail.Problems))
	for i, p := range detail.Problems {
		seq, err := strconv.Atoi(p)
		if err != nil || !slices.ContainsFunc(lines, func(l sent) bool { return l.seq == seq }) {
			return nil
		}
		seqs[i] = seq
	}
	return seqs
}

func (s *Store) CountTranscriptLines(ctx context.Context, _ string, sessionID string) (int, error) {
	var n int
	if err := s.do(ctx, "GET", withSession("/transcript-lines/count", sessionID), nil, &n); err != nil {
		return 0, err
	}
	return n, nil
}

func (s *Store) TranscriptLines(ctx context.Context, q session.LineQuery) ([]session.Doc, error) {
	return s.docs(ctx, "POST", prefix+"/transcript-lines/query", q)
}

// OriginalLines needs a server that keeps the texts. A 404 is one that lacks
// the route, never an unknown session, whose answer is empty.
func (s *Store) OriginalLines(ctx context.Context, q session.OriginalQuery) ([]session.OriginalLine, error) {
	const feature = "reading the original text of a transcript"
	if err := s.requireTranscriptLines(ctx, feature); err != nil {
		return nil, err
	}
	out := []session.OriginalLine{}
	err := s.do(ctx, "POST", prefix+"/transcript-lines/originals", q, &out)
	if isMissing(err) {
		s.forgetTranscriptLines()
		return nil, s.tooOld(session.Capabilities{}, feature, transcriptLines) // of the release that answered nothing is known
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpsertSubagentLine sends the line alone, not in an array, so that a server
// from before the batches takes it.
func (s *Store) UpsertSubagentLine(ctx context.Context, l session.SubagentLine) error {
	if err := s.requireFor(ctx, sent{l.Seq, l.Agent, l.Original}); err != nil {
		return err
	}
	if l = linebatch.Trim(l); linebatch.TooLong(l) {
		return session.LinesTooLarge{Seqs: []int{l.Seq}}
	}
	return s.putBatch(ctx, "/subagent-lines", l, sent{l.Seq, l.Agent, l.Original})
}

// UpsertSubagentLines sends the lines as arrays, by the rules of
// UpsertTranscriptLines; an empty batch sends nothing.
func (s *Store) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	return putLines(ctx, s, "/subagent-lines", lines, func(l session.SubagentLine) sent { return sent{l.Seq, l.Agent, l.Original} })
}

func (s *Store) SubagentIDs(ctx context.Context, _ string, sessionID string) ([]string, error) {
	return s.strList(ctx, "GET", withSession("/subagents", sessionID), nil)
}

func (s *Store) SubagentLines(ctx context.Context, _ string, sessionID, subagentID string) ([]session.Doc, error) {
	body := map[string]string{"session_id": sessionID, "subagent_id": subagentID}
	return s.docs(remote.WithTimeout(ctx, wholeTimeout), "POST", prefix+"/subagent-lines/query", body)
}

func (s *Store) InsertOtelEvents(ctx context.Context, events []session.OtelEvent) (int, error) {
	if len(events) == 0 {
		return 0, nil
	}
	var out struct {
		Inserted int `json:"inserted"`
	}
	err := s.do(ctx, "POST", prefix+"/otel-events", events, &out)
	return out.Inserted, err
}

// OtelEvents restores the event's own timestamp and sequence beside the
// times every document has.
func (s *Store) OtelEvents(ctx context.Context, q session.OtelQuery) ([]session.Doc, error) {
	docs, err := s.docs(ctx, "POST", prefix+"/otel-events/query", q)
	for _, d := range docs {
		setTime(d, "timestamp")
		setInt(d, "sequence")
	}
	return docs, err
}

func (s *Store) UpsertBlob(ctx context.Context, b session.Blob) error {
	return s.do(ctx, "PUT", prefix+"/blobs", b, nil)
}

func (s *Store) Blobs(ctx context.Context, _ string, sessionID string) ([]session.Doc, error) {
	return s.docs(remote.WithTimeout(ctx, wholeTimeout), "POST", prefix+"/blobs/query", map[string]string{"session_id": sessionID})
}

// BlobsOfType sends blob_type with the query. An older server ignores it and
// answers every blob, so the answer is filtered here too.
func (s *Store) BlobsOfType(ctx context.Context, _ string, sessionID, blobType string) ([]session.Doc, error) {
	found, err := s.docs(ctx, "POST", prefix+"/blobs/query", map[string]string{"session_id": sessionID, "blob_type": blobType})
	if err != nil {
		return nil, err
	}
	out := found[:0]
	for _, d := range found {
		if d["blob_type"] == blobType {
			out = append(out, d)
		}
	}
	return out, nil
}

// --- enrichment: served on the server, not through this adapter ---

func (s *Store) Unenriched(context.Context, string, string, int) ([]session.Doc, error) {
	return nil, session.ErrUnsupported
}

func (s *Store) UnenrichedSince(context.Context, string, string, time.Time, int) ([]session.Doc, error) {
	return nil, session.ErrUnsupported
}

func (s *Store) UnenrichedAfter(context.Context, string, string, any, time.Time, int) ([]session.Doc, error) {
	return nil, session.ErrUnsupported
}

func (s *Store) SetEnrichment(context.Context, string, any, string, any) error {
	return session.ErrUnsupported
}

func (s *Store) SetEnrichmentFailure(context.Context, string, any, string, string, time.Time) error {
	return session.ErrUnsupported
}

func (s *Store) SetEnrichmentSkipped(context.Context, string, any, string) error {
	return session.ErrUnsupported
}

// SearchVectors is not part of the transport: semantic search runs on the
// server (the search_semantic tool of its MCP endpoint).
func (s *Store) SearchVectors(context.Context, session.VectorQuery) ([]session.Doc, error) {
	return nil, session.ErrUnsupported
}

// ActivityCounts, ErrorCounts and LimitBuckets are not part of the
// transport: the hourly aggregates serve the server's own analytics.
func (s *Store) ActivityCounts(context.Context, session.CountQuery) ([]session.HourCount, error) {
	return nil, session.ErrUnsupported
}

func (s *Store) ErrorCounts(context.Context, session.CountQuery) ([]session.HourCount, error) {
	return nil, session.ErrUnsupported
}

func (s *Store) LimitBuckets(context.Context, session.CountQuery) ([]session.LimitBucket, error) {
	return nil, session.ErrUnsupported
}

// RequeueSkipped is the server's: the enrichment queue is not part of the
// transport.
func (s *Store) RequeueSkipped(context.Context, string, string, string) (int64, error) {
	return 0, session.ErrUnsupported
}

// DeleteSessions asks the server to forget the token's account's sessions.
// A query with no criterion deletes nothing and is not sent (the server
// refuses it).
func (s *Store) DeleteSessions(ctx context.Context, q session.ForgetQuery) (session.Forgotten, error) {
	var out session.Forgotten
	if q.Empty() {
		return session.Forgotten{Sessions: []string{}}, nil
	}
	if err := s.do(ctx, "POST", prefix+"/sessions/delete", q, &out); err != nil {
		return session.Forgotten{Sessions: []string{}}, err
	}
	if out.Sessions == nil {
		out.Sessions = []string{}
	}
	return out, nil
}

// DeleteAccount is the server operator's: the transport offers no way to
// delete an account's data.
func (s *Store) DeleteAccount(context.Context, string) (int64, error) {
	return 0, session.ErrUnsupported
}

// PurgeContent is the server operator's, like DeleteAccount: the transport
// offers no route for it (the server runs it on its own store, a clued
// cloud when a workspace switches to metadata capture).
func (s *Store) PurgeContent(context.Context, string, []string) (session.ContentPurged, error) {
	return session.ContentPurged{}, session.ErrUnsupported
}

// Close is a no-op: the client holds no connection to release.
func (s *Store) Close(context.Context) error { return nil }

// --- result decoding ---

// docs sends a request whose result is a list of documents.
func (s *Store) docs(ctx context.Context, method, path string, in any) ([]session.Doc, error) {
	var out []session.Doc
	if err := s.do(ctx, method, path, in, &out); err != nil {
		return nil, err
	}
	return normalizeDocs(out), nil
}

// strList sends a request whose result is a list of strings.
func (s *Store) strList(ctx context.Context, method, path string, in any) ([]string, error) {
	var out []string
	if err := s.do(ctx, method, path, in, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// timeKeys are the document fields the stores hold as times.
var timeKeys = []string{"created_at", "last_seen", "started_at", "model_changed_at", "model_late_at", "live_state_at", "live_state_seen_at", "at"}

// normalizeDocs normalises a list in place; a nil list becomes an empty one.
func normalizeDocs(docs []session.Doc) []session.Doc {
	if docs == nil {
		return []session.Doc{}
	}
	for i := range docs {
		docs[i] = normalizeDoc(docs[i])
	}
	return docs
}

// normalizeDoc restores the native types of one stored document decoded
// from JSON: its time fields, seq, host.uid and the times under enrichments.
func normalizeDoc(d session.Doc) session.Doc {
	if d == nil {
		return d
	}
	for _, k := range timeKeys {
		setTime(d, k)
	}
	setInt(d, "seq")
	if host := d.Map("host"); host != nil {
		setInt(host, "uid")
	}
	if e := d.Map("enrichments"); e != nil {
		for _, v := range e {
			if entry := session.Doc(asMap(v)); entry != nil {
				setTime(entry, "at")
			}
		}
	}
	return d
}

// normalizeFull normalises a session_full document and its joined lists,
// which become []session.Doc as the local stores return them.
func normalizeFull(d session.Doc) session.Doc {
	d = normalizeDoc(d)
	for _, k := range session.FullLists {
		items, ok := d[k].([]any)
		if !ok {
			continue
		}
		list := make([]session.Doc, 0, len(items))
		for _, item := range items {
			if m := asMap(item); m != nil {
				list = append(list, normalizeDoc(session.Doc(m)))
			}
		}
		d[k] = list
	}
	return d
}

func asMap(v any) map[string]any {
	switch m := v.(type) {
	case map[string]any:
		return m
	case session.Doc:
		return m
	}
	return nil
}

// setTime replaces an RFC 3339 string at key with the time it names.
func setTime(d session.Doc, key string) {
	if s, ok := d[key].(string); ok {
		if at, err := time.Parse(time.RFC3339Nano, s); err == nil {
			d[key] = at
		}
	}
}

// setInt replaces an integral float64 at key with an int.
func setInt(d session.Doc, key string) {
	if f, ok := d[key].(float64); ok && f == float64(int(f)) {
		d[key] = int(f)
	}
}
