package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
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
	// maxTranscriptChecks bounds the transcripts read at once.
	maxTranscriptChecks = 4
	// maxPendingChecks bounds the sessions with an event waiting for its
	// transcript check.
	maxPendingChecks = 64
)

// warmEvent is a hook event on its way to being tracked. overtaken is set
// when its session ends or changes directory first.
type warmEvent struct {
	session, transcript string
	// cwd is the event's own directory, kept only for an agent whose
	// transcript the lookup may not read (not Claude Code); it is checked
	// like a transcript's (usableRoot) before anything is warmed.
	cwd       string
	codex     bool // the transcript is a rollout of Codex
	at        time.Time
	overtaken bool
}

// warmsOn reports whether a hook event of this kind warms its session's
// directory.
func warmsOn(kind agenthook.Kind) bool {
	switch kind {
	case agenthook.KindSessionStart, agenthook.KindPromptSubmitted, agenthook.KindToolPost,
		agenthook.KindFileEdited, agenthook.KindAgentStop, agenthook.KindCwdChanged:
		return true
	}
	return false
}

// noteEvent starts warming the directory of the event's session for the
// warm timer. session.end ends its session and cwd.changed takes it out of its
// old directories. An event that did not decode (nil) warms nothing. It only touches memory, so the hook waits for neither the
// file system nor Warm: the event is checked in the background, one check
// per session at a time (an event that comes meanwhile waits, the latest
// replacing an older one) and at most maxTranscriptChecks in all.
//
// The directory is the cwd the session's transcript names last, never a path
// from the event: /event is unauthenticated, so an event can only point at a
// transcript Claude Code wrote, and the directory warmed is one the user
// worked in. A Codex event names a rollout file under the Codex sessions
// folder, read only with codexCapture on; without a folder from it the event's
// own is used. The transcript can name the new directory of a CwdChanged a
// little later than the event comes.
func (d *Daemon) noteEvent(event *agenthook.Event) {
	if d.opts.Warm == nil || event == nil {
		return
	}
	sessionID := event.Session.ID
	kind := event.Kind

	d.mu.Lock()
	switch kind {
	case agenthook.KindSessionEnd:
		d.endWarmSession(sessionID)
	case agenthook.KindCwdChanged:
		d.leaveRoots(sessionID)
	// A resumed session keeps its id.
	case agenthook.KindSessionStart, agenthook.KindPromptSubmitted:
		d.ended = slices.DeleteFunc(d.ended, func(id string) bool { return id == sessionID })
	}
	if !warmsOn(kind) || slices.Contains(d.ended, sessionID) {
		d.mu.Unlock()
		return
	}
	e := &warmEvent{session: sessionID, at: d.now()}
	e.transcript = event.Session.TranscriptPath
	if event.Agent != "claude-code" {
		e.cwd = event.Session.CWD
		e.codex = event.Agent == session.AgentCodex
	}
	// One event per session waits: the latest replaces an older one.
	if _, waiting := d.pendingChecks[sessionID]; !waiting {
		if len(d.checkOrder) >= maxPendingChecks {
			delete(d.pendingChecks, d.checkOrder[0])
			d.checkOrder = slices.Delete(d.checkOrder, 0, 1)
		}
		d.checkOrder = append(d.checkOrder, sessionID)
	}
	d.pendingChecks[sessionID] = e
	start := d.checkers < maxTranscriptChecks
	if start {
		d.checkers++
	}
	d.mu.Unlock()

	if start {
		d.background(d.runChecks)
	}
}

// runChecks checks waiting events until none is left that it may take.
// At most maxTranscriptChecks run, each reading one transcript at a time.
func (d *Daemon) runChecks() {
	for e := d.nextCheck(); e != nil; e = d.nextCheck() {
		root, ok := d.transcriptCwd(e.session, e.transcript)
		if !ok && e.codex {
			root, ok = d.codexFolder(e.session, e.transcript)
		}
		if !ok && filepath.IsAbs(e.cwd) {
			root, ok = filepath.Clean(e.cwd), true // Codex, with its rollout not read
		}
		usable := ok && d.usableRoot(root)
		if d.track(e, root, usable) {
			d.warmRoot(root)
		}
	}
}

// nextCheck takes the oldest waiting event whose session has no check under
// way. With none it returns nil, and the checker stops.
func (d *Daemon) nextCheck() *warmEvent {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i, id := range d.checkOrder {
		if _, busy := d.checking[id]; busy {
			continue
		}
		e := d.pendingChecks[id]
		delete(d.pendingChecks, id)
		d.checkOrder = slices.Delete(d.checkOrder, i, i+1)
		d.checking[id] = e
		return e
	}
	d.checkers--
	return nil
}

// track puts a checked event's session in root, its one directory, and
// reports whether it did: not when the check failed, the event was
// overtaken, or a later event already put the session elsewhere.
func (d *Daemon) track(e *warmEvent, root string, usable bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.checking, e.session)
	if !usable || e.overtaken {
		return false
	}
	for other, sessions := range d.warmRoots {
		if at, in := sessions[e.session]; in && other != root && at.After(e.at) {
			return false
		}
	}
	for other, sessions := range d.warmRoots {
		if other == root {
			continue
		}
		delete(sessions, e.session)
		if len(sessions) == 0 {
			delete(d.warmRoots, other)
		}
	}
	sessions := d.warmRoots[root]
	if sessions == nil {
		if len(d.warmRoots) >= maxWarmRoots {
			d.evictOldestRoot()
		}
		sessions = map[string]time.Time{}
		d.warmRoots[root] = sessions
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
// waiting or being checked included. The caller holds d.mu.
func (d *Daemon) leaveRoots(sessionID string) {
	if e := d.checking[sessionID]; e != nil {
		e.overtaken = true
	}
	if _, waiting := d.pendingChecks[sessionID]; waiting {
		delete(d.pendingChecks, sessionID)
		d.checkOrder = slices.DeleteFunc(d.checkOrder, func(id string) bool { return id == sessionID })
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
	// The path comes from a transcript a hook request named.
	dir := filepath.Clean(root)
	if !filepath.IsAbs(dir) || !linksTrusted(dir, d.trustedLink) {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir() && d.ownedByUser(info)
}

// maxTranscriptTail bounds what is read of a transcript to find its last
// cwd.
const maxTranscriptTail = 1 << 20

// transcriptCwd is the cwd the newest complete line of the session's
// transcript names, cleaned. The transcript must be named for the session
// and be an existing regular file under the projects directory once
// symlinks are resolved on both sides; only its last maxTranscriptTail
// bytes are read.
func (d *Daemon) transcriptCwd(sessionID, path string) (string, bool) {
	// The path comes from a hook request: it is checked here, where the
	// file is opened.
	if sessionID == "" || filepath.Base(path) != sessionID+".jsonl" {
		return "", false
	}
	projects := d.opts.Config.ProjectsDir
	resolvedProjects, err := filepath.EvalSymlinks(projects)
	if err != nil {
		return "", false
	}
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) ||
		(!strings.HasPrefix(path, projectsPrefix(projects)) && !strings.HasPrefix(path, projectsPrefix(resolvedProjects))) {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !strings.HasPrefix(resolved, projectsPrefix(resolvedProjects)) {
		return "", false
	}
	// Stat first: opening a FIFO would wait for a writer.
	if info, err := os.Stat(resolved); err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	file, err := os.Open(resolved)
	if err != nil {
		return "", false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	cwd := lastCwd(file, info.Size())
	if !filepath.IsAbs(cwd) {
		return "", false
	}
	return filepath.Clean(cwd), true
}

// lastCwd reads the end of a transcript of size bytes and returns the cwd
// of its newest complete line that has one, or "". A line still being
// written does not parse and is skipped.
func lastCwd(file *os.File, size int64) string {
	from := max(0, size-maxTranscriptTail)
	buf := make([]byte, size-from)
	n, err := file.ReadAt(buf, from)
	if err != nil && !errors.Is(err, io.EOF) {
		return ""
	}
	buf = buf[:n]
	if from > 0 {
		// The first line read is cut.
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return ""
		}
		buf = buf[i+1:]
	}
	for len(buf) > 0 {
		line := buf
		if i := bytes.LastIndexByte(buf, '\n'); i >= 0 {
			line, buf = buf[i+1:], buf[:i]
		} else {
			buf = nil
		}
		var entry struct {
			Cwd string `json:"cwd"`
		}
		if json.Unmarshal(line, &entry) == nil && entry.Cwd != "" {
			return entry.Cwd
		}
	}
	return ""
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
		// The path comes from a transcript. It is checked again here: the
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
