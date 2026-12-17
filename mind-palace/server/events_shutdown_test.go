package server

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream/ssetest"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

// lockedBuffer is a log sink the server goroutines and the test share.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// A-M1: shutting the server down ends its open event streams (WebSocket,
// legacy and topic SSE, an MCP watch call) at once instead of waiting the
// shutdown timeout on them, and a plain request still in flight finishes.
func TestShutdownEndsEventStreams(t *testing.T) {
	logs := &lockedBuffer{}
	c := NewClued(CluedOptions{
		Version:  "test",
		Tokens:   stubTokens{tokenP1: {Name: "p1only", AccountID: "acct-1", Projects: []string{"p1"}}},
		Sessions: memsession.New(),
		Open:     func(_ context.Context, key string) (store.Store, error) { return memstore.New(key), nil },
		NamespaceCtx: func(_ context.Context, _ auth.Principal, project string) (string, error) {
			return "ws__" + project, nil
		},
		Config: config.Default(),
		Logger: slog.New(slog.NewTextHandler(logs, nil)),
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan string, 1)
	served := make(chan error, 1)
	go func() { served <- c.Serve(ctx, Listen{Addr: "127.0.0.1:0"}, ready) }()
	url := "http://" + <-ready

	ws, _, err := dialEventsWS(t, "ws"+strings.TrimPrefix(url, "http")+PathWS, bearerWS(tokenP1, "p1"))
	if err != nil {
		t.Fatal(err)
	}
	wsSend(t, ws, `{"id":1,"op":"subscribe","params":{"topics":["story"]}}`)
	if f := evReply(t, ws, "1"); !*f.OK {
		t.Fatalf("subscribe: %+v", f.Error)
	}
	hdr := http.Header{"Authorization": {"Bearer " + tokenP1}, ProjectHeader: {"p1"}}
	topic := ssetest.Get(t, url+pathEvents+"?topics=story", hdr)
	topic.Next(t) // ready
	legacy := ssetest.Get(t, url+pathEvents, hdr)
	if legacy.Resp.StatusCode != http.StatusOK {
		t.Fatalf("legacy SSE %d", legacy.Resp.StatusCode)
	}
	watched := make(chan error, 1)
	go func() {
		_, _, err := mcpWatch(t, url, tokenP1, map[string]any{"topics": []string{"story"}, "timeoutSeconds": 60})
		watched <- err
	}()
	waitStreams(t, c.Hub(), 3) // the socket, the topic SSE response and the watch call

	start := time.Now()
	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(cluedShutdownTimeout + 5*time.Second):
		t.Fatal("Serve did not return")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("shutdown took %v with open streams", took)
	}
	if strings.Contains(logs.String(), "did not finish cleanly") {
		t.Errorf("shutdown logged: %s", logs.String())
	}
	ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
				t.Fatal("the WebSocket is still open after shutdown")
			}
			break
		}
	}
	if !topic.Ended() || !legacy.Ended() {
		t.Error("an SSE response did not end")
	}
	select {
	case <-watched:
	case <-time.After(5 * time.Second):
		t.Error("the watch call did not end")
	}
}
