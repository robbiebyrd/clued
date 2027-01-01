package catchup

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

// What needs longer than a hook's part of the time, such as one line of many
// megabytes on a slow way, is cut off at every hook, and nothing after it is
// ever sent. It is not passed. The hooks leave the file alone then, and one of
// them gives it a try of its own after all its other work: no agent waits for a
// hook that runs in the background, and no other hook waits for such a try.
const (
	// codexLongEvery is how long after a long try the next one of the file is.
	codexLongEvery = 10 * time.Minute
	// codexLongWait is how long a long try waits for a hook that has the
	// session, and codexAfterLong how long it goes on once it got further.
	codexLongWait  = 10 * time.Second
	codexAfterLong = 3 * time.Second
	// codexCuts is after how many hooks in a row a line that they cut off counts as
	// one that needs longer, when they had only a little time or it is small.
	codexCuts = 3
	// maxCodexSlow bounds the files that wait for a long try. Any other is cut
	// off again until there is room.
	maxCodexSlow = 32
)

// codexSlowFile is a file that waits for a long try.
type codexSlowFile struct {
	// Line is the number of the line that was cut off, from 1, or 0 when the file
	// has no place yet.
	Line int `json:"line"`
	// ModTime is that of the file when it was cut off.
	ModTime time.Time `json:"mtime"`
	// Tried is the last long try, and Noted says that one failed.
	Tried time.Time `json:"tried,omitzero"`
	Noted bool      `json:"noted,omitempty"`
}

// codexLongTry says which session's lock is held for longer than a hook does,
// whichever sessions folder the session is in.
type codexLongTry struct {
	Lock  string    `json:"lock"`
	Until time.Time `json:"until"`
}

// slowest is the file whose long try is due, the one tried longest ago first.
func (st codexState) slowest() (rel string) {
	for name, f := range st.Slow {
		if ago(f.Tried) < codexLongEvery {
			continue
		}
		if best := st.Slow[rel]; best == nil || f.Tried.Before(best.Tried) || f.Tried.Equal(best.Tried) && name < rel {
			rel = name
		}
	}
	return rel
}

// LongDue reports whether a file waits for RunLong. It only reads the state.
func (c Codex) LongDue() bool {
	st, _ := (&codexRun{Codex: c}).loadFolder()
	return st.slowest() != ""
}

// RunLong gives one file that a hook's time was too short for up to Budget to
// get further. It is for the end of a hook in the background, after all other
// work: it can hold the file's session that long. One runs at a time.
func (c Codex) RunLong(ctx context.Context) CodexReport {
	r := c.run()
	r.long = true
	if !c.LongDue() {
		return r.rep
	}
	path := filepath.Join(r.StateDir, "codex-long.lock")
	release, held, err := statefile.TryLock(path)
	if err != nil {
		r.note("%v", err)
	}
	if err != nil || held {
		return r.rep
	}
	defer release()
	defer keepFresh(path)()
	st, _ := r.loadFolder()
	rel := st.slowest() // another run can have had it since
	if rel == "" || !r.accepted(ctx) {
		return r.rep
	}
	if _, err := os.Stat(string(r.Root)); err != nil {
		return r.rep // the folder can be away for now
	}
	info, err := os.Lstat(filepath.Join(string(r.Root), rel))
	id, ready := "", false
	if err == nil {
		id, ready = r.sessionOf(rel)
	}
	if !ready {
		r.notSlow(rel) // it went away, or the hooks find out what is wrong
		return r.rep
	}
	if _, err := r.storeOf(ctx, rel); errors.Is(err, codex.ErrWait) {
		return r.rep // before the try counts as one
	}
	lock := r.lockPath(id)
	raw, err := json.Marshal(codexLongTry{Lock: filepath.Base(lock), Until: time.Now().Add(codexLongWait + r.Budget + codexAfterLong).UTC()})
	if err == nil {
		err = statefile.WriteFile(r.longPath(), raw)
	}
	if err != nil {
		r.note("the state cannot be saved: %v", err)
	}
	defer os.Remove(r.longPath())
	release, held, err = statefile.WaitLock(ctx, lock, time.Now().Add(codexLongWait), nil)
	if err != nil {
		r.note("%v", err)
	}
	if err != nil || held {
		return r.rep
	}
	defer release()
	defer keepFresh(lock)()
	// Before the try: one that is killed is not followed by the next at once.
	r.updateFolder(func(st *codexState) {
		if f := st.Slow[rel]; f != nil {
			f.Tried = time.Now().UTC()
		}
	})
	r.deadline = time.Now().Add(r.Budget)
	r.send(ctx, rel, id, info, true)
	switch {
	case r.tooOld:
		r.refuse()
	case r.stuck == nil || r.further:
		r.notSlow(rel)
	default:
		r.stillSlow(rel)
	}
	return r.rep
}

// markSlow has a file wait for a long try.
func (r *codexRun) markSlow(rel string, line int, at time.Time) {
	r.updateFolder(func(st *codexState) {
		if st.Slow[rel] == nil && len(st.Slow) < maxCodexSlow {
			if st.Slow == nil {
				st.Slow = map[string]*codexSlowFile{}
			}
			st.Slow[rel] = &codexSlowFile{Line: line, ModTime: at.UTC()}
		}
		if r.slow == nil {
			r.slow = map[string]*codexSlowFile{}
		}
		maps.Copy(r.slow, st.Slow) // one that a long try gave back meanwhile stays
	})
}

// notSlow gives a file back to the hooks, which look after it again from its
// last change on.
func (r *codexRun) notSlow(rel string) {
	r.updateFolder(func(st *codexState) {
		if f := st.Slow[rel]; f != nil {
			st.lookBackTo(f.ModTime)
			delete(st.Slow, rel)
		}
	})
}

// stillSlow notes a long try that failed, once for each file.
func (r *codexRun) stillSlow(rel string) {
	var f codexSlowFile
	r.updateFolder(func(st *codexState) {
		if known := st.Slow[rel]; known != nil {
			f = *known
			known.Noted = true
		}
	})
	if f.ModTime.IsZero() || f.Noted {
		return
	}
	why := ""
	if !errors.Is(r.stuck, context.Canceled) && !errors.Is(r.stuck, context.DeadlineExceeded) {
		why = ": " + r.stuck.Error()
	}
	if f.Line == 0 {
		r.note("the Codex rollout file %s could not be read through within %v%s; it is tried again every %v (noted once)", rel, r.Budget, why, codexLongEvery)
		return
	}
	r.note("line %d of the Codex rollout file %s could not be sent within %v%s; it is tried again every %v, and what comes after it waits (noted once)", f.Line, rel, r.Budget, why, codexLongEvery)
}

func (st *codexState) lookBackTo(at time.Time) {
	if at.Before(st.Since) {
		st.Since = at.UTC()
	}
}

func (r *codexRun) longPath() string { return filepath.Join(r.StateDir, "codex-long.json") }

// heldForLong reports whether a long try has the lock, for which no hook waits.
func (r *codexRun) heldForLong(lock string) bool {
	var try codexLongTry
	return readState(r.longPath(), &try) && try.Lock == filepath.Base(lock) && time.Now().Before(try.Until)
}

// keepFresh keeps a lock that is held for longer than statefile.StaleAfter from being
// taken over where a lock is only a file, until stop is called.
func keepFresh(path string) (stop func()) {
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		tick := time.NewTicker(statefile.StaleAfter / 4)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case now := <-tick.C:
				_ = os.Chtimes(path, now, now)
			}
		}
	}()
	return func() {
		close(done)
		<-ended
	}
}
