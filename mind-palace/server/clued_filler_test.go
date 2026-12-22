package server

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

// Serve runs the agent_event fill over its session store when it is given
// the adapters.
func TestCluedServeFillsAgentEvents(t *testing.T) {
	sessions := memsession.New()
	ctx := context.Background()
	if err := sessions.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acct"}); err != nil {
		t.Fatal(err)
	}
	if err := sessions.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acct", "hook_event_name": "Stop"}); err != nil {
		t.Fatal(err)
	}
	c := NewClued(CluedOptions{
		Version:  "test",
		Tokens:   stubTokens{},
		Sessions: sessions,
		Open:     func(_ context.Context, key string) (store.Store, error) { return memstore.New(key), nil },
		Adapters: adapters.Default(),
		Config:   config.Default(),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	runCtx, cancel := context.WithCancel(ctx)
	ready := make(chan string, 1)
	served := make(chan error, 1)
	go func() { served <- c.Serve(runCtx, Listen{Addr: "127.0.0.1:0"}, ready) }()
	<-ready
	deadline := time.Now().Add(5 * time.Second)
	for {
		left, _ := sessions.HookEventsWithout(ctx, "agent_event", nil, 10)
		if len(left) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server did not fill the stored event")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-served; err != nil {
		t.Errorf("Serve: %v", err)
	}
}
