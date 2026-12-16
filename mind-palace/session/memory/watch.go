package memory

import (
	"context"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// Watch is st calling changed after every write that stored or deleted
// something, so an operation that fails part way still reports what it did.
// A dry run or a write that failed with nothing done reports nothing.
func Watch(st session.Store, changed func()) session.Store {
	return watched{Store: st, changed: changed}
}

type watched struct {
	session.Store
	changed func()
}

func (w watched) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	err := w.Store.InsertHookEvent(ctx, ev)
	if err == nil {
		w.changed()
	}
	return err
}

func (w watched) DeleteMemory(ctx context.Context, d session.MemoryDelete) (int, error) {
	n, err := w.Store.DeleteMemory(ctx, d)
	if n > 0 {
		w.changed()
	}
	return n, err
}

func (w watched) DeleteSessions(ctx context.Context, q session.ForgetQuery) (session.Forgotten, error) {
	f, err := w.Store.DeleteSessions(ctx, q)
	// Sessions lists the ids asked for even when nothing was stored.
	if f.Documents > 0 {
		w.changed()
	}
	return f, err
}
