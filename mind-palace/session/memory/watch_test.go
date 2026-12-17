package memory

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/summary"
)

// watchLog records Watch's calls.
type watchLog struct {
	mu    sync.Mutex
	calls []bool
}

func (l *watchLog) changed(deleted bool) {
	l.mu.Lock()
	l.calls = append(l.calls, deleted)
	l.mu.Unlock()
}

// take returns the calls since the last take: how many, and how many of
// them reported a delete.
func (l *watchLog) take() (calls, deletes int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, d := range l.calls {
		if d {
			deletes++
		}
	}
	calls = len(l.calls)
	l.calls = nil
	return calls, deletes
}

// TestWatchTellsRoutineReplacementsFromUserDeletes pins that what a memory
// run deletes to replace its own records (a checkpoint the session's note
// supersedes, the previous version of a roll-up) is reported as a write,
// which marks the memory stale, while what the user forgets, edits away
// or replaces is reported as a delete, which purges every cache file.
func TestWatchTellsRoutineReplacementsFromUserDeletes(t *testing.T) {
	st := memsession.New()
	log := &watchLog{}
	c := &clock{t: day1.Add(5 * time.Minute)}
	svc := newService(Watch(st, log.changed), c)
	svc.Limits.MaxRunsPerDay = -1
	addSession(t, st, account, "s1", project, "", day1)

	must(t, svc.Checkpoint(ctx, "s1", summary.ExtractEngine{}, ""))
	c.set(day1.Add(2 * time.Hour))
	if _, err := svc.RunSession(ctx, "s1", summary.ExtractEngine{}, ""); err != nil {
		t.Fatal(err)
	}
	if got := ids(t, st, KindCheckpoint); len(got) != 0 {
		t.Fatalf("checkpoint left after the note: %v", got)
	}
	// Days go by: the recent roll-up is rewritten and its old version goes.
	daily(t, st, svc, c, &fakeEngine{}, day1.AddDate(0, 0, 1), 4)
	recent := ids(t, st, KindRecent)
	if calls, deletes := log.take(); calls == 0 || deletes != 0 || len(recent) != 1 {
		t.Fatalf("memory runs: %d calls, %d reported as deletes, recent %v", calls, deletes, recent)
	}

	userDelete := func(what string, fn func() error) {
		t.Helper()
		must(t, fn())
		if calls, deletes := log.take(); calls == 0 || deletes == 0 {
			t.Errorf("%s: %d calls, %d reported as deletes", what, calls, deletes)
		}
	}
	_, err := svc.Remember(ctx, project, "pinned", "the vault code is 1234", false)
	must(t, err)
	log.take()
	userDelete("pinned note replaced", func() error {
		_, err := svc.Remember(ctx, project, "pinned", "ask for the vault code", false)
		return err
	})
	_, err = svc.Remember(ctx, project, "note", "the door code is 9876", false)
	must(t, err)
	log.take()
	userDelete("note edited", func() error {
		md, err := svc.EditMarkdown(ctx, project)
		if err != nil {
			return err
		}
		_, err = svc.ApplyMarkdown(ctx, project, strings.Replace(md, "the door code is 9876", "ask for the door code", 1))
		return err
	})
	userDelete("forget", func() error {
		_, err := svc.Forget(ctx, project, nil, "door", false)
		return err
	})
}
