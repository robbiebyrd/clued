package eventstream

import (
	"context"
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

func (h capHub) Open(v events.Viewer) (*events.Stream, error) {
	st, err := h.Hub.Open(v)
	if err == nil {
		h.streams <- st
	}
	return st, err
}

// An account past its open-stream cap is refused with 429 rate_limited.
func TestSSETooManyStreams429(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "ep", StreamsPerAccount: 1})
	res := ViewerFunc(func(*http.Request) (events.Viewer, error) {
		return events.Viewer{Account: "a", Project: "p1", Namespace: "ns1"}, nil
	})
	url := sseServer(t, hub, res, SSEOptions{})
	first := ssetest.Get(t, url+"?topics=story", nil)
	if first.Resp.StatusCode != http.StatusOK {
		t.Fatalf("first stream: %d", first.Resp.StatusCode)
	}
	s := ssetest.Get(t, url+"?topics=story", nil)
	if body := s.Body(t); s.Resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, `"kind": "rate_limited"`) {
		t.Errorf("second stream of the account: %d %s", s.Resp.StatusCode, body)
	}
}

func TestSSEKeepalive(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "ep", SingleTenant: true})
	ts := httptest.NewServer(SSEHandler(hub, Default{}, SSEOptions{Keepalive: 10 * time.Millisecond}))
	t.Cleanup(ts.Close)
	// The request's deadline ends a read that would wait forever.
	ctx, cancel := context.WithTimeout(context.Background(), ssetest.Guard)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"?topics=story", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 0, 256)
	tmp := make([]byte, 64)
	for !strings.Contains(string(buf), ": keepalive\n\n") {
		n, err := resp.Body.Read(tmp)
		if err != nil {
			t.Fatalf("no keepalive in %q: %v", buf, err)
		}
		buf = append(buf, tmp[:n]...)
	}
}

// A Last-Event-ID past the hub's head is a gap (invalid), then live events.
func TestSSELastEventIDPastHead(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "ep", SingleTenant: true})
	url := sseServer(t, hub, Default{}, SSEOptions{})
	publishStory(t, hub, "one")
	s := ssetest.Get(t, url+"?topics=story", http.Header{"Last-Event-ID": {"ep:99"}})
	if f := s.Next(t); f.Event != "ready" {
		t.Fatalf("ready %+v", f)
	}
	f := s.Next(t)
	if f.Event != events.TypeStreamGap || f.HasID || !strings.Contains(f.Data, `"reason":"invalid"`) {
		t.Fatalf("gap %+v", f)
	}
	publishStory(t, hub, "live")
	if f := s.Next(t); f.ID != "ep:2" || !strings.Contains(f.Data, `"subject":"live"`) {
		t.Fatalf("live %+v", f)
	}
}

// A negative or overflowing seq in Last-Event-ID or since is 400.
func TestSSEBadSeq400(t *testing.T) {
	hub := events.NewHub(events.HubOptions{Epoch: "ep", SingleTenant: true})
	url := sseServer(t, hub, Default{}, SSEOptions{})
	for _, c := range []struct {
		query string
		h     http.Header
	}{
		{"&since=ep:-1", nil},
		{"&since=ep:9223372036854775808", nil},
		{"", http.Header{"Last-Event-ID": {"ep:-5"}}},
		{"", http.Header{"Last-Event-ID": {"ep:99999999999999999999"}}},
	} {
		s := ssetest.Get(t, url+"?topics=story"+c.query, c.h)
		if body := s.Body(t); s.Resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"BadRequest"`) {
			t.Errorf("%q %v: %d %s, want 400 BadRequest", c.query, c.h, s.Resp.StatusCode, body)
		}
	}
	if n := hub.Stats().Streams; n != 0 {
		t.Errorf("refused requests left %d streams", n)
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
