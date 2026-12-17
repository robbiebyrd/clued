package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/ops"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

const guard = 10 * time.Second

// tframe is any frame of either protocol.
type tframe struct {
	frame
	SpecVersion string          `json:"specversion"`
	Type        string          `json:"type"`
	Subject     string          `json:"subject"`
	Data        json.RawMessage `json:"data"`
}

type env struct {
	c      *websocket.Conn
	palace *service.Palace
	hub    events.Hub
	url    string
}

func dialHub(t *testing.T, opts Options) *env {
	t.Helper()
	palace, err := service.NewPalace(config.Default(), memstore.New(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	hub := events.NewHub(events.HubOptions{Epoch: "ep", SingleTenant: true})
	stop := events.Bridge(palace.Bus(), hub, events.Route{})
	t.Cleanup(stop)
	opts.Hub = hub
	ts := httptest.NewServer(Handler(palace, ops.All(), &opts))
	t.Cleanup(ts.Close)
	e := &env{palace: palace, hub: hub, url: "ws" + strings.TrimPrefix(ts.URL, "http")}
	e.c = e.dial(t, nil)
	return e
}

func (e *env) dial(t *testing.T, protos []string) *websocket.Conn {
	t.Helper()
	d := websocket.Dialer{Subprotocols: protos}
	c, _, err := d.Dial(e.url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func trecv(t *testing.T, c *websocket.Conn) tframe {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(guard))
	_, data, err := c.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var f tframe
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("bad frame %s: %v", data, err)
	}
	return f
}

// await reads frames until match accepts one, and returns it.
func await(t *testing.T, c *websocket.Conn, what string, match func(tframe) bool) tframe {
	t.Helper()
	for {
		f := trecv(t, c)
		if match(f) {
			return f
		}
	}
}

func replyTo(id string) func(tframe) bool {
	return func(f tframe) bool { return string(f.ID) == id }
}

func createStory(t *testing.T, c *websocket.Conn, id string) {
	t.Helper()
	input, err := os.ReadFile("../../testdata/create-story.json")
	if err != nil {
		t.Fatal(err)
	}
	send(t, c, `{"id":`+id+`,"kind":"story","op":"create","params":{"input":`+string(input)+`}}`)
}

type subResult struct {
	Subscription string   `json:"subscription"`
	Epoch        string   `json:"epoch"`
	Seq          int64    `json:"seq"`
	Topics       []string `json:"topics"`
	Scope        string   `json:"scope"`
}

func TestTopicSubscribeReceivesCloudEvents(t *testing.T) {
	e := dialHub(t, Options{})
	send(t, e.c, `{"id":1,"op":"subscribe","params":{"topics":["story"]}}`)
	createStory(t, e.c, "2")
	var gotReply, gotEvent bool
	for !(gotReply && gotEvent) {
		f := trecv(t, e.c)
		switch {
		case string(f.ID) == "1":
			if f.OK == nil || !*f.OK {
				t.Fatalf("subscribe: %+v", f)
			}
			var r subResult
			if err := json.Unmarshal(f.Result, &r); err != nil {
				t.Fatal(err)
			}
			if r.Subscription != "s1" || r.Epoch != "ep" || len(r.Topics) != 1 || r.Topics[0] != "story" || r.Scope != "project" {
				t.Errorf("subscribe result: %+v", r)
			}
			gotReply = true
		case f.SpecVersion == "1.0" && f.Type == "cloud.clued.story.created":
			gotEvent = true
		}
	}
}

func TestLegacyFramesUnchanged(t *testing.T) {
	e := dialHub(t, Options{})
	send(t, e.c, `{"id":1,"op":"subscribe"}`)
	if f := trecv(t, e.c); string(f.Result) != `{"subscribed":true,"all":true,"ids":[]}` {
		t.Fatalf("legacy subscribe: %s", f.Result)
	}
	if _, err := e.palace.Stories().Create(context.Background(), mustRead(t, "../../testdata/create-story.json"), ""); err != nil {
		t.Fatal(err)
	}
	f := await(t, e.c, "event", func(f tframe) bool { return f.Event != "" })
	if f.SpecVersion != "" || f.Event != "story.created" {
		t.Errorf("legacy event: %+v", f)
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTopicResumeOverSocket(t *testing.T) {
	e := dialHub(t, Options{})
	if _, err := e.palace.Stories().Create(context.Background(), mustRead(t, "../../testdata/create-story.json"), ""); err != nil {
		t.Fatal(err)
	}
	// Wait until the hub holds the event, so the resume has something to replay.
	for stop := time.Now().Add(guard); e.hub.Stats().Published < 1; time.Sleep(time.Millisecond) {
		if time.Now().After(stop) {
			t.Fatal("the hub never received the event")
		}
	}
	send(t, e.c, `{"id":1,"op":"subscribe","params":{"topics":["story"],"since":{"epoch":"ep","seq":0}}}`)
	var replayed, resumed bool
	for !(replayed && resumed) {
		f := trecv(t, e.c)
		switch {
		case f.Type == "cloud.clued.story.created":
			replayed = true
		case f.Type == "cloud.clued.stream.resumed":
			if !replayed {
				t.Error("stream.resumed before the replayed event")
			}
			resumed = true
		}
	}
	// since as the "<epoch>:<seq>" string is accepted too.
	send(t, e.c, `{"id":2,"op":"subscribe","params":{"topics":["plan"],"since":"ep:0"}}`)
	f := await(t, e.c, "reply", replyTo("2"))
	if f.OK == nil || !*f.OK {
		t.Errorf("string since: %+v", f)
	}
}

func TestUnsubscribeBySubscription(t *testing.T) {
	e := dialHub(t, Options{})
	send(t, e.c, `{"id":1,"op":"subscribe","params":{"topics":["story"]}}`)
	trecv(t, e.c)
	send(t, e.c, `{"id":2,"op":"subscribe","params":{"topics":["plan"]}}`)
	var r2 subResult
	f := trecv(t, e.c)
	json.Unmarshal(f.Result, &r2)
	if r2.Subscription != "s2" {
		t.Fatalf("second subscription: %s", f.Result)
	}
	send(t, e.c, `{"id":3,"op":"unsubscribe","params":{"subscription":"s1"}}`)
	if f := trecv(t, e.c); f.OK == nil || !*f.OK {
		t.Fatalf("unsubscribe: %+v", f)
	}
	send(t, e.c, `{"id":4,"op":"unsubscribe","params":{"subscription":"s1"}}`)
	if f := trecv(t, e.c); f.Error == nil || f.Error.Kind != service.KindNotFound {
		t.Errorf("unsubscribe again: %+v", f)
	}
	ctx := context.Background()
	if _, err := e.palace.Stories().Create(ctx, mustRead(t, "../../testdata/create-story.json"), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.palace.Plans().Create(ctx, mustRead(t, "../../testdata/create-dsgn.json"), ""); err != nil {
		t.Fatal(err)
	}
	f = await(t, e.c, "plan event", func(f tframe) bool { return f.SpecVersion == "1.0" })
	if f.Type != "cloud.clued.plan.created" {
		t.Errorf("first event after unsubscribing the story topic: %s", f.Type)
	}
}

func TestSubprotocolEchoed(t *testing.T) {
	e := dialHub(t, Options{})
	c := e.dial(t, []string{"clued.events.v1"})
	if got := c.Subprotocol(); got != "clued.events.v1" {
		t.Errorf("subprotocol = %q", got)
	}
}

func TestRepliesNeverDropped(t *testing.T) {
	e := dialHub(t, Options{})
	send(t, e.c, `{"id":0,"op":"subscribe","params":{"topics":["story"]}}`)
	trecv(t, e.c)
	for i := range 1000 {
		ev, err := events.Build(events.Spec{Type: "cloud.clued.story.updated", Route: events.Route{}, Subject: fmt.Sprintf("s%d", i), At: time.Unix(0, 0), Data: map[string]any{"i": i}})
		if err != nil {
			t.Fatal(err)
		}
		e.hub.Publish(ev)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 50 {
			if err := e.c.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf(`{"id":%d,"op":"ping"}`, 100+i))); err != nil {
				return
			}
		}
	}()
	pongs := 0
	for pongs < 50 {
		f := trecv(t, e.c)
		if f.Op == "ping" && f.OK != nil && *f.OK {
			pongs++
		}
	}
	<-done
}

func TestUnknownTopicRejected(t *testing.T) {
	e := dialHub(t, Options{})
	send(t, e.c, `{"id":1,"op":"subscribe","params":{"topics":["nope"]}}`)
	f := trecv(t, e.c)
	if f.OK == nil || *f.OK || f.Error == nil || f.Error.Kind != service.KindBadRequest {
		t.Errorf("unknown topic: %+v", f)
	}
	send(t, e.c, `{"id":2,"op":"subscribe","params":{"topics":["story"],"since":"garbage"}}`)
	if f := trecv(t, e.c); f.Error == nil || f.Error.Kind != service.KindBadRequest {
		t.Errorf("bad since: %+v", f)
	}
	send(t, e.c, `{"id":3,"op":"subscribe","params":{"topics":["story"],"scope":"galaxy"}}`)
	if f := trecv(t, e.c); f.Error == nil || f.Error.Kind != service.KindBadRequest {
		t.Errorf("bad scope: %+v", f)
	}
}

func TestSubscriptionCap(t *testing.T) {
	e := dialHub(t, Options{})
	for i := 1; i <= maxTopicSubs; i++ {
		send(t, e.c, fmt.Sprintf(`{"id":%d,"op":"subscribe","params":{"topics":["story"]}}`, i))
		if f := trecv(t, e.c); f.OK == nil || !*f.OK {
			t.Fatalf("subscribe %d: %+v", i, f)
		}
	}
	send(t, e.c, `{"id":99,"op":"subscribe","params":{"topics":["story"]}}`)
	if f := trecv(t, e.c); f.OK == nil || *f.OK || f.Error == nil || f.Error.Kind != service.KindBadRequest {
		t.Errorf("subscribe past the cap: %+v", f)
	}
	// Removing one makes room again.
	send(t, e.c, `{"id":100,"op":"unsubscribe","params":{"subscription":"s1"}}`)
	trecv(t, e.c)
	send(t, e.c, `{"id":101,"op":"subscribe","params":{"topics":["story"]}}`)
	if f := trecv(t, e.c); f.OK == nil || !*f.OK {
		t.Errorf("subscribe after unsubscribe: %+v", f)
	}
}

func TestAccountScopeProjectsForbiddenWithoutResolver(t *testing.T) {
	e := dialHub(t, Options{})
	send(t, e.c, `{"id":1,"op":"subscribe","params":{"topics":["story"],"scope":"account","projects":["github.com__o__r"]}}`)
	f := trecv(t, e.c)
	if f.OK == nil || *f.OK || f.Error == nil || f.Error.Kind != "forbidden" {
		t.Errorf("account projects: %+v", f)
	}
	send(t, e.c, `{"id":2,"op":"subscribe","params":{"topics":["story"],"scope":"account"}}`)
	if f := trecv(t, e.c); f.OK == nil || !*f.OK {
		t.Errorf("account scope without projects: %+v", f)
	}
}

type flipRes struct {
	eventstream.Default
	denied atomic.Bool
}

func (f *flipRes) Shared(_ context.Context, ps []string) (map[string]string, error) {
	if f.denied.Load() {
		return nil, eventstream.ErrForbidden
	}
	out := map[string]string{}
	for _, p := range ps {
		out[p] = "ns-" + p
	}
	return out, nil
}

func TestAccountScopeRecheckRevokes(t *testing.T) {
	res := &flipRes{}
	e := dialHub(t, Options{Resolver: res, Recheck: time.Millisecond})
	send(t, e.c, `{"id":1,"op":"subscribe","params":{"topics":["story"],"scope":"account","projects":["px"]}}`)
	if f := trecv(t, e.c); f.OK == nil || !*f.OK {
		t.Fatalf("subscribe: %+v", f)
	}
	res.denied.Store(true)
	f := await(t, e.c, "revoked", func(f tframe) bool { return f.Type == "cloud.clued.stream.revoked" })
	if f.Subject != "px" {
		t.Errorf("revoked subject %q", f.Subject)
	}
}

func TestTopicSubscribeWithoutHub(t *testing.T) {
	c, _ := dial(t)
	send(t, c, `{"id":1,"op":"subscribe","params":{"topics":["story"]}}`)
	if f := recv(t, c); f.Error == nil || f.Error.Kind != service.KindBadRequest {
		t.Errorf("no hub: %+v", f)
	}
}

func TestViewerErrorRefusesSubscribe(t *testing.T) {
	bad := eventstream.ViewerFunc(func(*http.Request) (events.Viewer, error) { return events.Viewer{}, fmt.Errorf("no account") })
	e := dialHub(t, Options{Resolver: bad})
	send(t, e.c, `{"id":1,"op":"subscribe","params":{"topics":["story"]}}`)
	if f := trecv(t, e.c); f.Error == nil || f.Error.Kind != "forbidden" {
		t.Errorf("viewer error: %+v", f)
	}
	send(t, e.c, `{"id":2,"op":"ping"}`)
	if f := trecv(t, e.c); f.OK == nil || !*f.OK {
		t.Errorf("ping after: %+v", f)
	}
}

// capHub captures the streams a handler opens.
type capHub struct {
	events.Hub
	streams chan *events.Stream
}

func (h capHub) Open(v events.Viewer) (*events.Stream, error) {
	s, err := h.Hub.Open(v)
	if err == nil {
		h.streams <- s
	}
	return s, err
}

func TestClosedStreamEndsConnectionWith1013(t *testing.T) {
	palace, err := service.NewPalace(config.Default(), memstore.New(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	h := capHub{Hub: events.NewHub(events.HubOptions{Epoch: "ep", SingleTenant: true}), streams: make(chan *events.Stream, 1)}
	ts := httptest.NewServer(Handler(palace, ops.All(), &Options{Hub: h}))
	t.Cleanup(ts.Close)
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	send(t, c, `{"id":1,"op":"subscribe","params":{"topics":["story"]}}`)
	trecv(t, c)
	(<-h.streams).Close() // as the hub does to a reader too far behind
	c.SetReadDeadline(time.Now().Add(guard))
	for {
		if _, _, err := c.ReadMessage(); err != nil {
			var ce *websocket.CloseError
			if !errors.As(err, &ce) || ce.Code != websocket.CloseTryAgainLater {
				t.Fatalf("read error %v, want close 1013", err)
			}
			return
		}
	}
}

type countRes struct {
	eventstream.Default
	shared atomic.Int32
}

func (r *countRes) Shared(ctx context.Context, ps []string) (map[string]string, error) {
	r.shared.Add(1)
	return r.Default.Shared(ctx, ps)
}

func TestCapsCheckedBeforeResolver(t *testing.T) {
	res := &countRes{}
	e := dialHub(t, Options{Resolver: res})
	var many []string
	for i := range maxTopicProjects + 1 {
		many = append(many, fmt.Sprintf("%q", fmt.Sprintf("p%d", i)))
	}
	send(t, e.c, `{"id":1,"op":"subscribe","params":{"topics":["story"],"scope":"account","projects":[`+strings.Join(many, ",")+`]}}`)
	if f := trecv(t, e.c); f.Error == nil || f.Error.Kind != service.KindBadRequest {
		t.Errorf("too many projects: %+v", f)
	}
	for i := 1; i <= maxTopicSubs; i++ {
		send(t, e.c, fmt.Sprintf(`{"id":%d,"op":"subscribe","params":{"topics":["story"]}}`, i))
		trecv(t, e.c)
	}
	send(t, e.c, `{"id":99,"op":"subscribe","params":{"topics":["story"],"scope":"account","projects":["x"]}}`)
	if f := trecv(t, e.c); f.Error == nil || f.Error.Kind != service.KindBadRequest {
		t.Errorf("past the cap: %+v", f)
	}
	if n := res.shared.Load(); n != 0 {
		t.Errorf("Resolver.Shared called %d times for refused subscribes", n)
	}
}

func TestTopicParamsErrorNamesTopicMode(t *testing.T) {
	e := dialHub(t, Options{})
	send(t, e.c, `{"id":1,"op":"subscribe","params":{"topics":"story"}}`)
	f := trecv(t, e.c)
	if f.Error == nil || !strings.Contains(f.Error.Message, "topics") {
		t.Errorf("topic-mode decode error: %+v", f.Error)
	}
}

func TestLegacyDecodeErrorKeepsLegacyMessage(t *testing.T) {
	e := dialHub(t, Options{})
	send(t, e.c, `{"id":1,"op":"subscribe","params":{"kind":"topics","ids":"x"}}`)
	f := trecv(t, e.c)
	want := `params must be {"kind"?: ..., "ids"?: [...]}`
	if f.Error == nil || f.Error.Message != want {
		t.Errorf("legacy decode error: %+v", f.Error)
	}
}
