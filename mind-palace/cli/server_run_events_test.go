package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/code"
	"github.com/robbiebyrd/clued/mind-palace/code/remotecode"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

func TestGraphKeyRoute(t *testing.T) {
	r := graphKeyRoute("github.com__o__r")
	if r.Namespace != "github.com__o__r" || r.Project != "github.com__o__r" || r.Account != "" {
		t.Errorf("route = %+v", r)
	}
}

// A graph event of the indexer reaches a stream on the hub the clued
// server's transports use: `server run --graph` passes one hub to both.
func TestServerRunGraphEventsReachTheServerHub(t *testing.T) {
	clearServerEnv(t)
	tokens, raw, _ := tokenFile(t, "laptop", "alpha")
	hub := events.NewHub(events.HubOptions{})
	stream := hub.Subscribe(events.Viewer{Namespace: "alpha", Project: "alpha"})
	defer stream.Close()
	if _, err := stream.Add(events.Selector{Topics: []string{"graph"}}, nil); err != nil {
		t.Fatal(err)
	}
	r := startServer(t, serverRunOptions{Addr: "127.0.0.1:0", Tokens: tokens, CodeStore: "memory", Graph: "memory", Events: hub}, nil)

	client, err := remote.New(session.Config{ServerURL: "http://" + r.addr, ServerToken: raw})
	if err != nil {
		t.Fatal(err)
	}
	store, err := remotecode.New(client, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	wt := "wt_0123456789abcdef"
	if err := store.PutWorktree(ctx, code.Worktree{ID: wt, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	head := strings.Repeat("a", 40)
	if _, err := store.Commit(ctx, code.Change{Worktree: wt, Ref: "main", Head: head, Upstream: head, Full: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev, ok := <-stream.C:
		if !ok || ev.Topic != "graph" || ev.Route.Namespace != "alpha" || ev.Project != "alpha" {
			t.Errorf("event = %+v (open %v)", ev, ok)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no graph event reached the server's hub")
	}
}
