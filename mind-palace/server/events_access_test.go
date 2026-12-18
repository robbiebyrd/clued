package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream/ssetest"
)

// --- final review A of plan 0023-cnz: A-I3 (R39) and A-I4 (R40) ---

// codeEvent publishes a code.committed of account's private worktree in
// project, routed as code/codeevents routes it.
func codeEvent(t *testing.T, hub events.Hub, account, project, subject string) {
	t.Helper()
	e, err := events.Build(events.Spec{
		Type:    "cloud.clued.code.committed",
		Route:   events.Route{Account: account, Namespace: "ws__" + project, Project: project},
		Subject: subject, At: time.Unix(0, 0),
		Data: map[string]any{"worktree": subject},
	})
	if err != nil {
		t.Fatal(err)
	}
	hub.Publish(e)
}

// mcpWatch calls watch in topic mode with token and returns the subjects of
// the events it returned and how long it took.
func mcpWatch(t *testing.T, url, token string, args map[string]any) ([]string, time.Duration, error) {
	hc := &http.Client{Transport: authTransport{http.Header{"Authorization": {"Bearer " + token}, ProjectHeader: {"p1"}}}}
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: url + PathMCP, HTTPClient: hc}, nil)
	if err != nil {
		return nil, 0, err
	}
	defer sess.Close()
	start := time.Now()
	res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "watch", Arguments: args})
	took := time.Since(start)
	if err != nil {
		return nil, took, err
	}
	if res.IsError {
		return nil, took, errors.New("watch answered an error")
	}
	var body struct {
		Result struct {
			Events []struct {
				Subject string `json:"subject"`
			} `json:"events"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &body); err != nil {
		return nil, took, err
	}
	var out []string
	for _, e := range body.Result.Events {
		out = append(out, e.Subject)
	}
	return out, took, nil
}

// R39: in account scope an account's project-store events (code.*) reach a
// token only for the projects it is allowed, on every transport; session
// events stay account-wide; a "*" token sees every project.
func TestAccountScopeProjectEventsFollowTokenProjects(t *testing.T) {
	c, ts := newEventsClued(t, nil)
	hub := c.Hub()
	subjects := func(fs []wsFrame) []string {
		var out []string
		for _, f := range fs {
			out = append(out, f.Subject)
		}
		return out
	}
	for _, tc := range []struct {
		token, account string
		want           []string
	}{
		{tokenP1, "acct-1", []string{"code-p1", "session-p2"}},
		{tokenStar, "acct-star", []string{"code-p2", "code-p1", "session-p2"}},
	} {
		ws, _, err := dialEventsWS(t, wsURL(ts, ""), bearerWS(tc.token, "p1"))
		if err != nil {
			t.Fatal(err)
		}
		wsSend(t, ws, `{"id":1,"op":"subscribe","params":{"topics":["code","session"],"scope":"account"}}`)
		if f := evReply(t, ws, "1"); !*f.OK {
			t.Fatalf("subscribe: %+v", f.Error)
		}
		s := ssetest.Get(t, ts.URL+pathEvents+"?topics=code,session&scope=account", http.Header{"Authorization": {"Bearer " + tc.token}, ProjectHeader: {"p1"}})
		if s.Resp.StatusCode != http.StatusOK {
			t.Fatalf("SSE %d: %s", s.Resp.StatusCode, s.Body(t))
		}
		s.Next(t) // ready
		since := hub.Epoch() + ":" + strconv.FormatUint(hub.Stats().Published, 10)

		codeEvent(t, hub, tc.account, "p2", "code-p2")
		codeEvent(t, hub, tc.account, "p1", "code-p1")
		publish(t, hub, "cloud.clued.session.started", events.Route{Account: tc.account, Project: "p2", Session: "s2"}, "session-p2")
		codeEvent(t, hub, tc.account, "p1", "marker")

		if got := subjects(wsEventsUntil(t, ws, "marker")); !slices.Equal(got, tc.want) {
			t.Errorf("%s over /ws: %v, want %v", tc.token, got, tc.want)
		}
		if got := sseSubjects(t, s, "marker"); !slices.Equal(got, tc.want) {
			t.Errorf("%s over SSE: %v, want %v", tc.token, got, tc.want)
		}
		s.Close()
		got, _, err := mcpWatch(t, ts.URL, tc.token, map[string]any{
			"topics": []string{"code", "session"}, "scope": "account", "since": since, "timeoutSeconds": 2,
		})
		if err != nil {
			t.Fatal(err)
		}
		if want := append(slices.Clone(tc.want), "marker"); !slices.Equal(got, want) {
			t.Errorf("%s over MCP watch: %v, want %v", tc.token, got, want)
		}
	}
}

// liveTokens is a token source whose principals can be revoked or narrowed
// while streams are open; it is an auth.Checker, as the token file is.
type liveTokens struct {
	mu sync.Mutex
	p  map[string]auth.Principal // raw token -> principal; absent = revoked
}

func (l *liveTokens) Lookup(raw string) (auth.Principal, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, ok := l.p[raw]
	return p, ok
}

func (l *liveTokens) Current(p auth.Principal) (auth.Principal, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, q := range l.p {
		if q.Name == p.Name && q.AccountID == p.AccountID {
			return q, true
		}
	}
	return auth.Principal{}, false
}

func (l *liveTokens) set(raw string, projects []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if projects == nil {
		delete(l.p, raw)
		return
	}
	l.p[raw] = auth.Principal{Name: "live", AccountID: "acct-live", Projects: projects}
}

const tokenLive = "tok-live"

func newLiveClued(t *testing.T, projects ...string) (*Clued, *liveTokens, string) {
	t.Helper()
	lt := &liveTokens{p: map[string]auth.Principal{}}
	lt.set(tokenLive, projects)
	c, ts := newEventsClued(t, nil, func(o *CluedOptions) { o.Tokens = lt })
	return c, lt, ts.URL
}

// R40: a token revoked while its streams are open ends them within one
// recheck period: the socket is closed as on a hub close, the SSE response
// ends and an MCP watch call returns.
func TestRevokedTokenEndsStreams(t *testing.T) {
	c, lt, url := newLiveClued(t, "p1")
	wsu := "ws" + strings.TrimPrefix(url, "http") + PathWS
	ws, _, err := dialEventsWS(t, wsu, bearerWS(tokenLive, "p1"))
	if err != nil {
		t.Fatal(err)
	}
	wsSend(t, ws, `{"id":1,"op":"subscribe","params":{"topics":["story"]}}`)
	if f := evReply(t, ws, "1"); !*f.OK {
		t.Fatalf("subscribe: %+v", f.Error)
	}
	s := ssetest.Get(t, url+pathEvents+"?topics=story", http.Header{"Authorization": {"Bearer " + tokenLive}, ProjectHeader: {"p1"}})
	if s.Resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE %d", s.Resp.StatusCode)
	}
	s.Next(t) // ready
	type watched struct {
		took time.Duration
		err  error
	}
	done := make(chan watched, 1)
	go func() {
		_, took, err := mcpWatch(t, url, tokenLive, map[string]any{"topics": []string{"story"}, "timeoutSeconds": 30})
		done <- watched{took, err}
	}()
	waitStreams(t, c.Hub(), 3) // the socket, the SSE response and the watch call

	lt.set(tokenLive, nil)

	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, _, err := ws.ReadMessage()
		if err == nil {
			continue
		}
		var ce *websocket.CloseError
		if !errors.As(err, &ce) || ce.Code != websocket.CloseTryAgainLater {
			t.Fatalf("the socket ended with %v, want a close frame", err)
		}
		break
	}
	if !s.Ended() {
		t.Error("the SSE response did not end")
	}
	select {
	case w := <-done:
		if w.err != nil {
			t.Fatalf("watch: %v", w.err)
		}
		if w.took > 10*time.Second {
			t.Errorf("the watch call took %v", w.took)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the watch call did not end")
	}
}

// R40: a token narrowed while its stream is open loses what it no longer
// may see: one stream.revoked for the lost project, then none of its events.
func TestNarrowedTokenRevokesLostProject(t *testing.T) {
	c, lt, url := newLiveClued(t, "p1", "p2")
	hub := c.Hub()
	wsu := "ws" + strings.TrimPrefix(url, "http") + PathWS
	for _, params := range []string{
		`{"topics":["code"],"scope":"account"}`,
		`{"topics":["code","story"],"scope":"account","projects":["p1","p2"]}`,
	} {
		lt.set(tokenLive, []string{"p1", "p2"})
		ws, _, err := dialEventsWS(t, wsu, bearerWS(tokenLive, "p1"))
		if err != nil {
			t.Fatal(err)
		}
		wsSend(t, ws, `{"id":1,"op":"subscribe","params":`+params+`}`)
		if f := evReply(t, ws, "1"); !*f.OK {
			t.Fatalf("subscribe %s: %+v", params, f.Error)
		}
		codeEvent(t, hub, "acct-live", "p2", "before")
		codeEvent(t, hub, "acct-live", "p1", "m1")
		if got := wsEventsUntil(t, ws, "m1"); len(got) != 1 || got[0].Subject != "before" {
			t.Fatalf("%s before: %+v", params, got)
		}
		lt.set(tokenLive, []string{"p1"})
		for {
			f := evRecv(t, ws)
			if f.Type == events.TypeStreamRevoked {
				if !strings.Contains(string(f.Data), `"project":"p2"`) {
					t.Fatalf("revoked %s", f.Data)
				}
				break
			}
			if f.SpecVersion != "" {
				t.Fatalf("event before stream.revoked: %+v", f)
			}
		}
		time.Sleep(100 * time.Millisecond) // a few more recheck rounds
		codeEvent(t, hub, "acct-live", "p2", "after")
		publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p2", Project: "p2"}, "shared-after")
		codeEvent(t, hub, "acct-live", "p1", "m2")
		for _, f := range wsEventsUntil(t, ws, "m2") {
			if f.Type == events.TypeStreamRevoked {
				t.Errorf("%s: a second stream.revoked %s", params, f.Data)
				continue
			}
			t.Errorf("%s: event of the lost project after the revoke: %s", params, f.Subject)
		}
		ws.Close()
	}
}

// A-M3: every transport refuses projects on a project-scope subscription
// as bad input.
func TestProjectsNeedAccountScope(t *testing.T) {
	_, ts := newEventsClued(t, nil)
	ws, _, err := dialEventsWS(t, "ws"+strings.TrimPrefix(ts.URL, "http")+PathWS, bearerWS(tokenP1, "p1"))
	if err != nil {
		t.Fatal(err)
	}
	wsSend(t, ws, `{"id":1,"op":"subscribe","params":{"topics":["story"],"projects":["p1"]}}`)
	if f := evReply(t, ws, "1"); *f.OK || f.Error == nil || f.Error.Kind != "BadRequest" {
		t.Errorf("WebSocket: %+v, want BadRequest", f.Error)
	}
	s := ssetest.Get(t, ts.URL+pathEvents+"?topics=story&projects=p1", http.Header{"Authorization": {"Bearer " + tokenP1}, ProjectHeader: {"p1"}})
	if s.Resp.StatusCode != http.StatusBadRequest {
		t.Errorf("SSE %d, want 400", s.Resp.StatusCode)
	}
	if _, _, err := mcpWatch(t, ts.URL, tokenP1, map[string]any{"topics": []string{"story"}, "projects": []string{"p1"}, "timeoutSeconds": 1}); err == nil {
		t.Error("MCP watch accepted projects in project scope")
	}
}

// waitStreams waits until the hub has n open streams.
func waitStreams(t *testing.T, hub events.Hub, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for hub.Stats().Streams < n {
		if time.Now().After(deadline) {
			t.Fatalf("%d streams open, want %d", hub.Stats().Streams, n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
