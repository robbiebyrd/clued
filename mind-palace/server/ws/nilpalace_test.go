package ws

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream"
)

func ok(f tframe) bool { return f.OK != nil && *f.OK }

// A socket with no palace (the session daemon's) serves topic mode only:
// service operations and the legacy subscribe answer unavailable.
func TestNilPalaceServesTopicsOnly(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "ep"})
	ts := httptest.NewServer(Handler(nil, nil, &Options{Hub: hub,
		Resolver: eventstream.ViewerFunc(func(*http.Request) (events.Viewer, error) {
			return events.Viewer{Account: "acct", Project: "p"}, nil
		})}))
	t.Cleanup(ts.Close)
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	for _, frame := range []string{
		`{"id":"1","kind":"plan","op":"list"}`,
		`{"id":"2","op":"get"}`,
		`{"id":"3","op":"subscribe"}`,
		`{"id":"4","op":"subscribe","params":{"plans":["0001-abc"]}}`,
	} {
		send(t, c, frame)
		f := trecv(t, c)
		if ok(f) || f.Error == nil || f.Error.Kind != KindUnavailable {
			t.Errorf("%s: %+v, want ok:false kind %s", frame, f.frame, KindUnavailable)
		}
	}
	send(t, c, `{"id":"5","op":"unsubscribe"}`)
	if f := trecv(t, c); !ok(f) {
		t.Errorf("legacy unsubscribe with nothing subscribed: %+v", f.Error)
	}
	send(t, c, `{"id":"6","op":"subscribe","params":{"topics":["session"]}}`)
	if f := trecv(t, c); !ok(f) {
		t.Fatalf("topic subscribe: %+v", f.Error)
	}
	e, err := events.Build(events.Spec{Type: "cloud.clued.session.updated", Subject: "s1",
		Route: events.Route{Account: "acct", Project: "p", Session: "s1"}, Data: map[string]any{"fields": map[string]any{}}})
	if err != nil {
		t.Fatal(err)
	}
	hub.Publish(e)
	if f := trecv(t, c); f.Type != "cloud.clued.session.updated" {
		t.Errorf("topic event: %+v", f)
	}
}
