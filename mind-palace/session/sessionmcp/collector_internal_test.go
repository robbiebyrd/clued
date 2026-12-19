package sessionmcp

import (
	"context"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// The MCP tools give store lookups over a clued server the same time
// `context render` does; with the local default the verify and touches
// lookups, which make several round trips, run out of time.
func TestCollectorUsesTheRemoteStoreTimeout(t *testing.T) {
	connect := func(context.Context) (session.Store, error) { return memsession.New(), nil }
	for name, tc := range map[string]struct {
		cfg  session.Config
		want int64
	}{
		"local":  {session.Config{}, 0},
		"remote": {session.Config{ServerURL: "https://clued.example", ServerToken: "t"}, int64(prime.RemoteStoreTimeout)},
	} {
		t.Run(name, func(t *testing.T) {
			c, done := New(tc.cfg, connect, "acct").collector(context.Background(), t.TempDir(), prime.Options{NoDocs: true})
			defer done()
			if got := int64(c.StoreTimeout); got != tc.want {
				t.Fatalf("StoreTimeout = %v, want %v", c.StoreTimeout, tc.want)
			}
		})
	}
}

// The impact source's graph is wired in remote mode only, and opened only
// when a render asks.
func TestCollectorWiresTheGraphInRemoteMode(t *testing.T) {
	connect := func(context.Context) (session.Store, error) { return memsession.New(), nil }
	local, done := New(session.Config{}, connect, "acct").collector(context.Background(), t.TempDir(), prime.Options{NoDocs: true})
	done()
	if local.Graph != nil {
		t.Errorf("local mode Graph = %v, want nil", local.Graph)
	}
	remote, done := New(session.Config{ServerURL: "https://clued.example", ServerToken: "t"}, connect, "acct").collector(context.Background(), t.TempDir(), prime.Options{NoDocs: true})
	done()
	if remote.Graph == nil {
		t.Error("remote mode Graph = nil")
	}
}
