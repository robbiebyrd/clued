// Package eventstest is the conformance suite of the clued open event
// protocol (plan 0023): Check runs against any clued server URL with a
// token and a project, writes through the server's normal REST APIs and
// checks what its WebSocket and SSE transports deliver. `mind-palace events
// conformance` runs it from the command line, Run from a Go test.
package eventstest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream"
)

// Target is the server under test. Token must be allowed Project; with
// OtherToken (a token of another account, also allowed Project) Check also
// verifies that no event of Token's account reaches it. HTTPClient carries
// the TLS settings (its *http.Transport's TLSClientConfig and Proxy are used
// for the WebSocket too); nil uses http.DefaultTransport.
type Target struct {
	BaseURL, Token, Project, OtherToken string
	HTTPClient                          *http.Client
}

// Failure is one failed check: Check names it (catalogue, ticket, cors, ws,
// sse, schema, seq, story, session, resume, isolation, …), Detail says what
// was seen.
type Failure struct {
	Check  string `json:"check"`
	Detail string `json:"detail"`
}

// ForeignOrigin is the Origin Check sends on the ticketed requests, which a
// server must accept from any origin.
const ForeignOrigin = "https://conformance.clued.invalid"

// Subprotocol is the WebSocket subprotocol Check offers and expects echoed.
const Subprotocol = "clued.events.v1"

// wait bounds each expectation (and each request), within ctx.
const wait = 10 * time.Second

// quiet is how long the isolation check listens after the owner's own
// stream saw the event.
const quiet = 750 * time.Millisecond

// accountTopics are the topics routed by account only; the isolation
// stream subscribes to them at account scope.
var accountTopics = []string{"session", "context", "memory", "limits", "usage", "hook", "transcript"}

// Run runs Check with t's context and reports each failure with t.Errorf.
func Run(t testing.TB, tg Target) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	for _, f := range Check(ctx, tg) {
		t.Errorf("events conformance: %s: %s", f.Check, f.Detail)
	}
}

// Check runs the conformance checks against tg and returns what failed
// (nil when everything passed). It
//   - reads the catalogue (GET /api/v1/events/types) and a schema without
//     credentials, from a foreign origin;
//   - mints a ticket from a foreign origin (preflight included) and opens a
//     ticketed WebSocket and SSE stream with it, from that origin; the
//     ticketed socket must refuse a service operation;
//   - opens a bearer WebSocket (subprotocol clued.events.v1; story topic,
//     and session at account scope) and a bearer SSE stream (story);
//   - creates a story through POST /api/v1/stories and expects
//     story.created on all four streams, then a session through the session
//     transport and expects session.updated on the bearer socket;
//   - resumes a new socket from just before story.created and expects the
//     replayed event and stream.resumed;
//   - with OtherToken, listens on that account's socket (account scope),
//     creates a session of that account and expects its session.updated
//     there (so a socket that delivers nothing fails), and fails on any
//     event of the first session up to and after its session.deleted;
//   - deletes the story and the sessions and expects story.deleted and
//     session.deleted.
//
// Every frame must pass events.ValidateEvent (check "schema") and the
// cluedseq of each stream's hub events must strictly increase ("seq").
// The story and sessions it creates are deleted at the end.
func Check(ctx context.Context, tg Target) []Failure {
	c := &checker{tg: tg, base: strings.TrimRight(tg.BaseURL, "/"), client: tg.HTTPClient}
	c.addSecret(tg.Token)
	c.addSecret(tg.OtherToken)
	if c.client == nil {
		c.client = &http.Client{}
	}
	if _, err := url.Parse(c.base); err != nil || c.base == "" {
		return []Failure{{Check: "target", Detail: fmt.Sprintf("bad base URL %q", tg.BaseURL)}}
	}
	defer c.closeAll()

	c.checkCatalogue(ctx)
	ticket := c.mintTicket(ctx)

	live := c.dialWS(ctx, "ws", tg.Token, "", "")
	if live != nil {
		live.subscribe(ctx, map[string]any{"topics": []string{"story"}})
		live.subscribe(ctx, map[string]any{"topics": []string{"session"}, "scope": "account"})
	}
	sse := c.openSSE(ctx, "sse", tg.Token, "", "", nil)
	var ticketWS, ticketSSE *stream
	if ticket != "" {
		ticketWS = c.dialWS(ctx, "ticket-ws", "", ticket, ForeignOrigin)
		if ticketWS != nil {
			ticketWS.subscribe(ctx, map[string]any{"topics": []string{"story"}})
			if r, ok := ticketWS.request(ctx, map[string]any{"kind": "story", "op": "list"}); ok && (r.OK || r.Error == nil || r.Error.Kind != "forbidden") {
				c.fail("ticket", "a ticketed socket answered a service operation: ok=%v error=%+v", r.OK, r.Error)
			}
		}
		ticketSSE = c.openSSE(ctx, "ticket-sse", "", ticket, ForeignOrigin, nil)
	}
	var other *stream
	if tg.OtherToken != "" {
		other = c.dialWS(ctx, "isolation", tg.OtherToken, "", "")
		if other != nil {
			other.subscribe(ctx, map[string]any{"topics": accountTopics, "scope": "account"})
		}
	}

	storyID := c.createStory(ctx)
	sessionID := c.createSession(ctx, "session", tg.Token)
	// The positive control: the other account's own session reaches its
	// socket, so a socket that delivers nothing cannot pass for isolated.
	var otherSession string
	if other != nil {
		otherSession = c.createSession(ctx, "isolation", tg.OtherToken)
	}

	var created event
	if storyID != "" {
		for _, s := range []*stream{live, sse, ticketWS, ticketSSE} {
			if s == nil {
				continue
			}
			e, ok := s.expect(ctx, "story.created of "+storyID, func(e event) bool {
				return e.Type == events.TypePrefix+"story.created" && e.Subject == storyID
			})
			if ok && s == live {
				created = e
			}
		}
	}
	if sessionID != "" && live != nil {
		live.expect(ctx, "session.updated of "+sessionID, func(e event) bool {
			return e.Type == events.TypePrefix+"session.updated" && e.Subject == sessionID
		})
	}

	if created.Seq > 0 {
		c.checkResume(ctx, created)
	}
	if other != nil && otherSession != "" {
		other.expectAs(ctx, "isolation", "session.updated of its own session "+otherSession, func(e event) bool {
			return e.Type == events.TypePrefix+"session.updated" && e.Subject == otherSession
		})
	}

	if storyID != "" && c.deleteStory(ctx, storyID) && live != nil {
		live.expect(ctx, "story.deleted of "+storyID, func(e event) bool {
			return e.Type == events.TypePrefix+"story.deleted" && e.Subject == storyID
		})
	}
	if sessionID != "" && c.deleteSession(ctx, "session", tg.Token, sessionID) && live != nil {
		live.expect(ctx, "session.deleted of "+sessionID, func(e event) bool {
			return e.Type == events.TypePrefix+"session.deleted" && e.Subject == sessionID
		})
	}
	// Isolation: listened to through session.deleted, nothing of the
	// session reached the other account's socket.
	if other != nil && sessionID != "" {
		select {
		case <-time.After(quiet):
		case <-ctx.Done():
		}
		if e, found := other.find(func(e event) bool { return e.Subject == sessionID || e.Session == sessionID }); found {
			c.fail("isolation", "another account's stream received %s of session %s", e.Type, sessionID)
		}
	}
	if otherSession != "" {
		c.deleteSession(ctx, "isolation", tg.OtherToken, otherSession)
	}
	c.closeAll()
	c.mu.Lock()
	defer c.mu.Unlock()
	// A failure recorded before a secret was known (a body echoing the
	// ticket) is scrubbed now.
	for i := range c.fails {
		c.fails[i].Detail = c.scrubLocked(c.fails[i].Detail)
	}
	return c.fails
}

// checker holds one run's state.
type checker struct {
	tg     Target
	base   string
	client *http.Client

	mu      sync.Mutex
	fails   []Failure
	secrets []string
	streams []*stream
	readers sync.WaitGroup
}

// fail records a failure. The detail never carries a token or a ticket
// (`events conformance` prints it): each known secret, raw or
// query-escaped, is replaced by [redacted].
func (c *checker) fail(check, format string, args ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fails = append(c.fails, Failure{Check: check, Detail: c.scrubLocked(fmt.Sprintf(format, args...))})
}

// scrubLocked replaces every known secret in s; the caller holds c.mu.
func (c *checker) scrubLocked(s string) string {
	for _, secret := range c.secrets {
		s = strings.ReplaceAll(s, secret, "[redacted]")
	}
	return s
}

// addSecret adds a value fail must never print.
func (c *checker) addSecret(v string) {
	if v == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.secrets = append(c.secrets, v)
	if q := url.QueryEscape(v); q != v {
		c.secrets = append(c.secrets, q)
	}
}

// bare is a request error without the URL: net/http's *url.Error quotes
// the whole URL, query (and so a ticket) included.
func bare(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// closeAll closes every stream and waits for their readers.
func (c *checker) closeAll() {
	c.mu.Lock()
	ss := c.streams
	c.streams = nil
	c.mu.Unlock()
	for _, s := range ss {
		s.close()
	}
	c.readers.Wait()
}

// --- HTTP ---

type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
	} `json:"error"`
}

// call sends one request: token as the bearer and the project header when
// not empty, body as JSON when not nil. It returns the status, the headers
// and the raw body.
func (c *checker) call(ctx context.Context, method, path, token, origin string, header http.Header, body any) (int, http.Header, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return 0, nil, nil, err
	}
	for k, vs := range header {
		req.Header[k] = vs
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Clued-Project", c.tg.Project)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, resp.Header, raw, err
}

// callOK is call expecting want and an ok envelope; it records a failure
// under check otherwise.
func (c *checker) callOK(ctx context.Context, check, method, path string, want int, body any) (json.RawMessage, bool) {
	return c.callOKAs(ctx, check, c.tg.Token, method, path, want, body)
}

// callOKAs is callOK with token.
func (c *checker) callOKAs(ctx context.Context, check, token, method, path string, want int, body any) (json.RawMessage, bool) {
	status, _, raw, err := c.call(ctx, method, path, token, "", nil, body)
	if err != nil {
		c.fail(check, "%s %s: %v", method, path, bare(err))
		return nil, false
	}
	var env envelope
	if status != want || json.Unmarshal(raw, &env) != nil || !env.OK {
		c.fail(check, "%s %s: HTTP %d: %s", method, path, status, clip(raw))
		return nil, false
	}
	return env.Result, true
}

func (c *checker) checkCatalogue(ctx context.Context) {
	status, h, raw, err := c.call(ctx, http.MethodGet, "/api/v1/events/types", "", ForeignOrigin, nil, nil)
	if err != nil {
		c.fail("catalogue", "GET /api/v1/events/types: %v", bare(err))
		return
	}
	var env struct {
		OK     bool `json:"ok"`
		Result []struct {
			Type       string `json:"type"`
			DataSchema string `json:"dataschema"`
		} `json:"result"`
	}
	if status != http.StatusOK || json.Unmarshal(raw, &env) != nil || !env.OK {
		c.fail("catalogue", "GET /api/v1/events/types without credentials: HTTP %d: %s", status, clip(raw))
		return
	}
	if h.Get("Access-Control-Allow-Origin") != "*" {
		c.fail("cors", "GET /api/v1/events/types: Access-Control-Allow-Origin %q, want *", h.Get("Access-Control-Allow-Origin"))
	}
	const typ = events.TypePrefix + "story.created"
	schemaURL := ""
	for _, r := range env.Result {
		if r.Type == typ {
			schemaURL = r.DataSchema
		}
	}
	if schemaURL != events.SchemaBase+"story.created.json" {
		c.fail("catalogue", "the catalogue lists %s with dataschema %q", typ, schemaURL)
		return
	}
	status, h, raw, err = c.call(ctx, http.MethodGet, "/api/v1/events/schemas/v1/story.created.json", "", ForeignOrigin, nil, nil)
	var doc struct {
		ID string `json:"$id"`
	}
	switch {
	case err != nil:
		c.fail("catalogue", "GET the story.created schema: %v", bare(err))
	case status != http.StatusOK || json.Unmarshal(raw, &doc) != nil || doc.ID != schemaURL:
		c.fail("catalogue", "GET the story.created schema: HTTP %d, $id %q", status, doc.ID)
	case h.Get("Access-Control-Allow-Origin") != "*":
		c.fail("cors", "the schema route: Access-Control-Allow-Origin %q, want *", h.Get("Access-Control-Allow-Origin"))
	}
}

// mintTicket checks the preflight and mints a ticket from ForeignOrigin.
func (c *checker) mintTicket(ctx context.Context) string {
	const path = "/api/v1/events/ticket"
	pre := http.Header{
		"Access-Control-Request-Method":  {"POST"},
		"Access-Control-Request-Headers": {"authorization,x-clued-project"},
	}
	status, h, _, err := c.call(ctx, http.MethodOptions, path, "", ForeignOrigin, pre, nil)
	switch {
	case err != nil:
		c.fail("cors", "OPTIONS %s: %v", path, bare(err))
	case status/100 != 2 || h.Get("Access-Control-Allow-Origin") != "*" ||
		!strings.Contains(strings.ToLower(h.Get("Access-Control-Allow-Headers")), "authorization"):
		c.fail("cors", "OPTIONS %s: HTTP %d, allow-origin %q, allow-headers %q", path, status, h.Get("Access-Control-Allow-Origin"), h.Get("Access-Control-Allow-Headers"))
	}
	status, h, raw, err := c.call(ctx, http.MethodPost, path, c.tg.Token, ForeignOrigin, nil, nil)
	if err != nil {
		c.fail("ticket", "POST %s: %v", path, bare(err))
		return ""
	}
	var env struct {
		OK     bool `json:"ok"`
		Result struct {
			Ticket  string `json:"ticket"`
			Project string `json:"project"`
		} `json:"result"`
	}
	if status != http.StatusOK || json.Unmarshal(raw, &env) != nil || !env.OK || env.Result.Ticket == "" {
		c.fail("ticket", "POST %s from a foreign origin: HTTP %d: %s", path, status, clip(raw))
		return ""
	}
	c.addSecret(env.Result.Ticket)
	if h.Get("Access-Control-Allow-Origin") != "*" || h.Get("Access-Control-Allow-Credentials") != "" {
		c.fail("cors", "POST %s: allow-origin %q, allow-credentials %q", path, h.Get("Access-Control-Allow-Origin"), h.Get("Access-Control-Allow-Credentials"))
	}
	return env.Result.Ticket
}

func (c *checker) createStory(ctx context.Context) string {
	body := map[string]any{"frontMatter": map[string]any{
		"title": "clued events conformance", "type": "chore", "priority": "P3",
		"purpose": "Checks that the server's event transports deliver this story's events; deleted at the end of the run.",
	}, "body": map[string]any{
		"problemStatement": map[string]any{
			"statement": "A client needs proof that this server's event transports deliver what the protocol promises.",
			"issue":     "None: the conformance suite of the clued open event protocol created this story.",
			"impact":    "None: the story is deleted when the run ends.",
		},
		"steps":              []any{map[string]any{"number": "1", "name": "Delete", "description": "The suite deletes this story."}},
		"acceptanceCriteria": []any{map[string]any{"text": "The suite saw story.created and story.deleted."}},
	}}
	res, ok := c.callOK(ctx, "story", http.MethodPost, "/api/v1/stories", http.StatusCreated, body)
	if !ok {
		return ""
	}
	var doc struct {
		FrontMatter struct {
			ID string `json:"id"`
		} `json:"frontMatter"`
	}
	if json.Unmarshal(res, &doc) != nil || doc.FrontMatter.ID == "" {
		c.fail("story", "POST /api/v1/stories returned no id: %s", clip(res))
		return ""
	}
	return doc.FrontMatter.ID
}

func (c *checker) deleteStory(ctx context.Context, id string) bool {
	_, ok := c.callOK(ctx, "story", http.MethodDelete, "/api/v1/stories/"+url.PathEscape(id)+"?force=true", http.StatusOK, nil)
	return ok
}

// createSession creates a session with token (failures under check) and
// sets its title, so a session.updated follows; "" when it failed.
func (c *checker) createSession(ctx context.Context, check, token string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	id := "conformance-" + hex.EncodeToString(b[:])
	sess := map[string]any{"session_id": id, "project_slug": c.tg.Project, "cwd": "/clued-events-conformance",
		"last_seen": time.Now().UTC().Format(time.RFC3339)}
	if _, ok := c.callOKAs(ctx, check, token, http.MethodPut, "/api/v1/session/sessions", http.StatusOK, sess); !ok {
		return ""
	}
	meta := map[string]any{"fields": map[string]any{"title": "clued events conformance"}}
	if _, ok := c.callOKAs(ctx, check, token, http.MethodPost, "/api/v1/session/sessions/"+id+"/meta", http.StatusOK, meta); !ok {
		c.deleteSession(ctx, check, token, id)
		return ""
	}
	return id
}

func (c *checker) deleteSession(ctx context.Context, check, token, id string) bool {
	_, ok := c.callOKAs(ctx, check, token, http.MethodPost, "/api/v1/session/sessions/delete", http.StatusOK, map[string]any{"sessionIds": []string{id}})
	return ok
}

// checkResume opens a socket resuming from just before created and
// expects the event replayed, then stream.resumed.
func (c *checker) checkResume(ctx context.Context, created event) {
	r := c.dialWS(ctx, "resume", c.tg.Token, "", "")
	if r == nil {
		return
	}
	since := map[string]any{"epoch": created.Epoch, "seq": created.Seq - 1}
	if _, ok := r.subscribe(ctx, map[string]any{"topics": []string{"story"}, "since": since}); !ok {
		return
	}
	if _, ok := r.expectAs(ctx, "resume", "the replayed "+created.ID, func(e event) bool { return e.ID == created.ID }); !ok {
		return
	}
	r.expectAs(ctx, "resume", "stream.resumed", func(e event) bool { return e.Type == events.TypeStreamResumed })
}

// --- streams ---

// event is what Check reads of a frame.
type event struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Subject string `json:"subject"`
	Seq     int64  `json:"cluedseq"`
	Epoch   string `json:"cluedepoch"`
	Session string `json:"cluedsession"`
}

// reply is a WebSocket reply frame.
type reply struct {
	ID     string          `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
	} `json:"error"`
}

// stream is one connection under test: a WebSocket or an SSE response.
type stream struct {
	c    *checker
	name string

	mu      sync.Mutex
	seen    []event
	lastSeq int64
	notify  chan struct{}

	// WebSocket only.
	ws      *websocket.Conn
	wmu     sync.Mutex
	nextID  int
	replies chan reply

	close func()
}

func (c *checker) newStream(name string) *stream {
	s := &stream{c: c, name: name, notify: make(chan struct{}, 1), replies: make(chan reply, 16)}
	c.mu.Lock()
	c.streams = append(c.streams, s)
	c.mu.Unlock()
	return s
}

// event checks one event frame (schema, seq) and keeps it.
func (s *stream) event(raw []byte) {
	if err := events.ValidateEvent(raw); err != nil {
		s.c.fail("schema", "%s: %v: %s", s.name, err, clip(raw))
	}
	var e event
	if err := json.Unmarshal(raw, &e); err != nil {
		return
	}
	s.mu.Lock()
	if e.Seq > 0 {
		if e.Seq <= s.lastSeq {
			s.c.fail("seq", "%s: cluedseq %d after %d (%s)", s.name, e.Seq, s.lastSeq, e.Type)
		}
		s.lastSeq = e.Seq
	}
	s.seen = append(s.seen, e)
	s.mu.Unlock()
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

// find returns the first event kept that matches.
func (s *stream) find(match func(event) bool) (event, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.seen {
		if match(e) {
			return e, true
		}
	}
	return event{}, false
}

// expect waits (wait, within ctx) for an event that matches; a timeout is a
// failure under the stream's name.
func (s *stream) expect(ctx context.Context, what string, match func(event) bool) (event, bool) {
	return s.expectAs(ctx, s.name, what, match)
}

func (s *stream) expectAs(ctx context.Context, check, what string, match func(event) bool) (event, bool) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		if e, ok := s.find(match); ok {
			return e, true
		}
		select {
		case <-s.notify:
		case <-timer.C:
			s.c.fail(check, "%s: no %s within %s", s.name, what, wait)
			return event{}, false
		case <-ctx.Done():
			s.c.fail(check, "%s: no %s: %v", s.name, what, ctx.Err())
			return event{}, false
		}
	}
}

// wsURL is the WebSocket URL of /ws, with the ticket when given.
func (c *checker) wsURL(ticket string) string {
	u := c.base + "/ws"
	switch {
	case strings.HasPrefix(u, "https://"):
		u = "wss://" + strings.TrimPrefix(u, "https://")
	case strings.HasPrefix(u, "http://"):
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	if ticket != "" {
		u += "?ticket=" + url.QueryEscape(ticket)
	}
	return u
}

// dialWS opens /ws with the bearer token or the ticket, from origin when
// set, offering Subprotocol.
func (c *checker) dialWS(ctx context.Context, name, token, ticket, origin string) *stream {
	d := websocket.Dialer{HandshakeTimeout: wait, Subprotocols: []string{Subprotocol}, Proxy: http.ProxyFromEnvironment}
	if tr, ok := c.client.Transport.(*http.Transport); ok {
		d.TLSClientConfig, d.Proxy = tr.TLSClientConfig, tr.Proxy
	}
	h := http.Header{}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
		h.Set("X-Clued-Project", c.tg.Project)
	}
	if origin != "" {
		h.Set("Origin", origin)
	}
	conn, resp, err := d.DialContext(ctx, c.wsURL(ticket), h)
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		c.fail(name, "dial /ws (HTTP %d): %v", status, bare(err))
		return nil
	}
	if conn.Subprotocol() != Subprotocol {
		c.fail("subprotocol", "%s: the server chose subprotocol %q, want %q", name, conn.Subprotocol(), Subprotocol)
	}
	s := c.newStream(name)
	s.ws = conn
	s.close = func() { _ = conn.Close() }
	c.readers.Add(1)
	go func() {
		defer c.readers.Done()
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var head map[string]json.RawMessage
			if json.Unmarshal(raw, &head) != nil {
				s.c.fail("ws", "%s: a frame that is not a JSON object: %s", name, clip(raw))
				continue
			}
			if _, ce := head["specversion"]; !ce {
				var r reply
				if json.Unmarshal(raw, &r) == nil {
					select {
					case s.replies <- r:
					default:
					}
				}
				continue
			}
			s.event(raw)
		}
	}()
	return s
}

// request sends one request on the socket and waits for its reply.
func (s *stream) request(ctx context.Context, msg map[string]any) (reply, bool) {
	s.wmu.Lock()
	s.nextID++
	id := strconv.Itoa(s.nextID)
	msg["id"] = id
	_ = s.ws.SetWriteDeadline(time.Now().Add(wait))
	err := s.ws.WriteJSON(msg)
	s.wmu.Unlock()
	if err != nil {
		s.c.fail(s.name, "send %v: %v", msg["op"], err)
		return reply{}, false
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case r := <-s.replies:
			if r.ID == id {
				return r, true
			}
		case <-timer.C:
			s.c.fail(s.name, "no reply to %v within %s", msg["op"], wait)
			return reply{}, false
		case <-ctx.Done():
			s.c.fail(s.name, "no reply to %v: %v", msg["op"], ctx.Err())
			return reply{}, false
		}
	}
}

// subscribe sends a topic subscribe and checks its reply.
func (s *stream) subscribe(ctx context.Context, params map[string]any) (json.RawMessage, bool) {
	r, ok := s.request(ctx, map[string]any{"op": "subscribe", "params": params})
	if !ok {
		return nil, false
	}
	var res struct {
		Subscription string `json:"subscription"`
		Epoch        string `json:"epoch"`
	}
	if !r.OK || json.Unmarshal(r.Result, &res) != nil || res.Subscription == "" || res.Epoch == "" {
		c := "subscribe"
		if r.Error != nil {
			c = r.Error.Kind + ": " + r.Error.Message
		}
		s.c.fail(s.name, "subscribe %v refused or incomplete (%s): %s", params["topics"], c, clip(r.Result))
		return nil, false
	}
	return r.Result, true
}

// openSSE opens GET /api/v1/events for the story topic with the bearer
// token or the ticket; extra adds query parameters.
func (c *checker) openSSE(ctx context.Context, name, token, ticket, origin string, extra url.Values) *stream {
	q := url.Values{"topics": {"story"}}
	for k, vs := range extra {
		q[k] = vs
	}
	if ticket != "" {
		q.Set("ticket", ticket)
	}
	sctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(sctx, http.MethodGet, c.base+"/api/v1/events?"+q.Encode(), nil)
	if err != nil {
		cancel()
		c.fail(name, "GET /api/v1/events: cannot build the request (bad base URL)")
		return nil
	}
	req.Header.Set("Accept", "text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Clued-Project", c.tg.Project)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		cancel()
		c.fail(name, "GET /api/v1/events: %v", bare(err))
		return nil
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		cancel()
		c.fail(name, "GET /api/v1/events: HTTP %d %q: %s", resp.StatusCode, resp.Header.Get("Content-Type"), clip(raw))
		return nil
	}
	if ticket != "" && resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		c.fail("cors", "%s: Access-Control-Allow-Origin %q, want *", name, resp.Header.Get("Access-Control-Allow-Origin"))
	}
	s := c.newStream(name)
	s.close = func() { cancel(); resp.Body.Close() }
	c.readers.Add(1)
	go func() {
		defer c.readers.Done()
		rd := eventstream.NewSSEReader(resp.Body)
		first := true
		for {
			f, err := rd.Next()
			if err != nil {
				if !errors.Is(err, io.EOF) && sctx.Err() == nil {
					c.fail(name, "reading the stream: %v", bare(err))
				}
				return
			}
			if first {
				first = false
				if f.Event != "ready" {
					c.fail(name, "the first frame is %q, want ready", f.Event)
				}
				continue
			}
			s.event([]byte(f.Data))
			var e event
			if json.Unmarshal([]byte(f.Data), &e) != nil {
				continue
			}
			want := ""
			if e.Seq > 0 {
				want = events.Position{Epoch: e.Epoch, Seq: e.Seq}.String()
			}
			if f.ID != want || f.Event != e.Type {
				c.fail("sse", "%s: frame event %q id %q for %s cluedseq %d (want id %q)", name, f.Event, f.ID, e.Type, e.Seq, want)
			}
		}
	}()
	return s
}

// clip shortens a body for a failure's detail.
func clip(b []byte) string {
	const max = 300
	if len(b) > max {
		return string(b[:max]) + "…"
	}
	return string(b)
}
