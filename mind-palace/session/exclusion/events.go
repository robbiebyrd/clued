package exclusion

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/wal"
)

// waitingFor is how long the list of the waiting events is used again: a replay
// asks for many sessions in a row.
const waitingFor = 5 * time.Second

// Waiting is the folders that waiting events name. An event from an excluded one waits
// when it could not be kept that its session is excluded, and any event does whose
// folder cannot be told. It is safe for concurrent use; nil knows of none.
type Waiting struct {
	lines func(visit func(line []byte))
	named func(event session.Doc) (folders []string, untold bool)
	rule  *codex.FolderRule
	// has is in the JSON of each event that can count, so that the others in a long
	// log are not decoded.
	has string

	mu       sync.Mutex
	at       time.Time
	sessions map[string]*waitingSession
}

// waitingSession is what the waiting events of a session name. It is judged when the
// session is asked for: the folder of one session must not hold up another.
type waitingSession struct {
	folders []string
	untold  bool // a folder that an event does not say in full
}

// NewCodexWaiting is for the events of Codex. lines calls visit with the JSON of each
// event in the write-ahead log (wal.WaitingEvents).
func NewCodexWaiting(lines func(visit func(line []byte)), rule *codex.FolderRule) *Waiting {
	return &Waiting{lines: lines, has: `"` + session.AgentCodex + `"`, named: codexNames, rule: rule}
}

// Named is the excluded folders that the waiting events of the session name, untold
// for one that its event does not say in full. The error is ErrUntold, for a folder
// that cannot be told now, whatever the others are.
func (w *Waiting) Named(sessionID string) (folders []string, untold bool, err error) {
	if w == nil {
		return nil, false, nil
	}
	w.mu.Lock()
	if w.sessions == nil || time.Since(w.at) > waitingFor {
		w.sessions, w.at = map[string]*waitingSession{}, time.Now()
		w.lines(func(line []byte) {
			var event session.Doc
			if !bytes.Contains(line, []byte(w.has)) || json.Unmarshal(line, &event) != nil {
				return
			}
			folders, untold := w.named(wal.AsCalled(event))
			if len(folders) == 0 && !untold {
				return
			}
			id, _ := event.String("session_id")
			s := w.sessions[id]
			if s == nil {
				s = &waitingSession{}
				w.sessions[id] = s
			}
			for _, folder := range folders {
				if !slices.Contains(s.folders, folder) {
					s.folders = append(s.folders, folder)
				}
			}
			s.untold = s.untold || untold
		})
	}
	s := w.sessions[sessionID] // is not changed any more
	w.mu.Unlock()
	if s == nil {
		return nil, false, nil
	}
	folders, err = among(w.rule, s.folders)
	return folders, s.untold, err
}

// among is rule.Among with ErrUntold.
func among(rule *codex.FolderRule, folders []string) ([]string, error) {
	excluded, err := rule.Among(context.Background(), folders...)
	if err != nil {
		err = fmt.Errorf("%w: %w", ErrUntold, err)
	}
	return excluded, err
}

// codexNames is the folders that a hook event of Codex names, and untold for one that
// it does not say in full. An event of another agent names none.
func codexNames(event session.Doc) (folders []string, untold bool) {
	id, _ := event.String("session_id")
	if agent, _ := event.String("clued_agent"); agent != session.AgentCodex || id == "" {
		return nil, false
	}
	folders, known := codex.EventFolders(event)
	return folders, !known
}

// CodexFolders is the folders that a hook event of Codex names and rule excludes, one
// that cannot be decoded among them, and untold for one that the event does not say in
// full. The error is ErrUntold, for a folder that cannot be told now.
func CodexFolders(event session.Doc, rule *codex.FolderRule) (folders []string, untold bool, err error) {
	named, untold := codexNames(event)
	folders, err = among(rule, named)
	return folders, untold, err
}

// Events keeps on disk which sessions a hook event put into an excluded folder, for
// one agent in local mode. No look at the files of a session finds such a folder
// again, and a restart of the daemon forgets what is in memory. It is safe for
// concurrent use; nil, for no excludePaths, keeps and knows nothing.
type Events struct {
	marker  func(sessionID string) Marker
	waiting *Waiting
	codex   bool

	mu sync.Mutex
	// asked is the sessions of which nothing was kept when they came, with what
	// FolderRule.Now was before.
	asked map[string]string

	renewing sync.Mutex
	renewed  map[string]time.Time // when the marker of a session was last asked to be renewed
}

// NewEvents is for the events of Claude Code, by the rule that its events have in
// the store. Those of Codex are left out.
func NewEvents(cfg session.Config) *Events {
	paths, _ := redact.NewPaths(cfg.ExcludePaths) // the store reports the bad ones
	store := redact.Excluding(redact.Wrap(nil, nil, paths, redact.LocalFolders()))
	if store == nil {
		return nil
	}
	rule := store.Rule()
	dir, rules := filepath.Join(cfg.Dir(), DirName), RulesHash(cfg.ExcludePaths)
	return &Events{
		marker: func(id string) Marker {
			return Marker{Path: MarkerPath(dir, id), Rules: rules, Covers: rule}
		},
		waiting: &Waiting{lines: waitingIn(cfg), rule: rule, named: func(event session.Doc) ([]string, bool) {
			id, _ := event.String("session_id")
			cwd, _ := event.String("cwd")
			if agent, _ := event.String("clued_agent"); agent == session.AgentCodex || !session.SafeID(id) || cwd == "" {
				return nil, false
			}
			return []string{cwd}, false
		}},
	}
}

// NewCodexEvents is for the events of Codex, by the rule of package codex.
func NewCodexEvents(cfg session.Config) *Events {
	rule := redact.FolderRule(cfg.ExcludePaths)
	if rule == nil {
		return nil
	}
	dir, rules := filepath.Join(cfg.Dir(), DirName), RulesHash(cfg.ExcludePaths)
	return &Events{
		marker:  func(id string) Marker { return CodexMarker(dir, id, rules, rule) },
		waiting: NewCodexWaiting(waitingIn(cfg), rule),
		codex:   true,
	}
}

func waitingIn(cfg session.Config) func(visit func(line []byte)) {
	return func(visit func(line []byte)) { _ = wal.WaitingEvents(cfg.WalPath, visit) }
}

// Keep reports whether the event names an excluded folder, and keeps then that its
// session was in it. After an error the event has to wait: that is not on
// disk, or one of its folders cannot be told now (ErrUntold), and nothing else would
// say so later.
func (e *Events) Keep(event session.Doc) (excluded bool, err error) {
	if e == nil {
		return false, nil
	}
	e.renew(event)
	named, untold := e.waiting.named(event)
	folders, err := among(e.waiting.rule, named)
	if len(folders) == 0 && !untold {
		return false, err
	}
	id, _ := event.String("session_id")
	return true, cmp.Or(e.marker(id).Keep(folders, untold, MarkerWait), err)
}

// renew says that the session goes on, at most once in renewAfter: the daemon asks for
// a marker only once in each run. An event that names no agent can be of either.
func (e *Events) renew(event session.Doc) {
	id, _ := event.String("session_id")
	if agent, _ := event.String("clued_agent"); id == "" || agent != "" && (agent == session.AgentCodex) != e.codex {
		return
	}
	e.renewing.Lock()
	due := time.Since(e.renewed[id]) >= renewAfter
	if due {
		if e.renewed == nil {
			e.renewed = map[string]time.Time{}
		}
		e.renewed[id] = time.Now()
	}
	e.renewing.Unlock()
	if !due {
		return
	}
	m := e.marker(id)
	if st, known, err := m.load(); err == nil {
		m.renew(st, known)
	}
}

// Known reports whether an event put the session into an excluded folder before
// this process began: a marker says it, or an event that waits because the marker
// could not be written. What comes later this process is given itself, so a session
// of which nothing is known is asked for once. The error is ErrUntold: such a session is
// asked for again.
func (e *Events) Known(sessionID string) (bool, error) {
	if e == nil {
		return false, nil
	}
	e.mu.Lock()
	judged, asked := e.asked[sessionID]
	e.mu.Unlock() // a folder that does not answer holds up its own session only
	if asked && e.waiting.rule.Holds(judged) {
		return false, nil
	}
	judged = e.waiting.rule.Now()
	m := e.marker(sessionID)
	if excluded, err := m.Excluded(); excluded || err != nil {
		return excluded, err
	}
	folders, untold, err := e.waiting.Named(sessionID)
	if len(folders) > 0 || untold {
		_ = m.Keep(folders, untold, 0) // else that event goes on waiting
		return true, nil
	}
	if err != nil {
		return false, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.asked == nil {
		e.asked = map[string]string{}
	}
	e.asked[sessionID] = judged
	return false, nil
}
