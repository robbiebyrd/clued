//go:build unix

package daemon

import (
	"context"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// scanStore blocks HookEventsWithout until released, counting the calls: the
// first pass of the fill job over a large store.
type scanStore struct {
	session.Store
	release chan struct{}
	scans   atomic.Int64
}

func (s *scanStore) HookEventsWithout(ctx context.Context, field string, after any, limit int) ([]session.Doc, error) {
	s.scans.Add(1)
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return s.Store.HookEventsWithout(ctx, field, after, limit)
}

// Review Focus 3: the fill job's first pass must not delay the socket,
// /health or the enrichment loop.
func TestDaemonServesWhileFillerRuns(t *testing.T) {
	store := &scanStore{Store: memsession.New(), release: make(chan struct{})}
	logs := &syncBuffer{}
	opts, _ := newOptions(t, store, logs)
	opts.Adapters = adapters.Default()
	d, _, sock := socketDaemonWith(t, opts)
	cancel, done := startRun(t, d, freeAddr(t))
	defer func() {
		cancel()
		<-done
	}()
	waitSocket(t, sock)
	eventually(t, "the filler's first scan", func() bool { return store.scans.Load() > 0 })

	sc := socketClient(sock)
	if code, body := doReq(t, sc, http.MethodPost, "http://daemon/event", `{"session_id":"live","hook_event_name":"Stop"}`, nil); code != http.StatusOK {
		t.Fatalf("POST /event while the filler is blocked = %d %s", code, body)
	}
	if code, _ := doReq(t, sc, http.MethodGet, "http://daemon/health", "", nil); code != http.StatusOK {
		t.Errorf("GET /health while the filler is blocked = %d", code)
	}
	close(store.release)
	eventually(t, "the live event gets its projection once released", func() bool {
		// Only the posted event: its state change is an event of its own,
		// stored in the background, perhaps after the pass (in production
		// agentstore.Wrap projects it on insert).
		left, _ := store.Store.HookEventsWithout(context.Background(), "agent_event", nil, 10)
		return !slices.ContainsFunc(left, func(d session.Doc) bool { return d["hook_event_name"] == "Stop" })
	})
}

func TestDaemonRemoteStoreStartsNoFiller(t *testing.T) {
	store := &scanStore{Store: memsession.New(), release: make(chan struct{})}
	logs := &syncBuffer{}
	opts, _ := newOptions(t, store, logs)
	opts.Adapters = adapters.Default()
	opts.Config.ServerURL = "https://clued.example.com"
	d := New(opts)
	addr := freeAddr(t)
	cancel, done := startRun(t, d, addr)
	waitHealthy(t, addr)
	time.Sleep(100 * time.Millisecond)
	cancel()
	<-done
	if n := store.scans.Load(); n != 0 {
		t.Errorf("a remote store was scanned %d times", n)
	}
}
