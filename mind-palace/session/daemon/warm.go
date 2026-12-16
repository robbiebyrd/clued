package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	defaultWarmInterval = 60 * time.Second
	// warmTimeout bounds one call of Options.Warm.
	warmTimeout = 2 * time.Second
	// warmIdle is how long after a session's last event the timer keeps
	// warming its directory.
	warmIdle = 30 * time.Minute
	// maxWarmRoots bounds the directories the timer keeps warm.
	maxWarmRoots = 64
	// maxEndedSessions bounds the ended sessions whose late events are
	// ignored.
	maxEndedSessions = 256
)

// warmEvent is a hook event on its way to being tracked. overtaken is set
// when its session ends or changes directory first.
type warmEvent struct {
	session, root, transcript string
	at                        time.Time
	overtaken                 bool
}

// noteEvent records the directory a hook event names for the warm timer and
// starts warming it. SessionEnd ends its session and CwdChanged takes it out
// of its old directories. It only touches memory, so the hook waits for
// neither the file system nor Warm: the event's paths are checked in the
// background.
func (d *Daemon) noteEvent(event session.Doc) {
	if d.opts.Warm == nil {
		return
	}
	sessionID, _ := event.String("session_id")
	name, _ := event.String("hook_event_name")
	root, ok := session.WarmRoot(event)

	d.mu.Lock()
	switch name {
	case "SessionEnd":
		d.endWarmSession(sessionID)
	case "CwdChanged":
		d.leaveRoots(sessionID)
	// A resumed session keeps its id.
	case "SessionStart", "UserPromptSubmit":
		d.ended = slices.DeleteFunc(d.ended, func(id string) bool { return id == sessionID })
	}
	if !ok || slices.Contains(d.ended, sessionID) {
		d.mu.Unlock()
		return
	}
	e := &warmEvent{session: sessionID, root: root, at: d.now()}
	e.transcript, _ = event.String("transcript_path")
	d.checking[e] = struct{}{}
	d.mu.Unlock()

	d.background(func() {
		usable := d.usableRoot(e.root) && d.isTranscript(e.session, e.transcript)
		if d.track(e, usable) {
			d.warmRoot(e.root)
		}
	})
}

// track adds a checked event's session to its directory and reports whether
// it did: not when the check failed or the event was overtaken.
func (d *Daemon) track(e *warmEvent, usable bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.checking, e)
	if !usable || e.overtaken {
		return false
	}
	sessions := d.warmRoots[e.root]
	if sessions == nil {
		if len(d.warmRoots) >= maxWarmRoots {
			d.evictOldestRoot()
		}
		sessions = map[string]time.Time{}
		d.warmRoots[e.root] = sessions
	}
	if e.at.After(sessions[e.session]) {
		sessions[e.session] = e.at
	}
	return true
}

// endWarmSession drops the session and remembers that it ended, so that a
// late event does not bring it back. The caller holds d.mu.
func (d *Daemon) endWarmSession(sessionID string) {
	d.leaveRoots(sessionID)
	if sessionID == "" || slices.Contains(d.ended, sessionID) {
		return
	}
	if len(d.ended) >= maxEndedSessions {
		d.ended = slices.Delete(d.ended, 0, 1)
	}
	d.ended = append(d.ended, sessionID)
}

// leaveRoots takes the session out of every directory, those of events still
// being checked included. The caller holds d.mu.
func (d *Daemon) leaveRoots(sessionID string) {
	for e := range d.checking {
		if e.session == sessionID {
			e.overtaken = true
		}
	}
	for root, sessions := range d.warmRoots {
		delete(sessions, sessionID)
		if len(sessions) == 0 {
			delete(d.warmRoots, root)
		}
	}
}

// usableRoot reports whether root is a directory git and gh may be run in:
// one that exists, belongs to the daemon's user and is reached through no
// symlink another user could point elsewhere.
func (d *Daemon) usableRoot(root string) bool {
	// The path comes from a hook request.
	dir := filepath.Clean(root)
	if !filepath.IsAbs(dir) || !linksTrusted(dir, d.trustedLink) {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir() && d.ownedByUser(info)
}

// isTranscript reports whether path is named for the session and is an
// existing regular file under the projects directory once symlinks are
// resolved on both sides. /event is unauthenticated: this ties an event to a
// session Claude Code is writing.
func (d *Daemon) isTranscript(sessionID, path string) bool {
	if sessionID == "" || filepath.Base(path) != sessionID+".jsonl" {
		return false
	}
	projects := d.opts.Config.ProjectsDir
	resolvedProjects, err := filepath.EvalSymlinks(projects)
	if err != nil {
		return false
	}
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) ||
		(!strings.HasPrefix(path, projectsPrefix(projects)) && !strings.HasPrefix(path, projectsPrefix(resolvedProjects))) {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !strings.HasPrefix(resolved, projectsPrefix(resolvedProjects)) {
		return false
	}
	info, err := os.Stat(resolved)
	return err == nil && info.Mode().IsRegular()
}

// evictOldestRoot drops the directory whose last event is the oldest. The
// caller holds d.mu.
func (d *Daemon) evictOldestRoot() {
	var oldest string
	var oldestAt time.Time
	for root, sessions := range d.warmRoots {
		var last time.Time
		for _, at := range sessions {
			if at.After(last) {
				last = at
			}
		}
		if oldest == "" || last.Before(oldestAt) {
			oldest, oldestAt = root, last
		}
	}
	delete(d.warmRoots, oldest)
}

// activeRoots drops the sessions idle for longer than warmIdle and returns
// the directories that still have one.
func (d *Daemon) activeRoots() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	var roots []string
	for root, sessions := range d.warmRoots {
		for id, at := range sessions {
			if now.Sub(at) > warmIdle {
				delete(sessions, id)
			}
		}
		if len(sessions) == 0 {
			delete(d.warmRoots, root)
			continue
		}
		roots = append(roots, root)
	}
	return roots
}

// warmLoop warms the active directories every WarmInterval until ctx or the
// daemon ends.
func (d *Daemon) warmLoop(ctx context.Context) {
	ticker := time.NewTicker(d.opts.WarmInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.ctx.Done():
			return
		case <-ticker.C:
			for _, root := range d.activeRoots() {
				d.warmRoot(root)
			}
		}
	}
}

// warmRoot calls Warm for root in the background unless a call for it is
// still running.
func (d *Daemon) warmRoot(root string) {
	d.mu.Lock()
	_, running := d.warming[root]
	if !running {
		d.warming[root] = struct{}{}
	}
	d.mu.Unlock()
	if running {
		return
	}
	d.background(func() {
		defer func() {
			// The panic's value may hold what was being collected.
			if recover() != nil {
				d.log.Error("panic in context warm")
			}
			d.mu.Lock()
			delete(d.warming, root)
			d.mu.Unlock()
		}()
		// The path comes from a hook request. It is checked again here: the
		// timer calls long after the event.
		dir := filepath.Clean(root)
		if !filepath.IsAbs(dir) || !d.usableRoot(dir) {
			return
		}
		ctx, cancel := context.WithTimeout(d.ctx, warmTimeout)
		defer cancel()
		d.opts.Warm(ctx, dir)
	})
}
