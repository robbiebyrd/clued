package server

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
)

// --- story 0178-q9k: /ws operations follow their token ---

// liveSocket dials /ws on project with tokenLive and checks that a read
// works.
func liveSocket(t *testing.T, url, project string) *websocket.Conn {
	t.Helper()
	ws, _, err := dialEventsWS(t, "ws"+strings.TrimPrefix(url, "http")+PathWS, bearerWS(tokenLive, project))
	if err != nil {
		t.Fatal(err)
	}
	wsSend(t, ws, `{"id":"r0","op":"list"}`)
	if f := evReply(t, ws, `"r0"`); !*f.OK {
		t.Fatalf("list before the change: %+v", f.Error)
	}
	return ws
}

// pastOpCache waits out the reuse of a token check (at most the recheck
// period, 20ms in these tests).
func pastOpCache() { time.Sleep(60 * time.Millisecond) }

// wantClosed reads until the socket ends and checks the close frame: code
// 1013 with reason.
func wantClosed(t *testing.T, ws *websocket.Conn, reason string) {
	t.Helper()
	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, _, err := ws.ReadMessage()
		if err == nil {
			continue
		}
		var ce *websocket.CloseError
		if !errors.As(err, &ce) || ce.Code != websocket.CloseTryAgainLater || ce.Text != reason {
			t.Fatalf("the socket ended with %v, want close 1013 %q", err, reason)
		}
		return
	}
}

// A socket that never subscribed can neither read nor write once its
// token is revoked: the operation answers unauthorized and the socket
// closes.
func TestRevokedTokenStopsWSOperations(t *testing.T) {
	_, lt, url := newLiveClued(t, "p1")
	reader := liveSocket(t, url, "p1")
	writer := liveSocket(t, url, "p1")
	lt.set(tokenLive, nil)
	pastOpCache()

	wsSend(t, reader, `{"id":"r1","op":"list"}`)
	if f := evReply(t, reader, `"r1"`); *f.OK || f.Error == nil || f.Error.Kind != "unauthorized" {
		t.Errorf("list after revoke: ok=%v %+v, want unauthorized", *f.OK, f.Error)
	}
	wantClosed(t, reader, "token revoked")

	wsSend(t, writer, `{"id":"w1","op":"create","params":{"input":`+planInput(t)+`}}`)
	if f := evReply(t, writer, `"w1"`); *f.OK || f.Error == nil || f.Error.Kind != "unauthorized" {
		t.Errorf("create after revoke: ok=%v %+v, want unauthorized", *f.OK, f.Error)
	}
	wantClosed(t, writer, "token revoked")
}

// A token narrowed off the socket's project has its operations refused as
// forbidden; the socket stays open (for its topic streams).
func TestNarrowedTokenRefusesWSOperations(t *testing.T) {
	_, lt, url := newLiveClued(t, "p1", "p2")
	ws := liveSocket(t, url, "p2")
	lt.set(tokenLive, []string{"p1"})
	pastOpCache()

	for _, op := range []string{
		`{"id":"n1","op":"list"}`,
		`{"id":"n2","op":"create","params":{"input":` + planInput(t) + `}}`,
		`{"id":"n3","op":"subscribe","kind":"plan"}`,
	} {
		wsSend(t, ws, op)
		id := op[strings.Index(op, `"n`) : strings.Index(op, `"n`)+4]
		if f := evReply(t, ws, id); *f.OK || f.Error == nil || f.Error.Kind != "forbidden" {
			t.Errorf("%s after narrowing: ok=%v %+v, want forbidden", op, *f.OK, f.Error)
		}
	}
	wsSend(t, ws, `{"id":"n4","op":"ping"}`)
	if f := evReply(t, ws, `"n4"`); !*f.OK {
		t.Errorf("ping after narrowing: %+v", f.Error)
	}
}

// A token that stays live keeps working, and one granted back works again.
func TestLiveTokenKeepsWSOperations(t *testing.T) {
	_, lt, url := newLiveClued(t, "p1", "p2")
	ws := liveSocket(t, url, "p2")
	lt.set(tokenLive, []string{"p1"})
	pastOpCache()
	wsSend(t, ws, `{"id":"g1","op":"list"}`)
	if f := evReply(t, ws, `"g1"`); *f.OK {
		t.Fatal("list allowed while narrowed")
	}
	lt.set(tokenLive, []string{"p1", "p2"})
	wsSend(t, ws, `{"id":"g2","op":"list"}`)
	if f := evReply(t, ws, `"g2"`); !*f.OK {
		t.Errorf("list after the grant: %+v", f.Error)
	}
}

// newSlowRecheckClued is newLiveClued with a recheck period no test waits
// out, so only the operation checks act within a test.
func newSlowRecheckClued(t *testing.T, projects ...string) (*Clued, *liveTokens, string) {
	t.Helper()
	lt := &liveTokens{p: map[string]auth.Principal{}}
	lt.set(tokenLive, projects)
	c, ts := newEventsClued(t, nil, func(o *CluedOptions) {
		o.Tokens = lt
		o.EventsRecheck = time.Hour
	})
	return c, lt, ts.URL
}

func dialLive(t *testing.T, url, project string) *websocket.Conn {
	t.Helper()
	ws, _, err := dialEventsWS(t, "ws"+strings.TrimPrefix(url, "http")+PathWS, bearerWS(tokenLive, project))
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

// A topic subscribe on a socket narrowed off its project is authorized as
// the token stands now (no recheck round has run yet): naming the lost
// project is refused, and a subscription without it delivers nothing of
// it, while the kept project's events flow.
func TestNarrowedTokenTopicSubscribeUsesTheTokenAsItStands(t *testing.T) {
	c, lt, url := newSlowRecheckClued(t, "p1", "p2")
	hub := c.Hub()
	ws := dialLive(t, url, "p1")
	lt.set(tokenLive, []string{"p2"})

	wsSend(t, ws, `{"id":"t1","op":"subscribe","params":{"topics":["code"],"scope":"account","projects":["p1"]}}`)
	if f := evReply(t, ws, `"t1"`); *f.OK || f.Error == nil || f.Error.Kind != "forbidden" {
		t.Errorf("topic subscribe naming the lost project: ok=%v %+v, want forbidden", *f.OK, f.Error)
	}
	for i, params := range []string{`{"topics":["code"]}`, `{"topics":["code"],"scope":"account"}`} {
		id := `"t` + string(rune('2'+i)) + `"`
		wsSend(t, ws, `{"id":`+id+`,"op":"subscribe","params":`+params+`}`)
		if f := evReply(t, ws, id); !*f.OK {
			t.Fatalf("topic subscribe %s: %+v", params, f.Error)
		}
	}
	codeEvent(t, hub, "acct-live", "p1", "lost")
	codeEvent(t, hub, "acct-live", "p2", "marker")
	for _, f := range wsEventsUntil(t, ws, "marker") {
		t.Errorf("event before the marker: %s %s", f.Type, f.Subject)
	}
}

// A socket narrowed off its own project keeps its topic stream on the
// project it kept (the lost one revoked by the stream's recheck), while
// its operations answer forbidden.
func TestNarrowedSocketKeepsTopicStreamOfKeptProject(t *testing.T) {
	c, lt, url := newLiveClued(t, "p1", "p2")
	hub := c.Hub()
	ws := dialLive(t, url, "p1")
	wsSend(t, ws, `{"id":"k1","op":"subscribe","params":{"topics":["code"],"scope":"account"}}`)
	if f := evReply(t, ws, `"k1"`); !*f.OK {
		t.Fatalf("topic subscribe: %+v", f.Error)
	}
	lt.set(tokenLive, []string{"p2"})
	for {
		f := evRecv(t, ws)
		if f.Type == events.TypeStreamRevoked {
			if !strings.Contains(string(f.Data), `"project":"p1"`) {
				t.Fatalf("revoked %s", f.Data)
			}
			break
		}
	}
	wsSend(t, ws, `{"id":"k2","op":"list"}`)
	if f := evReply(t, ws, `"k2"`); *f.OK || f.Error == nil || f.Error.Kind != "forbidden" {
		t.Errorf("list on the lost project: ok=%v %+v, want forbidden", *f.OK, f.Error)
	}
	codeEvent(t, hub, "acct-live", "p1", "lost")
	codeEvent(t, hub, "acct-live", "p2", "kept")
	codeEvent(t, hub, "acct-live", "p2", "marker")
	got := wsEventsUntil(t, ws, "marker")
	if len(got) != 1 || got[0].Subject != "kept" {
		t.Errorf("events after narrowing %+v, want only kept", got)
	}
}

// A check that fails for another reason than a refusal (the namespace
// lookup errs) answers StorageError; the socket stays.
func TestFailedTokenCheckAnswersStorageError(t *testing.T) {
	var down atomic.Bool
	_, ts := newEventsClued(t, func(_ context.Context, _ auth.Principal, project string) (string, error) {
		if down.Load() {
			return "", errors.New("namespace store down")
		}
		return "ws__" + project, nil
	}, func(o *CluedOptions) {
		lt := &liveTokens{p: map[string]auth.Principal{}}
		lt.set(tokenLive, []string{"p1"})
		o.Tokens = lt
	})
	ws := dialLive(t, ts.URL, "p1")
	down.Store(true)
	wsSend(t, ws, `{"id":"f1","op":"list"}`)
	if f := evReply(t, ws, `"f1"`); *f.OK || f.Error == nil || f.Error.Kind != "StorageError" {
		t.Errorf("list with the check failing: ok=%v %+v, want StorageError", *f.OK, f.Error)
	}
	down.Store(false)
	wsSend(t, ws, `{"id":"f2","op":"list"}`)
	if f := evReply(t, ws, `"f2"`); !*f.OK {
		t.Errorf("list once the check works: %+v", f.Error)
	}
}

// An operation refused because the socket lost its project ends an open
// legacy stream after the reply, as the stream's own recheck would.
func TestRefusedOperationEndsOpenLegacyStream(t *testing.T) {
	_, lt, url := newSlowRecheckClued(t, "p1", "p2")
	ws := dialLive(t, url, "p1")
	wsSend(t, ws, `{"id":"l1","op":"subscribe","kind":"plan"}`)
	if f := evReply(t, ws, `"l1"`); !*f.OK {
		t.Fatalf("legacy subscribe: %+v", f.Error)
	}
	lt.set(tokenLive, []string{"p2"})
	time.Sleep(1100 * time.Millisecond) // past the reuse of the subscribe's check (1 s)
	wsSend(t, ws, `{"id":"l2","op":"list"}`)
	if f := evReply(t, ws, `"l2"`); *f.OK || f.Error == nil || f.Error.Kind != "forbidden" {
		t.Errorf("list: ok=%v %+v, want forbidden", *f.OK, f.Error)
	}
	wantClosed(t, ws, "event stream closed")
}
