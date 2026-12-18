package backfill_test

import (
	"context"
	"sync"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionevents"
)

type recorder struct {
	mu  sync.Mutex
	got []string
}

func (r *recorder) Publish(e events.CloudEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, events.Short(e.Type))
}

// Backfill replays history: what it writes publishes nothing, however often
// it runs.
func TestRunPublishesNothing(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "-Users-test-myproject", sessionID,
		`{"type":"user","entrypoint":"sdk-cli","version":"2.0.0","message":{"role":"user","content":"x"}}`+"\n"+
			`{"type":"assistant","message":{"role":"assistant","model":"claude-x","content":"y"}}`+"\n"+
			`{"type":"custom-title","title":"Mine"}`+"\n")
	rec := &recorder{}
	store := sessionevents.Wrap(memsession.New(), rec, sessionevents.Options{})
	run(t, store, dir, "acc", func(context.Context, string) (string, string) { return "https://github.com/o/r.git", "main" })
	run(t, store, dir, "acc", nil)
	if err := store.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rec.got) != 0 {
		t.Fatalf("backfill published %v", rec.got)
	}
}
