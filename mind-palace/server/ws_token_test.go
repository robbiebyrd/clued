package server

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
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

// wantClosed reads until the socket ends and checks the close frame.
func wantClosed(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, _, err := ws.ReadMessage()
		if err == nil {
			continue
		}
		var ce *websocket.CloseError
		if !errors.As(err, &ce) || ce.Code != websocket.CloseTryAgainLater {
			t.Fatalf("the socket ended with %v, want close 1013", err)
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
	wantClosed(t, reader)

	wsSend(t, writer, `{"id":"w1","op":"create","params":{"input":`+planInput(t)+`}}`)
	if f := evReply(t, writer, `"w1"`); *f.OK || f.Error == nil || f.Error.Kind != "unauthorized" {
		t.Errorf("create after revoke: ok=%v %+v, want unauthorized", *f.OK, f.Error)
	}
	wantClosed(t, writer)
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
