package exclusion

import (
	"bytes"
	"encoding/json"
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

// Waiting is the excluded folders that waiting events name. An event from one waits
// when it could not be kept that its session is excluded. It is safe for concurrent
// use; nil knows of none.
type Waiting struct {
	lines func(visit func(line []byte))
	named func(event session.Doc) (folders []string, untold bool)
	// has is in the JSON of each event that can count, so that the others in a long
	// log are not decoded.
	has string

	mu       sync.Mutex
	at       time.Time
	sessions map[string]*waitingSession
}

type waitingSession struct {
	folders []string
	untold  bool // a folder that cannot be told
}

// NewCodexWaiting is for the events of Codex. lines calls visit with the JSON of each
// event in the write-ahead log (wal.WaitingEvents).
func NewCodexWaiting(lines func(visit func(line []byte)), covers func(folder string) bool) *Waiting {
	return &Waiting{lines: lines, has: `"` + session.AgentCodex + `"`,
		named: func(event session.Doc) ([]string, bool) { return CodexFolders(event, covers) }}
}

// Named is the excluded folders that the waiting events of the session name, untold
// for one that cannot be told.
func (w *Waiting) Named(sessionID string) (folders []string, untold bool) {
	if w == nil {
		return nil, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.sessions == nil || time.Since(w.at) > waitingFor {
		w.sessions, w.at = map[string]*waitingSession{}, time.Now()
		w.lines(func(line []byte) {
			var event session.Doc
			if !bytes.Contains(line, []byte(w.has)) || json.Unmarshal(line, &event) != nil {
				return
			}
			folders, untold := w.named(event)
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
	if s := w.sessions[sessionID]; s != nil {
		return s.folders, s.untold
	}
	return nil, false
}

// CodexFolders is the folders that a hook event of Codex names and covers excludes,
// one that cannot be decoded among them, and untold for one that cannot be told. An
// event of another agent names none.
func CodexFolders(event session.Doc, covers func(folder string) bool) (folders []string, untold bool) {
	id, _ := event.String("session_id")
	if agent, _ := event.String("clued_agent"); agent != session.AgentCodex || id == "" {
		return nil, false
	}
	folders, known := codex.EventFolders(event)
	return slices.DeleteFunc(slices.Clone(folders), func(dir string) bool { return !covers(dir) }), !known
}

// Events keeps on disk which sessions a hook event put into an excluded folder, for
// one agent in local mode. No look at the files of a session finds such a folder
// again, and a restart of the daemon forgets what is in memory. It is safe for
// concurrent use; nil, for no excludePaths, keeps and knows nothing.
type Events struct {
	marker  func(sessionID string) Marker
	waiting *Waiting

	mu    sync.Mutex
	asked map[string]bool // the sessions of which nothing was kept when they came
}

// NewEvents is for the events of Claude Code, by the rule that its events have in
// the store. Those of Codex are left out.
func NewEvents(cfg session.Config) *Events {
	paths, _ := redact.NewPaths(cfg.ExcludePaths) // the store reports the bad ones
	rule := redact.Excluding(redact.Wrap(nil, nil, paths))
	if rule == nil {
		return nil
	}
	dir, rules := filepath.Join(cfg.Dir(), DirName), RulesHash(cfg.ExcludePaths)
	return &Events{
		marker: func(id string) Marker {
			return Marker{Path: MarkerPath(dir, id), Rules: rules, Covers: rule.FolderExcluded}
		},
		waiting: &Waiting{lines: waitingIn(cfg), named: func(event session.Doc) ([]string, bool) {
			id, _ := event.String("session_id")
			cwd, _ := event.String("cwd")
			if agent, _ := event.String("clued_agent"); agent == session.AgentCodex || !session.SafeID(id) || cwd == "" || !rule.FolderExcluded(cwd) {
				return nil, false
			}
			return []string{cwd}, false
		}},
	}
}

// NewCodexEvents is for the events of Codex, by the rule of package codex.
func NewCodexEvents(cfg session.Config) *Events {
	covers := redact.ExcludedFolder(cfg.ExcludePaths)
	if covers == nil {
		return nil
	}
	dir, rules := filepath.Join(cfg.Dir(), DirName), RulesHash(cfg.ExcludePaths)
	return &Events{
		marker:  func(id string) Marker { return CodexMarker(dir, id, rules, covers) },
		waiting: NewCodexWaiting(waitingIn(cfg), covers),
	}
}

func waitingIn(cfg session.Config) func(visit func(line []byte)) {
	return func(visit func(line []byte)) { wal.WaitingEvents(cfg.WalPath, visit) }
}

// Keep reports whether the event names an excluded folder, and keeps then that its
// session was in it. After an error that is not on disk, and the event has to wait.
func (e *Events) Keep(event session.Doc) (excluded bool, err error) {
	if e == nil {
		return false, nil
	}
	folders, untold := e.waiting.named(event)
	if len(folders) == 0 && !untold {
		return false, nil
	}
	id, _ := event.String("session_id")
	return true, e.marker(id).Keep(folders, untold, MarkerWait)
}

// Known reports whether an event put the session into an excluded folder before
// this process began: a marker says it, or an event that waits because the marker
// could not be written. What comes later this process is given itself, so a session
// of which nothing is known is asked for once. The error is ErrUntold.
func (e *Events) Known(sessionID string) (bool, error) {
	if e == nil {
		return false, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.asked[sessionID] {
		return false, nil
	}
	m := e.marker(sessionID)
	if excluded, err := m.Excluded(); excluded || err != nil {
		return excluded, err
	}
	if folders, untold := e.waiting.Named(sessionID); len(folders) > 0 || untold {
		_ = m.Keep(folders, untold, 0) // else that event goes on waiting
		return true, nil
	}
	if e.asked == nil {
		e.asked = map[string]bool{}
	}
	e.asked[sessionID] = true
	return false, nil
}
