package redact

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
)

// Paths are the excludePaths globs (filepath.Match syntax, a leading ~
// standing for the home directory). A path is excluded when it or one of
// its parent directories matches one of them.
type Paths []string

// NewPaths expands ~ in patterns and checks their syntax; a bad pattern is
// skipped and reported in errs.
func NewPaths(patterns []string) (p Paths, errs []error) {
	home, _ := os.UserHomeDir()
	for i, pat := range patterns {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		if home != "" && (pat == "~" || strings.HasPrefix(pat, "~/")) {
			pat = filepath.Join(home, pat[1:])
		}
		if _, err := filepath.Match(pat, ""); err != nil {
			errs = append(errs, fmt.Errorf("excludePaths[%d] %q: %w", i, pat, err))
			continue
		}
		p = append(p, filepath.Clean(pat))
	}
	return p, errs
}

// Real is the patterns, and those that a symlink in their fixed part makes
// another path of. An agent can name a folder by its real path where the user
// excluded it by the link's.
func (p Paths) Real() Paths {
	out := slices.Clone(p)
	for _, pat := range p {
		fixed, rest := pat, ""
		for strings.ContainsAny(fixed, `*?[\`) && filepath.Dir(fixed) != fixed {
			rest = filepath.Join(filepath.Base(fixed), rest)
			fixed = filepath.Dir(fixed)
		}
		if real := realFolder(fixed); real != filepath.Clean(fixed) {
			out = append(out, filepath.Join(real, rest))
		}
	}
	return out
}

// realFolder is dir without symlinks: the deepest folder of it that is still
// there, and the rest of the name.
func realFolder(dir string) string {
	real, err := filepath.EvalSymlinks(dir)
	if err == nil {
		return real
	}
	at := strings.LastIndexByte(filepath.ToSlash(dir), '/') // not filepath.Dir, which takes ".." from the name
	if at < 1 {
		return filepath.Clean(dir)
	}
	return filepath.Join(realFolder(dir[:at]), dir[at+1:])
}

// Excludes reports whether path, or a directory above it, matches.
func (p Paths) Excludes(path string) bool {
	_, ok := p.Match(path)
	return ok
}

// Match reports the first pattern that matches path or a directory above
// it. It is the per-path matcher behind Excludes, applied to a session's
// cwd here and to each file by the code collector (codefilter.Matcher), so
// path is absolute.
func (p Paths) Match(path string) (pattern string, ok bool) {
	if len(p) == 0 || path == "" {
		return "", false
	}
	for dir := filepath.Clean(path); ; {
		for _, pat := range p {
			if ok, _ := filepath.Match(pat, dir); ok {
				return pat, true
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// ExcludedFolder reports whether excludePaths covers a folder, as it is named
// or as the folder that its symlinks lead to; nil when there are no patterns.
// As in the store, a folder can be a file: address, and one that cannot be
// decoded counts as covered. Bad patterns are reported where the store is
// opened.
func ExcludedFolder(patterns []string) func(string) bool {
	paths, _ := NewPaths(patterns)
	if len(paths) == 0 {
		return nil
	}
	paths = paths.Real()
	return func(dir string) bool {
		dir, ok := value.Folder(dir)
		if !ok || paths.Excludes(filepath.Clean(dir)) {
			return true
		}
		// A ".." after a symlink leads elsewhere when the system resolves it
		// than when it is taken from the name.
		for _, dir := range []string{dir, filepath.Clean(dir)} {
			if paths.Excludes(realFolder(dir)) {
				return true
			}
		}
		return false
	}
}

// Store is a session.Store whose writes are redacted (when R is set; a
// line's original text in place, and dropped when it is not the line's) and
// whose sessions under an excluded path are never written: their session
// record, hook events, transcript and subagent lines and blobs are dropped.
// A session is known to be excluded from the cwd or project path of its
// session record, its hook events or its transcript lines (the folder a line
// names and the one sent with it), and only for the account that wrote them
// (OnePerson aside); a batch of lines with one excluded line is dropped whole
// for that session. A folder written as an address that cannot be decoded
// counts as excluded. What was stored before stays, and so does the record of a
// session that was announced (AnnounceSession) before a hook event excluded it.
// Reads pass through. With MetadataOnly, content is never
// written either: transcript and subagent lines and blobs are dropped (with a
// nil error, so a caller moves on rather than retrying) and hook events are
// stored as session.WithoutContent of them, and a session's title is not set.
type Store struct {
	session.Store
	R            *Redactor
	Exclude      Paths
	MetadataOnly bool

	mu       sync.Mutex
	excluded map[session.SessionRef]bool // keyed by account too: a mark binds only who made it
	// announced is the first records that are not stored yet (AnnounceSession).
	announced map[session.SessionRef]session.Session
	// onePerson is OnePerson's: the marks then name no account.
	onePerson bool
	links     LinkRule
}

// Option changes what FromConfig's store does by default.
type Option func(*Store)

// OnePerson says every writer is the same person (a machine's own daemon
// and commands), whose writes may name several accounts: none in an event
// the hooks put in the write-ahead log, "unknown" before a login. A session
// is then excluded whatever account a write to it names. A store that
// serves many accounts must not use it: one could exclude another's
// session.
func OnePerson() Option { return func(s *Store) { s.onePerson = true } }

// LinkRule masks a value of session.LinksField or session.UserLinksField with r.
type LinkRule func(r *Redactor, links any) any

// Links has the store mask the links of a session by rule, links.MaskStored,
// before their fields are masked as all others are. Without it the key and the
// title of a link that comes unmasked can tell what masking hides. The rule is
// given because its package needs this one.
func Links(rule LinkRule) Option { return func(s *Store) { s.links = rule } }

// ByAccount is a store that masks each account's writes by rules of its own, as
// a server with many accounts can. Reads pass through it unmasked, so who reads
// a session has to know the rules for what is only derived then, such as the
// link from its branch (For).
type ByAccount interface {
	// RedactorFor is the Redactor that a write of the account goes through at
	// this moment, nil when its writes are not masked. A reader asks once per
	// call, also for a list of sessions, so it must be cheap, and safe for
	// concurrent use. nil shows all that the rules hide: a store that can not
	// read the rules of an account returns the last ones it knew, or a
	// Redactor that hides more, and not nil.
	RedactorFor(ctx context.Context, accountID string) *Redactor
}

// For is the Redactor that masks what the account writes to st, nil for none:
// that of the first Store or ByAccount among st and the stores that it wraps.
func For(ctx context.Context, st session.Store, accountID string) *Redactor {
	for st != nil {
		switch s := st.(type) {
		case *Store:
			return s.R
		case ByAccount:
			return s.RedactorFor(ctx, accountID)
		}
		w, ok := st.(interface{ Unwrap() session.Store })
		if !ok {
			break
		}
		st = w.Unwrap()
	}
	return nil
}

// Excluding is the session.ExcluderOf of st when that is a Store with excluded
// folders, else nil.
func Excluding(st session.Store) *Store {
	s, _ := session.ExcluderOf(st).(*Store)
	if s == nil || len(s.Exclude) == 0 {
		return nil
	}
	return s
}

// Wrap returns inner itself when there is nothing to redact or exclude,
// else the Store around it.
func Wrap(inner session.Store, r *Redactor, exclude Paths, opts ...Option) session.Store {
	if r == nil && len(exclude) == 0 {
		return inner
	}
	st := &Store{Store: inner, R: r, Exclude: exclude}
	for _, opt := range opts {
		opt(st)
	}
	return st
}

// FromConfig wraps inner as cfg says: redaction when cfg.RedactAtCapture,
// with cfg.RedactPatterns, cfg.ExcludePaths, and metadata-only capture
// when cfg.CaptureContent is false. Patterns that do not compile are
// skipped and returned as one error beside the store, which still applies
// the others.
func FromConfig(inner session.Store, cfg session.Config, opts ...Option) (session.Store, error) {
	var errs []error
	r, bad := AtCapture(cfg)
	errs = append(errs, bad...)
	paths, bad := NewPaths(cfg.ExcludePaths)
	errs = append(errs, bad...)
	if cfg.CapturesContent() && r == nil && len(paths) == 0 {
		return inner, errors.Join(errs...)
	}
	st := &Store{Store: inner, R: r, Exclude: paths, MetadataOnly: !cfg.CapturesContent()}
	for _, opt := range opts {
		opt(st)
	}
	return st, errors.Join(errs...)
}

// markKey is what a mark on the account's session is kept under.
func (s *Store) markKey(accountID, sessionID string) session.SessionRef {
	if s.onePerson {
		accountID = ""
	}
	return session.SessionRef{AccountID: accountID, SessionID: sessionID}
}

// mark excludes the session, its announced record too.
func (s *Store) mark(accountID, sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markLocked(accountID, sessionID)
	delete(s.announced, s.markKey(accountID, sessionID))
}

func (s *Store) markLocked(accountID, sessionID string) {
	if s.excluded == nil {
		s.excluded = map[session.SessionRef]bool{}
	}
	s.excluded[s.markKey(accountID, sessionID)] = true
}

// AnnounceSession makes the Store a session.Announcer. The record has to name a
// folder, since without one it does not say that the session was outside the
// excluded ones. A session of Codex is not announced: nothing more of it is
// stored once it is excluded. A mark and an announcement are made under one lock,
// so the one that is second sees the first: a session that is excluded already is
// not announced.
//
// Only the mark that a hook event makes leaves the announced record: that event
// was handled after the announced one. A transcript line can be older than both, and
// ExcludeSession does not say when the session was in the folder.
func (s *Store) AnnounceSession(first session.Session) {
	if len(s.Exclude) == 0 || first.Cwd == "" || first.Agent == session.AgentCodex ||
		s.excludes(first.AccountID, first.SessionID, first.ProjectPath, first.Cwd) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := s.markKey(first.AccountID, first.SessionID)
	if s.excluded[key] {
		return
	}
	if s.announced == nil {
		s.announced = map[session.SessionRef]session.Session{}
	}
	s.announced[key] = first
}

// takeAnnounced reports whether in is the announced record of its session, which
// it then is no more. Any other record, such as one of a later event, is not.
func (s *Store) takeAnnounced(in session.Session) bool {
	in.GitOrigin, in.GitBranch = "", ""
	s.mu.Lock()
	defer s.mu.Unlock()
	key := s.markKey(in.AccountID, in.SessionID)
	first, ok := s.announced[key]
	if !ok || !reflect.DeepEqual(first, in) {
		return false
	}
	delete(s.announced, key)
	return true
}

// ExcludeSession and SessionExcluded make the Store a session.Excluder: what
// reads a session's files can know more of it than its writes say.
func (s *Store) ExcludeSession(accountID, sessionID string) { s.mark(accountID, sessionID) }

// ExcludeByEvent is ExcludeSession for a hook event from an excluded folder that is
// not stored yet: as when it is, the record that was announced before stays.
func (s *Store) ExcludeByEvent(accountID, sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markLocked(accountID, sessionID)
}

func (s *Store) SessionExcluded(accountID, sessionID string) bool {
	return s.isExcluded(accountID, sessionID)
}

func (s *Store) isExcluded(accountID, sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.excluded[s.markKey(accountID, sessionID)]
}

// excludes marks and reports a session of the account whose path is
// excluded, or reports one already marked. A path may be a file: address; one
// that cannot be decoded counts as excluded, because its folder may be.
func (s *Store) excludes(accountID, sessionID string, paths ...string) bool {
	if s.covers(paths...) {
		s.mark(accountID, sessionID)
		return true
	}
	return s.isExcluded(accountID, sessionID)
}

// covers reports whether one of the paths is excluded.
func (s *Store) covers(paths ...string) bool {
	return len(s.Exclude) > 0 && slices.ContainsFunc(paths, func(p string) bool {
		folder, ok := value.Folder(p)
		return !ok || s.Exclude.Excludes(folder)
	})
}

// excludesEvent is excludes for a hook event from the folder cwd. Its mark leaves
// the record that was announced before.
func (s *Store) excludesEvent(accountID, sessionID, cwd string) bool {
	if !s.covers(cwd) {
		return s.isExcluded(accountID, sessionID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markLocked(accountID, sessionID)
	return true
}

// excludesLine is excludes for a transcript line: by the folder sent with it
// and those the line itself names (codex.LineFolders, which goes for a line of
// any agent). A line of another agent than Claude Code need not name one, so the
// folder sent with it is what a store that has seen nothing else of the session,
// such as a server just started, goes by. That folder is also the one that a
// folder of the line is below when it is no whole path. For a line without one
// it is the folder of the session's record; when that does not say it either,
// the line counts as excluded.
func (s *Store) excludesLine(ctx context.Context, accountID, sessionID, agent, cwd string, seq int, line any) bool {
	if len(s.Exclude) == 0 || s.isExcluded(accountID, sessionID) {
		return s.isExcluded(accountID, sessionID)
	}
	if s.namesExcluded(agent, cwd, seq, line, func() string {
		var base string
		if d, err := s.Store.GetSession(ctx, accountID, sessionID); err == nil {
			base, _ = d.String("cwd")
		}
		return base
	}) {
		s.mark(accountID, sessionID)
		return true
	}
	return s.isExcluded(accountID, sessionID)
}

// namesExcluded is the rule of excludesLine. sessionCwd is the folder of the
// session's record, asked for only when the line cannot be told without it.
func (s *Store) namesExcluded(agent, cwd string, seq int, line any, sessionCwd func() string) bool {
	r := agentline.Decode(agent, seq, line)
	folders, known := codex.LineFolders(line, r, cwd)
	if !known && cwd == "" {
		folders, known = codex.LineFolders(line, r, sessionCwd())
	}
	return !known || s.covers(append(folders, cwd)...)
}

// LineExcluded reports whether a line of a Claude Code transcript excludes its
// session when it is stored, for a reader that has to know it before anything of
// the session is. sessionCwd is the folder that the session's record has by the
// time the line is stored. It marks nothing (ExcludeSession).
func (s *Store) LineExcluded(line any, sessionCwd string) bool {
	return s.namesExcluded("", "", 0, line, func() string { return sessionCwd })
}

// FolderExcluded reports whether a hook event from the folder excludes its session.
func (s *Store) FolderExcluded(dir string) bool { return s.covers(dir) }

// UpsertSession drops the record of an excluded session, but for the one that
// AnnounceSession was told of: that is stored when the session has none.
func (s *Store) UpsertSession(ctx context.Context, in session.Session) error {
	announced := s.takeAnnounced(in)
	if s.excludes(in.AccountID, in.SessionID, in.ProjectPath, in.Cwd) {
		if !announced {
			return nil
		}
		in.IfMissing, in.KeepAccount = true, true
	}
	return s.Store.UpsertSession(ctx, in)
}

func (s *Store) TouchSession(ctx context.Context, accountID, sessionID string, at time.Time) error {
	if s.isExcluded(accountID, sessionID) {
		return nil
	}
	return s.Store.TouchSession(ctx, accountID, sessionID, at)
}

func (s *Store) SetModel(ctx context.Context, accountID, sessionID, model string, at time.Time) (previous string, changed bool, err error) {
	if s.isExcluded(accountID, sessionID) {
		return "", false, nil
	}
	return s.Store.SetModel(ctx, accountID, sessionID, model, at)
}

func (s *Store) SetModelIfNewest(ctx context.Context, accountID, sessionID, model string, at time.Time) (previous string, changed bool, err error) {
	if s.isExcluded(accountID, sessionID) {
		return "", false, nil
	}
	return s.Store.SetModelIfNewest(ctx, accountID, sessionID, model, at)
}

func (s *Store) SetLiveState(ctx context.Context, accountID, sessionID, state, reason string, at time.Time) (previous string, changed bool, err error) {
	if s.isExcluded(accountID, sessionID) {
		return "", false, nil
	}
	return s.Store.SetLiveState(ctx, accountID, sessionID, state, reason, at)
}

func (s *Store) SetGitInfoIfMissing(ctx context.Context, accountID, sessionID, origin, branch string) error {
	if s.isExcluded(accountID, sessionID) {
		return nil
	}
	return s.Store.SetGitInfoIfMissing(ctx, accountID, sessionID, origin, branch)
}

// SetSessionMeta redacts every string of the fields, the title among them, the
// links by their rule first (Links), and drops session.SessionContentFields (the title) under MetadataOnly.
func (s *Store) SetSessionMeta(ctx context.Context, accountID, sessionID string, fields session.Doc) error {
	if s.isExcluded(accountID, sessionID) {
		return nil
	}
	if s.MetadataOnly {
		kept := make(session.Doc, len(fields))
		for k, v := range fields {
			kept[k] = v
		}
		for _, f := range session.SessionContentFields {
			delete(kept, f)
		}
		if len(kept) == 0 {
			return nil
		}
		fields = kept
	}
	if s.R != nil {
		if fields = s.maskLinks(fields); len(fields) == 0 {
			return nil
		}
		masked, _ := s.R.Value(fields)
		fields = masked.(session.Doc)
	}
	return s.Store.SetSessionMeta(ctx, accountID, sessionID, fields)
}

// maskLinks is fields with the links that the rule keeps.
func (s *Store) maskLinks(fields session.Doc) session.Doc {
	if s.links == nil {
		return fields
	}
	out := maps.Clone(fields)
	for _, name := range []string{session.LinksField, session.UserLinksField} {
		if v, ok := out[name]; ok {
			out[name] = s.links(s.R, v)
			if d, ok := out[name].(session.Doc); ok && len(d) == 0 {
				delete(out, name)
			}
		}
	}
	return out
}

// InsertHookEvent redacts every string of the event; a redacted event
// carries the names of the rules that fired under "redacted".
func (s *Store) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	sid, _ := ev.String("session_id")
	cwd, _ := ev.String("cwd")
	account, _ := ev.String("account_id")
	if s.excludesEvent(account, sid, cwd) {
		return nil
	}
	if s.MetadataOnly {
		ev, _ = session.WithoutContent(ev)
	}
	if s.R != nil {
		masked, fired := s.R.Value(ev)
		if len(fired) > 0 {
			ev = masked.(session.Doc)
			ev["redacted"] = fired
		}
	}
	return s.Store.InsertHookEvent(ctx, ev)
}

// line masks the fields of a transcript line: the line, and its original text
// in place. An original that is not the text of the line is dropped, because
// what it holds could then not be told to be masked. originalBytes becomes
// the length before the first masking that changed it.
func (r *Redactor) line(line *any, redacted *[]string, original *string, originalBytes *int) {
	masked, fired := r.Value(*line)
	*line, *redacted = masked, Merge(*redacted, fired)
	if *original == "" {
		return
	}
	text, ok := r.lineText(*original, masked)
	switch {
	case !ok:
		*originalBytes = 0
	case *originalBytes == 0 && len(text) != len(*original):
		*originalBytes = len(*original)
	}
	*original = text
}

func (s *Store) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	for _, l := range lines {
		s.excludesLine(ctx, l.AccountID, l.SessionID, l.Agent, l.Cwd, l.Seq, l.Line)
	}
	if s.MetadataOnly {
		return nil
	}
	kept := make([]session.TranscriptLine, 0, len(lines))
	for _, l := range lines {
		if s.isExcluded(l.AccountID, l.SessionID) {
			continue
		}
		if s.R != nil {
			s.R.line(&l.Line, &l.Redacted, &l.Original, &l.OriginalBytes)
		}
		kept = append(kept, l)
	}
	if len(kept) == 0 {
		return nil
	}
	return s.Store.UpsertTranscriptLines(ctx, kept)
}

func (s *Store) UpsertSubagentLine(ctx context.Context, l session.SubagentLine) error {
	if s.excludesLine(ctx, l.AccountID, l.SessionID, l.Agent, l.Cwd, l.Seq, l.Line) || s.MetadataOnly {
		return nil
	}
	if s.R != nil {
		s.R.line(&l.Line, &l.Redacted, &l.Original, &l.OriginalBytes)
	}
	return s.Store.UpsertSubagentLine(ctx, l)
}

// UpsertSubagentLines applies UpsertTranscriptLines' rules and passes the
// lines kept on in one call.
func (s *Store) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	for _, l := range lines {
		s.excludesLine(ctx, l.AccountID, l.SessionID, l.Agent, l.Cwd, l.Seq, l.Line)
	}
	if s.MetadataOnly {
		return nil
	}
	kept := make([]session.SubagentLine, 0, len(lines))
	for _, l := range lines {
		if s.isExcluded(l.AccountID, l.SessionID) {
			continue
		}
		if s.R != nil {
			s.R.line(&l.Line, &l.Redacted, &l.Original, &l.OriginalBytes)
		}
		kept = append(kept, l)
	}
	if len(kept) == 0 {
		return nil
	}
	return s.Store.UpsertSubagentLines(ctx, kept)
}

// UpsertBlob redacts text content; base64 content is stored as given.
func (s *Store) UpsertBlob(ctx context.Context, b session.Blob) error {
	if s.isExcluded(b.AccountID, b.SessionID) || s.MetadataOnly {
		return nil
	}
	if s.R != nil && b.Encoding != "base64" {
		masked, fired := s.R.String(b.Content)
		b.Content, b.Redacted = masked, Merge(b.Redacted, fired)
	}
	return s.Store.UpsertBlob(ctx, b)
}

// InsertOtelEvents drops the events of excluded sessions and redacts every
// string of the attributes that are kept.
func (s *Store) InsertOtelEvents(ctx context.Context, events []session.OtelEvent) (int, error) {
	kept := make([]session.OtelEvent, 0, len(events))
	for _, e := range events {
		if s.isExcluded(e.AccountID, e.SessionID) {
			continue
		}
		if s.R != nil {
			masked, fired := s.R.Value(e.Attributes)
			if len(fired) > 0 {
				e.Attributes, e.Redacted = masked.(session.Doc), Merge(e.Redacted, fired)
			}
		}
		kept = append(kept, e)
	}
	if len(kept) == 0 {
		return 0, nil
	}
	return s.Store.InsertOtelEvents(ctx, kept)
}
