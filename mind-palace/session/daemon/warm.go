package daemon

import (
	"context"
	"os"
	"path/filepath"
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
)

// noteEvent records the directory a hook event names for the warm timer and
// starts warming it. SessionEnd drops its session instead. It only touches
// memory, so the hook waits for neither the file system nor Warm.
func (d *Daemon) noteEvent(event session.Doc) {
	if d.opts.Warm == nil {
		return
	}
	sessionID, _ := event.String("session_id")
	if name, _ := event.String("hook_event_name"); name == "SessionEnd" {
		d.endWarmSession(sessionID)
		return
	}
	root, ok := session.WarmRoot(event)
	if !ok {
		return
	}
	d.mu.Lock()
	sessions := d.warmRoots[root]
	if sessions == nil {
		if len(d.warmRoots) >= maxWarmRoots {
			d.evictOldestRoot()
		}
		sessions = map[string]time.Time{}
		d.warmRoots[root] = sessions
	}
	sessions[sessionID] = d.now()
	d.mu.Unlock()
	d.warmRoot(root)
}

func (d *Daemon) endWarmSession(sessionID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for root, sessions := range d.warmRoots {
		delete(sessions, sessionID)
		if len(sessions) == 0 {
			delete(d.warmRoots, root)
		}
	}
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
		// The path comes from a hook request.
		dir := filepath.Clean(root)
		if !filepath.IsAbs(dir) {
			return
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return
		}
		ctx, cancel := context.WithTimeout(d.ctx, warmTimeout)
		defer cancel()
		d.opts.Warm(ctx, dir)
	})
}
