package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream/ssetest"
)

// --- story 0175-6ti: legacy streams follow their token as topic streams do ---

// legacyStreams are a project's three legacy streams opened with one token:
// a WebSocket with a legacy subscribe, a legacy SSE response and a legacy
// MCP watch call (whose outcome arrives on watched).
type legacyStreams struct {
	ws      *websocket.Conn
	sse     *ssetest.Stream
	watched chan legacyWatched
}

type legacyWatched struct {
	res  *mcp.CallToolResult
	took time.Duration
	err  error
}

func openLegacyStreams(t *testing.T, c *Clued, url, token, project string) legacyStreams {
	t.Helper()
	wsu := "ws" + strings.TrimPrefix(url, "http") + PathWS
	ws, _, err := dialEventsWS(t, wsu, bearerWS(token, project))
	if err != nil {
		t.Fatal(err)
	}
	wsSend(t, ws, `{"id":1,"op":"subscribe","kind":"plan"}`)
	if f := evReply(t, ws, "1"); !*f.OK {
		t.Fatalf("legacy subscribe: %+v", f.Error)
	}
	sse := ssetest.Get(t, url+pathEvents+"?kind=plan", http.Header{"Authorization": {"Bearer " + token}, ProjectHeader: {project}})
	if sse.Resp.StatusCode != http.StatusOK {
		t.Fatalf("legacy SSE %d: %s", sse.Resp.StatusCode, sse.Body(t))
	}
	if f := sse.Next(t); f.Event != "ready" {
		t.Fatalf("legacy SSE first frame %+v", f)
	}
	hc := &http.Client{Transport: authTransport{http.Header{"Authorization": {"Bearer " + token}, ProjectHeader: {project}}}}
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: url + PathMCP, HTTPClient: hc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	subscribed := watchOpening(t, c, project)
	watched := make(chan legacyWatched, 1)
	go func() {
		start := time.Now()
		res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "watch", Arguments: map[string]any{"kind": "plan", "timeoutSeconds": 30}})
		watched <- legacyWatched{res: res, took: time.Since(start), err: err}
	}()
	subscribed()
	return legacyStreams{ws: ws, sse: sse, watched: watched}
}

// watchOpening counts the subscribers of project's palace bus now (the
// legacy streams already open and the MCP server's own) and returns a wait
// for one more: the watch call about to start has subscribed, so it was
// authenticated and is waiting.
func watchOpening(t *testing.T, c *Clued, project string) func() {
	t.Helper()
	pal, err := c.Palace(t.Context(), auth.Principal{Name: "test", AccountID: "acct-live", Projects: []string{"*"}}, project)
	if err != nil {
		t.Fatal(err)
	}
	before := pal.Bus().Len()
	return func() {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for pal.Bus().Len() <= before {
			if time.Now().After(deadline) {
				t.Fatalf("the watch call on %s did not subscribe", project)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// wantEnded checks that all three streams ended: the socket with the close
// frame a topic stream's end sends, the SSE response, and the watch call
// with a forbidden error.
func (l legacyStreams) wantEnded(t *testing.T) {
	t.Helper()
	l.ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, _, err := l.ws.ReadMessage()
		if err == nil {
			continue
		}
		var ce *websocket.CloseError
		if !errors.As(err, &ce) || ce.Code != websocket.CloseTryAgainLater {
			t.Fatalf("the socket ended with %v, want a close frame", err)
		}
		break
	}
	if !l.sse.Ended() {
		t.Error("the legacy SSE response did not end")
	}
	select {
	case w := <-l.watched:
		if w.err != nil {
			t.Fatalf("watch: %v", w.err)
		}
		if w.took > 10*time.Second {
			t.Errorf("the watch call took %v", w.took)
		}
		var body struct {
			OK    bool `json:"ok"`
			Error struct {
				Kind string `json:"kind"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(w.res.Content[0].(*mcp.TextContent).Text), &body); err != nil {
			t.Fatal(err)
		}
		if !w.res.IsError || body.OK || body.Error.Kind != "forbidden" {
			t.Errorf("watch answered %s, want a forbidden error", w.res.Content[0].(*mcp.TextContent).Text)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the watch call did not end")
	}
}

// A token revoked while its legacy streams are open ends them within one
// recheck period, as it ends topic streams (R40).
func TestRevokedTokenEndsLegacyStreams(t *testing.T) {
	c, lt, url := newLiveClued(t, "p1")
	l := openLegacyStreams(t, c, url, tokenLive, "p1")
	lt.set(tokenLive, nil)
	l.wantEnded(t)
}

// A token narrowed to exclude a legacy stream's project ends that stream;
// the streams of a project it keeps stay open.
func TestNarrowedTokenEndsLegacyStreamsOfTheLostProject(t *testing.T) {
	c, lt, url := newLiveClued(t, "p1", "p2")
	lost := openLegacyStreams(t, c, url, tokenLive, "p2")
	kept := openLegacyStreams(t, c, url, tokenLive, "p1")
	lt.set(tokenLive, []string{"p1"})
	lost.wantEnded(t)

	time.Sleep(100 * time.Millisecond) // a few more recheck rounds
	// The kept streams still deliver: a plan created in p1 reaches all three.
	wsSend(t, kept.ws, `{"id":9,"op":"create","params":{"input":`+planInput(t)+`}}`)
	for {
		f := evRecv(t, kept.ws)
		if f.OK == nil {
			break // the legacy event frame (no ok)
		}
		if !*f.OK {
			t.Fatalf("create on the kept socket: %+v", f.Error)
		}
	}
	if f := kept.sse.Next(t); f.Event != "plan.created" {
		t.Errorf("kept SSE frame %+v, want plan.created", f)
	}
	select {
	case w := <-kept.watched:
		if w.err != nil || w.res.IsError {
			t.Fatalf("kept watch: %v %+v", w.err, w.res)
		}
		if !strings.Contains(w.res.Content[0].(*mcp.TextContent).Text, "plan.created") {
			t.Errorf("kept watch answered %s", w.res.Content[0].(*mcp.TextContent).Text)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the kept watch call saw no event")
	}
}

// Clued.EndStreams (what a host registers on its own server's shutdown)
// ends the legacy streams as it ends the topic streams.
func TestEndStreamsEndsLegacyStreams(t *testing.T) {
	c, _, url := newLiveClued(t, "p1")
	wsu := "ws" + strings.TrimPrefix(url, "http") + PathWS
	ws, _, err := dialEventsWS(t, wsu, bearerWS(tokenLive, "p1"))
	if err != nil {
		t.Fatal(err)
	}
	wsSend(t, ws, `{"id":1,"op":"subscribe","kind":"story"}`)
	if f := evReply(t, ws, "1"); !*f.OK {
		t.Fatalf("legacy subscribe: %+v", f.Error)
	}
	sse := ssetest.Get(t, url+pathEvents+"?kind=story", http.Header{"Authorization": {"Bearer " + tokenLive}, ProjectHeader: {"p1"}})
	sse.Next(t) // ready
	hc := &http.Client{Transport: authTransport{http.Header{"Authorization": {"Bearer " + tokenLive}, ProjectHeader: {"p1"}}}}
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: url + PathMCP, HTTPClient: hc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	subscribed := watchOpening(t, c, "p1")
	watched := make(chan error, 1)
	go func() {
		_, err := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "watch", Arguments: map[string]any{"kind": "story", "timeoutSeconds": 30}})
		watched <- err
	}()
	subscribed()

	c.EndStreams()

	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
				t.Fatal("the legacy socket is still open")
			}
			break
		}
	}
	if !sse.Ended() {
		t.Error("the legacy SSE response did not end")
	}
	select {
	case <-watched:
	case <-time.After(5 * time.Second):
		t.Error("the legacy watch call did not end")
	}
}

// rawMCPSession initializes an MCP session on p1 with token over plain
// HTTP and answers its id.
func rawMCPSession(t *testing.T, url, token string) string {
	t.Helper()
	status, h, body := rawMCP(t, url, http.MethodPost, token, "",
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`)
	sid := h.Get("Mcp-Session-Id")
	if status != http.StatusOK || sid == "" {
		t.Fatalf("initialize: %d %q %s", status, sid, body)
	}
	if status, _, body := rawMCP(t, url, http.MethodPost, token, sid, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); status != http.StatusAccepted {
		t.Fatalf("initialized: %d %s", status, body)
	}
	return sid
}

// The MCP session's GET stream (resources/updated notifications) follows
// its token as the other legacy streams do: revoked, or narrowed off the
// session's project, the response ends.
func TestTokenChangeEndsTheMCPGetStream(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after []string // the token's projects after the change; nil revokes
	}{{"revoked", nil}, {"narrowed", []string{"p2"}}} {
		t.Run(tc.name, func(t *testing.T) {
			_, lt, url := newLiveClued(t, "p1", "p2")
			sid := rawMCPSession(t, url, tokenLive)
			get := ssetest.Get(t, url+PathMCP, http.Header{
				"Authorization": {"Bearer " + tokenLive}, ProjectHeader: {"p1"},
				"Mcp-Session-Id": {sid}, "Accept": {"text/event-stream"},
			})
			if get.Resp.StatusCode != http.StatusOK {
				t.Fatalf("GET /mcp %d: %s", get.Resp.StatusCode, get.Body(t))
			}
			lt.set(tokenLive, tc.after)
			if !get.Ended() {
				t.Error("the MCP GET stream did not end")
			}
		})
	}
}
