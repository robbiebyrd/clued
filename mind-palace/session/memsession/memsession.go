// Package memsession is an in-memory session.Store. It mirrors the MongoDB
// adapter's semantics (unique keys, projections, orderings, the session_full
// join) and backs the use-case tests.
package memsession

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
)

const (
	sessions        = "sessions"
	hookEvents      = "hook_events"
	transcriptLines = "transcript_lines"
	subagentLines   = "subagent_lines"
	blobs           = "blobs"
	otelEvents      = "otel_events"

	maxSessions = 500
)

// Store keeps every collection as a slice of documents guarded by one mutex.
type Store struct {
	mu     sync.Mutex
	nextID int
	cols   map[string][]session.Doc
	// stored is when each document was inserted, by _id (UnenrichedSince).
	stored map[any]time.Time
	// restamp is WithRestamp's.
	restamp bool
}

var _ session.Store = (*Store)(nil)

// Option changes what a store does from New's defaults.
type Option func(*Store)

// WithRestamp makes the store one person's, as mongosession.WithRestamp
// does: an upsert matches a document whatever account it is stored under
// and stamps it with the writer's.
func WithRestamp() Option { return func(s *Store) { s.restamp = true } }

// New returns an empty store.
func New(opts ...Option) *Store {
	s := &Store{cols: map[string][]session.Doc{}, stored: map[any]time.Time{}}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// DeleteSessions deletes the sessions the query selects with their
// documents, oldest first under a limit, and orphaned captures when asked.
func (s *Store) DeleteSessions(_ context.Context, q session.ForgetQuery) (session.Forgotten, error) {
	out := session.Forgotten{Sessions: []string{}}
	if q.AccountID == "" {
		return out, session.ErrNoAccount
	}
	if q.Empty() {
		return out, nil
	}
	var re *regexp.Regexp
	if q.ProjectPathRe != "" {
		var err error
		if re, err = regexp.Compile("(?i)" + q.ProjectPathRe); err != nil {
			return out, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := map[string]bool{}
	if re == nil && q.Before.IsZero() {
		for _, id := range q.SessionIDs {
			ids[id] = true
		}
	} else {
		inSessions := setOf(q.SessionIDs)
		var found []session.Doc
		for _, d := range s.cols[sessions] {
			if !owned(d, q.AccountID) || (len(inSessions) > 0 && !inSessions[strOf(d, "session_id")]) {
				continue
			}
			if re != nil && !re.MatchString(strOf(d, "project_path")) {
				continue
			}
			if !q.Before.IsZero() && !timeOf(d, "last_seen").Before(q.Before) {
				continue
			}
			found = append(found, d)
		}
		sort.SliceStable(found, func(i, j int) bool { return timeOf(found[i], "last_seen").Before(timeOf(found[j], "last_seen")) })
		if q.Limit > 0 && len(found) > q.Limit {
			found, out.More = found[:q.Limit], true
		}
		for _, d := range found {
			ids[strOf(d, "session_id")] = true
		}
		if q.Orphans && re == nil {
			if s.orphans(q, inSessions, ids) {
				out.More = true
			}
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	for name, docs := range s.cols {
		kept := docs[:0]
		for _, d := range docs {
			if owned(d, q.AccountID) && ids[strOf(d, "session_id")] {
				out.Documents++
				s.forget(d)
				continue
			}
			kept = append(kept, d)
		}
		s.cols[name] = kept
	}
	for id := range ids {
		out.Sessions = append(out.Sessions, id)
	}
	sort.Strings(out.Sessions)
	return out, nil
}

// orphans adds to ids, per capture collection, up to q.Limit session ids
// (all with no limit) of the account's documents created before q.Before
// (timestamp for OpenTelemetry events) whose session has no record, oldest
// first; only the ids in inSessions when it is not empty. It reports
// whether a collection held more. Callers hold s.mu.
func (s *Store) orphans(q session.ForgetQuery, inSessions, ids map[string]bool) bool {
	recorded := map[string]bool{}
	for _, d := range s.cols[sessions] {
		if owned(d, q.AccountID) {
			recorded[strOf(d, "session_id")] = true
		}
	}
	more := false
	for _, col := range []string{hookEvents, transcriptLines, subagentLines, blobs, otelEvents} {
		field := "created_at"
		if col == otelEvents {
			field = "timestamp"
		}
		first := map[string]time.Time{}
		for _, d := range s.cols[col] {
			sid := strOf(d, "session_id")
			if sid == "" || !owned(d, q.AccountID) || recorded[sid] || (len(inSessions) > 0 && !inSessions[sid]) {
				continue
			}
			at := timeOf(d, field)
			if at.IsZero() || !at.Before(q.Before) {
				continue
			}
			if prev, seen := first[sid]; !seen || at.Before(prev) {
				first[sid] = at
			}
		}
		found := make([]string, 0, len(first))
		for sid := range first {
			found = append(found, sid)
		}
		sort.Slice(found, func(i, j int) bool {
			if a, b := first[found[i]], first[found[j]]; !a.Equal(b) {
				return a.Before(b)
			}
			return found[i] < found[j]
		})
		if q.Limit > 0 && len(found) > q.Limit {
			found, more = found[:q.Limit], true
		}
		for _, sid := range found {
			ids[sid] = true
		}
	}
	return more
}

// PurgeContent deletes the selected sessions' lines and blobs and strips
// their hook events (session.WithoutContent); session records stay.
func (s *Store) PurgeContent(_ context.Context, accountID string, sessionIDs []string) (session.ContentPurged, error) {
	var out session.ContentPurged
	if accountID == "" {
		return out, session.ErrNoAccount
	}
	ids := setOf(sessionIDs)
	selected := func(d session.Doc) bool {
		return owned(d, accountID) && (len(ids) == 0 || ids[strOf(d, "session_id")])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, name := range []string{transcriptLines, subagentLines, blobs} {
		docs := s.cols[name]
		kept := docs[:0]
		for _, d := range docs {
			if selected(d) {
				out.Deleted++
				s.forget(d)
				continue
			}
			kept = append(kept, d)
		}
		s.cols[name] = kept
	}
	for i, d := range s.cols[hookEvents] {
		if !selected(d) {
			continue
		}
		if stripped, changed := session.WithoutContent(d); changed {
			s.cols[hookEvents][i] = stripped
			out.Stripped++
		}
	}
	for _, d := range s.cols[sessions] {
		if !selected(d) {
			continue
		}
		changed := false
		for _, f := range session.SessionContentFields {
			if _, ok := d[f]; ok {
				delete(d, f)
				changed = true
			}
		}
		if changed {
			out.Sessions++
		}
	}
	return out, nil
}

// DeleteAccount drops every document of every collection stamped with the account.
func (s *Store) DeleteAccount(_ context.Context, accountID string) (int64, error) {
	if accountID == "" {
		return 0, session.ErrNoAccount
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for col, docs := range s.cols {
		kept := docs[:0]
		for _, d := range docs {
			if owned(d, accountID) {
				n++
				s.forget(d)
				continue
			}
			kept = append(kept, d)
		}
		s.cols[col] = kept
	}
	return n, nil
}

// Close is a no-op; the store has nothing to release.
func (s *Store) Close(context.Context) error { return nil }

// --- storage primitives (callers hold s.mu) ---

func (s *Store) insert(col string, d session.Doc) {
	s.nextID++
	d["_id"] = fmt.Sprint(s.nextID)
	s.stored[d["_id"]] = time.Now()
	s.cols[col] = append(s.cols[col], d)
}

// forget drops what the store keeps about a deleted document besides the
// document itself.
func (s *Store) forget(d session.Doc) { delete(s.stored, d["_id"]) }

func (s *Store) find(col string, match func(session.Doc) bool) session.Doc {
	for _, d := range s.cols[col] {
		if match(d) {
			return d
		}
	}
	return nil
}

func (s *Store) filter(col string, match func(session.Doc) bool) []session.Doc {
	var out []session.Doc
	for _, d := range s.cols[col] {
		if match(d) {
			out = append(out, d)
		}
	}
	return out
}

// upsert applies set to the document matching key, or inserts a new one made
// of key, set and onInsert. It returns the stored document. Unless the store
// restamps, a document another account holds is left as it is and nothing is
// inserted under a session whose record is another account's; it then returns
// nil, and the caller must not touch the document either.
func (s *Store) upsert(col, accountID string, key, set, onInsert session.Doc) session.Doc {
	d := s.find(col, func(d session.Doc) bool { return hasFields(d, key) })
	if !s.restamp && (d != nil && !owned(d, accountID) || col != sessions && s.sessionHeld(accountID, strOf(key, "session_id"))) {
		return nil
	}
	if d == nil {
		d = session.Doc{}
		for k, v := range key {
			d[k] = v
		}
		for k, v := range onInsert {
			d[k] = deepCopy(v)
		}
		s.insert(col, d)
	}
	for k, v := range set {
		d[k] = deepCopy(v)
	}
	return d
}

// sessionHeld reports whether the session has a record, and only of another
// account.
func (s *Store) sessionHeld(accountID, sessionID string) bool {
	return s.ownedSession(accountID, sessionID) == nil && s.find(sessions, func(d session.Doc) bool { return d["session_id"] == sessionID }) != nil
}

func hasFields(d, fields session.Doc) bool {
	for k, v := range fields {
		if d[k] != v {
			return false
		}
	}
	return true
}

// --- copying and shaping ---

func deepCopy(v any) any {
	switch x := v.(type) {
	case session.Doc:
		return copyDoc(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = deepCopy(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = deepCopy(e)
		}
		return out
	case []session.Doc:
		out := make([]session.Doc, len(x))
		for i, e := range x {
			out[i] = copyDoc(e)
		}
		return out
	case []string:
		return append([]string(nil), x...)
	case []int8:
		return append([]int8(nil), x...)
	}
	return v
}

func copyDoc(d session.Doc) session.Doc {
	out := make(session.Doc, len(d))
	for k, v := range d {
		out[k] = deepCopy(v)
	}
	return out
}

// without returns a copy of d minus the named fields.
func without(d session.Doc, fields ...string) session.Doc {
	out := copyDoc(d)
	for _, f := range fields {
		delete(out, f)
	}
	return out
}

// project returns a copy of d holding only the named fields that are present.
func project(d session.Doc, fields ...string) session.Doc {
	out := session.Doc{}
	for _, f := range fields {
		if v, ok := d[f]; ok {
			out[f] = deepCopy(v)
		}
	}
	return out
}

func hostDoc(h *session.HostInfo) session.Doc {
	var ip, mac any
	if h.IP != nil {
		ip = *h.IP
	}
	if h.MAC != nil {
		mac = *h.MAC
	}
	return session.Doc{
		"hostname": h.Hostname, "ip": ip, "mac": mac, "username": h.Username, "uid": h.UID,
		"platform": h.Platform, "arch": h.Arch, "os_release": h.OSRelease, "os_type": h.OSType,
	}
}

// present adds the string fields whose value is not empty.
func present(d session.Doc, fields map[string]string) {
	for k, v := range fields {
		if v != "" {
			d[k] = v
		}
	}
}

// --- sorting and matching ---

func timeOf(d session.Doc, key string) time.Time {
	t, _ := d[key].(time.Time)
	return t
}

func intOf(d session.Doc, key string) int {
	n, _ := d[key].(int)
	return n
}

// numOf reads a number of any type a stored or decoded document holds.
func numOf(d session.Doc, key string) int64 {
	switch n := d[key].(type) {
	case int:
		return int64(n)
	case int32:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	}
	return 0
}

func strOf(d session.Doc, key string) string {
	s, _ := d.String(key)
	return s
}

// compileRe compiles a case-insensitive regex; nil when pattern is empty.
func compileRe(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		return nil, nil
	}
	return regexp.Compile("(?i)" + pattern)
}

func matches(re *regexp.Regexp, d session.Doc, keys ...string) bool {
	if re == nil {
		return true
	}
	for _, k := range keys {
		if s, ok := d.String(k); ok && re.MatchString(s) {
			return true
		}
	}
	return false
}

func owned(d session.Doc, accountID string) bool { return strOf(d, "account_id") == accountID }

// page applies offset and limit; a limit of zero or less means no limit.
func page(docs []session.Doc, offset, limit int) []session.Doc {
	if offset >= len(docs) {
		return []session.Doc{}
	}
	docs = docs[offset:]
	if limit > 0 && limit < len(docs) {
		docs = docs[:limit]
	}
	return docs
}

// copies returns copies of docs with the named fields removed.
func copies(docs []session.Doc, drop ...string) []session.Doc {
	out := make([]session.Doc, len(docs))
	for i, d := range docs {
		out[i] = without(d, drop...)
	}
	return out
}

// --- sessions ---

func (s *Store) UpsertSession(_ context.Context, in session.Session) error {
	in.GitOrigin = gitinfo.WithoutLogin(in.GitOrigin)
	s.mu.Lock()
	defer s.mu.Unlock()
	set := session.Doc{"session_id": in.SessionID, "last_seen": in.LastSeen}
	present(set, map[string]string{
		"transcript_path": in.TranscriptPath, "cwd": in.Cwd, "project_path": in.ProjectPath,
		"git_origin": in.GitOrigin, "git_branch": in.GitBranch, "account_id": in.AccountID,
		"project_slug": session.ProjectSlugOf(in), "agent": in.Agent,
	})
	if in.Host != nil {
		set["host"] = hostDoc(in.Host)
	}
	if len(in.RolloutFiles) > 0 {
		files := make([]any, len(in.RolloutFiles))
		for i, f := range in.RolloutFiles {
			files[i] = map[string]any{"thread_id": f.ThreadID, "name": f.Name, "first_seq": f.FirstSeq, "head": f.Head}
		}
		set["rollout_files"] = files
	}
	if in.IfMissing {
		if d := s.find(sessions, func(d session.Doc) bool { return d["session_id"] == in.SessionID }); d != nil && (s.restamp || owned(d, in.AccountID)) {
			if !in.KeepAccount {
				present(d, map[string]string{"account_id": in.AccountID})
			}
			return nil
		}
	}
	if s.upsert(sessions, in.AccountID, session.Doc{"session_id": in.SessionID}, set, session.Doc{"started_at": in.LastSeen}) == nil {
		session.LogRefused(slog.Default(), sessions, []session.SessionRef{{AccountID: in.AccountID, SessionID: in.SessionID}})
	}
	return nil
}

func (s *Store) TouchSession(_ context.Context, accountID, sessionID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.ownedSession(accountID, sessionID); d != nil {
		if !after(d, "last_seen", at) {
			d["last_seen"] = at
		}
	}
	return nil
}

// after reports whether the record has a time under key that is after at.
func after(d session.Doc, key string, at time.Time) bool {
	t, _ := d[key].(time.Time)
	return t.After(at)
}

func (s *Store) SetGitInfoIfMissing(_ context.Context, accountID, sessionID, origin, branch string) error {
	origin = gitinfo.WithoutLogin(origin)
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.find(sessions, func(d session.Doc) bool {
		return d["session_id"] == sessionID && (s.restamp || owned(d, accountID))
	})
	if d == nil || d["git_origin"] != nil {
		return nil
	}
	d["git_origin"] = origin
	if slug := session.ProjectSlugOf(session.Session{GitOrigin: origin}); slug != "" {
		d["project_slug"] = slug
	}
	if branch != "" {
		d["git_branch"] = branch
	}
	return nil
}

func (s *Store) SetModel(_ context.Context, accountID, sessionID, model string, at time.Time) (string, bool, error) {
	return s.setModel(accountID, sessionID, model, at, false)
}

func (s *Store) SetModelIfNewest(_ context.Context, accountID, sessionID, model string, at time.Time) (string, bool, error) {
	return s.setModel(accountID, sessionID, model, at, true)
}

func (s *Store) setModel(accountID, sessionID, model string, at time.Time, ifNewest bool) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if model == "" {
		return "", false, nil
	}
	d := s.ownedSession(accountID, sessionID)
	if d == nil {
		return "", false, session.ErrNotFound
	}
	previous := strOf(d, "model")
	_, late := d["model_late_at"]
	if ifNewest && previous != "" && (after(d, "model_late_at", at) || after(d, "model_changed_at", at) || !late && after(d, "last_seen", at)) {
		return previous, false, nil
	}
	if ifNewest && previous == model && !late {
		return previous, false, nil // it stays a live one
	}
	if ifNewest {
		d["model_late_at"] = at
	} else {
		delete(d, "model_late_at")
	}
	if previous == model {
		return previous, false, nil
	}
	d["model"], d["model_changed_at"] = model, at
	return previous, true, nil
}

func (s *Store) SetSessionMeta(_ context.Context, accountID, sessionID string, fields session.Doc) error {
	if len(fields) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.ownedSession(accountID, sessionID)
	if d == nil {
		return session.ErrNotFound
	}
	session.EachMetaPath(fields, func(path []string, v any) {
		at := d
		for _, name := range path[:len(path)-1] {
			next, ok := at[name].(session.Doc)
			if !ok {
				next = session.Doc{}
				at[name] = next
			}
			at = next
		}
		at[path[len(path)-1]] = deepCopy(v)
	})
	return nil
}

func (s *Store) SetLiveState(_ context.Context, accountID, sessionID, state, reason string, at time.Time) (string, bool, error) {
	if state == "" {
		return "", false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.ownedSession(accountID, sessionID)
	if d == nil {
		return "", false, session.ErrNotFound
	}
	previous := strOf(d, "live_state")
	latest, ok := d["live_state_seen_at"].(time.Time)
	if !ok {
		latest = timeOf(d, "live_state_at")
	}
	if at.Before(latest) {
		return previous, false, nil
	}
	d["live_state_seen_at"] = at
	if previous == state {
		return previous, false, nil
	}
	d["live_state"], d["live_state_at"], d["live_state_reason"] = state, at, reason
	return previous, true, nil
}

func (s *Store) StateChanges(_ context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	inSessions := setOf(q.SessionIDs)
	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.filter(hookEvents, func(d session.Doc) bool {
		if strOf(d, "hook_event_name") != session.StateChangedEventName || !owned(d, q.AccountID) {
			return false
		}
		if len(inSessions) > 0 && !inSessions[strOf(d, "session_id")] {
			return false
		}
		return q.Since.IsZero() || !timeOf(d, "created_at").Before(q.Since)
	})
	sort.SliceStable(found, func(i, j int) bool { return timeOf(found[i], "created_at").After(timeOf(found[j], "created_at")) })
	out := []session.Doc{}
	for _, d := range page(found, 0, q.Limit) {
		out = append(out, project(d, "session_id", "from", "to", "reason", "at", "created_at"))
	}
	return out, nil
}

func (s *Store) RejectedToolUses(_ context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	inSessions := setOf(q.SessionIDs)
	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.filter(transcriptLines, func(d session.Doc) bool {
		if !owned(d, q.AccountID) || (len(inSessions) > 0 && !inSessions[strOf(d, "session_id")]) {
			return false
		}
		if rejected, _ := d.Map("enrichments").Map("error-flag")["rejected"].(bool); !rejected {
			return false
		}
		return q.Since.IsZero() || !timeOf(d, "created_at").Before(q.Since)
	})
	sort.SliceStable(found, func(i, j int) bool {
		ti, tj := timeOf(found[i], "created_at"), timeOf(found[j], "created_at")
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return intOf(found[i], "seq") > intOf(found[j], "seq")
	})
	out := []session.Doc{}
	for _, d := range page(found, 0, q.Limit) {
		p := project(d, "session_id", "seq", "created_at")
		p["enrichments"] = session.Doc{"error-flag": deepCopy(d.Map("enrichments")["error-flag"])}
		out = append(out, p)
	}
	return out, nil
}

func (s *Store) LastModelBefore(_ context.Context, accountID, sessionID string, seq int, at time.Time) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	best, bestSeq := "", -1
	for _, d := range s.filter(transcriptLines, func(d session.Doc) bool { return owned(d, accountID) && strOf(d, "session_id") == sessionID }) {
		lineSeq := intOf(d, "seq")
		if seq >= 0 && lineSeq >= seq || !at.IsZero() && timeOf(d, "created_at").After(at) || lineSeq <= bestSeq {
			continue
		}
		if model := lineModel(d); model != "" {
			best, bestSeq = model, lineSeq
		}
	}
	return best, nil
}

// lineModel is the model of a line's record, or of the line itself when it
// has neither a record nor an agent (stored before there were records). A
// line that names another thread, such as the usage records a copied fork
// holds of its parent, gives none; the stored record leaves the thread out.
func lineModel(d session.Doc) string {
	if d["agent_line"] == nil && strOf(d, "agent") == "" {
		return session.LineModel(d)
	}
	if thread := strOf(d.Map("line").Map("payload"), "thread_id"); thread != "" && thread != strOf(d, "session_id") {
		return ""
	}
	return strOf(d.Map("agent_line"), "model")
}

func (s *Store) ownedSession(accountID, sessionID string) session.Doc {
	return s.find(sessions, func(d session.Doc) bool { return d["session_id"] == sessionID && owned(d, accountID) })
}

func (s *Store) GetSession(_ context.Context, accountID, sessionID string) (session.Doc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.ownedSession(accountID, sessionID)
	if d == nil {
		return nil, session.ErrNotFound
	}
	return without(d, "_id"), nil
}

func (s *Store) FindSessions(_ context.Context, q session.SessionQuery) ([]session.Doc, error) {
	projectRe, err := compileRe(q.ProjectPathRe)
	if err != nil {
		return nil, err
	}
	originRe, err := compileRe(q.GitOriginRe)
	if err != nil {
		return nil, err
	}
	queryRe, err := compileRe(q.QueryRe)
	if err != nil {
		return nil, err
	}
	titleRe, err := compileRe(q.TitleRe)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	inStates := setOf(q.LiveStates)
	inSlugs := setOf(q.ProjectSlugs)
	inAgents := setOf(q.Agents)
	found := s.filter(sessions, func(d session.Doc) bool {
		if len(inStates) > 0 && !inStates[strOf(d, "live_state")] {
			return false
		}
		if len(inSlugs) > 0 && !inSlugs[strOf(d, "project_slug")] {
			return false
		}
		if len(inAgents) > 0 && !inAgents[agentOf(d)] {
			return false
		}
		if !matches(titleRe, d, "title") {
			return false
		}
		lastSeen := timeOf(d, "last_seen")
		if !q.LastSeenFrom.IsZero() && lastSeen.Before(q.LastSeenFrom) || !q.LastSeenBefore.IsZero() && !lastSeen.Before(q.LastSeenBefore) {
			return false
		}
		return owned(d, q.AccountID) && matches(projectRe, d, "project_path") &&
			matches(originRe, d, "git_origin") && matches(queryRe, d, "project_path", "cwd")
	})
	sort.SliceStable(found, func(i, j int) bool { return timeOf(found[i], "last_seen").After(timeOf(found[j], "last_seen")) })

	limit := q.Limit
	if limit <= 0 || limit > maxSessions {
		limit = maxSessions
	}
	out := []session.Doc{}
	for _, d := range page(found, 0, limit) {
		p := project(d, "session_id", "project_path", "git_origin", "git_branch", "agent", "project_slug", "cwd", "model", "live_state", "live_state_at", "live_state_reason",
			"title", "title_kind", "slug", "permission_mode", "pr_link", "worktree", "entrypoint", "claude_version", session.LinksField, session.UserLinksField, "started_at", "last_seen")
		if hostname, ok := d.Map("host")["hostname"]; ok {
			p["host"] = session.Doc{"hostname": hostname}
		}
		out = append(out, p)
	}
	return out, nil
}

// --- hook events ---

func (s *Store) InsertHookEvent(_ context.Context, ev session.Doc) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if hash := memoryHash(ev); hash != "" {
		acc := strOf(ev, "account_id")
		if dup := s.find(hookEvents, func(d session.Doc) bool { return strOf(d, "account_id") == acc && memoryHash(d) == hash }); dup != nil {
			return nil
		}
	}
	s.insert(hookEvents, copyDoc(ev))
	return nil
}

// memoryHash is the hash of a MemorySaved event, empty for anything else.
func memoryHash(d session.Doc) string {
	if strOf(d, "hook_event_name") != session.MemoryEventName {
		return ""
	}
	return strOf(d.Map("memory"), "hash")
}

func (s *Store) MemoryEvents(_ context.Context, q session.MemoryQuery) ([]session.Doc, error) {
	re, err := compileRe(q.PatternRe)
	if err != nil {
		return nil, err
	}
	inSessions := map[string]bool{}
	for _, id := range q.SessionIDs {
		inSessions[id] = true
	}
	inKinds, inProjects, inIDs := set(q.Kinds), set(q.Projects), set(q.IDs)

	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.filter(hookEvents, func(d session.Doc) bool {
		if strOf(d, "hook_event_name") != session.MemoryEventName || !owned(d, q.AccountID) {
			return false
		}
		if len(inSessions) > 0 && !inSessions[strOf(d, "session_id")] {
			return false
		}
		mem := d.Map("memory")
		if len(inKinds) > 0 && !inKinds[strOf(mem, "kind")] {
			return false
		}
		if len(inProjects) > 0 && !inProjects[strOf(mem, "project")] {
			return false
		}
		if len(inIDs) > 0 && !inIDs[strOf(mem, "id")] {
			return false
		}
		if private, _ := mem["private"].(bool); private && !q.IncludePrivate {
			return false
		}
		at := timeOf(d, "created_at")
		if (!q.Since.IsZero() && at.Before(q.Since)) || (!q.Until.IsZero() && !at.Before(q.Until)) {
			return false
		}
		text, isString := mem.String("text")
		return isString && (re == nil || re.MatchString(text))
	})
	sort.SliceStable(found, func(i, j int) bool { return timeOf(found[i], "created_at").After(timeOf(found[j], "created_at")) })

	out := []session.Doc{}
	for _, d := range page(found, 0, q.Limit) {
		out = append(out, project(d, "session_id", "cwd", "memory", "created_at"))
	}
	return out, nil
}

func (s *Store) DeleteMemory(_ context.Context, q session.MemoryDelete) (int, error) {
	if q.AccountID == "" {
		return 0, session.ErrNoAccount
	}
	if q.Empty() {
		return 0, nil
	}
	ids, hashes := set(q.IDs), set(q.Hashes)
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	kept := s.cols[hookEvents][:0]
	for _, d := range s.cols[hookEvents] {
		mem := d.Map("memory")
		if strOf(d, "hook_event_name") == session.MemoryEventName && owned(d, q.AccountID) &&
			(ids[strOf(mem, "id")] && strOf(mem, "id") != "" || hashes[strOf(mem, "hash")] && strOf(mem, "hash") != "") {
			n++
			s.forget(d)
			continue
		}
		kept = append(kept, d)
	}
	s.cols[hookEvents] = kept
	return n, nil
}

// set is the set of the strings.
func set(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, v := range values {
		out[v] = true
	}
	return out
}

// limitProjection is what LimitSamples returns of a LimitsSampled event.
var limitProjection = []string{"session_id", "cwd", "model", "version", "context_window", "rate_limits", "cost", "live_state", "sampled_at", "created_at"}

func (s *Store) LimitSamples(_ context.Context, q session.LimitQuery) ([]session.Doc, error) {
	inSessions := map[string]bool{}
	for _, id := range q.SessionIDs {
		inSessions[id] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.filter(hookEvents, func(d session.Doc) bool {
		if strOf(d, "hook_event_name") != session.LimitsEventName || !owned(d, q.AccountID) {
			return false
		}
		if len(inSessions) > 0 && !inSessions[strOf(d, "session_id")] {
			return false
		}
		return q.Since.IsZero() || !timeOf(d, "created_at").Before(q.Since)
	})
	sort.SliceStable(found, func(i, j int) bool { return timeOf(found[i], "created_at").After(timeOf(found[j], "created_at")) })
	out := []session.Doc{}
	for _, d := range page(found, 0, q.Limit) {
		out = append(out, project(d, limitProjection...))
	}
	return out, nil
}

// --- OpenTelemetry events ---

var otelProjection = []string{"session_id", "prompt_id", "name", "sequence", "timestamp", "attributes", "redacted", "created_at"}

// InsertOtelEvents stores each event unless one with the same account,
// session, name, sequence and timestamp is stored.
func (s *Store) InsertOtelEvents(_ context.Context, events []session.OtelEvent) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	inserted := 0
	for _, e := range events {
		at := e.Timestamp.UTC()
		if s.find(otelEvents, func(d session.Doc) bool {
			return owned(d, e.AccountID) && strOf(d, "session_id") == e.SessionID && strOf(d, "name") == e.Name &&
				numOf(d, "sequence") == e.Sequence && timeOf(d, "timestamp").Equal(at)
		}) != nil {
			continue
		}
		d := session.Doc{"session_id": e.SessionID, "name": e.Name, "sequence": e.Sequence, "timestamp": at,
			"attributes": deepCopy(e.Attributes), "created_at": time.Now()}
		present(d, map[string]string{"account_id": e.AccountID, "prompt_id": e.PromptID})
		withRedacted(d, e.Redacted)
		s.insert(otelEvents, d)
		inserted++
	}
	return inserted, nil
}

func (s *Store) OtelEvents(_ context.Context, q session.OtelQuery) ([]session.Doc, error) {
	inSessions, names := setOf(q.SessionIDs), setOf(q.Names)
	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.filter(otelEvents, func(d session.Doc) bool {
		switch {
		case !owned(d, q.AccountID),
			len(inSessions) > 0 && !inSessions[strOf(d, "session_id")],
			len(names) > 0 && !names[strOf(d, "name")],
			q.PromptID != "" && strOf(d, "prompt_id") != q.PromptID:
			return false
		}
		return q.Since.IsZero() || !timeOf(d, "timestamp").Before(q.Since)
	})
	sort.SliceStable(found, func(i, j int) bool {
		if a, b := timeOf(found[i], "timestamp"), timeOf(found[j], "timestamp"); !a.Equal(b) {
			return a.After(b)
		}
		return numOf(found[i], "sequence") > numOf(found[j], "sequence")
	})
	out := []session.Doc{}
	for _, d := range page(found, 0, q.Limit) {
		out = append(out, project(d, otelProjection...))
	}
	return out, nil
}

func (s *Store) HookEventIDsByToolUse(_ context.Context, accountID, sessionID string, toolUseIDs []string) ([]string, error) {
	wanted := map[string]bool{}
	for _, id := range toolUseIDs {
		wanted[id] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := []string{}
	for _, d := range s.filter(hookEvents, func(d session.Doc) bool {
		return owned(d, accountID) && (sessionID == "" || d["session_id"] == sessionID) && wanted[strOf(d.Map("agent_event").Map("tool"), "call_id")]
	}) {
		ids = append(ids, d["_id"].(string))
	}
	return ids, nil
}

func (s *Store) HookEventsWithout(_ context.Context, field string, after any, limit int) ([]session.Doc, error) {
	if err := session.CheckHookEventFillField(field); err != nil {
		return nil, err
	}
	from := int64(-1)
	if after != nil {
		from = idNumber(after)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := s.filter(hookEvents, func(d session.Doc) bool {
		return idNumber(d["_id"]) > from && d.Map(field)["v"] == nil
	})
	sort.SliceStable(pending, func(i, j int) bool { return idNumber(pending[i]["_id"]) < idNumber(pending[j]["_id"]) })
	return copies(page(pending, 0, limit)), nil
}

func (s *Store) SetHookEventFieldIfAbsent(_ context.Context, id any, field string, value any) (bool, error) {
	if err := session.CheckHookEventFillField(field); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.find(hookEvents, func(d session.Doc) bool { return d["_id"] == id })
	if d == nil {
		return false, nil
	}
	// Absent means what HookEventsWithout scans for: no field, a null, or an
	// object without v (a malformed projection is repaired, not rescanned).
	if d.Map(field)["v"] != nil {
		return false, nil
	}
	d[field] = storable(value)
	return true, nil
}

func (s *Store) AgentEventSessions(_ context.Context, agent string) ([]session.SessionRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[session.SessionRef]bool{}
	out := []session.SessionRef{}
	for _, d := range s.filter(hookEvents, func(d session.Doc) bool {
		return (strOf(d.Map("agent_event"), "agent") == agent || strOf(d, "clued_agent") == agent) && strOf(d, "session_id") != ""
	}) {
		ref := session.SessionRef{AccountID: strOf(d, "account_id"), SessionID: strOf(d, "session_id")}
		if !seen[ref] {
			seen[ref] = true
			out = append(out, ref)
		}
	}
	sortRefs(out)
	return out, nil
}

func (s *Store) HasHookEvent(_ context.Context, accountID, sessionID, agent string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.filter(hookEvents, func(d session.Doc) bool {
		return strOf(d, "session_id") == sessionID && strOf(d, "clued_agent") == agent && !slices.Contains(session.CluedRecordNames, strOf(d, "hook_event_name")) && (owned(d, accountID) || owned(d, ""))
	})) > 0, nil
}

// sortRefs orders refs by account, then session id.
func sortRefs(refs []session.SessionRef) {
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].AccountID != refs[j].AccountID {
			return refs[i].AccountID < refs[j].AccountID
		}
		return refs[i].SessionID < refs[j].SessionID
	})
}

func (s *Store) BashEvents(_ context.Context, q session.CommandQuery) ([]session.CommandRow, error) {
	re, err := compileRe(q.PatternRe)
	if err != nil {
		return nil, err
	}
	inSessions := setOf(q.SessionIDs)

	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.filter(hookEvents, func(d session.Doc) bool {
		if !owned(d, q.AccountID) || (len(inSessions) > 0 && !inSessions[strOf(d, "session_id")]) {
			return false
		}
		tool := d.Map("agent_event").Map("tool")
		if kind, _ := tool.String("kind"); kind != "shell" {
			return false
		}
		cmd, isString := tool.String("command")
		return isString && (re == nil || re.MatchString(cmd))
	})
	sort.SliceStable(found, func(i, j int) bool { return timeOf(found[i], "created_at").After(timeOf(found[j], "created_at")) })

	out := []session.CommandRow{}
	for _, d := range page(found, 0, q.Limit) {
		ev := d.Map("agent_event")
		tool := ev.Map("tool")
		out = append(out, session.CommandRow{
			SessionID: strOf(d, "session_id"),
			Agent:     strOf(ev, "agent"),
			CallID:    strOf(tool, "call_id"),
			Command:   strOf(tool, "command"),
			CreatedAt: timeOf(d, "created_at"),
		})
	}
	return out, nil
}

// fileOps are the operations a tool.post row can have; a tool.pre row has
// read or list.
var (
	preFileOps  = map[string]bool{"read": true, "list": true}
	postFileOps = map[string]bool{"write": true, "edit": true, "delete": true, "move": true}
)

// enrichedFile is the entry of an enrichment's files list for path.
func enrichedFile(d session.Doc, enrichment, path string) session.Doc {
	for _, f := range d.Map("enrichments").Map(enrichment).Docs("files") {
		if p, _ := f.String("file_path"); p == path {
			return f
		}
	}
	return nil
}

func (s *Store) FileEvents(_ context.Context, q session.FileQuery) ([]session.FileRow, error) {
	re, err := compileRe(q.PathRe)
	if err != nil {
		return nil, err
	}
	inSessions := setOf(q.SessionIDs)
	s.mu.Lock()
	defer s.mu.Unlock()
	events := s.filter(hookEvents, func(d session.Doc) bool {
		return owned(d, q.AccountID) && (len(inSessions) == 0 || inSessions[strOf(d, "session_id")])
	})
	sort.SliceStable(events, func(i, j int) bool { return timeOf(events[i], "created_at").After(timeOf(events[j], "created_at")) })

	out := []session.FileRow{}
	for _, d := range events {
		ev := d.Map("agent_event")
		kind, _ := ev.String("kind")
		tool := ev.Map("tool")
		seen := map[string]bool{}
		for _, f := range tool.Docs("files") {
			path, _ := f.String("path")
			op, _ := f.String("op")
			// A file is a path: a path named twice by one event is one row.
			if seen[path] {
				continue
			}
			seen[path] = true
			if path == "" || (re != nil && !re.MatchString(path)) {
				continue
			}
			row := session.FileRow{
				SessionID: strOf(d, "session_id"),
				AgentID:   strOf(ev.Map("subagent"), "id"),
				AgentType: strOf(ev.Map("subagent"), "type"),
				Agent:     strOf(ev, "agent"),
				Kind:      kind,
				Tool:      strOf(tool, "name"),
				CallID:    strOf(tool, "call_id"),
				Path:      path,
				Op:        op,
				From:      strOf(f, "from"),
				CreatedAt: timeOf(d, "created_at"),
			}
			switch {
			case kind == "tool.pre" && preFileOps[op]:
			case kind == "tool.post" && postFileOps[op]:
				// A change is a row whether or not edit-diff-stats-v2 has
				// measured it yet; unmeasured, it has no lines and no span.
				if stats := enrichedFile(d, "edit-diff-stats-v2", path); stats != nil {
					row.LinesAdded, row.LinesRemoved, row.Span = stats.Int("lines_added"), stats.Int("lines_removed"), strOf(stats, "span")
				}
			default:
				continue
			}
			tracked := enrichedFile(d, "file-tracker-v2", path)
			row.Language, row.ArtifactType = strOf(tracked, "language"), strOf(tracked, "artifact_type")
			out = append(out, row)
			if q.Limit > 0 && len(out) == q.Limit {
				return out, nil
			}
		}
	}
	return out, nil
}

func (s *Store) ErrorLines(_ context.Context, q session.ErrorQuery) ([]session.Doc, error) {
	inSessions, inTypes := setOf(q.SessionIDs), setOf(q.Types)
	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.filter(transcriptLines, func(d session.Doc) bool {
		if !owned(d, q.AccountID) || (len(inSessions) > 0 && !inSessions[strOf(d, "session_id")]) {
			return false
		}
		flag := d.Map("enrichments").Map("error-flag")
		if isErr, _ := flag["is_error"].(bool); !isErr {
			return false
		}
		typ, _ := flag.String("error_type")
		return len(inTypes) == 0 || inTypes[typ]
	})
	sort.SliceStable(found, func(i, j int) bool {
		ti, tj := timeOf(found[i], "created_at"), timeOf(found[j], "created_at")
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return intOf(found[i], "seq") > intOf(found[j], "seq")
	})
	out := []session.Doc{}
	for _, d := range page(found, 0, q.Limit) {
		p := project(d, "session_id", "seq", "line", "agent", "created_at")
		p["enrichments"] = session.Doc{"error-flag": deepCopy(d.Map("enrichments")["error-flag"])}
		out = append(out, p)
	}
	return out, nil
}

func (s *Store) Activities(_ context.Context, q session.ActivityQuery) ([]session.Doc, error) {
	inSessions, inKinds := setOf(q.SessionIDs), setOf(q.Kinds)
	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.filter(transcriptLines, func(d session.Doc) bool {
		if !owned(d, q.AccountID) || (len(inSessions) > 0 && !inSessions[strOf(d, "session_id")]) {
			return false
		}
		activity := d.Map("enrichments").Map("activity-kind")
		if activity == nil {
			return false
		}
		if kind, _ := activity.String("kind"); len(inKinds) > 0 && !inKinds[kind] {
			return false
		}
		return q.Since.IsZero() || !timeOf(d, "created_at").Before(q.Since)
	})
	sort.SliceStable(found, func(i, j int) bool {
		ti, tj := timeOf(found[i], "created_at"), timeOf(found[j], "created_at")
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return intOf(found[i], "seq") > intOf(found[j], "seq")
	})
	out := []session.Doc{}
	for _, d := range page(found, 0, q.Limit) {
		p := project(d, "session_id", "seq", "created_at")
		line := session.Doc{}
		for _, k := range []string{"timestamp", "cwd"} {
			if v, ok := d.Line()[k]; ok {
				line[k] = v
			}
		}
		if len(line) > 0 {
			p["line"] = line
		}
		if agent := strOf(d, "agent"); agent != "" {
			p["agent"] = agent
			if cwd := strOf(d.Map("agent_line"), "cwd"); cwd != "" {
				p["agent_line"] = session.Doc{"cwd": cwd}
			}
		}
		p["enrichments"] = session.Doc{"activity-kind": deepCopy(d.Map("enrichments")["activity-kind"])}
		for _, name := range []string{"tool-result-detail", "system-record"} {
			if detail, ok := d.Map("enrichments")[name]; ok {
				p["enrichments"].(session.Doc)[name] = deepCopy(detail)
			}
		}
		out = append(out, p)
	}
	return out, nil
}

func setOf(values []string) map[string]bool {
	out := map[string]bool{}
	for _, v := range values {
		out[v] = true
	}
	return out
}

// --- transcript, subagent lines and blobs ---

// lineUnit names the fields that are one unit with "line", which every write
// has: a write sets those present and removes those absent.
var lineUnit = []string{"agent", "agent_line", "original", "original_bytes"}

// originalFields are the exact text of a line, which only OriginalLines
// returns: not even the enrichment reads have it.
var originalFields = []string{"original", "original_bytes"}

// hiddenLineFields are left out of every read that returns whole lines.
var hiddenLineFields = append([]string{"agent_line"}, originalFields...)

// lineSet is the unit of a line, the fields that are present.
func lineSet(line any, agent string, r *record.Record, original string, originalBytes int) session.Doc {
	set := session.Doc{"line": line}
	present(set, map[string]string{"agent": agent, "original": original})
	if r != nil {
		set["agent_line"] = storable(r)
	}
	if originalBytes != 0 {
		set["original_bytes"] = originalBytes
	}
	return set
}

// upsertLine upserts a line and removes the fields of lineUnit that set does
// not have. A line that upsert leaves out keeps all of its fields; stored is
// then false.
func (s *Store) upsertLine(col, accountID string, key, set session.Doc, now time.Time) (stored bool) {
	d := s.upsert(col, accountID, key, set, session.Doc{"created_at": now})
	if d == nil {
		return false
	}
	for _, f := range lineUnit {
		if _, ok := set[f]; !ok {
			delete(d, f)
		}
	}
	return true
}

func (s *Store) UpsertTranscriptLines(_ context.Context, lines []session.TranscriptLine) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	var refused []session.SessionRef
	for _, l := range lines {
		set := lineSet(l.Line, l.Agent, l.AgentLine, l.Original, l.OriginalBytes)
		set["session_id"], set["seq"] = l.SessionID, l.Seq
		present(set, map[string]string{"account_id": l.AccountID})
		if l.Host != nil {
			set["host"] = hostDoc(l.Host)
		}
		withRedacted(set, l.Redacted)
		if !s.upsertLine(transcriptLines, l.AccountID, session.Doc{"session_id": l.SessionID, "seq": l.Seq}, set, now) {
			refused = append(refused, session.SessionRef{AccountID: l.AccountID, SessionID: l.SessionID})
		}
	}
	session.LogRefused(slog.Default(), transcriptLines, refused)
	return nil
}

func (s *Store) CountTranscriptLines(_ context.Context, accountID, sessionID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.filter(transcriptLines, func(d session.Doc) bool {
		return d["session_id"] == sessionID && owned(d, accountID)
	})), nil
}

func (s *Store) TranscriptLines(_ context.Context, q session.LineQuery) ([]session.Doc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.filter(transcriptLines, func(d session.Doc) bool {
		return d["session_id"] == q.SessionID && (q.AccountID == "" || owned(d, q.AccountID))
	})
	sort.SliceStable(found, func(i, j int) bool {
		if q.Descending {
			return intOf(found[i], "seq") > intOf(found[j], "seq")
		}
		return intOf(found[i], "seq") < intOf(found[j], "seq")
	})
	return copies(page(found, q.Offset, q.Limit), append([]string{"_id"}, hiddenLineFields...)...), nil
}

func (s *Store) OriginalLines(_ context.Context, q session.OriginalQuery) ([]session.OriginalLine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	col := transcriptLines
	if q.SubagentID != "" {
		col = subagentLines
	}
	found := s.filter(col, func(d session.Doc) bool {
		return d["session_id"] == q.SessionID && strOf(d, "subagent_id") == q.SubagentID && owned(d, q.AccountID) && intOf(d, "seq") >= q.FromSeq
	})
	sort.SliceStable(found, func(i, j int) bool { return intOf(found[i], "seq") < intOf(found[j], "seq") })
	out, size := []session.OriginalLine{}, 0
	for _, d := range page(found, 0, q.Lines()) {
		l := value.OwnOriginal(session.OriginalLine{Seq: intOf(d, "seq"), Original: strOf(d, "original"), OriginalBytes: intOf(d, "original_bytes")}, d["line"])
		if size += len(l.Original); len(out) > 0 && size > session.MaxOriginalBytes {
			break
		}
		out = append(out, l)
	}
	return out, nil
}

func (s *Store) UpsertSubagentLine(ctx context.Context, l session.SubagentLine) error {
	return s.UpsertSubagentLines(ctx, []session.SubagentLine{l})
}

func (s *Store) UpsertSubagentLines(_ context.Context, lines []session.SubagentLine) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	var refused []session.SessionRef
	for _, l := range lines {
		if !s.upsertSubagentLine(l, now) {
			refused = append(refused, session.SessionRef{AccountID: l.AccountID, SessionID: l.SessionID})
		}
	}
	session.LogRefused(slog.Default(), subagentLines, refused)
	return nil
}

func (s *Store) upsertSubagentLine(l session.SubagentLine, now time.Time) (stored bool) {
	set := lineSet(l.Line, l.Agent, l.AgentLine, l.Original, l.OriginalBytes)
	set["session_id"], set["subagent_id"], set["seq"] = l.SessionID, l.SubagentID, l.Seq
	present(set, map[string]string{"account_id": l.AccountID})
	if l.Host != nil {
		set["host"] = hostDoc(l.Host)
	}
	withRedacted(set, l.Redacted)
	key := session.Doc{"session_id": l.SessionID, "subagent_id": l.SubagentID, "seq": l.Seq}
	return s.upsertLine(subagentLines, l.AccountID, key, set, now)
}

func (s *Store) subagentLines(accountID, sessionID string) []session.Doc {
	found := s.filter(subagentLines, func(d session.Doc) bool {
		return d["session_id"] == sessionID && owned(d, accountID)
	})
	sortSubagentLines(found)
	return found
}

func sortSubagentLines(docs []session.Doc) {
	sort.SliceStable(docs, func(i, j int) bool {
		if a, b := strOf(docs[i], "subagent_id"), strOf(docs[j], "subagent_id"); a != b {
			return a < b
		}
		return intOf(docs[i], "seq") < intOf(docs[j], "seq")
	})
}

func (s *Store) SubagentIDs(_ context.Context, accountID, sessionID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := []string{}
	for _, d := range s.subagentLines(accountID, sessionID) {
		if id := strOf(d, "subagent_id"); len(ids) == 0 || ids[len(ids)-1] != id {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (s *Store) SubagentLines(_ context.Context, accountID, sessionID, subagentID string) ([]session.Doc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []session.Doc
	for _, d := range s.subagentLines(accountID, sessionID) {
		if d["subagent_id"] == subagentID {
			found = append(found, d)
		}
	}
	return copies(found, append([]string{"_id"}, hiddenLineFields...)...), nil
}

// withRedacted records the redaction rules that fired, as a list of
// strings like the one MongoDB stores.
func withRedacted(set session.Doc, rules []string) {
	if len(rules) > 0 {
		list := make([]any, len(rules))
		for i, r := range rules {
			list[i] = r
		}
		set["redacted"] = list
	}
}

func (s *Store) UpsertBlob(_ context.Context, b session.Blob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := session.Doc{"session_id": b.SessionID, "blob_type": b.BlobType, "name": b.Name, "content": b.Content, "encoding": b.Encoding}
	present(set, map[string]string{"account_id": b.AccountID})
	withRedacted(set, b.Redacted)
	key := session.Doc{"session_id": b.SessionID, "blob_type": b.BlobType, "name": b.Name}
	if s.upsert(blobs, b.AccountID, key, set, session.Doc{"created_at": time.Now()}) == nil {
		session.LogRefused(slog.Default(), blobs, []session.SessionRef{{AccountID: b.AccountID, SessionID: b.SessionID}})
	}
	return nil
}

func (s *Store) Blobs(_ context.Context, accountID, sessionID string) ([]session.Doc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return copies(s.sortedBlobs(sessionID, func(d session.Doc) bool { return owned(d, accountID) }), "_id"), nil
}

func (s *Store) BlobsOfType(_ context.Context, accountID, sessionID, blobType string) ([]session.Doc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return copies(s.sortedBlobs(sessionID, func(d session.Doc) bool { return owned(d, accountID) && d["blob_type"] == blobType }), "_id"), nil
}

func (s *Store) sortedBlobs(sessionID string, keep func(session.Doc) bool) []session.Doc {
	found := s.filter(blobs, func(d session.Doc) bool { return d["session_id"] == sessionID && keep(d) })
	sort.SliceStable(found, func(i, j int) bool {
		if a, b := strOf(found[i], "blob_type"), strOf(found[j], "blob_type"); a != b {
			return a < b
		}
		return strOf(found[i], "name") < strOf(found[j], "name")
	})
	return found
}

// --- session_full ---

// FullSession is the session_full view scoped to the account: the session
// joined with the account's transcript lines, subagent lines, blobs (without
// content) and hook events of it.
func (s *Store) FullSession(_ context.Context, accountID, sessionID string, lists ...string) (session.Doc, error) {
	if len(lists) == 0 {
		lists = session.FullLists
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	base := s.ownedSession(accountID, sessionID)
	if base == nil {
		return nil, session.ErrNotFound
	}
	full := without(base, "_id")
	for _, list := range lists {
		if docs, err := s.joined(accountID, sessionID, list); err == nil {
			full[list] = docs
		}
	}
	return full, nil
}

// EachPart gives the list as one part.
func (s *Store) EachPart(ctx context.Context, accountID, sessionID, list string, fn func(at int, docs []session.Doc) error) error {
	docs, err := s.listOf(ctx, accountID, sessionID, list)
	if err != nil || len(docs) == 0 {
		return err
	}
	return fn(0, docs)
}

func (s *Store) listOf(ctx context.Context, accountID, sessionID, list string) ([]session.Doc, error) {
	if list == session.ListBlobs {
		return s.Blobs(ctx, accountID, sessionID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.joined(accountID, sessionID, list)
}

// joined is one list of a full session. The caller holds the lock.
func (s *Store) joined(accountID, sessionID, list string) ([]session.Doc, error) {
	forSession := func(d session.Doc) bool { return d["session_id"] == sessionID && owned(d, accountID) }
	stripped := append([]string{"_id", "session_id", "account_id", "host"}, hiddenLineFields...)
	switch list {
	case session.ListTranscript:
		lines := s.filter(transcriptLines, forSession)
		sort.SliceStable(lines, func(i, j int) bool { return intOf(lines[i], "seq") < intOf(lines[j], "seq") })
		return copies(lines, stripped...), nil
	case session.ListSubagents:
		agents := s.filter(subagentLines, forSession)
		sortSubagentLines(agents)
		return copies(agents, stripped...), nil
	case session.ListBlobs:
		return copies(s.sortedBlobs(sessionID, func(d session.Doc) bool { return owned(d, accountID) }), "_id", "session_id", "account_id", "content"), nil
	case session.ListHookEvents:
		return copies(s.eventsOf(accountID, sessionID), "_id", "session_id", "account_id"), nil
	}
	return nil, fmt.Errorf("%q is no list of a session", list)
}

// eventsOf are the account's hook events of the session by created_at, those
// of the same time as they were stored.
func (s *Store) eventsOf(accountID, sessionID string) []session.Doc {
	events := s.filter(hookEvents, func(d session.Doc) bool { return d["session_id"] == sessionID && owned(d, accountID) })
	sort.SliceStable(events, func(i, j int) bool { return timeOf(events[i], "created_at").Before(timeOf(events[j], "created_at")) })
	return events
}

// HookEvents names a place in the order by the time of an event and the number
// in its _id, which insert counts up.
func (s *Store) HookEvents(_ context.Context, q session.HookEventQuery) (session.HookEventPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	events := s.eventsOf(q.AccountID, q.SessionID)
	if q.After != "" {
		stamp, number, ok := strings.Cut(q.After, "/")
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if !ok || err != nil {
			return session.HookEventPage{}, session.ErrBadAfter
		}
		events = events[sort.Search(len(events), func(i int) bool {
			t := timeOf(events[i], "created_at")
			return t.After(at) || t.Equal(at) && idNumber(events[i]["_id"]) > idNumber(number)
		}):]
	}
	events = page(events, max(q.Offset, 0), 0)
	kept, size := []session.Doc{}, 0
	for _, d := range events {
		raw, _ := json.Marshal(d)
		if size += len(raw); len(kept) == q.Events() || len(kept) > 0 && size > session.MaxHookEventBytes {
			last := kept[len(kept)-1]
			next := timeOf(last, "created_at").Format(time.RFC3339Nano) + "/" + fmt.Sprint(last["_id"])
			return session.HookEventPage{Events: copies(kept, "_id", "session_id", "account_id"), Next: next}, nil
		}
		kept = append(kept, d)
	}
	return session.HookEventPage{Events: copies(kept, "_id", "session_id", "account_id")}, nil
}

// --- enrichment ---

func (s *Store) Unenriched(ctx context.Context, collection, enricher string, limit int) ([]session.Doc, error) {
	return s.UnenrichedSince(ctx, collection, enricher, time.Time{}, limit)
}

// notEnriched are the fields the enrichment reads leave out.
func notEnriched(collection string) []string {
	if collection == transcriptLines || collection == subagentLines {
		return originalFields
	}
	return nil
}

// UnenrichedSince returns the pending documents inserted at or after since.
func (s *Store) UnenrichedSince(_ context.Context, collection, enricher string, since time.Time, limit int) ([]session.Doc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := s.filter(collection, func(d session.Doc) bool {
		if !since.IsZero() && s.stored[d["_id"]].Before(since) {
			return false
		}
		e := d.Map("enrichments")
		return e[enricher] == nil && e[enricher+"_failed"] == nil && e[enricher+"_skipped"] == nil
	})
	return copies(page(pending, 0, limit), notEnriched(collection)...), nil
}

// UnenrichedAfter orders documents by the number in their _id, which
// insert counts up.
func (s *Store) UnenrichedAfter(_ context.Context, collection, enricher string, after any, before time.Time, limit int) ([]session.Doc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	from := int64(-1)
	if after != nil {
		from = idNumber(after)
	}
	pending := s.filter(collection, func(d session.Doc) bool {
		if idNumber(d["_id"]) <= from || (!before.IsZero() && !s.stored[d["_id"]].Before(before)) {
			return false
		}
		e := d.Map("enrichments")
		return e[enricher] == nil && e[enricher+"_failed"] == nil && e[enricher+"_skipped"] == nil
	})
	sort.SliceStable(pending, func(i, j int) bool { return idNumber(pending[i]["_id"]) < idNumber(pending[j]["_id"]) })
	return copies(page(pending, 0, limit), notEnriched(collection)...), nil
}

// idNumber is the count insert put in an _id; -1 for any other _id.
func idNumber(id any) int64 {
	n, err := strconv.ParseInt(fmt.Sprint(id), 10, 64)
	if err != nil {
		return -1
	}
	return n
}

func (s *Store) SetEnrichment(_ context.Context, collection string, id any, enricher string, result any) error {
	return s.setEnrichmentField(collection, id, enricher, result)
}

func (s *Store) SetEnrichmentFailure(_ context.Context, collection string, id any, enricher, message string, at time.Time) error {
	return s.setEnrichmentField(collection, id, enricher+"_failed", session.Doc{"message": message, "at": at})
}

func (s *Store) SetEnrichmentSkipped(_ context.Context, collection string, id any, enricher string) error {
	return s.setEnrichmentField(collection, id, enricher+"_skipped", true)
}

func (s *Store) RequeueSkipped(_ context.Context, collection, accountID, enricher string) (int64, error) {
	if accountID == "" {
		return 0, session.ErrNoAccount
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, d := range s.cols[collection] {
		if e := d.Map("enrichments"); owned(d, accountID) && e != nil {
			if _, ok := e[enricher+"_skipped"]; ok {
				delete(e, enricher+"_skipped")
				n++
			}
		}
	}
	return n, nil
}

// setEnrichmentField writes enrichments.<field> on the document with _id id;
// a missing document is ignored, as an update that matches nothing is.
func (s *Store) setEnrichmentField(collection string, id any, field string, value any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.find(collection, func(d session.Doc) bool { return d["_id"] == id })
	if d == nil {
		return nil
	}
	e := d.Map("enrichments")
	if e == nil {
		e = session.Doc{}
		d["enrichments"] = e
	}
	e[field] = storable(value)
	return nil
}

// storable is how the store keeps an enrichment result: documents and plain
// values as they are, anything else (an enricher's result struct) as the
// document its JSON encodes, the way MongoDB keeps the BSON of the struct,
// so reads find the same fields in both stores.
func storable(v any) any {
	switch e := v.(type) {
	case session.Embedding:
		return embeddingDoc(e)
	case *session.Embedding:
		return embeddingDoc(*e)
	}
	switch v.(type) {
	case nil, bool, string, int, int32, int64, float64, time.Time, session.Doc, map[string]any, []any:
		return deepCopy(v)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return deepCopy(v)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return deepCopy(v)
	}
	if m, ok := out.(map[string]any); ok {
		return session.Doc(m)
	}
	return out
}

// hourCounts counts the account's transcript lines that kindOf returns a
// kind for, per UTC hour of their LineTime. Lines for which actionOf returns
// the same action, not "", count once, at the earliest of them; a nil
// actionOf counts every line. Lines created before Since minus
// session.LineTimeSlack are not read, as in mongosession.
func (s *Store) hourCounts(q session.CountQuery, kindOf func(session.Doc) (string, bool), actionOf func(session.Doc) string) []session.HourCount {
	type key struct {
		hour time.Time
		kind string
	}
	type action struct{ session, id string }
	type line struct {
		at   time.Time
		kind string
	}
	counts := map[key]int64{}
	count := func(l line) {
		if q.InRange(l.at) {
			counts[key{l.at.Truncate(time.Hour), l.kind}]++
		}
	}
	first := map[action]line{}
	s.mu.Lock()
	for _, d := range s.cols[transcriptLines] {
		if !owned(d, q.AccountID) || !q.Since.IsZero() && timeOf(d, "created_at").Before(q.Since.Add(-session.LineTimeSlack)) {
			continue
		}
		kind, ok := kindOf(d)
		if !ok {
			continue
		}
		l := line{session.LineTime(d), kind}
		if actionOf != nil {
			if id := actionOf(d); id != "" {
				a := action{strOf(d, "session_id"), id}
				if was, seen := first[a]; !seen || l.at.Before(was.at) || l.at.Equal(was.at) && l.kind < was.kind {
					first[a] = l
				}
				continue
			}
		}
		count(l)
	}
	s.mu.Unlock()
	for _, l := range first {
		count(l)
	}
	out := make([]session.HourCount, 0, len(counts))
	for k, n := range counts {
		out = append(out, session.HourCount{Hour: k.hour, Kind: k.kind, Count: n})
	}
	session.SortHourCounts(out)
	return out
}

func (s *Store) ActivityCounts(_ context.Context, q session.CountQuery) ([]session.HourCount, error) {
	return s.hourCounts(q, func(d session.Doc) (string, bool) {
		return d.Map("enrichments").Map("activity-kind").String("kind")
	}, nil), nil
}

func (s *Store) ErrorCounts(_ context.Context, q session.CountQuery) ([]session.HourCount, error) {
	return s.hourCounts(q, func(d session.Doc) (string, bool) {
		flag := d.Map("enrichments").Map("error-flag")
		if isErr, _ := flag["is_error"].(bool); !isErr {
			return "", false
		}
		typ, _ := flag.String("error_type")
		return typ, true
	}, func(d session.Doc) string {
		if strOf(d, "agent") == "" {
			return ""
		}
		return strOf(d.Map("enrichments").Map("error-flag"), "tool_use_id")
	}), nil
}

func (s *Store) LimitBuckets(_ context.Context, q session.CountQuery) ([]session.LimitBucket, error) {
	buckets := map[time.Time]*session.LimitBucket{}
	s.mu.Lock()
	for _, d := range s.cols[hookEvents] {
		if !owned(d, q.AccountID) || strOf(d, "hook_event_name") != session.LimitsEventName {
			continue
		}
		at := timeOf(d, "created_at").UTC()
		if !q.InRange(at) {
			continue
		}
		hour := at.Truncate(time.Hour)
		b := buckets[hour]
		if b == nil {
			b = &session.LimitBucket{Hour: hour, FiveHourMax: -1, SevenDayMax: -1, ContextMax: -1, CostUSDMax: -1}
			buckets[hour] = b
		}
		b.Samples++
		limits := d.Map("rate_limits")
		for _, f := range []struct {
			into *float64
			v    any
		}{
			{&b.FiveHourMax, limits.Map("five_hour")["used_percentage"]},
			{&b.SevenDayMax, limits.Map("seven_day")["used_percentage"]},
			{&b.ContextMax, d.Map("context_window")["used_percentage"]},
			{&b.CostUSDMax, d.Map("cost")["total_cost_usd"]},
		} {
			if n, ok := number(f.v); ok && (*f.into < 0 || n > *f.into) {
				*f.into = n
			}
		}
	}
	s.mu.Unlock()
	out := make([]session.LimitBucket, 0, len(buckets))
	for _, b := range buckets {
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Hour.Before(out[j].Hour) })
	return out, nil
}

// number reads a stored number of any numeric type.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		return n, true
	case float32:
		return float64(n), true
	}
	return 0, false
}

// embeddingDoc keeps the vector as []int8, as Mongo keeps a binary vector.
func embeddingDoc(e session.Embedding) session.Doc {
	return session.Doc{"model": e.Model, "dim": e.Dim, "v": append([]int8(nil), e.V...), "scale": float64(e.Scale)}
}

// SearchVectors scans the account's lines with an embedding of the
// query's model and length and keeps the best by cosine similarity.
func (s *Store) SearchVectors(_ context.Context, q session.VectorQuery) ([]session.Doc, error) {
	if len(q.Vector) == 0 {
		return []session.Doc{}, nil
	}
	inSessions := setOf(q.SessionIDs)
	top := session.NewTopK(session.VectorLimit(q.Limit))
	s.mu.Lock()
	for _, d := range s.cols[transcriptLines] {
		if !owned(d, q.AccountID) || (len(inSessions) > 0 && !inSessions[strOf(d, "session_id")]) {
			continue
		}
		if !q.Since.IsZero() && timeOf(d, "created_at").Before(q.Since) {
			continue
		}
		emb := d.Map("enrichments").Map(session.EmbeddingName)
		v, _ := emb["v"].([]int8)
		if model, _ := emb.String("model"); model != q.Model || len(v) != len(q.Vector) {
			continue
		}
		p := project(d, "session_id", "seq", "created_at")
		if text, ok := d.Map("enrichments")["search-text"].(string); ok {
			p["enrichments"] = session.Doc{"search-text": text}
		}
		top.Push(session.CosineInt8(q.Vector, v), p)
	}
	s.mu.Unlock()
	return top.Sorted(), nil
}

// UsageTotals keeps, per session and message id, the largest value of each
// counter of the usage enrichment, then sums the messages by group, model
// and (with LongPromptTokens) prompt length.
func (s *Store) UsageTotals(_ context.Context, q session.UsageQuery) ([]session.UsageTotal, error) {
	inSessions := setOf(q.SessionIDs)
	type message struct{ session, id string }
	type entry struct {
		total      session.UsageTotal
		day, model string
	}
	messages := map[message]*entry{}
	order := []message{}
	s.mu.Lock()
	for _, d := range s.cols[transcriptLines] {
		u := d.Map("enrichments").Map("usage")
		id, _ := u.String("message_id")
		if u == nil || id == "" || !owned(d, q.AccountID) || (len(inSessions) > 0 && !inSessions[strOf(d, "session_id")]) {
			continue
		}
		day, _ := u.String("day")
		if (q.Since != "" && day < q.Since) || (q.Until != "" && day > q.Until) {
			continue
		}
		k := message{strOf(d, "session_id"), id}
		e := messages[k]
		if e == nil {
			e = &entry{day: day}
			messages[k] = e
			order = append(order, k)
		}
		if model, _ := u.String("model"); model > e.model {
			e.model = model
		}
		e.day = min(e.day, day)
		t := &e.total
		t.InputTokens = max(t.InputTokens, numOf(u, "input_tokens"))
		t.CacheCreationInputTokens = max(t.CacheCreationInputTokens, numOf(u, "cache_creation_input_tokens"))
		t.CacheCreation1hTokens = max(t.CacheCreation1hTokens, numOf(u, "cache_creation_1h_tokens"))
		t.CacheReadInputTokens = max(t.CacheReadInputTokens, numOf(u, "cache_read_input_tokens"))
		t.OutputTokens = max(t.OutputTokens, numOf(u, "output_tokens"))
		t.PeakContextTokens = max(t.PeakContextTokens, numOf(u, "context_tokens"))
	}
	s.mu.Unlock()
	type group struct {
		key, model string
		long       bool
	}
	groups := map[group]*session.UsageTotal{}
	for _, k := range order {
		e := messages[k]
		g := group{k.session, e.model, q.LongPromptTokens > 0 && e.total.PeakContextTokens > q.LongPromptTokens}
		switch q.GroupBy {
		case session.UsageByModel:
			g.key = e.model
		case session.UsageByDay:
			g.key = e.day
		}
		t := groups[g]
		if t == nil {
			t = &session.UsageTotal{Key: g.key, Model: g.model, LongPrompt: g.long}
			groups[g] = t
		}
		e.total.Messages = 1
		t.Add(e.total)
	}
	out := make([]session.UsageTotal, 0, len(groups))
	for _, t := range groups {
		out = append(out, *t)
	}
	session.SortUsage(out)
	return out, nil
}

// SearchTranscripts scores lines the way a Mongo text index with no
// language does, closely enough for one process: the query's words, "quoted
// phrases" (all of which must appear) and -excluded words, matched
// case-insensitively on word boundaries; the score is how often the
// positive words occur.
func (s *Store) SearchTranscripts(_ context.Context, q session.TextQuery) ([]session.Doc, error) {
	words, phrases, excluded := parseTextQuery(q.Query)
	if len(words) == 0 && len(phrases) == 0 {
		return []session.Doc{}, nil
	}
	inSessions := setOf(q.SessionIDs)
	type hit struct {
		doc   session.Doc
		score float64
	}
	s.mu.Lock()
	var hits []hit
	for _, d := range s.cols[transcriptLines] {
		if !owned(d, q.AccountID) || (len(inSessions) > 0 && !inSessions[strOf(d, "session_id")]) {
			continue
		}
		text, ok := d.Map("enrichments")["search-text"].(string)
		if !ok {
			continue
		}
		lower := strings.ToLower(text)
		tokens := textTokens(lower)
		if anyToken(tokens, excluded) {
			continue
		}
		matched := true
		for _, p := range phrases {
			if !strings.Contains(lower, p) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		score := 0.0
		for _, w := range words {
			score += float64(tokens[w])
		}
		for _, p := range phrases {
			for _, w := range strings.Fields(p) {
				score += float64(tokens[w])
			}
		}
		if score == 0 {
			continue
		}
		p := project(d, "session_id", "seq", "created_at")
		p["score"] = score
		p["enrichments"] = session.Doc{"search-text": text}
		hits = append(hits, hit{p, score})
	}
	s.mu.Unlock()
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return timeOf(hits[i].doc, "created_at").After(timeOf(hits[j].doc, "created_at"))
	})
	out := []session.Doc{}
	for i, h := range hits {
		if q.Limit > 0 && i == q.Limit {
			break
		}
		out = append(out, h.doc)
	}
	return out, nil
}

// parseTextQuery splits a text search into words, "phrases" and -excluded
// words, lower-cased.
func parseTextQuery(query string) (words, phrases, excluded []string) {
	query = strings.ToLower(query)
	for {
		start := strings.IndexByte(query, '"')
		if start < 0 {
			break
		}
		end := strings.IndexByte(query[start+1:], '"')
		if end < 0 {
			break
		}
		if p := strings.TrimSpace(query[start+1 : start+1+end]); p != "" {
			phrases = append(phrases, p)
		}
		query = query[:start] + " " + query[start+1+end+1:]
	}
	for _, f := range strings.Fields(query) {
		if strings.HasPrefix(f, "-") {
			for w := range textTokens(f[1:]) {
				excluded = append(excluded, w)
			}
			continue
		}
		for w := range textTokens(f) {
			words = append(words, w)
		}
	}
	return words, phrases, excluded
}

// textTokens counts the words of lower-cased text, split on anything that
// is not a letter, a digit or, as in MongoDB's text index, an underscore.
func textTokens(text string) map[string]int {
	out := map[string]int{}
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' }) {
		out[w]++
	}
	return out
}

func anyToken(tokens map[string]int, words []string) bool {
	for _, w := range words {
		if tokens[w] > 0 {
			return true
		}
	}
	return false
}

// agentOf is the agent a stored session document names; no key is Claude Code.
func agentOf(d session.Doc) string {
	return session.Session{Agent: strOf(d, "agent")}.AgentName()
}
