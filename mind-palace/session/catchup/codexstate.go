package catchup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/modeltrack"
)

// The state of the Codex catch-up lies beside that of Claude Code's sessions:
// codex.<hash of its path>.json for a sessions folder, codex-long.json while a
// long try goes on, and codex-<hash of the id>.json for each
// session, with codex-<hash>-looked.json when folders are excluded, or only
// codex-<hash>-excluded.json for a session that was in one. It
// holds paths, ids, numbers, hashes and times, and nothing of what a line says.
// What the server has is what counts: a state that is lost, damaged or of
// another version costs time and no line. But for the last file: only a hook event
// can have named the folder, so it holds that folder, and excludes when it is damaged.
const (
	codexStateVersion = 1
	// maxCodexFiles bounds the files that a session's state names. The ones
	// that changed last are kept.
	maxCodexFiles = 500
	// maxCodexEntry bounds one of them, in bytes of JSON. The strings of a
	// first line can have any length.
	maxCodexEntry = 16 << 10
	// maxCodexState is the largest state that is read.
	maxCodexState = maxCodexFiles*maxCodexEntry + 1<<20
	// maxCodexLooked bounds the files of which is kept how far they were
	// looked through. The ones that changed last are kept.
	maxCodexLooked = 10000
	// maxCodexModels bounds the models of a file that the server is still to
	// know of. The newest are kept.
	maxCodexModels = 16
	// maxCodexNoted bounds the paths that were noted.
	maxCodexNoted = 32
	// codexKeep is how long a session's state is kept after its last change.
	codexKeep = 30 * 24 * time.Hour
	// codexLocks is how many lock files the sessions share. They are never
	// removed, because a run could still wait for one.
	codexLocks = 64
)

// codexState is what the catch-up knows of a sessions folder.
type codexState struct {
	Version int `json:"version"`
	// Since is the time up to which the files are looked after: one that did
	// not change later needs nothing.
	Since time.Time `json:"since"`
	// Next is the file, by its path below the root, that the next run looks at
	// first, when the last one did not get to all that changed after Since.
	Next string `json:"next,omitempty"`
	// Refused is the server that does not take the lines of Codex.
	Refused *codexRefusal `json:"refused,omitempty"`
	// Noted is the hashes of the paths that were reported: no rollout files, or
	// not to be read.
	Noted  []string  `json:"noted,omitempty"`
	Pruned time.Time `json:"pruned,omitzero"`
	// Slow is the files that wait for a long try, by the path below the root.
	// Since does not wait for them.
	Slow map[string]*codexSlowFile `json:"slow,omitempty"`
}

type codexRefusal struct {
	Server string    `json:"server"`
	At     time.Time `json:"at"`
}

// codexSessionState is what the catch-up knows of one session.
type codexSessionState struct {
	Version int `json:"version"`
	// Rules is the hash of the excludePaths that the rest holds for.
	Rules string `json:"rules"`
	// Excluded is set once the session was in an excluded folder. A file of its
	// own says it, so that it can be kept without the session's lock.
	Excluded bool `json:"-"`
	// Chunk is codex.Capture's, as large as the way to the server allows.
	Chunk int64                 `json:"chunk,omitempty"`
	Files map[string]*codexFile `json:"files,omitempty"` // by the path below the root
}

// codexFile is one file and how far it is on the server.
type codexFile struct {
	codex.Rollout
	// Size and ModTime are those of the file at the last look, and Done says
	// that nothing of it was left to send then.
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mtime"`
	Done    bool      `json:"done,omitempty"`
	// Stopped is the reason why nothing more of it is sent.
	Stopped  string    `json:"stopped,omitempty"`
	Tried    time.Time `json:"tried"`
	Failures int       `json:"failures,omitempty"`
	// Cuts is how often in a row the time was over in the same smallest batch.
	Cuts int `json:"cuts,omitempty"`
	// SessionModel is the model that its lines last named, and Models those of
	// them that the server does not know of yet, the oldest first.
	SessionModel string              `json:"session_model,omitempty"`
	Models       []modeltrack.Change `json:"models,omitempty"`
}

// sound reports whether the numbers can be those of a file.
func (f *codexFile) sound() bool {
	return f != nil && f.Offset >= 0 && f.Lines >= 0 && f.FirstSeq >= 0 && f.Next >= 0 &&
		f.LastStart >= 0 && f.LastStart <= f.Offset && (f.Offset == 0) == (f.Lines == 0) && (f.LastHash == "") == (f.Lines == 0)
}

// canPass reports whether the file is stopped for a reason that can go away
// without a change of the file. Then it is tried again, until it is older than
// anybody waits for.
func (f *codexFile) canPass() bool {
	switch f.Stopped {
	case codex.Unreadable, codex.NotTaken, codex.PreviousFile:
		return time.Since(f.ModTime) < codexPatience
	}
	return false
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func (r *codexRun) sessionPath(id string) string {
	return filepath.Join(r.StateDir, "codex-"+shortHash(id)+".json")
}

func (r *codexRun) lockPath(id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(r.StateDir, fmt.Sprintf("codex-%02d.lock", sum[0]%codexLocks))
}

// readState reads a state into out and reports whether it could.
func readState(path string, out any) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxCodexState+1))
	return err == nil && len(raw) <= maxCodexState && json.Unmarshal(raw, out) == nil
}

func (r *codexRun) folderPath() string {
	return filepath.Join(r.StateDir, "codex."+shortHash(filepath.Clean(string(r.Root)))+".json")
}

// loadFolder is the state of the folder. known is false for a new one.
func (r *codexRun) loadFolder() (st codexState, known bool) {
	if !readState(r.folderPath(), &st) || st.Version != codexStateVersion {
		st = codexState{Version: codexStateVersion}
	}
	maps.DeleteFunc(st.Slow, func(_ string, f *codexSlowFile) bool { return f == nil })
	known = !st.Since.IsZero() && !st.Since.After(time.Now())
	if !known {
		st.Since = time.Now().Add(-codexFirst).UTC()
	}
	return st, known
}

// updateFolder changes the state of the folder. The lock is held only for
// that, so that two runs do not undo each other's change.
func (r *codexRun) updateFolder(change func(*codexState)) {
	release, held, err := waitLock(context.Background(), filepath.Join(r.StateDir, "codex.lock"), time.Now().Add(time.Second), nil)
	if err == nil && !held {
		defer release()
		st, _ := r.loadFolder()
		change(&st)
		var raw []byte
		if raw, err = json.Marshal(st); err == nil {
			err = writeFile(r.folderPath(), raw)
		}
	}
	if err != nil {
		r.note("the state cannot be saved: %v", err)
	}
}

// loadSession is the state of a session. One for other excludePaths is of no
// use: a file gets its place, and the session is looked through, by the new
// ones.
// The error is ErrUntold.
func (r *codexRun) loadSession(id string) (codexSessionState, error) {
	var st codexSessionState
	excluded, err := r.isExcluded(id)
	if err != nil {
		return st, err
	}
	if !readState(r.sessionPath(id), &st) || st.Version != codexStateVersion || st.Rules != r.rules {
		st = codexSessionState{Version: codexStateVersion, Rules: r.rules}
	}
	if st.Excluded = excluded; st.Excluded {
		r.saveSession(id, st) // an event can have said it
	}
	if st.Files == nil {
		st.Files = map[string]*codexFile{}
	}
	for rel, f := range st.Files {
		if !f.sound() {
			delete(st.Files, rel)
			continue
		}
		f.Rel = rel
	}
	return st, nil
}

// saveSession keeps the state of a session. An excluded one needs no more than
// that it is one.
func (r *codexRun) saveSession(id string, st codexSessionState) {
	if st.Excluded {
		os.Remove(r.sessionPath(id))
		os.Remove(r.lookedPath(id))
		return
	}
	files := map[string]*codexFile{}
	for rel, f := range st.Files {
		if raw, err := json.Marshal(f); err == nil && len(rel)+len(raw) <= maxCodexEntry {
			files[rel] = f
		}
	}
	if len(files) > maxCodexFiles {
		byTime := make([]*codexFile, 0, len(files))
		for _, f := range files {
			byTime = append(byTime, f)
		}
		slices.SortFunc(byTime, func(a, b *codexFile) int { return a.ModTime.Compare(b.ModTime) })
		for _, f := range byTime[:len(files)-maxCodexFiles] {
			delete(files, f.Rel)
		}
	}
	st.Files = files
	raw, err := json.Marshal(st)
	if err == nil {
		err = writeFile(r.sessionPath(id), raw)
	}
	if err != nil {
		r.note("the state cannot be saved: %v", err)
	}
}

// marker says that the session was in an excluded folder. Released versions wrote
// no folders into it, and take what is written now for their own.
func (r *codexRun) marker(id string) marker {
	return marker{path: filepath.Join(r.StateDir, "codex-"+shortHash(id)+"-excluded.json"), rules: r.rules, covers: r.Excluded, released: true}
}

// isExcluded reports whether a run found the session in a folder that is still
// excluded, or an event that says so waits. The error is ErrUntold.
func (r *codexRun) isExcluded(id string) (bool, error) {
	if r.Excluded == nil {
		return false, nil
	}
	if excluded, err := r.marker(id).excluded(); excluded || err != nil {
		return excluded, err
	}
	folders, untold := r.Waiting.named(id)
	if folders = r.excludedOf(folders); len(folders) == 0 && !untold {
		return false, nil
	}
	_ = r.marker(id).keep(folders, untold, 0) // else that event goes on waiting
	return true, nil
}

// excludedOf is those of the folders that are excluded, one that cannot be decoded
// among them.
func (r *codexRun) excludedOf(folders []string) []string {
	return slices.DeleteFunc(slices.Clone(folders), func(dir string) bool { return !r.Excluded(dir) })
}

// exclude keeps that the session was in an excluded folder, with the folders that
// an event named (marker.keep), and notes it once.
func (r *codexRun) exclude(id string, folders []string, untold bool) error {
	before, _ := r.marker(id).excluded()
	err := r.marker(id).keep(folders, untold, markerWait)
	if !before {
		r.note("the Codex session %s is not stored further, its hook events included: it was in an excluded folder (noted once)", id)
	}
	return err
}

// left is exclude for a folder that a line named. When it cannot be kept, the next
// look finds the line again.
func (r *codexRun) left(id string) {
	if err := r.exclude(id, nil, false); err != nil {
		r.note("the state cannot be saved: %v", err)
	}
}

// CodexWaiting is the folders that the waiting events of Codex name. An event from an
// excluded folder waits when it could not be kept that its session is excluded. It
// is safe for concurrent use; nil knows of none.
type CodexWaiting struct {
	// Events calls visit with the JSON of each event in the write-ahead log.
	Events func(visit func(event []byte))

	mu    sync.Mutex
	at    time.Time
	names map[string]*codexNamed // by session
}

type codexNamed struct {
	folders []string
	untold  bool // a folder that cannot be told
}

// named is the folders that the waiting events of the session name.
func (w *CodexWaiting) named(id string) (folders []string, untold bool) {
	if w == nil {
		return nil, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.names == nil || time.Since(w.at) > waitingFor {
		w.names, w.at = map[string]*codexNamed{}, time.Now()
		w.Events(func(raw []byte) {
			var event session.Doc
			if json.Unmarshal(raw, &event) != nil {
				return
			}
			id, _ := event.String("session_id")
			if agent, _ := event.String("clued_agent"); agent != session.AgentCodex || id == "" {
				return
			}
			n := w.names[id]
			if n == nil {
				n = &codexNamed{}
				w.names[id] = n
			}
			folders, known := codex.EventFolders(event)
			for _, dir := range folders {
				if !slices.Contains(n.folders, dir) {
					n.folders = append(n.folders, dir)
				}
			}
			n.untold = n.untold || !known
		})
	}
	if n := w.names[id]; n != nil {
		return n.folders, n.untold
	}
	return nil, false
}

// codexLooked is how far the files that can be of a session were looked
// through for an excluded folder.
type codexLooked struct {
	Version int                     `json:"version"`
	Rules   string                  `json:"rules"`
	Files   map[string]codex.Looked `json:"files"` // by the path below the root
}

func (r *codexRun) lookedPath(id string) string {
	return filepath.Join(r.StateDir, "codex-"+shortHash(id)+"-looked.json")
}

// loadLooked is what earlier runs looked through, nil when that was by other
// excludePaths.
func (r *codexRun) loadLooked(id string) map[string]codex.Looked {
	var st codexLooked
	if r.Excluded == nil || !readState(r.lookedPath(id), &st) || st.Version != codexStateVersion || st.Rules != r.rules {
		return nil
	}
	maps.DeleteFunc(st.Files, func(_ string, l codex.Looked) bool {
		return l.LastStart < 0 || l.LastStart > l.Offset || (l.Offset == 0) != (l.LastHash == "") || l.Offset == 0 && !l.Partial
	})
	return st.Files
}

// saveLooked keeps what was looked through.
func (r *codexRun) saveLooked(id string, files map[string]codex.Looked) {
	if r.Excluded == nil || len(files) == 0 {
		return
	}
	if !r.listed.IsZero() {
		there := make(map[string]bool, len(r.all.Files))
		for _, f := range r.all.Files {
			there[f.Rel] = true
		}
		maps.DeleteFunc(files, func(rel string, _ codex.Looked) bool { return !there[rel] })
	}
	if len(files) > maxCodexLooked {
		byTime := slices.SortedFunc(maps.Keys(files), func(a, b string) int { return files[a].ModTime.Compare(files[b].ModTime) })
		for _, rel := range byTime[:len(files)-maxCodexLooked] {
			delete(files, rel)
		}
	}
	raw, err := json.Marshal(codexLooked{Version: codexStateVersion, Rules: r.rules, Files: files})
	if err == nil {
		err = writeFile(r.lookedPath(id), raw)
	}
	if err != nil {
		r.note("the state cannot be saved: %v", err)
	}
}

// dropped reports whether saveSession can have left the file out because the
// state was full: it changed before every file that is there.
func (st *codexSessionState) dropped(file codex.File) bool {
	if len(st.Files) < maxCodexFiles {
		return false
	}
	for _, f := range st.Files {
		if !file.ModTime.Before(f.ModTime) {
			return false
		}
	}
	return true
}

// prune removes the states of sessions that ended long ago, and what a killed
// run left of a state it was writing. That a session was in an excluded folder
// stays: an event can have said it, which nothing else keeps.
func (r *codexRun) prune() {
	entries, _ := os.ReadDir(r.StateDir)
	for _, e := range entries {
		name := e.Name()
		info, err := e.Info()
		if err != nil || !strings.HasPrefix(name, "codex") || !e.Type().IsRegular() {
			continue
		}
		age := time.Since(info.ModTime())
		if strings.HasPrefix(name, "codex-") && strings.HasSuffix(name, ".json") && !strings.HasSuffix(name, "-excluded.json") && age > codexKeep || strings.HasSuffix(name, ".tmp") && age > time.Hour {
			os.Remove(filepath.Join(r.StateDir, name))
		}
	}
}

// waitLock takes the lock at path, waiting for it until the time given, or
// until leave, which can be nil, says so.
func waitLock(ctx context.Context, path string, until time.Time, leave func() bool) (release func(), held bool, err error) {
	for {
		release, held, err = tryLock(path)
		if err != nil || !held || !time.Now().Before(until) || ctx.Err() != nil || leave != nil && leave() {
			return release, held, err
		}
		select {
		case <-ctx.Done():
		case <-time.After(20 * time.Millisecond):
		}
	}
}
