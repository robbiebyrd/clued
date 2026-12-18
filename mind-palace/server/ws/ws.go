// Package ws exposes the plan and story services over WebSockets. A client
// sends JSON requests and receives responses plus, once subscribed, a stream
// of document events.
//
// Request:  {"id": "1", "kind": "story", "op": "get", "params": {"story": "0002-a3f"}}
// Response: {"id": "1", "ok": true, "result": …, "warning"?: …}
//
//	{"id": "1", "ok": false, "error": {"kind": …, "message": …, "problems": […]}}
//
// kind selects the service ("plan" by default, or "story").
//
// Subscriptions (not service operations, handled by the socket itself):
//
//	{"op": "subscribe"}                                             every document of every kind
//	{"op": "subscribe", "kind": "story"}                             every story
//	{"op": "subscribe", "kind": "plan", "params": {"ids": ["0002-a3f"]}}  add plans
//	{"op": "unsubscribe", "params": {"ids": ["0002-a3f"]}}          drop documents
//	{"op": "unsubscribe"}                                           stop everything
//	{"op": "ping"}
//
// params.plans and params.stories are shortcuts for kind + ids.
//
// Events: {"event": "story.updated", "kind": "story", "documentId": "0002-a3f", "document": {…}, "operation": "setStatus", "at": "…"}
//
// Topic mode (the open event protocol, see topics.go): a subscribe whose
// params carry a non-empty "topics" opens (on the first one) an events.Stream
// on Options.Hub and delivers CloudEvents instead of the legacy frames:
//
//	{"op": "subscribe", "params": {"topics": ["story"], "types"?, "subjects"?, "scope"?, "projects"?, "since"?}}
//	{"op": "unsubscribe", "params": {"subscription": "s1"}}
//
// The legacy subscribe above is unchanged and may be used on the same socket.
//
// A socket built with a nil palace (the session daemon's) serves topic mode
// only: service operations and the legacy subscribe answer ok:false with
// kind "unavailable".
package ws

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/ops"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream"
	"github.com/robbiebyrd/clued/mind-palace/server/httpapi"
	"github.com/robbiebyrd/clued/mind-palace/service"
)

// Request is an inbound frame.
type Request struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Kind   string          `json:"kind,omitempty"`
	Op     string          `json:"op"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Response is an outbound reply frame.
type Response struct {
	ID      json.RawMessage `json:"id,omitempty"`
	Kind    string          `json:"kind,omitempty"`
	Op      string          `json:"op,omitempty"`
	OK      bool            `json:"ok"`
	Result  any             `json:"result,omitempty"`
	Warning *service.Error  `json:"warning,omitempty"`
	Error   *service.Error  `json:"error,omitempty"`
}

type subscribeParams struct {
	Kind    string   `json:"kind,omitempty"`
	IDs     []string `json:"ids,omitempty"`
	Plans   []string `json:"plans,omitempty"`
	Stories []string `json:"stories,omitempty"`

	// Topic mode.
	Topics       []string         `json:"topics,omitempty"`
	Types        []string         `json:"types,omitempty"`
	Subjects     []string         `json:"subjects,omitempty"`
	Scope        string           `json:"scope,omitempty"`
	Projects     []string         `json:"projects,omitempty"`
	Since        *events.Position `json:"since,omitempty"`
	Subscription string           `json:"subscription,omitempty"`
}

// Options configures the socket handler.
type Options struct {
	// CheckOrigin decides whether a browser origin may connect. nil allows
	// any origin for a request authenticated by an event ticket
	// (auth.Ticketed: a ticket is not an ambient credential), else
	// same-host and non-browser clients only.
	CheckOrigin func(r *http.Request) bool
	// WriteTimeout bounds each write (default 10s).
	WriteTimeout time.Duration
	// Hub, when set, enables topic mode (subscribe with "topics"). Without
	// it such a subscribe is refused as BadRequest.
	Hub events.Hub
	// Resolver names the viewer of a connection and resolves the shared
	// projects of an account-scope subscription (nil: eventstream.Default).
	Resolver eventstream.Resolver
	// Recheck is how often a stream's token is checked again (default
	// eventstream.DefaultRecheck, 60s): a topic stream's shared projects and
	// token (eventstream.Recheck), and, once the connection made a legacy
	// subscribe, its token and project (eventstream.Follow: revoked, or no
	// longer allowed the connection's project, ends the connection with
	// the close frame a topic stream's end sends). It also bounds how long
	// the token check of an operation is reused (checkToken, at most 1 s).
	Recheck time.Duration
}

// Handler returns the WebSocket handler over one palace.
func Handler(palace *service.Palace, regs ops.Registries, opts *Options) http.Handler {
	return ResolvingHandler(httpapi.Fixed(palace), regs, opts)
}

// ResolvingHandler returns the WebSocket handler over the palace resolve
// picks for each connection. The palace is resolved before the upgrade, so
// a failure answers the handshake with the httpapi envelope (see
// httpapi.WriteResolveError) and opens no socket; operations and
// subscriptions then stay on that palace (and its event bus) for the life
// of the connection.
func ResolvingHandler(resolve httpapi.Resolver, regs ops.Registries, opts *Options) http.Handler {
	if opts == nil {
		opts = &Options{}
	}
	if opts.WriteTimeout == 0 {
		opts.WriteTimeout = 10 * time.Second
	}
	if opts.Resolver == nil {
		opts.Resolver = eventstream.Default{}
	}
	if opts.Recheck <= 0 {
		opts.Recheck = eventstream.DefaultRecheck
	}
	up := websocket.Upgrader{ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10, CheckOrigin: opts.CheckOrigin,
		Subprotocols: []string{Subprotocol}}
	if up.CheckOrigin == nil {
		up.CheckOrigin = ticketOrSameHost
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		palace, err := resolve(r)
		if err != nil {
			httpapi.WriteResolveError(w, err)
			return
		}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		conn := &conn{c: c, r: r, palace: palace, regs: regs, out: make(chan any, 256), opts: opts,
			replies: make(chan any, 256), evt: make(chan events.CloudEvent), dead: make(chan struct{})}
		conn.serve(r.Context())
	})
}

// ticketOrSameHost is the default origin rule: any origin with a ticket,
// else sameHost.
func ticketOrSameHost(r *http.Request) bool {
	return auth.Ticketed(r.Context()) || sameHost(r)
}

func sameHost(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	return websocket.IsWebSocketUpgrade(r) && equalHost(origin, r.Host)
}

func equalHost(origin, host string) bool {
	for _, scheme := range []string{"http://", "https://", "ws://", "wss://"} {
		if origin == scheme+host {
			return true
		}
	}
	return false
}

type conn struct {
	c      *websocket.Conn
	r      *http.Request
	palace *service.Palace
	regs   ops.Registries
	opts   *Options
	out    chan any // legacy events: dropped when full

	// replies carries every response; the reader blocks when it is full
	// (never dropped). evt carries the topic stream's events from pump to
	// writer. dead is closed when the writer has stopped.
	replies chan any
	evt     chan events.CloudEvent
	dead    chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc

	topics topicState

	mu      sync.Mutex
	sub     *events.Subscription
	subKind string
	all     bool
	ids     []string
	// follower rechecks the connection's token (nil without a Refresher:
	// mind-palace serve); made when the connection starts, so its
	// starting namespace is the one the palace was resolved under. follow:
	// its Run, the legacy stream's recheck, was started.
	follower *eventstream.Follower
	follow   bool

	// ended makes endStream send one close frame.
	ended sync.Once

	// The last Live token check of an operation (checkToken), reused
	// until opUntil; touched by the reader goroutine only.
	opPrincipal auth.Principal
	opUntil     time.Time
	// closeReason, when set by checkToken, closes the socket after the
	// reply with this reason: "token revoked" (the token is gone), or
	// "event stream closed" (refused for the socket's project while a
	// legacy stream is open, as its own recheck would). Reader goroutine
	// only.
	closeReason string
}

// maxOpCheckAge is the longest a token check is reused for the operations
// of one socket (at most Options.Recheck), so a busy socket does not look
// the token up on every frame.
const maxOpCheckAge = time.Second

// closeAfterReply, queued as a reply, makes the writer end the connection
// once the replies before it are written: the close frame of endStream
// with reason.
type closeAfterReply struct{ reason string }

// checkToken looks again at the connection's token before an operation
// (a service operation or a subscribe) on the clued server, through the
// connection's Follower (the R40 refresh and the resolver's viewer). It
// returns ctx carrying the principal as the token stands now (nil only
// when the token is gone) and, when the operation on the connection's
// project must not run, the error to answer it with:
//   - a token that is gone: unauthorized, and the socket closes after the
//     reply ("token revoked");
//   - one no longer allowed the connection's project (or whose namespace
//     moved): forbidden; an open legacy stream (which reads that project)
//     ends after the reply, as its own recheck would end it;
//   - a check that failed otherwise: StorageError.
//
// A Live check is reused for up to maxOpCheckAge (at most the recheck
// period). Without a Follower (mind-palace serve) ctx is returned as it is.
func (cn *conn) checkToken(ctx context.Context) (context.Context, *service.Error) {
	if cn.follower == nil {
		return ctx, nil
	}
	if time.Now().Before(cn.opUntil) {
		return auth.WithPrincipal(ctx, cn.opPrincipal), nil
	}
	next, verdict := cn.follower.Check()
	var opCtx context.Context
	if next != nil {
		opCtx = ctx
		if p, ok := auth.FromContext(next); ok {
			opCtx = auth.WithPrincipal(ctx, p)
			if verdict == eventstream.Live {
				cn.opPrincipal = p
				cn.opUntil = time.Now().Add(min(maxOpCheckAge, cn.opts.Recheck))
			}
		}
	}
	switch verdict {
	case eventstream.Live:
		return opCtx, nil
	case eventstream.Gone:
		cn.closeReason = "token revoked"
		return nil, &service.Error{Kind: kindUnauthorized, Message: "the token of this connection was revoked or has expired; the connection closes"}
	case eventstream.Refused:
		cn.mu.Lock()
		legacy := cn.follow && cn.sub != nil
		cn.mu.Unlock()
		if legacy {
			cn.closeReason = "event stream closed"
		}
		return opCtx, &service.Error{Kind: kindForbidden, Message: "the token of this connection no longer allows its project"}
	}
	return opCtx, &service.Error{Kind: service.KindStorage, Message: "the token of this connection could not be checked; try again"}
}

func (cn *conn) serve(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	cn.ctx, cn.cancel = ctx, cancel
	defer cancel()
	cn.follower = eventstream.NewFollower(cn.r.WithContext(ctx), cn.opts.Resolver)
	defer cn.c.Close()
	defer cn.unsubscribeAll()
	defer cn.closeTopics()

	go cn.writer(ctx)
	cn.c.SetReadLimit(16 << 20)
	for {
		_, data, err := cn.c.ReadMessage()
		if err != nil {
			return
		}
		var req Request
		if err := json.Unmarshal(data, &req); err != nil {
			cn.reply(Response{OK: false, Error: &service.Error{Kind: service.KindBadRequest, Message: "invalid frame: " + err.Error()}})
			continue
		}
		cn.reply(cn.handle(ctx, req))
		if cn.closeReason != "" {
			// The writer closes the socket once the reply is out; the
			// read then fails and serve returns.
			cn.reply(closeAfterReply{reason: cn.closeReason})
		}
	}
}

func (cn *conn) handle(ctx context.Context, req Request) Response {
	resp := Response{ID: req.ID, Op: req.Op, Kind: req.Kind}
	switch req.Op {
	case "ping":
		resp.OK, resp.Result = true, "pong"
		return resp
	case "subscribe", "unsubscribe":
		var p subscribeParams
		if len(req.Params) > 0 {
			if err := json.Unmarshal(req.Params, &p); err != nil {
				msg := "params must be {\"kind\"?: ..., \"ids\"?: [...]}"
				if topicKeys(req.Params) {
					msg = "params must be {\"topics\": [...], \"types\"?, \"subjects\"?, \"scope\"?, \"projects\"?, \"since\"?: {\"epoch\", \"seq\"} or \"<epoch>:<seq>\"} (unsubscribe: {\"subscription\"}): " + err.Error()
				}
				resp.Error = &service.Error{Kind: service.KindBadRequest, Message: msg}
				return resp
			}
		}
		if req.Op == "subscribe" && len(p.Topics) > 0 {
			// A topic subscription answers for its own projects
			// (Authorize, Recheck) as the token stands now: only a token
			// that is gone refuses it here; a refused or unchecked own
			// project does not, but the subscription is authorized as
			// the refreshed principal, so it gets none of a lost project.
			opCtx, refusal := cn.checkToken(ctx)
			if opCtx == nil {
				resp.Error = refusal
				return resp
			}
			return cn.topicSubscribe(opCtx, resp, p)
		}
		if req.Op == "unsubscribe" && p.Subscription != "" {
			return cn.topicUnsubscribe(resp, p.Subscription)
		}
		if req.Op == "subscribe" && cn.palace == nil {
			resp.Error = unavailable()
			return resp
		}
		if p.Kind == "" {
			p.Kind = req.Kind
		}
		filter, err := toFilter(p)
		if err != nil {
			resp.Error = service.AsError(err)
			return resp
		}
		if req.Op == "subscribe" {
			// A legacy subscription reads the connection's project.
			opCtx, refusal := cn.checkToken(ctx)
			if refusal != nil {
				resp.Error = refusal
				return resp
			}
			ctx = opCtx
		}
		var state subState
		if req.Op == "subscribe" {
			state, err = cn.subscribe(ctx, filter)
		} else {
			state = cn.unsubscribe(filter.IDs)
		}
		if err != nil {
			resp.Error = service.AsError(err)
			return resp
		}
		resp.OK, resp.Result = true, state
		return resp
	}
	if cn.palace == nil {
		resp.Error = unavailable()
		return resp
	}
	// A connection opened with an event ticket carries events only: the
	// ticket is not the bearer token, and any origin may hold one.
	if auth.Ticketed(cn.r.Context()) {
		resp.Error = &service.Error{Kind: kindForbidden, Message: "a ticketed connection carries events only (ping, subscribe, unsubscribe); use the bearer token for operations"}
		return resp
	}
	// Every operation runs as the token stands now, on the clued server.
	ctx, refusal := cn.checkToken(ctx)
	if refusal != nil {
		resp.Error = refusal
		return resp
	}
	k := req.Kind
	if k == "" {
		k = kind.Plan
	}
	reg, err := cn.regs.Get(k)
	if err != nil {
		resp.Error = service.AsError(err)
		return resp
	}
	svc, _ := cn.palace.Service(k)
	resp.Kind = svc.Kind().Name
	res, err := reg.Invoke(ctx, svc, req.Op, req.Params)
	if err != nil {
		resp.Error = service.AsError(err)
		return resp
	}
	resp.OK, resp.Result, resp.Warning = true, res.Value, res.Warning
	return resp
}

// unavailable is the reply error of a service operation or legacy
// subscribe on a socket with no palace.
func unavailable() *service.Error {
	return &service.Error{Kind: KindUnavailable, Message: "this socket serves events only (subscribe with topics); plans and stories are served by mind-palace serve or the clued server"}
}

// toFilter turns subscribe parameters into an event filter.
func toFilter(p subscribeParams) (events.Filter, error) {
	f := events.Filter{}
	if p.Kind != "" {
		k, ok := kind.Get(p.Kind)
		if !ok {
			return f, &service.Error{Kind: service.KindBadRequest, Message: fmt.Sprintf("unknown document kind %q (known: %s)", p.Kind, strings.Join(kind.Names(), ", "))}
		}
		f.Kind = k.Name
	}
	if len(p.IDs) > 0 {
		f.IDs = append(f.IDs, p.IDs...)
	}
	for _, shortcut := range []struct {
		kind string
		ids  []string
	}{{kind.Plan, p.Plans}, {kind.Story, p.Stories}} {
		if len(shortcut.ids) == 0 {
			continue
		}
		if f.Kind != "" && f.Kind != shortcut.kind {
			return f, &service.Error{Kind: service.KindBadRequest, Message: "a subscription covers one kind; use ids with kind, or plans/stories alone"}
		}
		f.Kind = shortcut.kind
		f.IDs = append(f.IDs, shortcut.ids...)
	}
	return f, nil
}

type subState struct {
	Subscribed bool     `json:"subscribed"`
	Kind       string   `json:"kind,omitempty"`
	All        bool     `json:"all"`
	IDs        []string `json:"ids"`
}

func (cn *conn) state() subState {
	ids := cn.ids
	if ids == nil {
		ids = []string{}
	}
	return subState{Subscribed: cn.sub != nil, Kind: cn.subKind, All: cn.all, IDs: ids}
}

func (cn *conn) subscribe(ctx context.Context, f events.Filter) (subState, error) {
	cn.mu.Lock()
	defer cn.mu.Unlock()
	if cn.sub == nil {
		cn.sub = cn.palace.Bus().Subscribe(f, 256)
		cn.subKind = f.Kind
		cn.all = len(f.IDs) == 0
		cn.ids = appendUnique(nil, f.IDs...)
		go cn.forward(ctx, cn.sub)
		if !cn.follow && cn.follower != nil {
			// The token behind a legacy stream is rechecked as a topic
			// stream's is: revoked, or no longer allowed the connection's
			// project, ends the connection.
			cn.follow = true
			go cn.follower.Run(cn.ctx, cn.opts.Recheck, cn.endStream)
		}
		return cn.state(), nil
	}
	if f.Kind != "" && f.Kind != cn.subKind {
		return cn.state(), &service.Error{Kind: service.KindBadRequest, Message: fmt.Sprintf("already subscribed to %s events; unsubscribe first to switch kind", kindLabel(cn.subKind))}
	}
	if len(f.IDs) == 0 {
		cn.all = true
		cn.sub.SetFilter(nil)
		cn.ids = nil
		return cn.state(), nil
	}
	if cn.all {
		return cn.state(), nil
	}
	cn.sub.Add(f.IDs...)
	cn.ids = appendUnique(cn.ids, f.IDs...)
	return cn.state(), nil
}

func kindLabel(k string) string {
	if k == "" {
		return "all"
	}
	return k
}

func (cn *conn) unsubscribe(ids []string) subState {
	cn.mu.Lock()
	defer cn.mu.Unlock()
	if cn.sub == nil {
		return cn.state()
	}
	if len(ids) == 0 || cn.all {
		cn.sub.Close()
		cn.sub, cn.all, cn.ids, cn.subKind = nil, false, nil, ""
		return cn.state()
	}
	cn.sub.Remove(ids...)
	cn.ids = removeAll(cn.ids, ids...)
	if len(cn.ids) == 0 {
		cn.sub.Close()
		cn.sub, cn.subKind = nil, ""
	}
	return cn.state()
}

func (cn *conn) unsubscribeAll() {
	cn.mu.Lock()
	defer cn.mu.Unlock()
	if cn.sub != nil {
		cn.sub.Close()
		cn.sub = nil
	}
	cn.ids = nil
}

func appendUnique(list []string, items ...string) []string {
	seen := map[string]bool{}
	for _, x := range list {
		seen[x] = true
	}
	for _, x := range items {
		if !seen[x] {
			seen[x] = true
			list = append(list, x)
		}
	}
	return list
}

func removeAll(list []string, items ...string) []string {
	drop := map[string]bool{}
	for _, x := range items {
		drop[x] = true
	}
	var out []string
	for _, x := range list {
		if !drop[x] {
			out = append(out, x)
		}
	}
	return out
}

func (cn *conn) forward(ctx context.Context, sub *events.Subscription) {
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-sub.C:
			if !ok {
				return
			}
			cn.send(e)
		}
	}
}

func (cn *conn) send(v any) {
	select {
	case cn.out <- v:
	default:
		// Drop rather than block the reader when the client is not keeping up.
	}
}

// reply queues a response for the writer, waiting for room: a response is
// never dropped. It gives up only when the connection is ending.
func (cn *conn) reply(v any) {
	select {
	case cn.replies <- v:
	case <-cn.dead:
	case <-cn.ctx.Done():
	}
}

// writer is the only goroutine that writes data frames. Replies come first,
// then legacy events and topic events; when it stops (write error or the
// connection ending) it closes the socket, which fails the reader.
func (cn *conn) writer(ctx context.Context) {
	defer close(cn.dead)
	defer cn.cancel()
	defer cn.c.Close()
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	write := func(v any) bool {
		cn.c.SetWriteDeadline(time.Now().Add(cn.opts.WriteTimeout))
		return cn.c.WriteJSON(v) == nil
	}
	for {
		select {
		case v := <-cn.replies:
			if c, ok := v.(closeAfterReply); ok {
				cn.endWith(c.reason)
				return
			}
			if !write(v) {
				return
			}
			continue
		default:
		}
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			cn.c.SetWriteDeadline(time.Now().Add(cn.opts.WriteTimeout))
			if err := cn.c.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case v := <-cn.replies:
			if c, ok := v.(closeAfterReply); ok {
				cn.endWith(c.reason)
				return
			}
			if !write(v) {
				return
			}
		case v := <-cn.out:
			if !write(v) {
				return
			}
		case e := <-cn.evt:
			if !write(e) {
				return
			}
		}
	}
}

// topicKeys reports whether params is an object with a topic-mode key, so a
// decode failure is explained in topic-mode terms; any other failure keeps
// the legacy message.
func topicKeys(params json.RawMessage) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(params, &m) != nil {
		return false
	}
	for _, k := range []string{"topics", "since", "subscription"} {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}
