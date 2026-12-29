package catchup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// ErrUntold is returned (wrapped) when it cannot be told yet whether a session was
// in an excluded folder. Nothing of it may be sent then.
var ErrUntold = errors.New("it cannot be told whether the session was in an excluded folder")

// Exclusion knows which sessions of Claude Code were in an excluded folder, for
// hooks that are each a process of their own. It looks through what is new in a
// session's transcript and in those of its subagents, by the rule of the store, and
// keeps in the session's state how far it looked. That a session is excluded is in a
// file of its own, <session id>-excluded.json, for two reasons: the state is
// written only under the lock that another run can hold for as long as it sends, and
// an older clued that writes the state drops what it does not know. A folder that
// only an event named would then be forgotten, since no later look finds it.
//
// It is safe for concurrent use once its fields are set.
type Exclusion struct {
	ProjectsDir string
	StateDir    string
	// Cwd is the folder of the session's record, "" for a session without one. It is
	// asked for only when there is something to read for an event that names no
	// folder; nil knows none.
	Cwd func(ctx context.Context, sessionID string) (string, error)
	// Waiting calls visit with the folder of each event in the write-ahead log; nil
	// is allowed. One from an excluded folder waits there when it could not be kept
	// that its session is excluded.
	Waiting func(visit func(sessionID, cwd string))
	// Note is told once of each session that is found; nil is allowed.
	Note func(text string)

	rule  *redact.Store
	rules string // the hash of the excludePaths

	mu    sync.Mutex
	found map[string]bool                      // the sessions that this process found
	cwds  map[string]string                    // the folder that a session's last event named
	looks map[string]map[string]tail.FileStamp // by session, then as in looked

	waiting   map[string]string // an excluded folder of a waiting event, by session
	waitingAt time.Time
}

// NewExclusion is nil when excludePaths covers no folder.
func NewExclusion(excludePaths []string, projectsDir, stateDir string) *Exclusion {
	paths, _ := redact.NewPaths(excludePaths) // the store reports the bad ones
	rule := redact.Excluding(redact.Wrap(nil, nil, paths))
	if rule == nil {
		return nil
	}
	return &Exclusion{ProjectsDir: projectsDir, StateDir: stateDir, rule: rule, rules: rulesHash(excludePaths),
		found: map[string]bool{}, cwds: map[string]string{}, looks: map[string]map[string]tail.FileStamp{}}
}

func rulesHash(excludePaths []string) string { return shortHash(strings.Join(excludePaths, "\n")) }

// looked is how far the files of a session were looked through for a folder that
// Rules, the hash of excludePaths, excludes: up to Offset. One that has the size and
// time of its stamp has nothing new. The keys are paths below the projects directory.
type looked struct {
	Rules string                    `json:"rules"`
	Files map[string]tail.FileStamp `json:"files"`
}

const (
	// unread is the size in the stamp of a file whose look was cut off.
	unread = -1
	// keepAfter is how many bytes a look has to read to be kept at once, as one that
	// was cut off always is. The catch-up keeps a shorter one, or the next look reads
	// it again: the lock is spared, since a run that finds it held sends nothing.
	keepAfter       = 1 << 20
	excludedVersion = 1
	// waitingFor is how long the list of the waiting events is used again: a replay
	// asks for each of them.
	waitingFor = 5 * time.Second
	// markerWait is how long a hook waits for another one that writes the same
	// marker. It is well below the second in which an event has to be judged.
	markerWait = 250 * time.Millisecond
)

// MayStore is codex.ErrExcluded for an event of a session that was in an excluded
// folder, as an earlier run found it, or as the event or the session's files say.
// ErrUntold means that a file could not be read, or not before ctx ended. Events
// of Codex are not judged (Codex.MayStore).
func (e *Exclusion) MayStore(ctx context.Context, event session.Doc) error {
	id, _ := event.String("session_id")
	if agent, _ := event.String("clued_agent"); agent == session.AgentCodex || !session.SafeID(id) {
		return nil
	}
	cwd, _ := event.String("cwd")
	if e.rule.FolderExcluded(cwd) {
		// Also for a session that is excluded already: other rules can leave only
		// this folder excluded.
		if err := e.exclude(id, cwd); err != nil {
			// The event waits, since nothing else would tell the next hook.
			return fmt.Errorf("%w: the state cannot be saved: %v", ErrUntold, err)
		}
		return codex.ErrExcluded
	}
	if err := e.Known(id); err != nil {
		return err
	}
	if cwd != "" {
		e.mu.Lock()
		e.cwds[id] = cwd
		e.mu.Unlock()
	}
	named, _ := event.String("transcript_path")
	path := filepath.Clean(named)
	root := filepath.Clean(e.ProjectsDir)
	if e.ProjectsDir == "" || !filepath.IsAbs(path) || !strings.HasPrefix(path, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator)) {
		path = "" // Run would not send it
	}
	read, err := e.look(ctx, id, path)
	if read > keepAfter || read > 0 && errors.Is(err, ErrUntold) {
		e.keep(id)
	}
	return err
}

// Known is MayStore without a look at the session's files: codex.ErrExcluded for one
// that an earlier run found, or of which an event from an excluded folder waits.
// ErrUntold means that what is kept of it cannot be read.
func (e *Exclusion) Known(sessionID string) error {
	if !session.SafeID(sessionID) {
		return nil
	}
	if excluded, err := e.isExcluded(sessionID); err != nil {
		return err
	} else if excluded {
		return codex.ErrExcluded
	}
	if folder := e.waitingFolder(sessionID); folder != "" {
		_ = e.exclude(sessionID, folder) // else that event goes on waiting
		return codex.ErrExcluded
	}
	return nil
}

// look looks through what is new in the session's files, and reports how many bytes
// it read.
func (e *Exclusion) look(ctx context.Context, id, path string) (read int64, err error) {
	if excluded, err := e.isExcluded(id); err != nil {
		return 0, err
	} else if excluded {
		return 0, codex.ErrExcluded
	}
	untold := func(err error) error { return fmt.Errorf("%w: %v", ErrUntold, err) }
	files, err := exclusion.Transcripts(e.ProjectsDir, id, path)
	if err != nil {
		return 0, untold(err)
	}
	e.mu.Lock()
	last, known := e.looks[id]
	cwd := e.cwds[id]
	e.mu.Unlock()
	if !known {
		// A state that cannot be read has looked at nothing.
		if st, err := loadState(e.statePath(id)); err == nil && st.Looked != nil && st.Looked.Rules == e.rules {
			last = st.Looked.Files
		}
	}
	now := make(map[string]tail.FileStamp, len(files))
	defer func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.looks[id] = now
	}()
	asked := cwd != "" || e.Cwd == nil
	for i, file := range files {
		key, err := filepath.Rel(e.ProjectsDir, file)
		if err != nil {
			return read, untold(err)
		}
		key = filepath.ToSlash(key)
		info, err := os.Stat(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		stamp := last[key]
		if err == nil && stamp.Size == info.Size() && stamp.MTime == info.ModTime().UnixNano() {
			now[key] = stamp
			continue
		}
		var excluded bool
		from := max(stamp.Offset, 0)
		if err == nil && !asked {
			cwd, err = e.Cwd(ctx, id)
			asked = err == nil
		}
		if err == nil {
			if info.Size() < from {
				from = 0
			}
			stamp.Offset, excluded, err = exclusion.File(ctx, e.rule, file, from, cwd)
			read += max(stamp.Offset-from, 0)
		}
		if excluded {
			_ = e.exclude(id, "") // the next look finds the line again
			return read, codex.ErrExcluded
		}
		if err != nil {
			stamp.Size = unread
			now[key] = stamp
			for _, rest := range files[i+1:] { // not looked at this time
				if key, err := filepath.Rel(e.ProjectsDir, rest); err == nil {
					if stamp, known := last[filepath.ToSlash(key)]; known {
						now[filepath.ToSlash(key)] = stamp
					}
				}
			}
			return read, untold(err)
		}
		// Of before the look: what came during it is new to the next one.
		stamp.Size, stamp.MTime = info.Size(), info.ModTime().UnixNano()
		now[key] = stamp
	}
	return read, nil
}

func (e *Exclusion) statePath(id string) string { return filepath.Join(e.StateDir, id+".json") }

func (e *Exclusion) lookedAt(id string) *looked {
	e.mu.Lock()
	defer e.mu.Unlock()
	return &looked{Rules: e.rules, Files: maps.Clone(e.looks[id])}
}

// keep writes how far the session was looked through into its state, unless another
// run has the lock: that one keeps its own look.
func (e *Exclusion) keep(id string) {
	if err := os.MkdirAll(e.StateDir, 0o700); err != nil {
		return // Run reports it
	}
	lock, held, err := acquireLock(filepath.Join(e.StateDir, id+".lock"))
	if err != nil || held {
		return
	}
	defer lock.release()
	st, err := loadState(e.statePath(id))
	if err != nil {
		return
	}
	st.Looked = e.lookedAt(id)
	_ = (&saver{lock: lock, path: e.statePath(id), st: &st}).save()
}

// excludedState says that a session was in an excluded folder.
type excludedState struct {
	Version int    `json:"version"`
	Rules   string `json:"rules"` // the hash of the excludePaths that excluded it last
	// Folders is those that a hook event named, in the event's own words: a look at
	// the files does not find them again. It is empty, not null, when a line named it.
	Folders []string `json:"folders"`
	// Untold is set when an event of Codex meant a folder that cannot be told. That
	// counts as excluded, whatever the rules are.
	Untold bool `json:"untold,omitempty"`
}

// marker is the file with the excludedState of one session, of either agent.
type marker struct {
	path   string
	rules  string                   // the hash of the present excludePaths
	covers func(folder string) bool // by the present excludePaths
	// released says that released versions wrote such a file without folders, which
	// counts under their rules only.
	released bool
}

func (e *Exclusion) marker(id string) marker {
	return marker{path: filepath.Join(e.StateDir, id+"-excluded.json"), rules: e.rules, covers: e.rule.FolderExcluded}
}

// load is what is kept of an excluded session, nil when nothing is. known
// is false for one that does not say which folder it was: such a session stays
// excluded, whatever the rules are.
func (m marker) load() (st *excludedState, known bool, err error) {
	raw, err := os.ReadFile(m.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrUntold, err)
	}
	st = &excludedState{}
	known = json.Unmarshal(raw, st) == nil && st.Version == excludedVersion && (st.Folders != nil || m.released && st.Rules != "")
	return st, known, nil
}

func (m marker) save(folders []string, untold bool) error {
	raw, err := json.Marshal(excludedState{excludedVersion, m.rules, append([]string{}, folders...), untold})
	if err != nil {
		return err
	}
	return writeFile(m.path, raw)
}

// Excluded reports whether the session is known to have been in an excluded folder,
// without a look at its files. A nil Exclusion knows none.
func (e *Exclusion) Excluded(sessionID string) bool {
	if e == nil || !session.SafeID(sessionID) {
		return false
	}
	excluded, _ := e.isExcluded(sessionID)
	return excluded
}

// isExcluded reports whether this or another process found the session in a folder
// that is still excluded (marker.excluded).
func (e *Exclusion) isExcluded(id string) (bool, error) {
	e.mu.Lock()
	found := e.found[id]
	e.mu.Unlock()
	if found {
		return true, nil
	}
	return e.marker(id).excluded()
}

// excluded reports whether the session was found in a folder that is still
// excluded. What was found under other excludePaths counts when an
// event named the folder and it is excluded now too. When it is not, the session is
// looked through from the start, which finds the folders of its lines. The file is
// left then: it counts again when its folder is excluded again. The error is
// ErrUntold.
func (m marker) excluded() (bool, error) {
	st, known, err := m.load()
	if err != nil || st == nil {
		return false, err
	}
	if !known || st.Rules == m.rules {
		return true, nil
	}
	if !st.Untold && !slices.ContainsFunc(st.Folders, m.covers) {
		return false, nil
	}
	_ = m.keep(st.Folders, st.Untold, 0) // else the next hook asks the folders again
	return true, nil
}

// exclude keeps that the session was in an excluded folder, and the folder when an
// event named it. The error means that it is not kept.
func (e *Exclusion) exclude(id, folder string) error {
	before, _ := e.isExcluded(id)
	e.mu.Lock()
	e.found[id] = true
	e.mu.Unlock()
	if !before && e.Note != nil {
		e.Note(fmt.Sprintf("the session %s is not stored further, its hook events included: it was in an excluded folder (noted once)", id))
	}
	var folders []string
	if folder != "" {
		folders = []string{folder}
	}
	err := e.marker(id).keep(folders, false, markerWait)
	if err != nil && !errors.Is(err, ErrUntold) && !before && e.Note != nil {
		e.Note(fmt.Sprintf("the state cannot be saved: %v", err))
	}
	return err
}

// keep says that the session is excluded under the present rules, and adds the
// folders that an event named, untold for one that cannot be told. The error means
// that it is not kept. Hooks that run at once do so one after the other, or one would
// undo what another one adds. The lock is the marker's own, held for one write, and
// waited for as long as wait; there is none when the marker says it all already.
func (m marker) keep(named []string, untold bool, wait time.Duration) error {
	if _, _, done, err := m.with(named, untold); done || err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	release, held, err := waitLock(context.Background(), strings.TrimSuffix(m.path, ".json")+".lock", time.Now().Add(wait), nil)
	if err != nil {
		return err
	}
	if held {
		return errors.New("another hook is writing it")
	}
	defer release()
	folders, untold, done, err := m.with(named, untold)
	if done || err != nil {
		return err
	}
	return m.save(folders, untold)
}

// with is what the marker has to say with the folders added, and done when it does.
func (m marker) with(named []string, untold bool) (folders []string, all, done bool, err error) {
	st, known, err := m.load()
	if err != nil {
		return nil, false, false, err
	}
	there := st != nil
	if !there {
		st = &excludedState{}
	} else if !known {
		return nil, false, true, nil // it says enough
	}
	folders = st.Folders
	for _, folder := range named {
		if !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	all = st.Untold || untold
	return folders, all, there && st.Rules == m.rules && len(folders) == len(st.Folders) && all == st.Untold, nil
}

// waitingFolder is the excluded folder that an event of the session names which
// waits in the write-ahead log, "" when none does.
func (e *Exclusion) waitingFolder(id string) string {
	if e.Waiting == nil {
		return ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.waiting == nil || time.Since(e.waitingAt) > waitingFor {
		e.waiting, e.waitingAt = map[string]string{}, time.Now()
		e.Waiting(func(sessionID, cwd string) {
			if cwd != "" && e.rule.FolderExcluded(cwd) {
				e.waiting[sessionID] = cwd
			}
		})
	}
	return e.waiting[id]
}

// leaving is the store of a run. It takes nothing more of the session once another
// hook found that it is excluded, or the store did, by a line written since the look.
type leaving struct {
	session.Store
	e       *Exclusion
	account string
	id      string
}

func (s leaving) Unwrap() session.Store { return s.Store }

func (s leaving) write(do func() error) error {
	if excluded, err := s.e.isExcluded(s.id); err != nil {
		return err
	} else if excluded {
		return codex.ErrExcluded
	}
	err := do()
	if st := session.ExcluderOf(s.Store); st != nil && st.SessionExcluded(s.account, s.id) {
		_ = s.e.exclude(s.id, "") // the next look finds the line again
		return codex.ErrExcluded
	}
	return err
}

func (s leaving) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	return s.write(func() error { return s.Store.UpsertTranscriptLines(ctx, lines) })
}

func (s leaving) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	return s.write(func() error { return s.Store.UpsertSubagentLines(ctx, lines) })
}

func (s leaving) UpsertBlob(ctx context.Context, b session.Blob) error {
	return s.write(func() error { return s.Store.UpsertBlob(ctx, b) })
}
