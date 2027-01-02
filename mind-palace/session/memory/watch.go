package memory

import (
	"context"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// Watch is st calling changed after every write that stored or deleted
// something, so an operation that fails part way still reports what it did;
// deleted is true when the write deleted memory records or sessions the
// user asked to be rid of. A memory run's own replacements (a checkpoint
// its session's note supersedes, the previous version of a roll-up) are
// reported as writes: what they remove is no text the user deleted. A dry
// run or a write that failed with nothing done reports nothing.
func Watch(st session.Store, changed func(deleted bool)) session.Store {
	return &watched{Store: st, changed: changed}
}

type watched struct {
	session.Store
	changed func(deleted bool)
}

// Unwrap is for session.ExcluderOf and redact.For.
func (w *watched) Unwrap() session.Store { return w.Store }

func (w *watched) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	err := w.Store.InsertHookEvent(ctx, ev)
	if err == nil {
		w.changed(false)
	}
	return err
}

func (w *watched) DeleteMemory(ctx context.Context, d session.MemoryDelete) (int, error) {
	n, err := w.Store.DeleteMemory(ctx, d)
	if n > 0 {
		w.changed(!isRun(ctx))
	}
	return n, err
}

func (w *watched) DeleteSessions(ctx context.Context, q session.ForgetQuery) (session.Forgotten, error) {
	f, err := w.Store.DeleteSessions(ctx, q)
	// Sessions lists the ids asked for even when nothing was stored.
	if f.Documents > 0 {
		w.changed(true)
	}
	return f, err
}

type runKey struct{}

// inRun marks ctx as a memory run's (Run, RunSession, Checkpoint): the
// records it deletes are the ones it replaces.
func inRun(ctx context.Context) context.Context {
	return context.WithValue(ctx, runKey{}, true)
}

func isRun(ctx context.Context) bool {
	run, _ := ctx.Value(runKey{}).(bool)
	return run
}
