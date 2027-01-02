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

// splitPattern is the folders of a pattern before the first one with a sign of a
// glob, and the rest. Windows has "\" between folders, and no sign for it.
func splitPattern(pat string) (fixed, rest string) {
	signs := `*?[\`
	if filepath.Separator == '\\' {
		signs = `*?[`
	}
	fixed = pat
	for strings.ContainsAny(fixed, signs) && filepath.Dir(fixed) != fixed {
		rest = filepath.Join(filepath.Base(fixed), rest)
		fixed = filepath.Dir(fixed)
	}
	return fixed, rest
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
	// local is LocalFolders' rule for a folder; nil goes by the name only.
	local *localPaths
	// undecided is the folders that hook events of a session named and that cannot be
	// told yet (EventTold).
	undecided map[session.SessionRef][]string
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

// LocalFolders says that the folders of the sessions and of excludePaths are on
// this machine: a folder is then excluded also when only a symlink, in its own name
// or in that of a pattern, makes it one that a pattern covers. A write that names a
// folder of which that cannot be told, because its file system does not answer, fails
// with ErrFolderUntold; one of Claude Code's transcript lines, or of a session's
// record, waits for the answer until its context ends. ByName and NetworkByName make a
// context for folders that a file from elsewhere names. A server must not use it: it
// would ask its own file system for the paths of another machine.
func LocalFolders() Option {
	return func(s *Store) { s.local = localRule(s.Exclude) }
}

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

// LeavesContentOut reports whether what is written to st loses its content (MetadataOnly).
func LeavesContentOut(st session.Store) bool {
	s, _ := session.ExcluderOf(st).(*Store)
	return s != nil && s.MetadataOnly
}

// ContentLeftOut counts what a load of sessions wrote to a store that leaves content out
// (LeavesContentOut). That took it without an error and stored nothing of it.
type ContentLeftOut struct {
	Lines         int `json:"lines"`
	SubagentLines int `json:"subagent_lines"`
	Blobs         int `json:"blobs"`
}

// Add adds the counts of more.
func (n *ContentLeftOut) Add(more ContentLeftOut) {
	n.Lines += more.Lines
	n.SubagentLines += more.SubagentLines
	n.Blobs += more.Blobs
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
	st := &Store{Store: inner, R: r, Exclude: exclude} // by the name of a folder only, without LocalFolders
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
	key := s.markKey(accountID, sessionID)
	s.excluded[key] = true
	delete(s.undecided, key) // not before the mark is there: another write asks for either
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
	if len(s.Exclude) == 0 || first.Cwd == "" || first.Agent == session.AgentCodex {
		return
	}
	if excluded, err := s.excludes(context.Background(), false, first.AccountID, first.SessionID, first.ProjectPath, first.Cwd); excluded || err != nil {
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
// that cannot be decoded counts as excluded, because its folder may be. The error
// is covers'; a session that is marked has none.
func (s *Store) excludes(ctx context.Context, patient bool, accountID, sessionID string, paths ...string) (bool, error) {
	covered, err := s.coversWith(ctx, patient, accountID, sessionID, paths...)
	if covered {
		s.mark(accountID, sessionID)
		return true, nil
	}
	return s.told(accountID, sessionID, err)
}

// told is whether the session is marked, and err when it is not.
func (s *Store) told(accountID, sessionID string, err error) (bool, error) {
	if s.isExcluded(accountID, sessionID) {
		return true, nil
	}
	return false, err
}

// covers reports whether one of the paths is excluded. The error is
// ErrFolderUntold, and only LocalFolders has it; a patient caller gets it when ctx
// ends, any other after realpath.Limit.
func (s *Store) covers(ctx context.Context, patient bool, paths ...string) (bool, error) {
	if len(s.Exclude) == 0 {
		return false, nil
	}
	if s.local != nil {
		return s.local.covers(ctx, patient, paths...)
	}
	return s.Exclude.names(paths...), nil
}

// coversWith is covers, and for the folders of the session's events that could not be
// told when they came: until they are, nothing of the session is stored. When one is
// excluded they stay until the caller has marked the session.
func (s *Store) coversWith(ctx context.Context, patient bool, accountID, sessionID string, paths ...string) (bool, error) {
	covered, err := s.covers(ctx, patient, paths...)
	if covered || err != nil || s.local == nil {
		return covered, err
	}
	key := s.markKey(accountID, sessionID)
	s.mu.Lock()
	open := s.undecided[key]
	s.mu.Unlock()
	if len(open) == 0 {
		return false, nil
	}
	if covered, err = s.covers(ctx, patient, open...); covered || err != nil {
		return covered, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.undecided[key]) == len(open) { // else another event came meanwhile
		delete(s.undecided, key)
	}
	return false, nil
}

// excludesEvent is excludes for a hook event from the folder cwd. Its mark leaves
// the record that was announced before.
func (s *Store) excludesEvent(ctx context.Context, accountID, sessionID, cwd string) (bool, error) {
	covered, err := s.coversWith(ctx, false, accountID, sessionID, cwd)
	if !covered {
		return s.told(accountID, sessionID, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markLocked(accountID, sessionID)
	return true, nil
}

// excludesLine is excludes for a transcript line: by the folder sent with it
// and those the line itself names (codex.LineFolders, which goes for a line of
// any agent). A line of another agent than Claude Code need not name one, so the
// folder sent with it is what a store that has seen nothing else of the session,
// such as a server just started, goes by. That folder is also the one that a
// folder of the line is below when it is no whole path. For a line without one
// it is the folder of the session's record; when that does not say it either,
// the line counts as excluded.
func (s *Store) excludesLine(ctx context.Context, patient bool, accountID, sessionID, agent, cwd string, seq int, line any) (bool, error) {
	if len(s.Exclude) == 0 || s.isExcluded(accountID, sessionID) {
		return s.isExcluded(accountID, sessionID), nil
	}
	named, err := s.namesExcluded(ctx, patient, agent, cwd, seq, line, func() string {
		var base string
		if d, err := s.Store.GetSession(ctx, accountID, sessionID); err == nil {
			base, _ = d.String("cwd")
		}
		return base
	})
	if !named && err == nil {
		named, err = s.coversWith(ctx, patient, accountID, sessionID)
	}
	if named {
		s.mark(accountID, sessionID)
		return true, nil
	}
	return s.told(accountID, sessionID, err)
}

// namesExcluded is the rule of excludesLine. sessionCwd is the folder of the
// session's record, asked for only when the line cannot be told without it.
func (s *Store) namesExcluded(ctx context.Context, patient bool, agent, cwd string, seq int, line any, sessionCwd func() string) (bool, error) {
	r := agentline.Decode(agent, seq, line)
	folders, known := codex.LineFolders(line, r, cwd)
	if !known && cwd == "" {
		folders, known = codex.LineFolders(line, r, sessionCwd())
	}
	if !known {
		return true, nil
	}
	return s.covers(ctx, patient, append(folders, cwd)...)
}

// LineExcluded reports whether a line of a Claude Code transcript excludes its
// session when it is stored, for a reader that has to know it before anything of
// the session is. sessionCwd is the folder that the session's record has by the
// time the line is stored. It marks nothing (ExcludeSession). When that cannot be
// told it is false; JudgeLine says so.
func (s *Store) LineExcluded(line any, sessionCwd string) bool {
	excluded, _ := s.JudgeLine(context.Background(), line, sessionCwd)
	return excluded
}

// JudgeLine is LineExcluded, or ErrFolderUntold.
func (s *Store) JudgeLine(ctx context.Context, line any, sessionCwd string) (bool, error) {
	return s.namesExcluded(ctx, false, "", "", 0, line, func() string { return sessionCwd })
}

// FolderExcluded reports whether a hook event from the folder excludes its session.
// When that cannot be told it is false; JudgeFolder says so.
func (s *Store) FolderExcluded(dir string) bool {
	excluded, _ := s.JudgeFolder(context.Background(), dir)
	return excluded
}

// JudgeFolder is FolderExcluded, or ErrFolderUntold.
func (s *Store) JudgeFolder(ctx context.Context, dir string) (bool, error) {
	return s.covers(ctx, false, dir)
}

// JudgeSentLine is JudgeLine for a line of any agent that is stored with the folder
// cwd (session.TranscriptLine.Cwd), "" for none.
func (s *Store) JudgeSentLine(ctx context.Context, agent, cwd string, seq int, line any) (bool, error) {
	return s.namesExcluded(ctx, false, agent, cwd, seq, line, func() string { return "" })
}

// JudgeEvent reports whether a folder that the hook event names is excluded. For one
// of Codex, a folder that the event does not say in full counts as excluded.
func (s *Store) JudgeEvent(ctx context.Context, event session.Doc) (bool, error) {
	folders, known := eventFolders(event)
	if !known {
		return true, nil
	}
	return s.covers(ctx, false, folders...)
}

// eventFolders is the folders that a hook event names, and known as codex.EventFolders.
func eventFolders(event session.Doc) (folders []string, known bool) {
	cwd, _ := event.String("cwd")
	folders, known = []string{cwd}, true
	if agent, _ := event.String("clued_agent"); agent == session.AgentCodex {
		var named []string
		named, known = codex.EventFolders(event)
		folders = append(folders, named...)
	}
	return folders, known
}

// EventTold is ErrFolderUntold when it cannot be told now whether a folder that the
// hook event names is excluded: the event has to wait then. So does, from now on, all
// else that is written of its session, until the folder is told.
func (s *Store) EventTold(ctx context.Context, event session.Doc) error {
	folders, _ := eventFolders(event)
	covered, err := s.covers(ctx, false, folders...)
	id, _ := event.String("session_id")
	if covered || err == nil || id == "" {
		return err
	}
	account, _ := event.String("account_id")
	key := s.markKey(account, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.undecided == nil {
		s.undecided = map[session.SessionRef][]string{}
	}
	open := slices.Clone(s.undecided[key])
	for _, folder := range folders {
		if !slices.Contains(open, folder) {
			open = append(open, folder)
		}
	}
	s.undecided[key] = open
	return err
}

// UpsertSession drops the record of an excluded session, but for the one that
// AnnounceSession was told of: that is stored when the session has none.
func (s *Store) UpsertSession(ctx context.Context, in session.Session) error {
	announced := s.takeAnnounced(in)
	// The capture of Codex tries again, and has other sessions to go on with.
	excluded, err := s.excludes(ctx, in.Agent != session.AgentCodex, in.AccountID, in.SessionID, in.ProjectPath, in.Cwd)
	if err != nil {
		return err
	}
	if excluded {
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
	if excluded, err := s.excludesEvent(ctx, account, sid, cwd); excluded || err != nil {
		return err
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
		// The daemon's tailer gives a line once, so that one waits. Codex's lines
		// come again after an error.
		if _, err := s.excludesLine(ctx, l.Agent == "", l.AccountID, l.SessionID, l.Agent, l.Cwd, l.Seq, l.Line); err != nil {
			return err
		}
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
	if excluded, err := s.excludesLine(ctx, false, l.AccountID, l.SessionID, l.Agent, l.Cwd, l.Seq, l.Line); excluded || err != nil || s.MetadataOnly {
		return err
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
		if _, err := s.excludesLine(ctx, false, l.AccountID, l.SessionID, l.Agent, l.Cwd, l.Seq, l.Line); err != nil {
			return err
		}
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
	if excluded, err := s.excludes(ctx, true, b.AccountID, b.SessionID); excluded || err != nil || s.MetadataOnly {
		return err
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
