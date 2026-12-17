package eventstream

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream/ssetest"
)

func sseServer(t *testing.T, hub events.Hub, res Resolver, o SSEOptions) string {
	t.Helper()
	ts := httptest.NewServer(SSEHandler(hub, res, o))
	t.Cleanup(ts.Close)
	return ts.URL
}

func publishStory(t *testing.T, hub events.Hub, subject string) {
	t.Helper()
	e, err := events.Build(events.Spec{Type: "cloud.clued.story.updated", Subject: subject, At: time.Unix(0, 0),
		Data: map[string]any{"id": subject}})
	if err != nil {
		t.Fatal(err)
	}
	hub.Publish(e)
}

// Control events carry no id line, so the Last-Event-ID a browser keeps
// (and sends on reconnect) always names the last real event.
func TestSSEControlEventsHaveNoID(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "ep", SingleTenant: true, RingEvents: 2})
	url := sseServer(t, hub, Default{}, SSEOptions{})
	for i := range 5 {
		publishStory(t, hub, fmt.Sprint("old", i))
	}
	// ep:1 has left the ring: a gap (too_old), then live.
	s := ssetest.Get(t, url+"?topics=story", http.Header{"Last-Event-ID": {"ep:1"}})
	if f := s.Next(t); f.Event != "ready" || f.HasID {
		t.Fatalf("ready %+v", f)
	}
	s.LastID = "ep:1" // what the browser holds
	f := s.Next(t)
	if f.Event != events.TypeStreamGap || f.HasID || !strings.Contains(f.Data, `"reason":"too_old"`) {
		t.Fatalf("gap %+v", f)
	}
	if s.LastID != "ep:1" {
		t.Fatalf("Last-Event-ID after the gap %q, want ep:1", s.LastID)
	}
	publishStory(t, hub, "live")
	f = s.Next(t)
	if f.Event != "cloud.clued.story.updated" || !f.HasID || f.ID != "ep:6" || !strings.Contains(f.Data, `"cluedseq":6`) {
		t.Fatalf("live %+v", f)
	}
	if s.LastID != "ep:6" {
		t.Errorf("Last-Event-ID %q, want ep:6", s.LastID)
	}
}

// A disconnected client's stream is closed: no stream is left on the hub.
func TestSSEDisconnectClosesStream(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "ep", SingleTenant: true})
	url := sseServer(t, hub, Default{}, SSEOptions{})
	s := ssetest.Get(t, url+"?topics=story", nil)
	s.Next(t)
	if n := hub.Stats().Streams; n != 1 {
		t.Fatalf("streams while connected: %d", n)
	}
	s.Close()
	deadline := time.Now().Add(ssetest.Guard)
	for hub.Stats().Streams != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("streams after the disconnect: %d", hub.Stats().Streams)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A stream the hub closes (a reader too far behind) ends the response, so
// an EventSource reconnects and resumes with Last-Event-ID.
func TestSSEClosedStreamEndsResponse(t *testing.T) {
	h := capHub{Hub: events.NewHub(events.HubOptions{Epoch: "ep", SingleTenant: true}), streams: make(chan *events.Stream, 1)}
	url := sseServer(t, h, Default{}, SSEOptions{})
	s := ssetest.Get(t, url+"?topics=story", nil)
	s.Next(t)
	(<-h.streams).Close()
	if !s.Ended() {
		t.Fatal("the response did not end with its stream")
	}
}

type capHub struct {
	events.Hub
	streams chan *events.Stream
}

func (h capHub) Subscribe(v events.Viewer) *events.Stream {
	st := h.Hub.Subscribe(v)
	h.streams <- st
	return st
}

func TestSSEKeepalive(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "ep", SingleTenant: true})
	ts := httptest.NewServer(SSEHandler(hub, Default{}, SSEOptions{Keepalive: 10 * time.Millisecond}))
	t.Cleanup(ts.Close)
	resp, err := http.Get(ts.URL + "?topics=story")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 0, 256)
	tmp := make([]byte, 64)
	deadline := time.Now().Add(ssetest.Guard)
	for !strings.Contains(string(buf), ": keepalive\n\n") {
		if time.Now().After(deadline) {
			t.Fatalf("no keepalive in %q", buf)
		}
		n, err := resp.Body.Read(tmp)
		if err != nil {
			t.Fatal(err)
		}
		buf = append(buf, tmp[:n]...)
	}
}

func TestSSEViewerErrorForbidden(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "ep", SingleTenant: true})
	bad := ViewerFunc(func(*http.Request) (events.Viewer, error) { return events.Viewer{}, fmt.Errorf("no account") })
	url := sseServer(t, hub, bad, SSEOptions{})
	s := ssetest.Get(t, url+"?topics=story", nil)
	if body := s.Body(t); s.Resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `"kind": "forbidden"`) {
		t.Errorf("viewer error: %d %s", s.Resp.StatusCode, body)
	}
	if n := hub.Stats().Streams; n != 0 {
		t.Errorf("a refused request left %d streams", n)
	}
}

// A request authenticated by a ticket is readable from any origin, and its
// account scope is confined to the ticket's project.
func TestSSETicketedCORSAndConfined(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "ep"})
	res := ViewerFunc(func(*http.Request) (events.Viewer, error) {
		return events.Viewer{Account: "a", Project: "p1", Namespace: "ns1"}, nil
	})
	h := SSEHandler(hub, res, SSEOptions{})
	ticketed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(auth.WithTicket(r.Context())))
	})
	ts := httptest.NewServer(ticketed)
	t.Cleanup(ts.Close)
	s := ssetest.Get(t, ts.URL+"?topics=story&scope=account&projects=p2", nil)
	if s.Resp.StatusCode != http.StatusForbidden || s.Resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("ticketed, another project: %d %v", s.Resp.StatusCode, s.Resp.Header)
	}
	s = ssetest.Get(t, ts.URL+"?topics=story", nil)
	if s.Resp.StatusCode != http.StatusOK || s.Resp.Header.Get("Access-Control-Allow-Origin") != "*" ||
		s.Resp.Header.Get("Access-Control-Allow-Credentials") != "" {
		t.Errorf("ticketed: %d %v", s.Resp.StatusCode, s.Resp.Header)
	}
	// Without a ticket, no CORS header.
	plain := sseServer(t, hub, res, SSEOptions{})
	s = ssetest.Get(t, plain+"?topics=story", nil)
	if v := s.Resp.Header.Get("Access-Control-Allow-Origin"); v != "" {
		t.Errorf("bearer request answers Access-Control-Allow-Origin %q", v)
	}
}
