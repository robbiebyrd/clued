package daemon

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionevents"
)

// repoProject is the slug fakeGit's origin maps to.
const repoProject = "github.com__test__repo"

type eventsFixture struct {
	d         *Daemon
	hub       events.Hub
	srv       *httptest.Server
	logs      *syncBuffer
	tmp       string
	tokenPath string
}

// newEventsFixture is a daemon serving events from a hub its session store
// publishes to, as the cli wires it.
func newEventsFixture(t *testing.T) *eventsFixture {
	t.Helper()
	logs := &syncBuffer{}
	hub := events.NewHub(events.HubOptions{})
	store := sessionevents.Wrap(memsession.New(), hub, sessionevents.Options{ResolveWait: 200 * time.Millisecond})
	opts, tmp := newOptions(t, store, logs)
	opts.Events = hub
	opts.EventsTokenPath = filepath.Join(tmp, "conf", "events.token")
	d := New(opts)
	srv := httptest.NewServer(d.Handler())
	t.Cleanup(func() {
		srv.Close()
		d.shutdown()
		_ = store.Close(context.Background())
		if out := logs.String(); out != "" {
			t.Errorf("unexpected daemon log output:\n%s", out)
		}
	})
	return &eventsFixture{d: d, hub: hub, srv: srv, logs: logs, tmp: tmp, tokenPath: opts.EventsTokenPath}
}

func (f *eventsFixture) token(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func (f *eventsFixture) wsURL(query string) string {
	u := "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/ws"
	if query != "" {
		u += "?" + query
	}
	return u
}

// do sends a request to the daemon and returns the status, headers and body.
func (f *eventsFixture) do(t *testing.T, method, path string, hdr http.Header) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequest(method, f.srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header[k] = v
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		// A stream never ends on its own: the status and headers are the answer.
		return res.StatusCode, res.Header, ""
	}
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, string(b)
}

func bearer(tok string) http.Header {
	return http.Header{"Authorization": {"Bearer " + tok}}
}

// mint asks for a ticket for project with the bearer token.
func (f *eventsFixture) mint(t *testing.T, project string) string {
	t.Helper()
	h := bearer(f.token(t))
	h.Set("X-Clued-Project", project)
	code, _, body := f.do(t, http.MethodPost, "/api/v1/events/ticket", h)
	if code != http.StatusOK {
		t.Fatalf("mint: %d %s", code, body)
	}
	var env struct {
		OK     bool `json:"ok"`
		Result struct {
			Ticket  string    `json:"ticket"`
			Project string    `json:"project"`
			Expires time.Time `json:"expires_at"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil || !env.OK || env.Result.Ticket == "" {
		t.Fatalf("mint answer %s (%v)", body, err)
	}
	if env.Result.Project != project || env.Result.Expires.IsZero() {
		t.Fatalf("mint answer %s", body)
	}
	return env.Result.Ticket
}

func (f *eventsFixture) dial(t *testing.T, query string, hdr http.Header) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	c, res, err := websocket.DefaultDialer.Dial(f.wsURL(query), hdr)
	if err == nil {
		t.Cleanup(func() { c.Close() })
	}
	return c, res, err
}

type wsFrame struct {
	ID    string `json:"id"`
	OK    bool   `json:"ok"`
	Error *struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
	} `json:"error"`
	Result json.RawMessage `json:"result"`

	Type    string          `json:"type"`
	Project string          `json:"cluedproject"`
	Session string          `json:"cluedsession"`
	Data    json.RawMessage `json:"data"`
}

func send(t *testing.T, c *websocket.Conn, frame string) {
	t.Helper()
	if err := c.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
		t.Fatal(err)
	}
}

func recv(t *testing.T, c *websocket.Conn) wsFrame {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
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

// call sends a frame with an id and returns the reply to it.
func call(t *testing.T, c *websocket.Conn, frame string) wsFrame {
	t.Helper()
	send(t, c, frame)
	for {
		f := recv(t, c)
		if f.ID != "" {
			return f
		}
	}
}

func status(res *http.Response) int {
	if res == nil {
		return 0
	}
	return res.StatusCode
}

func TestDaemonEventsRequireToken(t *testing.T) {
	f := newEventsFixture(t)
	for _, tc := range []struct {
		method, path string
	}{
		{http.MethodGet, "/ws"},
		{http.MethodGet, "/api/v1/events?topics=session"},
		{http.MethodPost, "/api/v1/events/ticket?project=" + repoProject},
	} {
		for name, hdr := range map[string]http.Header{
			"none":      nil,
			"wrong":     bearer(strings.Repeat("0", 64)),
			"empty":     {"Authorization": {"Bearer "}},
			"malformed": {"Authorization": {"Basic " + f.token(t)}},
			"prefix":    bearer(f.token(t)[:32]),
		} {
			code, h, body := f.do(t, tc.method, tc.path, hdr)
			if code != http.StatusUnauthorized {
				t.Errorf("%s %s (%s token): %d %s, want 401", tc.method, tc.path, name, code, body)
			}
			if h.Get("WWW-Authenticate") != "Bearer" {
				t.Errorf("%s %s (%s token): WWW-Authenticate %q", tc.method, tc.path, name, h.Get("WWW-Authenticate"))
			}
		}
	}
	// An unknown ticket is no credential either.
	for _, p := range []string{"/ws?ticket=nope", "/api/v1/events?topics=session&ticket=nope"} {
		if code, _, body := f.do(t, http.MethodGet, p, nil); code != http.StatusUnauthorized {
			t.Errorf("GET %s: %d %s, want 401", p, code, body)
		}
	}
	// A ticket opens only the stream routes, never the ticket route.
	tk := f.mint(t, repoProject)
	if code, _, body := f.do(t, http.MethodPost, "/api/v1/events/ticket?project="+repoProject+"&ticket="+tk, nil); code != http.StatusUnauthorized {
		t.Errorf("mint with a ticket: %d %s, want 401", code, body)
	}
	// The right token opens the SSE stream and the socket.
	if code, _, body := f.do(t, http.MethodGet, "/api/v1/events?topics=session", bearer(f.token(t))); code != http.StatusOK {
		t.Errorf("SSE with the token: %d %s", code, body)
	}
	if _, res, err := f.dial(t, "", bearer(f.token(t))); err != nil {
		t.Errorf("/ws with the token: %v (%d)", err, status(res))
	}
}

func TestDaemonTokenFileMode0600(t *testing.T) {
	t.Run("created", func(t *testing.T) {
		f := newEventsFixture(t)
		info, err := os.Stat(f.tokenPath)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("token file mode %o, want 600", perm)
		}
		tok := f.token(t)
		if raw, err := hex.DecodeString(tok); err != nil || len(raw) != 32 {
			t.Errorf("token is not 32 bytes of hex: %d chars (%v)", len(tok), err)
		}
	})
	t.Run("tightened", func(t *testing.T) {
		logs := &syncBuffer{}
		opts, tmp := newOptions(t, memsession.New(), logs)
		path := filepath.Join(tmp, "events.token")
		const existing = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		if err := os.WriteFile(path, []byte(existing+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil { // past the umask
			t.Fatal(err)
		}
		opts.Events = events.NewHub(events.HubOptions{})
		opts.EventsTokenPath = path
		d := New(opts)
		srv := httptest.NewServer(d.Handler())
		defer func() { srv.Close(); d.shutdown() }()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("token file mode %o, want 600", perm)
		}
		if b, _ := os.ReadFile(path); strings.TrimSpace(string(b)) != existing {
			t.Errorf("an existing token was replaced")
		}
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/events?topics=session", nil)
		req.Header.Set("Authorization", "Bearer "+existing)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Errorf("the existing token: %d", res.StatusCode)
		}
		if logs.String() != "" {
			t.Errorf("unexpected log output:\n%s", logs.String())
		}
	})
	t.Run("not a regular file", func(t *testing.T) {
		logs := &syncBuffer{}
		opts, tmp := newOptions(t, memsession.New(), logs)
		path := filepath.Join(tmp, "events.token")
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		opts.Events = events.NewHub(events.HubOptions{})
		opts.EventsTokenPath = path
		err := New(opts).Run(context.Background(), "127.0.0.1:0")
		if err == nil || !strings.Contains(err.Error(), "events token") {
			t.Errorf("Run with a directory as the token file: %v", err)
		}
	})
}

func TestDaemonStreamsStateChange(t *testing.T) {
	f := newEventsFixture(t)
	h := bearer(f.token(t))
	h.Set("X-Clued-Project", repoProject)
	c, res, err := f.dial(t, "", h)
	if err != nil {
		t.Fatalf("dial: %v (%d)", err, status(res))
	}
	if r := call(t, c, `{"id":"1","op":"subscribe","params":{"topics":["session"]}}`); !r.OK {
		t.Fatalf("subscribe: %+v", r.Error)
	}
	cwd := filepath.Join(f.tmp, "repo")
	body, _ := json.Marshal(map[string]any{"session_id": "s-ev", "hook_event_name": "Stop", "cwd": cwd})
	resp, err := http.Post(f.srv.URL+"/event", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /event: %d", resp.StatusCode)
	}
	for {
		ev := recv(t, c)
		if ev.Type != "cloud.clued.session.state_changed" {
			continue
		}
		var data struct{ From, To string }
		_ = json.Unmarshal(ev.Data, &data)
		if ev.Project != repoProject || ev.Session != "s-ev" || data.To != "waiting" {
			t.Errorf("state_changed: project %q session %q data %s", ev.Project, ev.Session, ev.Data)
		}
		break
	}
}

func TestDaemonForeignOriginNeedsTicket(t *testing.T) {
	f := newEventsFixture(t)
	const origin = "vscode-webview://0a1b2c"
	withOrigin := func(h http.Header) http.Header {
		if h == nil {
			h = http.Header{}
		}
		h.Set("Origin", origin)
		return h
	}
	// The bearer token from a page is refused: a page holds no token.
	if _, res, err := f.dial(t, "", withOrigin(bearer(f.token(t)))); err == nil || status(res) != http.StatusForbidden {
		t.Errorf("/ws with Origin and the token: %v (%d), want 403", err, status(res))
	}
	if code, _, body := f.do(t, http.MethodGet, "/api/v1/events?topics=session", withOrigin(bearer(f.token(t)))); code != http.StatusForbidden {
		t.Errorf("SSE with Origin and the token: %d %s, want 403", code, body)
	}

	tk := f.mint(t, repoProject)
	q := url.Values{"ticket": {tk}, "project": {"github.com__other__repo"}}.Encode()
	c, res, err := f.dial(t, q, withOrigin(nil))
	if err != nil || status(res) != http.StatusSwitchingProtocols {
		t.Fatalf("/ws with Origin and a ticket: %v (%d), want 101", err, status(res))
	}
	// Events only, confined to the ticket's project (not the ?project= sent).
	if r := call(t, c, `{"id":"1","op":"subscribe","params":{"topics":["session"],"scope":"account","projects":["github.com__other__repo"]}}`); r.OK || r.Error == nil || r.Error.Kind != "forbidden" {
		t.Errorf("ticketed subscribe to another project: %+v", r)
	}
	if r := call(t, c, `{"id":"2","op":"subscribe","params":{"topics":["session"]}}`); !r.OK {
		t.Fatalf("ticketed subscribe: %+v", r.Error)
	}
	if r := call(t, c, `{"id":"3","kind":"plan","op":"list"}`); r.OK {
		t.Errorf("a ticketed connection ran a service operation: %+v", r)
	}
	for _, p := range []string{repoProject, "github.com__other__repo"} {
		e, err := events.Build(events.Spec{Type: "cloud.clued.session.updated", Subject: "s1",
			Route: events.Route{Account: testAccount, Project: p, Session: "s1"}, At: time.Now(), Data: map[string]any{"fields": map[string]any{"p": p}}})
		if err != nil {
			t.Fatal(err)
		}
		f.hub.Publish(e)
	}
	// The first event delivered is the ticket project's, never the other's.
	ev := recv(t, c)
	if ev.Type != "cloud.clued.session.updated" || ev.Project != repoProject {
		t.Errorf("ticketed stream got %s of %q", ev.Type, ev.Project)
	}

	// SSE with a ticket from a foreign origin: allowed, with CORS open.
	code, h, body := f.do(t, http.MethodGet, "/api/v1/events?topics=session&ticket="+url.QueryEscape(tk), withOrigin(nil))
	if code != http.StatusOK || h.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("SSE with Origin and a ticket: %d ACAO %q %s", code, h.Get("Access-Control-Allow-Origin"), body)
	}
	if h.Get("Access-Control-Allow-Credentials") != "" {
		t.Errorf("SSE allowed credentials")
	}
	// A failed ticket still lets the page read the 401.
	code, h, _ = f.do(t, http.MethodGet, "/api/v1/events?topics=session&ticket=nope", withOrigin(nil))
	if code != http.StatusUnauthorized || h.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("SSE with a bad ticket: %d ACAO %q", code, h.Get("Access-Control-Allow-Origin"))
	}
}

func TestDaemonTicketDiesWithToken(t *testing.T) {
	f := newEventsFixture(t)
	old := f.token(t)
	tk := f.mint(t, repoProject)
	// A new token in the file: the old token and its tickets stop working.
	if err := os.WriteFile(f.tokenPath, []byte(strings.Repeat("ab", 32)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, body := f.do(t, http.MethodGet, "/api/v1/events?topics=session&ticket="+url.QueryEscape(tk), nil); code != http.StatusUnauthorized {
		t.Errorf("a ticket of a replaced token: %d %s, want 401", code, body)
	}
	if code, _, body := f.do(t, http.MethodGet, "/api/v1/events?topics=session", bearer(old)); code != http.StatusUnauthorized {
		t.Errorf("a replaced token: %d %s, want 401", code, body)
	}
	if code, _, body := f.do(t, http.MethodGet, "/api/v1/events?topics=session", bearer(strings.Repeat("ab", 32))); code != http.StatusOK {
		t.Errorf("the new token: %d %s", code, body)
	}
	// An empty token file opens nothing, not even an empty bearer.
	if err := os.WriteFile(f.tokenPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, f.srv.URL+"/api/v1/events?topics=session", nil)
	req.Header.Set("Authorization", "Bearer")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("empty token file: %d, want 401", res.StatusCode)
	}
}

func TestDaemonEventStillRefusesOrigin(t *testing.T) {
	f := newEventsFixture(t)
	tk := f.mint(t, repoProject)
	for _, path := range []string{"/event", "/event?ticket=" + url.QueryEscape(tk)} {
		req, _ := http.NewRequest(http.MethodPost, f.srv.URL+path, strings.NewReader(`{"session_id":"s1","hook_event_name":"Stop"}`))
		req.Header.Set("Origin", "http://localhost:3000")
		req.Header.Set("Authorization", "Bearer "+f.token(t))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s with Origin: %d, want 403", path, res.StatusCode)
		}
	}
}

func TestDaemonTicketMintRefusesOrigin(t *testing.T) {
	f := newEventsFixture(t)
	path := "/api/v1/events/ticket?project=" + repoProject
	for _, origin := range []string{"http://localhost:3000", "vscode-webview://0a1b2c", "null"} {
		h := bearer(f.token(t))
		h.Set("Origin", origin)
		code, hdr, body := f.do(t, http.MethodPost, path, h)
		if code != http.StatusForbidden {
			t.Errorf("mint from %s: %d %s, want 403", origin, code, body)
		}
		if strings.Contains(body, `"ticket"`) || hdr.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("mint from %s answered %s (ACAO %q)", origin, body, hdr.Get("Access-Control-Allow-Origin"))
		}
		// No preflight either.
		code, hdr, _ = f.do(t, http.MethodOptions, path, http.Header{"Origin": {origin}, "Access-Control-Request-Method": {"POST"}})
		if code != http.StatusForbidden || hdr.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("preflight from %s: %d ACAO %q", origin, code, hdr.Get("Access-Control-Allow-Origin"))
		}
	}
	// Without an Origin: a ticket, never cached.
	code, hdr, body := f.do(t, http.MethodPost, path, bearer(f.token(t)))
	if code != http.StatusOK || !strings.Contains(body, `"ticket"`) || hdr.Get("Cache-Control") != "no-store" {
		t.Errorf("mint: %d %s Cache-Control %q", code, body, hdr.Get("Cache-Control"))
	}
	// The project is required and must be a slug.
	for _, p := range []string{"/api/v1/events/ticket", "/api/v1/events/ticket?project=..%2Fetc", "/api/v1/events/ticket?project=Upper"} {
		if code, _, body := f.do(t, http.MethodPost, p, bearer(f.token(t))); code != http.StatusBadRequest {
			t.Errorf("POST %s: %d %s, want 400", p, code, body)
		}
	}
	if code, _, _ := f.do(t, http.MethodGet, path, bearer(f.token(t))); code != http.StatusMethodNotAllowed {
		t.Errorf("GET ticket route: %d, want 405", code)
	}
}

func TestDaemonEventsRefuseNonLoopback(t *testing.T) {
	f := newEventsFixture(t)
	tk := f.mint(t, repoProject)
	h := f.d.Handler()
	for _, remote := range []string{"10.0.0.2:5555", "[2001:db8::1]:443", "[::ffff:10.0.0.2]:1", "127.example:1", "garbage"} {
		for _, tc := range []struct{ method, target string }{
			{http.MethodGet, "/ws"},
			{http.MethodGet, "/api/v1/events?topics=session"},
			{http.MethodGet, "/api/v1/events?topics=session&ticket=" + url.QueryEscape(tk)},
			{http.MethodPost, "/api/v1/events/ticket?project=" + repoProject},
		} {
			req := httptest.NewRequest(tc.method, tc.target, nil)
			req.RemoteAddr = remote
			req.Header.Set("Authorization", "Bearer "+f.token(t))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), `"ticket"`) {
				t.Errorf("%s %s from %s: %d %s, want 403", tc.method, tc.target, remote, rec.Code, rec.Body.String())
			}
		}
	}
	// Loopback in either family (an IPv4-mapped one included) is served.
	for _, remote := range []string{"127.0.0.1:1", "[::1]:1", "[::ffff:127.0.0.1]:1"} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/events/ticket?project="+repoProject, nil)
		req.RemoteAddr = remote
		req.Header.Set("Authorization", "Bearer "+f.token(t))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("mint from %s: %d %s", remote, rec.Code, rec.Body.String())
		}
	}
}

func TestDaemonLegacyOpsUnavailable(t *testing.T) {
	f := newEventsFixture(t)
	c, res, err := f.dial(t, "", bearer(f.token(t)))
	if err != nil {
		t.Fatalf("dial: %v (%d)", err, status(res))
	}
	for _, frame := range []string{
		`{"id":"1","kind":"plan","op":"list"}`,
		`{"id":"2","kind":"story","op":"get","params":{"story":"0001-abc"}}`,
		`{"id":"3","op":"subscribe"}`,
		`{"id":"4","op":"subscribe","kind":"story","params":{"ids":["0001-abc"]}}`,
	} {
		r := call(t, c, frame)
		if r.OK || r.Error == nil || r.Error.Kind != "unavailable" {
			t.Errorf("%s: %+v, want ok:false kind unavailable", frame, r)
		}
	}
	if r := call(t, c, `{"id":"5","op":"ping"}`); !r.OK {
		t.Errorf("ping: %+v", r.Error)
	}
	if r := call(t, c, `{"id":"6","op":"subscribe","params":{"topics":["*"]}}`); !r.OK {
		t.Errorf("topic subscribe: %+v", r.Error)
	}
}

func TestDaemonWithoutHubServesNoEvents(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		f := newFixture(t)
		for _, p := range []string{"/ws", "/api/v1/events?topics=session", "/api/v1/events/ticket"} {
			if code, _ := f.get(t, p); code != http.StatusNotFound {
				t.Errorf("GET %s without a hub: %d, want 404", p, code)
			}
		}
	})
}

func TestDaemonRunEndsOpenStreams(t *testing.T) {
	logs := &syncBuffer{}
	opts, tmp := newOptions(t, memsession.New(), logs)
	opts.Events = events.NewHub(events.HubOptions{})
	opts.EventsTokenPath = filepath.Join(tmp, "events.token")
	addr := freeAddr(t)
	d := New(opts)
	cancel, done := startRun(t, d, addr)
	tok, err := os.ReadFile(opts.EventsTokenPath)
	if err != nil {
		t.Fatal(err)
	}
	var res *http.Response
	eventually(t, "the SSE stream", func() bool {
		req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/v1/events?topics=session", nil)
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(tok)))
		res, err = http.DefaultClient.Do(req)
		return err == nil && res.StatusCode == http.StatusOK
	})
	defer res.Body.Close()
	c, _, err := websocket.DefaultDialer.Dial("ws://"+addr+"/ws", http.Header{"Authorization": {"Bearer " + strings.TrimSpace(string(tok))}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Run did not end with streams open")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("Run took %v to end", took)
	}
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := c.ReadMessage(); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("the socket stayed open: %v", err)
	}
	if out := logs.String(); out != "" {
		t.Errorf("unexpected daemon log output:\n%s", out)
	}
}
