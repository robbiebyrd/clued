package exclusion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
	"github.com/robbiebyrd/clued/mind-palace/session/wal"
)

const (
	// keepFor is how long a marker stays after the last sign of its session: an event,
	// or a transcript that a clean-up saw. A session that has just begun has no
	// transcript yet, and one that runs can go on after its own was deleted.
	keepFor = 30 * 24 * time.Hour
	// renewAfter is the age at which a sign of the session renews the time of its
	// marker, so that this costs one write a day.
	renewAfter = 24 * time.Hour

	markerSuffix = "-excluded.json"
	codexPrefix  = "codex-"
	// archivedDir is where Codex moves a rollout that is archived, beside its
	// sessions folder.
	archivedDir = "archived_sessions"
)

// renew sets the time of the marker, which was just read as st, to now when it is
// older than renewAfter, and writes it again when it went in between. known is load's:
// a marker that is damaged or of another version is left as it is.
func (m Marker) renew(st *marked, known bool) {
	if st == nil || !known {
		return
	}
	if info, err := os.Lstat(m.Path); err == nil && time.Since(info.ModTime()) <= renewAfter || err != nil && !errors.Is(err, fs.ErrNotExist) {
		return
	}
	// Under the lock, so that a clean-up which has just found the marker old does not
	// remove it unseen.
	release, held, err := statefile.WaitLock(context.Background(), m.lockPath(), time.Now().Add(MarkerWait), nil)
	if err != nil || held {
		return // the next event tries again
	}
	defer release()
	now := time.Now()
	if err := os.Chtimes(m.Path, now, now); errors.Is(err, fs.ErrNotExist) {
		_ = m.save(*st)
	}
}

// old reports whether the file is there and its time is longer ago than that. One in
// the future, of a clock that was ahead, is not.
func (m Marker) old(than time.Duration) bool {
	info, err := os.Lstat(m.Path)
	return err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) > than
}

// Cleaner removes the markers of sessions that cannot come back. A marker goes only
// when all of this holds, and whatever cannot be told keeps it:
//
//   - an earlier clean-up saw a transcript of the session in the present folder of
//     transcripts (marked.Seen), so that one which lies elsewhere is not taken for
//     deleted;
//   - that folder was read as a whole, and holds a transcript of another session;
//   - no transcript of the session, or of one of its subagents, is there;
//   - keepFor has passed since the last sign of the session;
//   - no event of it waits in the write-ahead log;
//   - the marker can be read, and is of this version.
type Cleaner struct {
	Dir string // of the markers
	// ProjectsDir is the transcripts of Claude Code. "" keeps all its markers.
	ProjectsDir string
	// CodexRoot is the rollouts of Codex. "" keeps all its markers, and is for
	// codexCapture off: nothing is listed there then.
	CodexRoot codex.Root
	// Waiting calls visit with each line of the write-ahead log (wal.WaitingEvents).
	Waiting func(visit func(line []byte)) error
}

// NewCleaner is nil without excludePaths: no marker is written or renewed then. dir is
// the folder of the config file.
func NewCleaner(cfg session.Config, dir string) *Cleaner {
	if len(cfg.ExcludePaths) == 0 {
		return nil
	}
	c := &Cleaner{Dir: filepath.Join(dir, DirName), ProjectsDir: cfg.ProjectsDir,
		Waiting: func(visit func(line []byte)) error { return wal.WaitingEvents(cfg.WalPath, visit) }}
	if cfg.CodexCapture {
		c.CodexRoot = codex.Root(cfg.CodexSessionsDir)
	}
	return c
}

// oldMarker is a sound marker that the clean-up looks at.
type oldMarker struct {
	Marker
	key  string // the file's name without markerSuffix
	seen string
}

// transcripts is what a folder of transcripts holds.
type transcripts struct {
	seen string // the hash of the folder, for marked.Seen
	// has reports whether a transcript of the session is there, by the marker's key.
	has func(key string) (bool, error)
	// all is has for the subagents that has does not know of; nil when it knows all.
	all func(ctx context.Context) (has map[string]bool, err error)
}

// Run looks at each marker once. It reads the names in the folders of transcripts, and
// for Codex the first line of the rollouts when a marker would go otherwise. The error
// says why markers that are old enough stay; it holds no path of an excluded folder.
func (c *Cleaner) Run(ctx context.Context) (removed int, err error) {
	entries, err := os.ReadDir(c.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, withoutPath(err)
	}
	var claudes, codexs []oldMarker
	for _, e := range entries {
		key, ok := strings.CutSuffix(e.Name(), markerSuffix)
		if !ok || key == "" || !e.Type().IsRegular() {
			continue
		}
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		m := oldMarker{Marker: Marker{Path: filepath.Join(c.Dir, e.Name()), Released: isCodex(key)}, key: key}
		st, known, err := m.load()
		if err != nil || st == nil || !known {
			continue
		}
		m.seen = st.Seen
		if m.Released {
			codexs = append(codexs, m)
		} else {
			claudes = append(claudes, m)
		}
	}
	var gone []oldMarker
	var errs []error
	for _, agent := range []struct {
		markers []oldMarker
		on      bool
		name    string
		look    func(context.Context) (transcripts, error)
	}{
		{claudes, c.ProjectsDir != "", "Claude Code", c.claude},
		{codexs, c.CodexRoot != "", "Codex", c.codex},
	} {
		if len(agent.markers) == 0 || !agent.on {
			continue
		}
		found, err := agent.look(ctx)
		if err == nil {
			var old []oldMarker
			if old, err = found.gone(ctx, agent.markers); err == nil {
				gone = append(gone, old...)
			}
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("the markers of %s stay: %w", agent.name, withoutPath(err)))
		}
	}
	if len(gone) == 0 {
		return 0, errors.Join(errs...)
	}
	// Read last: an event can have come while the folders were read.
	waiting, err := c.waiting()
	if err != nil {
		return 0, errors.Join(append(errs, fmt.Errorf("the markers stay: the write-ahead log cannot be read: %w", withoutPath(err)))...)
	}
	for _, m := range gone {
		if ctx.Err() != nil {
			return removed, errors.Join(append(errs, ctx.Err())...)
		}
		if waiting[m.key] {
			continue
		}
		ok, err := m.remove()
		if err != nil {
			errs = append(errs, withoutPath(err))
		}
		if ok {
			removed++
		}
	}
	return removed, errors.Join(errs...)
}

// withoutPath is the error without the file it is about: the name of a project's
// folder holds the path of the project.
func withoutPath(err error) error {
	var file *fs.PathError
	if errors.As(err, &file) {
		return fmt.Errorf("%s: %w", file.Op, file.Err)
	}
	return err
}

// isCodex reports whether the key is one of CodexMarkerPath.
func isCodex(key string) bool {
	hash, ok := strings.CutPrefix(key, codexPrefix)
	return ok && len(hash) == 16 && strings.Trim(hash, "0123456789abcdef") == ""
}

// gone is the markers whose session has no transcript any more and gave no sign for
// keepFor. Those of a session that has one say so from now on.
func (t transcripts) gone(ctx context.Context, markers []oldMarker) (gone []oldMarker, err error) {
	for _, m := range markers {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		has, err := t.has(m.key)
		switch {
		case err != nil: // it cannot be told
		case has:
			m.see(t.seen)
		case m.seen == t.seen && m.old(keepFor):
			gone = append(gone, m)
		}
	}
	if len(gone) == 0 || t.all == nil {
		return gone, nil
	}
	all, err := t.all(ctx)
	if err != nil {
		return nil, err
	}
	left := gone[:0]
	for _, m := range gone {
		if all[m.key] {
			m.see(t.seen)
		} else {
			left = append(left, m)
		}
	}
	return left, nil
}

// see keeps that a transcript of the session is in the folder with that hash, and
// renews the time.
func (m oldMarker) see(folder string) {
	if m.seen == folder {
		if st, known, err := m.load(); err == nil {
			m.renew(st, known)
		}
		return
	}
	release, held, err := statefile.TryLock(m.lockPath())
	if err != nil || held {
		return // the next clean-up does it
	}
	defer release()
	if st, known, err := m.load(); err == nil && st != nil && known {
		st.Seen = folder
		_ = m.save(*st)
	}
}

// remove removes the marker and its lock file, unless something has changed it since
// it was looked at.
func (m oldMarker) remove() (bool, error) {
	release, held, err := statefile.TryLock(m.lockPath())
	if err != nil || held {
		return false, err
	}
	defer release()
	st, known, err := m.load()
	if err != nil || st == nil || !known || st.Seen != m.seen || !m.old(keepFor) {
		return false, err
	}
	if err := os.Remove(m.Path); err != nil {
		return false, err
	}
	statefile.Unlink(m.lockPath())
	return true, nil
}

// waiting is the keys of the sessions of which an event waits. A line that cannot be
// read as an event can be one of any session.
func (c *Cleaner) waiting() (map[string]bool, error) {
	keys, torn := map[string]bool{}, false
	err := c.Waiting(func(line []byte) {
		var event struct {
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(line, &event) != nil {
			torn = true
		}
		keys[event.SessionID], keys[codexKey(event.SessionID)] = true, true
	})
	if err == nil && torn {
		err = errors.New("a line of it is no event")
	}
	return keys, err
}

func codexKey(sessionID string) string { return codexPrefix + shortHash(sessionID) }

func folderHash(dir string) string { return shortHash(filepath.Clean(dir)) }

var errNoTranscript = errors.New("the folder of the transcripts holds none")

// unchanged is an error when dir is not the folder that it was: a volume went away or
// came while it was read.
func unchanged(dir string, before fs.FileInfo) error {
	after, err := os.Stat(dir)
	if err == nil && !os.SameFile(before, after) {
		err = errors.New("the folder of the transcripts changed while it was read")
	}
	return err
}

// claude lists the transcripts in all folders of the projects directory.
func (c *Cleaner) claude(ctx context.Context) (transcripts, error) {
	before, err := os.Stat(c.ProjectsDir)
	if err != nil {
		return transcripts{}, err
	}
	projects, err := os.ReadDir(c.ProjectsDir)
	if err != nil {
		return transcripts{}, err
	}
	mains, folders := map[string]bool{}, map[string][]string{}
	for _, project := range projects {
		if ctx.Err() != nil {
			return transcripts{}, ctx.Err()
		}
		dir := filepath.Join(c.ProjectsDir, project.Name())
		info, err := os.Stat(dir) // an entry can be a link, also to a volume that is away
		if err != nil {
			return transcripts{}, err
		}
		if !info.IsDir() {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return transcripts{}, err
		}
		for _, e := range entries {
			if id, ok := strings.CutSuffix(e.Name(), ".jsonl"); ok {
				mains[id] = true
			} else if !e.Type().IsRegular() {
				folders[e.Name()] = append(folders[e.Name()], filepath.Join(dir, e.Name()))
			}
		}
	}
	if len(mains) == 0 {
		return transcripts{}, errNoTranscript
	}
	if err := unchanged(c.ProjectsDir, before); err != nil {
		return transcripts{}, err
	}
	return transcripts{seen: folderHash(c.ProjectsDir), has: func(key string) (bool, error) {
		if mains[key] {
			return true, nil
		}
		for _, dir := range folders[key] {
			if _, err := os.Stat(dir); err != nil {
				return false, err
			}
			if files, err := tail.SubagentTranscripts(dir); err != nil || len(files) > 0 {
				return len(files) > 0, err
			}
		}
		return false, nil
	}}, nil
}

// codex lists the rollouts below the sessions folder, and the names of those that are
// archived.
func (c *Cleaner) codex(ctx context.Context) (transcripts, error) {
	root, err := filepath.EvalSymlinks(string(c.CodexRoot))
	if err != nil {
		return transcripts{}, err
	}
	before, err := os.Stat(root)
	if err != nil {
		return transcripts{}, err
	}
	threads := map[string]bool{}
	files, err := rollouts(ctx, root, threads)
	if err != nil {
		return transcripts{}, err
	}
	if len(files) == 0 {
		return transcripts{}, errNoTranscript
	}
	archive := filepath.Join(filepath.Dir(filepath.Clean(string(c.CodexRoot))), archivedDir)
	if _, err := os.Lstat(archive); !errors.Is(err, fs.ErrNotExist) {
		// Its names only: no file is opened outside the sessions folder.
		if archive, err = filepath.EvalSymlinks(archive); err == nil {
			_, err = rollouts(ctx, archive, threads)
		}
		if err != nil {
			return transcripts{}, err
		}
	}
	if err := unchanged(root, before); err != nil {
		return transcripts{}, err
	}
	return transcripts{seen: folderHash(string(c.CodexRoot)),
		has: func(key string) (bool, error) { return threads[key], nil },
		all: func(ctx context.Context) (map[string]bool, error) {
			has := map[string]bool{}
			for _, rel := range files {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				m, err := codex.Root(root).Meta(rel)
				if err != nil {
					return nil, fmt.Errorf("a rollout does not say its session: %w", err)
				}
				has[codexKey(m.SessionID)] = true
			}
			return has, unchanged(root, before)
		}}, nil
}

// rollouts is the rollout files below dir, and adds the keys of the threads that their
// names give. What can hide one is an error: a folder that cannot be read, a link, a
// compressed file (it is not read, so it can be a subagent's of any session) and a
// name that is not known.
func rollouts(ctx context.Context, dir string, threads map[string]bool) (rels []string, err error) {
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err = errors.Join(err, ctx.Err()); err != nil {
			return err
		}
		name := d.Name()
		switch {
		case d.IsDir():
			return nil
		case d.Type()&fs.ModeSymlink != 0:
			return errors.New("there is a link below the folder of the rollouts")
		case !strings.HasPrefix(name, "rollout-"):
			return nil
		case strings.HasSuffix(name, ".zst"):
			return errors.New("there is a compressed rollout")
		case !strings.HasSuffix(name, ".jsonl"):
			return nil
		}
		thread, ok := codex.ThreadOf(name)
		if !ok {
			return errors.New("the name of a rollout is not known")
		}
		threads[codexKey(thread)] = true
		rel, err := filepath.Rel(dir, path)
		rels = append(rels, rel)
		return err
	})
	return rels, err
}
