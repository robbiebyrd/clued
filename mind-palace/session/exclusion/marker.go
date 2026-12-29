package exclusion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

// ErrUntold is returned (wrapped) when it cannot be told yet whether a session was
// in an excluded folder. Nothing of it may be stored or sent then.
var ErrUntold = errors.New("it cannot be told whether the session was in an excluded folder")

// DirName is the folder below that of the config file with the markers of both
// modes, and the state of the catch-up in remote mode.
const DirName = "catchup"

const (
	markerVersion = 1
	// MarkerWait is how long an event waits for another process that writes the same
	// marker. It is well below the second in which an event has to be judged.
	MarkerWait = 250 * time.Millisecond
)

// Marker is the file that says of one session that it was in an excluded folder.
// The hooks write it in remote mode and the daemon in local mode, in the same place,
// so that a change of the mode loses none. The daemon writes one only for a folder
// that a hook event named: it finds a line that names one again. Cleaner removes it.
type Marker struct {
	Path  string
	Rules string // RulesHash of the present excludePaths
	// Covers is by the present excludePaths. After an error, such as
	// redact.ErrFolderUntold, it is not told whether the session is excluded.
	Covers *codex.FolderRule
	// Released says that released versions wrote such a file without folders, which
	// counts under the rules that it names only.
	Released bool
}

// marked is the content of a Marker.
type marked struct {
	Version int    `json:"version"`
	Rules   string `json:"rules"` // of the excludePaths that excluded the session last
	// Folders is those that a hook event named, in the event's own words: a look at
	// the files does not find them again. It is empty, not null, when a line named it.
	Folders []string `json:"folders"`
	// Untold is set when an event of Codex meant a folder that cannot be told. That
	// counts as excluded, whatever the rules are.
	Untold bool `json:"untold,omitempty"`
	// Seen is the hash of the folder in which a clean-up last saw a transcript of the
	// session. An older clued that writes the file leaves it out.
	Seen string `json:"seen,omitempty"`
}

// RulesHash is the Rules of a Marker for excludePaths.
func RulesHash(excludePaths []string) string { return shortHash(strings.Join(excludePaths, "\n")) }

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

// MarkerPath is the Path for a session of Claude Code. An id that is no path element
// has no transcript either; its hash stands for it.
func MarkerPath(dir, sessionID string) string {
	if !filepath.IsLocal(sessionID) || filepath.Base(sessionID) != sessionID {
		sessionID = shortHash(sessionID)
	}
	return filepath.Join(dir, sessionID+"-excluded.json")
}

// CodexMarkerPath is the Path for a session of Codex, whose id can be any text.
func CodexMarkerPath(dir, sessionID string) string {
	return MarkerPath(dir, "codex-"+shortHash(sessionID))
}

// CodexMarker is the Marker of a session of Codex. Released versions wrote no folders
// into it, and take what is written now for their own.
func CodexMarker(dir, sessionID, rules string, covers *codex.FolderRule) Marker {
	return Marker{Path: CodexMarkerPath(dir, sessionID), Rules: rules, Released: true, Covers: covers}
}

// load is what the file says, nil when it is not there. known is false for one that
// does not say which folder it was: such a session stays excluded, whatever the
// rules are.
func (m Marker) load() (st *marked, known bool, err error) {
	raw, err := os.ReadFile(m.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", ErrUntold, err)
	}
	st = &marked{}
	known = json.Unmarshal(raw, st) == nil && st.Version == markerVersion && (st.Folders != nil || m.Released && st.Rules != "")
	return st, known, nil
}

func (m Marker) save(st marked) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return statefile.WriteFile(m.Path, raw)
}

// Excluded reports whether the session was found in a folder that is still excluded.
// What was found under other excludePaths counts when an event named the folder and
// it is excluded now too. When it is not, the session is looked through from the
// start, which finds the folders of its lines. The file is left then: it counts
// again when its folder is excluded again. The error is ErrUntold.
func (m Marker) Excluded() (bool, error) {
	st, known, err := m.load()
	if err != nil || st == nil {
		return false, err
	}
	m.renew(st, known)
	if !known || st.Rules == m.Rules {
		return true, nil
	}
	if !st.Untold {
		if covered, err := among(m.Covers, st.Folders); len(covered) == 0 {
			return false, err
		}
	}
	_ = m.Keep(st.Folders, st.Untold, 0) // else the next one asks the folders again
	return true, nil
}

// Keep says that the session is excluded under the present rules, and adds the
// folders that an event named, untold for one that cannot be told. The error means
// that it is not kept. Hooks and a daemon that run at once do so one after the
// other, or one would undo what another one adds. The lock is the marker's own, held
// for one write, and waited for as long as wait; there is none when the marker says it
// all already.
func (m Marker) Keep(named []string, untold bool, wait time.Duration) error {
	if st, done, err := m.with(named, untold); done || err != nil {
		m.renew(&st, done && st.Version == markerVersion)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.Path), 0o700); err != nil {
		return err
	}
	release, held, err := statefile.WaitLock(context.Background(), m.lockPath(), time.Now().Add(wait), nil)
	if err != nil {
		return err
	}
	if held {
		return errors.New("another process is writing it")
	}
	defer release()
	st, done, err := m.with(named, untold)
	if done || err != nil {
		return err
	}
	return m.save(st)
}

func (m Marker) lockPath() string { return strings.TrimSuffix(m.Path, ".json") + ".lock" }

// with is what the marker has to say with the folders added, and done when it does.
func (m Marker) with(named []string, untold bool) (next marked, done bool, err error) {
	st, known, err := m.load()
	if err != nil {
		return marked{}, false, err
	}
	there := st != nil
	if !there {
		st = &marked{}
	} else if !known {
		return marked{}, true, nil // it says enough
	}
	folders := append([]string{}, st.Folders...)
	for _, folder := range named {
		if !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	next = marked{markerVersion, m.Rules, folders, st.Untold || untold, st.Seen}
	return next, there && st.Rules == m.Rules && len(folders) == len(st.Folders) && next.Untold == st.Untold, nil
}
