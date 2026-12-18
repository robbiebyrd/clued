package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/robbiebyrd/clued/mind-palace/code"
	"github.com/robbiebyrd/clued/mind-palace/code/memcode"
	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/model"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream"
	"github.com/robbiebyrd/clued/mind-palace/server/httpapi"
	"github.com/robbiebyrd/clued/mind-palace/server/tickets"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

// TestTransportCommitPublishes drives a code-sync write over codeapi and
// reads the events from the hub: private to the owner's account, with the
// project slug (not the namespaced key) in cluedproject.
func TestTransportCommitPublishes(t *testing.T) {
	var mu sync.Mutex
	stores := map[string]code.Store{}
	c := NewClued(CluedOptions{
		Version: "test",
		Tokens: stubTokens{
			tokenAB:   {Name: "ab", AccountID: "acct-ab", Projects: []string{"a", "b"}},
			tokenStar: {Name: "star", AccountID: "acct-star", Projects: []string{"*"}},
		},
		Sessions: memsession.New(),
		Open:     func(_ context.Context, key string) (store.Store, error) { return memstore.New(key), nil },
		Code: func(_ context.Context, key string) (code.Store, error) {
			mu.Lock()
			defer mu.Unlock()
			if stores[key] == nil {
				stores[key] = memcode.New()
			}
			return stores[key], nil
		},
		Namespace: func(p auth.Principal, project string) string { return p.AccountID + "__" + project },
		Config:    config.Default(),
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	t.Cleanup(c.Close)
	ts := httptest.NewServer(c.Handler)
	t.Cleanup(ts.Close)

	hub := c.Hub()
	owner := hub.Subscribe(events.Viewer{Account: "acct-ab", Namespace: "acct-ab__a", Project: "a"})
	defer owner.Close()
	if _, err := owner.Add(events.Selector{Topics: []string{"code"}}, nil); err != nil {
		t.Fatal(err)
	}
	other := hub.Subscribe(events.Viewer{Account: "acct-star", Namespace: "acct-ab__a", Project: "a"})
	defer other.Close()
	if _, err := other.Add(events.Selector{Topics: []string{"code"}}, nil); err != nil {
		t.Fatal(err)
	}

	const wt = "wt_0123456789abcdef"
	const oid = "1111111111111111111111111111111111111111"
	put := func(method, path, body string) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+"/api/v1/projects/a/code/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tokenAB)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(resp.Body)
			t.Fatalf("%s %s = %d %s", method, path, resp.StatusCode, raw)
		}
	}
	put("PUT", "worktrees/"+wt, `{"root":"/home/dev/repo","host":"devbox","default_branch":"main","ref":"main","head":"`+oid+`"}`)
	put("POST", "worktrees/"+wt+"/changes", `{"ref":"main","head":"`+oid+`","upstream":"`+oid+`","session_id":"sess-1","upserts":[{"path":"pkg/a.go","size":3,"mode":"100644","lang":"go","git_oid":"`+oid+`"}]}`)

	if e := nextHubEvent(t, owner); e.Type != "cloud.clued.code.worktree_updated" || e.Project != "a" {
		t.Fatalf("first event %+v", e)
	}
	e := nextHubEvent(t, owner)
	var d struct {
		Worktree string   `json:"worktree"`
		Seq      int64    `json:"seq"`
		Upserts  int      `json:"upserts"`
		Paths    []string `json:"paths"`
	}
	if err := json.Unmarshal(e.Data, &d); err != nil {
		t.Fatal(err)
	}
	if e.Type != "cloud.clued.code.committed" || e.Project != "a" || e.Subject != wt || e.Source != "/projects/a" ||
		d.Worktree != wt || d.Seq != 1 || d.Upserts != 1 || len(d.Paths) != 1 || d.Paths[0] != "pkg/a.go" {
		t.Fatalf("commit event %+v data %s", e, e.Data)
	}
	raw, _ := json.Marshal(e)
	if err := events.ValidateEvent(raw); err != nil {
		t.Errorf("does not validate: %v\n%s", err, raw)
	}
	noMoreHubEvents(t, owner)
	noMoreHubEvents(t, other) // a client worktree's events are private to its owner
}

// --- tickets, origins and account scope (plan 0023-cnz 1.7) ---

const tokenP1 = "tok-p1" // account acct-1, project p1 only

// newEventsClued composes a clued server for the event tests: every project
// is namespaced "ws__<project>" (one workspace every account shares, so a
// project's shared events are the same namespace for all), unless ns says
// otherwise; the account-scope recheck runs every 20ms.
func newEventsClued(t *testing.T, ns func(ctx context.Context, p auth.Principal, project string) (string, error), edit ...func(*CluedOptions)) (*Clued, *httptest.Server) {
	t.Helper()
	if ns == nil {
		ns = func(_ context.Context, _ auth.Principal, project string) (string, error) {
			return "ws__" + project, nil
		}
	}
	opts := CluedOptions{
		Version: "test",
		Tokens: stubTokens{
			tokenP1:   {Name: "p1only", AccountID: "acct-1", Projects: []string{"p1"}},
			tokenAB:   {Name: "ab", AccountID: "acct-ab", Projects: []string{"a", "b"}},
			tokenStar: {Name: "star", AccountID: "acct-star", Projects: []string{"*"}},
		},
		Sessions:      memsession.New(),
		Open:          func(_ context.Context, key string) (store.Store, error) { return memstore.New(key), nil },
		NamespaceCtx:  ns,
		Config:        config.Default(),
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		EventsRecheck: 20 * time.Millisecond,
	}
	for _, e := range edit {
		e(&opts)
	}
	c := NewClued(opts)
	t.Cleanup(c.Close)
	ts := httptest.NewServer(c.Handler)
	t.Cleanup(ts.Close)
	return c, ts
}

// mintTicket mints a ticket for project with token over POST tickets.Path.
func mintTicket(t *testing.T, ts *httptest.Server, token, project string) string {
	t.Helper()
	status, env := call(t, ts, "POST", tickets.Path, "", token, project)
	if status != http.StatusOK || !env.OK {
		t.Fatalf("mint: %d %+v", status, env.Error)
	}
	var res struct {
		Ticket    string    `json:"ticket"`
		ExpiresAt time.Time `json:"expires_at"`
		Project   string    `json:"project"`
	}
	if err := json.Unmarshal(env.Result, &res); err != nil || res.Ticket == "" || res.Project != project || res.ExpiresAt.IsZero() {
		t.Fatalf("mint result %s: %v", env.Result, err)
	}
	return res.Ticket
}

func wsURL(ts *httptest.Server, query string) string {
	u := "ws" + strings.TrimPrefix(ts.URL, "http") + PathWS
	if query != "" {
		u += "?" + query
	}
	return u
}

func dialEventsWS(t *testing.T, url string, h http.Header) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	c, resp, err := websocket.DefaultDialer.Dial(url, h)
	if c != nil {
		t.Cleanup(func() { c.Close() })
	}
	return c, resp, err
}

func bearerWS(token, project string) http.Header {
	h := http.Header{"Authorization": {"Bearer " + token}}
	if project != "" {
		h.Set(ProjectHeader, project)
	}
	return h
}

// wsFrame is a reply or a CloudEvent read from the socket.
type wsFrame struct {
	ID     json.RawMessage `json:"id"`
	OK     *bool           `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
	} `json:"error"`
	SpecVersion string          `json:"specversion"`
	Type        string          `json:"type"`
	Subject     string          `json:"subject"`
	Project     string          `json:"cluedproject"`
	Data        json.RawMessage `json:"data"`
}

func evRecv(t *testing.T, c *websocket.Conn) wsFrame {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, data, err := c.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var f wsFrame
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("bad frame %s: %v", data, err)
	}
	return f
}

// evReply reads frames until the reply with id, and returns it.
func evReply(t *testing.T, c *websocket.Conn, id string) wsFrame {
	t.Helper()
	for {
		if f := evRecv(t, c); string(f.ID) == id && f.OK != nil {
			return f
		}
	}
}

// wsEventsUntil reads CloudEvents until one whose subject is marker, and
// returns those before it; replies are skipped.
func wsEventsUntil(t *testing.T, c *websocket.Conn, marker string) []wsFrame {
	t.Helper()
	var got []wsFrame
	for {
		f := evRecv(t, c)
		if f.SpecVersion == "" {
			continue
		}
		if f.Subject == marker {
			return got
		}
		got = append(got, f)
	}
}

func publish(t *testing.T, hub events.Hub, typ string, r events.Route, subject string) {
	t.Helper()
	e, err := events.Build(events.Spec{Type: typ, Route: r, Subject: subject, At: time.Unix(0, 0), Data: map[string]any{"id": subject}})
	if err != nil {
		t.Fatal(err)
	}
	hub.Publish(e)
}

func TestTicketMintCORS(t *testing.T) {
	_, ts := newEventsClued(t, nil)

	pre, _ := http.NewRequest(http.MethodOptions, ts.URL+tickets.Path, nil)
	pre.Header.Set("Origin", "https://example.com")
	pre.Header.Set("Access-Control-Request-Method", "POST")
	pre.Header.Set("Access-Control-Request-Headers", "authorization, x-clued-project, content-type")
	resp, err := http.DefaultClient.Do(pre)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	allowHeaders := strings.ToLower(resp.Header.Get("Access-Control-Allow-Headers"))
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != "*" ||
		!strings.Contains(allowHeaders, "authorization") || !strings.Contains(allowHeaders, "x-clued-project") ||
		!strings.Contains(allowHeaders, "content-type") || !strings.Contains(resp.Header.Get("Access-Control-Allow-Methods"), "POST") {
		t.Fatalf("preflight: %d %v", resp.StatusCode, resp.Header)
	}
	if v := resp.Header.Get("Access-Control-Allow-Credentials"); v != "" {
		t.Errorf("preflight allows credentials: %q", v)
	}

	post := func(token, project string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+tickets.Path, nil)
		req.Header.Set("Origin", "https://example.com")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if project != "" {
			req.Header.Set(ProjectHeader, project)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp = post(tokenP1, "p1")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Access-Control-Allow-Origin") != "*" ||
		!strings.Contains(string(body), `"ticket"`) || !strings.Contains(string(body), `"expires_at"`) || !strings.Contains(string(body), `"project": "p1"`) {
		t.Fatalf("mint: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if v := resp.Header.Get("Access-Control-Allow-Credentials"); v != "" {
		t.Errorf("mint allows credentials: %q", v)
	}
	if v := resp.Header.Get("Cache-Control"); v != "no-store" {
		t.Errorf("mint Cache-Control %q, want no-store", v)
	}

	// Failures carry the CORS header too, so a page can read them.
	for _, c := range []struct {
		token, project string
		status         int
	}{
		{"", "p1", http.StatusUnauthorized},
		{tokenP1, "p2", http.StatusForbidden},
		{tokenP1, "", http.StatusBadRequest},
		{tokenStar, "../x", http.StatusBadRequest},
	} {
		resp := post(c.token, c.project)
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != c.status || resp.Header.Get("Access-Control-Allow-Origin") != "*" || strings.Contains(string(body), `"ticket"`) {
			t.Errorf("mint %q/%q: %d %v %s; want %d", c.token, c.project, resp.StatusCode, resp.Header, body, c.status)
		}
	}
}

func TestBearerPathsUnchanged(t *testing.T) {
	_, ts := newEventsClued(t, nil)
	tk := mintTicket(t, ts, tokenStar, "p1")
	for _, r := range []struct{ method, path string }{
		{"GET", PathWhoami},
		{"GET", "/api/v1/plans"},
		{"POST", "/api/v1/plans"},
		{"GET", "/api/v1/stories"},
		{"GET", "/api/v1/events"},
		{"GET", PathWS},
		{"POST", PathMCP},
		{"POST", tickets.Path},
		{"GET", "/api/v1/session/sessions"},
		{"POST", "/v1/logs"},
		{"GET", "/api/v1/projects/p1/store/plans"},
		{"GET", "/api/v1/projects/p1/code/capabilities"},
	} {
		for _, q := range []string{"", "?project=p1", "?ticket=" + tk + "&project=p1"} {
			if q != "" && strings.HasPrefix(q, "?ticket=") && r.method == "GET" && (r.path == PathWS || r.path == "/api/v1/events") {
				continue // the two event paths, where a ticket stands in for the header
			}
			req, _ := http.NewRequest(r.method, ts.URL+r.path+q, nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != "Bearer" {
				t.Errorf("%s %s%s without a bearer: %d, want 401", r.method, r.path, strings.Replace(q, tk, "<ticket>", 1), resp.StatusCode)
			}
		}
	}
	// A ticket is not a bearer token either.
	if status, _ := call(t, ts, "GET", PathWhoami, "", tk, "p1"); status != http.StatusUnauthorized {
		t.Errorf("ticket as a bearer token: %d", status)
	}
	if resp, err := http.Get(ts.URL + PathHealth); err != nil || resp.StatusCode != http.StatusOK {
		t.Errorf("health: %v %v", resp, err)
	}
}

func TestTicketOpensWSFromForeignOrigin(t *testing.T) {
	_, ts := newEventsClued(t, nil)
	tk := mintTicket(t, ts, tokenP1, "p1")
	c, resp, err := dialEventsWS(t, wsURL(ts, "ticket="+tk), http.Header{"Origin": {"https://example.com"}})
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("dial with a ticket: %v %v", resp, err)
	}
	wsSend(t, c, `{"id":1,"op":"subscribe","params":{"topics":["story"]}}`)
	if f := evReply(t, c, "1"); !*f.OK {
		t.Fatalf("subscribe: %+v", f.Error)
	}
	// Reusable: the same URL opens a second socket within the TTL.
	if _, resp, err := dialEventsWS(t, wsURL(ts, "ticket="+tk), http.Header{"Origin": {"https://example.com"}}); err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("second dial with the ticket: %v %v", resp, err)
	}
	// An unknown ticket is 401, and says nothing about the value.
	_, resp, err = dialEventsWS(t, wsURL(ts, "ticket=bogus"+tk[:8]), http.Header{"Origin": {"https://example.com"}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("dial with a bad ticket: %v %v", resp, err)
	}
	body, _ := io.ReadAll(resp.Body)
	if strings.Contains(string(body), tk[:8]) {
		t.Errorf("401 echoes the ticket: %s", body)
	}
}

func TestForeignOriginWithoutTicketRefused(t *testing.T) {
	_, ts := newEventsClued(t, nil)
	h := bearerWS(tokenP1, "p1")
	h.Set("Origin", "https://example.com")
	_, resp, err := dialEventsWS(t, wsURL(ts, ""), h)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bearer from a foreign origin: %v %v, want 403", resp, err)
	}
	// The same host is still accepted, and so is a client with no Origin.
	h.Set("Origin", ts.URL)
	if _, resp, err := dialEventsWS(t, wsURL(ts, ""), h); err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("same-host origin: %v %v", resp, err)
	}
	if _, resp, err := dialEventsWS(t, wsURL(ts, ""), bearerWS(tokenP1, "p1")); err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("no origin: %v %v", resp, err)
	}
}

func TestTicketBoundToProject(t *testing.T) {
	c, ts := newEventsClued(t, nil)
	// tokenStar may open p2 too, so only the ticket's binding keeps it on p1.
	tk := mintTicket(t, ts, tokenStar, "p1")
	h := http.Header{"Origin": {"https://example.com"}, ProjectHeader: {"p2"}}
	ws, _, err := dialEventsWS(t, wsURL(ts, "ticket="+tk+"&project=p2"), h)
	if err != nil {
		t.Fatal(err)
	}
	// The legacy subscribe follows the palace of the ticket's project.
	wsSend(t, ws, `{"id":1,"op":"subscribe"}`)
	if f := evReply(t, ws, "1"); !*f.OK {
		t.Fatalf("legacy subscribe: %+v", f.Error)
	}
	titled := func(title string) string {
		return strings.Replace(planInput(t), `"title": "Plan service design"`, `"title": "`+title+`"`, 1)
	}
	for _, p := range []string{"p2", "p1"} {
		if status, env := call(t, ts, "POST", "/api/v1/plans", titled("in "+p), tokenStar, p); status != http.StatusCreated {
			t.Fatalf("create in %s: %d %+v", p, status, env.Error)
		}
	}
	for {
		ws.SetReadDeadline(time.Now().Add(10 * time.Second))
		_, data, err := ws.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), `"event"`) {
			continue
		}
		if !strings.Contains(string(data), `in p1`) {
			t.Fatalf("legacy event from another palace: %s", data)
		}
		break
	}
	// The topic viewer is p1's too.
	wsSend(t, ws, `{"id":2,"op":"subscribe","params":{"topics":["story"]}}`)
	if f := evReply(t, ws, "2"); !*f.OK {
		t.Fatalf("subscribe: %+v", f.Error)
	}
	hub := c.Hub()
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p2", Project: "p2"}, "in-p2")
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p1", Project: "p1"}, "marker")
	if got := wsEventsUntil(t, ws, "marker"); len(got) != 0 {
		t.Errorf("p2 events reached the p1 ticket: %+v", got)
	}

	// The SSE path is bound the same way, and answers cross-origin.
	req, _ := http.NewRequest("GET", ts.URL+"/api/v1/events?ticket="+tk+"&project=p2", nil)
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set(ProjectHeader, "p2")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resp, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Access-Control-Allow-Origin") != "*" ||
		resp.Header.Get("Access-Control-Allow-Credentials") != "" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("ticketed SSE: %d %v", resp.StatusCode, resp.Header)
	}
}

func TestTicketOnlyOnEventPaths(t *testing.T) {
	_, ts := newEventsClued(t, nil)
	tk := mintTicket(t, ts, tokenStar, "p1")
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/v1/plans"},
		{"GET", PathWhoami},
		{"POST", PathMCP},
		{"POST", PathWS},
		{"POST", "/api/v1/events"},
		{"POST", tickets.Path},
		{"GET", "/api/v1/events/other"}, // the catalogue routes are public: see TestTypesAndSchemaRoutes
		{"GET", PathWS + "/"},
	} {
		req, _ := http.NewRequest(r.method, ts.URL+r.path+"?ticket="+tk+"&project=p1", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s?ticket=: %d, want 401", r.method, r.path, resp.StatusCode)
		}
	}
	for _, q := range []string{"ticket=", "ticket=nope"} {
		resp, err := http.Get(ts.URL + "/api/v1/events?" + q)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("GET /api/v1/events?%s: %d, want 401", q, resp.StatusCode)
		}
	}
}

func TestAccountScopeRespectsTokenProjects(t *testing.T) {
	c, ts := newEventsClued(t, nil)
	ws, _, err := dialEventsWS(t, wsURL(ts, ""), bearerWS(tokenP1, "p1"))
	if err != nil {
		t.Fatal(err)
	}
	for i, projects := range []string{`["p2"]`, `["p1","p2"]`, `["../x"]`} {
		id := fmt.Sprint(i + 1)
		wsSend(t, ws, `{"id":`+id+`,"op":"subscribe","params":{"topics":["story"],"scope":"account","projects":`+projects+`}}`)
		if f := evReply(t, ws, id); *f.OK || f.Error == nil || f.Error.Kind != "forbidden" {
			t.Fatalf("account subscribe naming %s: %s %+v, want forbidden", projects, f.Result, f.Error)
		}
	}
	// A client cannot hand itself a Shared map.
	wsSend(t, ws, `{"id":9,"op":"subscribe","params":{"topics":["story"],"scope":"account","Shared":{"p2":"ws__p2"},"shared":{"p2":"ws__p2"}}}`)
	if f := evReply(t, ws, "9"); !*f.OK {
		t.Fatalf("account subscribe without projects: %+v", f.Error)
	}
	wsSend(t, ws, `{"id":10,"op":"subscribe","params":{"topics":["story"],"scope":"account","projects":["p1"]}}`)
	if f := evReply(t, ws, "10"); !*f.OK {
		t.Fatalf("account subscribe naming p1: %+v", f.Error)
	}
	// Another account writes in p2 and p1 of the shared workspace.
	if status, env := call(t, ts, "POST", "/api/v1/plans", planInput(t), tokenStar, "p2"); status != http.StatusCreated {
		t.Fatalf("create in p2: %d %+v", status, env.Error)
	}
	hub := c.Hub()
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p2", Project: "p2"}, "in-p2")
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p1", Project: "p1"}, "in-p1")
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p1", Project: "p1"}, "marker")
	got := wsEventsUntil(t, ws, "marker")
	if len(got) != 1 || got[0].Subject != "in-p1" {
		t.Fatalf("events before the marker: %+v; want only in-p1", got)
	}
}

func TestRevokedProjectEndsWithRevoked(t *testing.T) {
	var refuseP1 atomic.Bool
	c, ts := newEventsClued(t, func(_ context.Context, _ auth.Principal, project string) (string, error) {
		if project == "p1" && refuseP1.Load() {
			return "", fmt.Errorf("%w: removed from the workspace", ErrProjectForbidden)
		}
		return "ws__" + project, nil
	})
	ws, _, err := dialEventsWS(t, wsURL(ts, ""), bearerWS(tokenStar, "p0"))
	if err != nil {
		t.Fatal(err)
	}
	wsSend(t, ws, `{"id":1,"op":"subscribe","params":{"topics":["story"],"scope":"account","projects":["p1","p3"]}}`)
	if f := evReply(t, ws, "1"); !*f.OK {
		t.Fatalf("subscribe: %+v", f.Error)
	}
	hub := c.Hub()
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p1", Project: "p1"}, "before")
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p3", Project: "p3"}, "marker1")
	if got := wsEventsUntil(t, ws, "marker1"); len(got) != 1 || got[0].Subject != "before" {
		t.Fatalf("before the revoke: %+v", got)
	}

	refuseP1.Store(true)
	for {
		f := evRecv(t, ws)
		if f.Type == events.TypeStreamRevoked {
			if !strings.Contains(string(f.Data), `"project":"p1"`) {
				t.Fatalf("revoked data %s", f.Data)
			}
			break
		}
		if f.SpecVersion != "" {
			t.Fatalf("event before stream.revoked: %+v", f)
		}
	}
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p1", Project: "p1"}, "after")
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p3", Project: "p3"}, "marker2")
	if got := wsEventsUntil(t, ws, "marker2"); len(got) != 0 {
		t.Fatalf("events after the revoke: %+v", got)
	}
}

func TestOwnAccountEventsAcrossProjects(t *testing.T) {
	c, ts := newEventsClued(t, nil)
	ws, _, err := dialEventsWS(t, wsURL(ts, ""), bearerWS(tokenP1, "p1"))
	if err != nil {
		t.Fatal(err)
	}
	wsSend(t, ws, `{"id":1,"op":"subscribe","params":{"topics":["session"],"scope":"account"}}`)
	if f := evReply(t, ws, "1"); !*f.OK {
		t.Fatalf("subscribe: %+v", f.Error)
	}
	hub := c.Hub()
	publish(t, hub, "cloud.clued.session.started", events.Route{Account: "acct-1", Project: "p2", Session: "s2"}, "own-p2")
	publish(t, hub, "cloud.clued.session.started", events.Route{Account: "acct-star", Project: "p1", Session: "sx"}, "other-account")
	publish(t, hub, "cloud.clued.session.started", events.Route{Account: "acct-1", Project: "p1", Session: "s1"}, "own-p1")
	publish(t, hub, "cloud.clued.session.started", events.Route{Account: "acct-1", Project: "p9", Session: "s9"}, "marker")
	got := wsEventsUntil(t, ws, "marker")
	if len(got) != 2 || got[0].Subject != "own-p2" || got[1].Subject != "own-p1" {
		t.Fatalf("events: %+v; want own-p2 and own-p1", got)
	}
}

// clock is a hand-moved clock for the ticket store and the token file.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// dialStatus dials /ws with a ticket from a foreign origin and returns the
// handshake status.
func dialStatus(t *testing.T, ts *httptest.Server, tk string) int {
	t.Helper()
	_, resp, err := dialEventsWS(t, wsURL(ts, "ticket="+tk), http.Header{"Origin": {"https://example.com"}})
	if resp == nil {
		t.Fatalf("dial: %v", err)
	}
	return resp.StatusCode
}

func sseStatus(t *testing.T, ts *httptest.Server, tk string) int {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/v1/events?ticket="+tk, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestTicketExpiredRefused(t *testing.T) {
	clk := &clock{now: time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)}
	_, ts := newEventsClued(t, nil, func(o *CluedOptions) { o.Tickets = tickets.Options{Now: clk.Now} })
	tk := mintTicket(t, ts, tokenP1, "p1")
	if got := dialStatus(t, ts, tk); got != http.StatusSwitchingProtocols {
		t.Fatalf("fresh ticket: %d", got)
	}
	clk.Advance(tickets.DefaultTTL)
	if got := dialStatus(t, ts, tk); got != http.StatusUnauthorized {
		t.Errorf("expired ticket on /ws: %d, want 401", got)
	}
	if got := sseStatus(t, ts, tk); got != http.StatusUnauthorized {
		t.Errorf("expired ticket on /api/v1/events: %d, want 401", got)
	}
}

// A ticket rests on the token that minted it: revoked, the ticket stops
// opening streams; short-lived, the ticket ends with it.
func TestTicketFollowsMintingToken(t *testing.T) {
	clk := &clock{now: time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)}
	tf := auth.OpenTokenFile(filepath.Join(t.TempDir(), "tokens.json"))
	tf.Now = clk.Now
	raw, err := tf.Create("laptop", "acct-1", []string{"p1"})
	if err != nil {
		t.Fatal(err)
	}
	key, err := tf.CreateEnvironmentKey("env", "acct-1", []string{"p1"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ex, err := tf.Exchange(context.Background(), key, "c", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, ts := newEventsClued(t, nil, func(o *CluedOptions) {
		o.Tokens = tf
		o.Tickets = tickets.Options{Now: clk.Now}
	})

	tk := mintTicket(t, ts, raw, "p1")
	if got := dialStatus(t, ts, tk); got != http.StatusSwitchingProtocols {
		t.Fatalf("before the revoke: %d", got)
	}
	if err := tf.Revoke("laptop"); err != nil {
		t.Fatal(err)
	}
	if got := dialStatus(t, ts, tk); got != http.StatusUnauthorized {
		t.Errorf("after the token was revoked: %d, want 401", got)
	}

	// The exchanged token expires in a minute; so does its ticket.
	clk.Advance(59 * time.Minute)
	status, env := call(t, ts, "POST", tickets.Path, "", ex.Token, "p1")
	if status != http.StatusOK {
		t.Fatalf("mint with the short-lived token: %d %+v", status, env.Error)
	}
	var res struct {
		Ticket    string    `json:"ticket"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(env.Result, &res); err != nil || !res.ExpiresAt.Equal(ex.ExpiresAt) {
		t.Fatalf("ticket expires %v (%v), want the token's %v", res.ExpiresAt, err, ex.ExpiresAt)
	}
	if got := dialStatus(t, ts, res.Ticket); got != http.StatusSwitchingProtocols {
		t.Fatalf("short-lived ticket: %d", got)
	}
	clk.Advance(time.Minute)
	if got := dialStatus(t, ts, res.Ticket); got != http.StatusUnauthorized {
		t.Errorf("after the token expired: %d, want 401", got)
	}
}

// A ticketed socket carries events only: every service operation, read or
// write, is refused as forbidden and the socket stays open.
func TestTicketedSocketIsEventOnly(t *testing.T) {
	_, ts := newEventsClued(t, nil)
	tk := mintTicket(t, ts, tokenStar, "p1")
	ws, _, err := dialEventsWS(t, wsURL(ts, "ticket="+tk), http.Header{"Origin": {"https://example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	input := planInput(t)
	for i, op := range []string{
		`{"id":%d,"op":"create","params":{"input":` + input + `}}`,
		`{"id":%d,"op":"update","params":{"plan":"0001-aaa","content":"x"}}`,
		`{"id":%d,"op":"list"}`,
		`{"id":%d,"kind":"story","op":"get","params":{"story":"0001-aaa"}}`,
		`{"id":%d,"op":"listTemplates"}`,
	} {
		wsSend(t, ws, fmt.Sprintf(op, i+1))
		if f := evReply(t, ws, fmt.Sprint(i+1)); *f.OK || f.Error == nil || f.Error.Kind != "forbidden" {
			t.Errorf("ticketed op %d: %s %+v, want forbidden", i+1, f.Result, f.Error)
		}
	}
	for i, ok := range []string{
		`{"id":20,"op":"ping"}`,
		`{"id":21,"op":"subscribe","params":{"topics":["story"]}}`,
		`{"id":22,"op":"subscribe","kind":"story"}`,
		`{"id":23,"op":"unsubscribe","params":{"subscription":"s1"}}`,
		`{"id":24,"op":"unsubscribe"}`,
	} {
		wsSend(t, ws, ok)
		if f := evReply(t, ws, fmt.Sprint(20+i)); !*f.OK {
			t.Errorf("ticketed %s: %+v", ok, f.Error)
		}
	}
	// The bearer socket still runs operations.
	bs, _, err := dialEventsWS(t, wsURL(ts, ""), bearerWS(tokenStar, "p1"))
	if err != nil {
		t.Fatal(err)
	}
	wsSend(t, bs, `{"id":1,"op":"list"}`)
	if f := evReply(t, bs, "1"); !*f.OK {
		t.Errorf("bearer list: %+v", f.Error)
	}
}

// A ticketed account-scope subscription is confined to the ticket's
// project: other projects are refused, and without projects it sees the
// account's own and the shared events of that project only.
func TestTicketedAccountScopeConfined(t *testing.T) {
	c, ts := newEventsClued(t, nil)
	tk := mintTicket(t, ts, tokenStar, "p1")
	ws, _, err := dialEventsWS(t, wsURL(ts, "ticket="+tk), http.Header{"Origin": {"https://example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	for i, projects := range []string{`["p2"]`, `["p1","p2"]`} {
		id := fmt.Sprint(i + 1)
		wsSend(t, ws, `{"id":`+id+`,"op":"subscribe","params":{"topics":["story","session"],"scope":"account","projects":`+projects+`}}`)
		if f := evReply(t, ws, id); *f.OK || f.Error == nil || f.Error.Kind != "forbidden" {
			t.Fatalf("ticketed account subscribe naming %s: %+v, want forbidden", projects, f.Error)
		}
	}
	wsSend(t, ws, `{"id":5,"op":"subscribe","params":{"topics":["story","session"],"scope":"account"}}`)
	if f := evReply(t, ws, "5"); !*f.OK {
		t.Fatalf("ticketed account subscribe: %+v", f.Error)
	}
	hub := c.Hub()
	publish(t, hub, "cloud.clued.session.started", events.Route{Account: "acct-star", Project: "p2", Session: "s2"}, "own-p2")
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p2", Project: "p2"}, "shared-p2")
	publish(t, hub, "cloud.clued.session.started", events.Route{Account: "acct-star", Project: "p1", Session: "s1"}, "own-p1")
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p1", Project: "p1"}, "shared-p1")
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p1", Project: "p1"}, "marker")
	got := wsEventsUntil(t, ws, "marker")
	if len(got) != 2 || got[0].Subject != "own-p1" || got[1].Subject != "shared-p1" {
		t.Fatalf("events: %+v; want own-p1 and shared-p1 only", got)
	}
	// Naming the ticket's own project is allowed.
	wsSend(t, ws, `{"id":6,"op":"subscribe","params":{"topics":["story"],"scope":"account","projects":["p1"]}}`)
	if f := evReply(t, ws, "6"); !*f.OK {
		t.Fatalf("ticketed account subscribe naming p1: %+v", f.Error)
	}
}

// The resolver itself refuses, on a ticketed request, any project other
// than the ticket's (whatever the transport did before calling it).
func TestTicketedSharedRefusesOtherProjects(t *testing.T) {
	c, _ := newEventsClued(t, nil)
	star := auth.Principal{Name: "star", AccountID: "acct-star", Projects: []string{"*"}}
	res := eventResolver{c}
	bearer := auth.WithPrincipal(context.Background(), star)
	if got, err := res.Shared(bearer, []string{"p1", "p2"}); err != nil || got["p2"] != "ws__p2" {
		t.Fatalf("bearer Shared = %v, %v", got, err)
	}
	ticketed := context.WithValue(auth.WithTicket(bearer), ticketProjectKey{}, "p1")
	if got, err := res.Shared(ticketed, []string{"p1"}); err != nil || got["p1"] != "ws__p1" {
		t.Fatalf("ticketed Shared of its own project = %v, %v", got, err)
	}
	for _, projects := range [][]string{{"p2"}, {"p1", "p2"}} {
		if _, err := res.Shared(ticketed, projects); !errors.Is(err, eventstream.ErrForbidden) {
			t.Errorf("ticketed Shared %v = %v, want ErrForbidden", projects, err)
		}
	}
	if _, err := res.Shared(auth.WithTicket(bearer), []string{"p1"}); !errors.Is(err, eventstream.ErrForbidden) {
		t.Errorf("ticketed without a project: %v, want ErrForbidden", err)
	}
}

// A store write resolves the request's namespace once (for the store and
// for its event), which matters when NamespaceCtx does I/O, and the
// event still reaches the namespace's viewer.
func TestStoreWriteResolvesNamespaceOnce(t *testing.T) {
	var calls atomic.Int32
	c, ts := newEventsClued(t, func(_ context.Context, _ auth.Principal, project string) (string, error) {
		calls.Add(1)
		return "ws__" + project, nil
	})
	st := c.hub.Subscribe(events.Viewer{Account: "acct-star", Project: "p1", Namespace: "ws__p1"})
	defer st.Close()
	if _, err := st.Add(events.Selector{Topics: []string{"plan"}}, nil); err != nil {
		t.Fatal(err)
	}
	d := &model.Document{Kind: "plan", Path: model.FileName("0001-abc", "impl", "x"), FrontMatter: model.FrontMatter{
		ID: "0001-abc", Title: "x", Type: "impl", Status: "draft", Priority: "2",
		Created: "2026-01-01T00:00:00.000Z", Updated: "2026-01-01T00:00:00.000Z",
	}, Content: "# x\n"}
	body, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	status, env := call(t, ts, "PUT", "/api/v1/projects/p1/store/plan/0001-abc", string(body), tokenStar, "")
	if status != http.StatusOK || !env.OK {
		t.Fatalf("PUT: %d %+v", status, env.Error)
	}
	select {
	case e := <-st.C:
		if e.Subject != "0001-abc" || e.Project != "p1" {
			t.Errorf("event %s %q project %q", e.Type, e.Subject, e.Project)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no plan event")
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("NamespaceCtx ran %d times for one write, want 1", n)
	}
}

// One account's open event streams are capped across connections: a
// subscribe past the cap answers rate_limited, and another account is not
// affected.
func TestWSStreamsCappedPerAccount(t *testing.T) {
	_, ts := newEventsClued(t, nil, func(o *CluedOptions) {
		o.Events = events.NewHub(events.HubOptions{StreamsPerAccount: 1})
	})
	sub := func(token string) wsFrame {
		c, resp, err := dialEventsWS(t, wsURL(ts, ""), bearerWS(token, "p1"))
		if err != nil {
			t.Fatalf("dial: %v %v", resp, err)
		}
		wsSend(t, c, `{"id":1,"op":"subscribe","params":{"topics":["story"]}}`)
		return evReply(t, c, "1")
	}
	if f := sub(tokenP1); !*f.OK {
		t.Fatalf("first stream: %+v", f.Error)
	}
	if f := sub(tokenP1); *f.OK || f.Error == nil || f.Error.Kind != "rate_limited" {
		t.Fatalf("second stream of the account: %+v", f)
	}
	if f := sub(tokenStar); !*f.OK {
		t.Fatalf("another account: %+v", f.Error)
	}
}

// MintTicket mints for a host-authenticated principal what POST
// tickets.Path mints for a bearer, with the same project check.
func TestMintTicketForHostPrincipal(t *testing.T) {
	c, ts := newEventsClued(t, nil)
	p := auth.Principal{Name: "web:u1", AccountID: "acct-1", Projects: []string{"p1"}}
	tk, exp, err := c.MintTicket(context.Background(), p, "p1")
	if err != nil || tk == "" || exp.IsZero() {
		t.Fatalf("mint: %q %v %v", tk, exp, err)
	}
	resp, err := http.Get(ts.URL + "/api/v1/events?topics=story&ticket=" + tk)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream with the ticket: %d", resp.StatusCode)
	}
	var se *httpapi.StatusError
	if _, _, err := c.MintTicket(context.Background(), p, "p2"); !errors.As(err, &se) || se.Status != http.StatusForbidden {
		t.Errorf("a project outside the principal: %v", err)
	}
	if _, _, err := c.MintTicket(context.Background(), p, ""); !errors.As(err, &se) || se.Status != http.StatusBadRequest {
		t.Errorf("no project: %v", err)
	}
}

// A host serving Handler from its own http.Server ends the event streams
// with EndStreams, which its shutdown hook calls.
func TestEndStreamsForAHostServer(t *testing.T) {
	c, ts := newEventsClued(t, nil)
	req, _ := http.NewRequest("GET", ts.URL+"/api/v1/events?topics=story", nil)
	req.Header.Set("Authorization", "Bearer "+tokenP1)
	req.Header.Set(ProjectHeader, "p1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream: %d", resp.StatusCode)
	}
	read := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, resp.Body); close(read) }()
	c.EndStreams()
	select {
	case <-read:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not end")
	}
}
