package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream/ssetest"
)

// --- SSE topic mode on the clued server (plan 0023-cnz 1.8) ---

// sseSubjects reads real events until one whose subject is marker and
// returns the subjects before it; control events are skipped.
func sseSubjects(t *testing.T, s *ssetest.Stream, marker string) []string {
	t.Helper()
	var got []string
	for {
		f := s.Next(t)
		if !f.HasID {
			continue
		}
		var e struct {
			Subject string `json:"subject"`
		}
		if err := json.Unmarshal([]byte(f.Data), &e); err != nil {
			t.Fatalf("frame %q: %v", f.Data, err)
		}
		if e.Subject == marker {
			return got
		}
		got = append(got, e.Subject)
	}
}

// An EventSource reconnects to the same ?ticket= URL with Last-Event-ID:
// within the ticket's lifetime both requests stream, cross-origin, and the
// second resumes after the last event the first delivered.
func TestSSETicketReconnect(t *testing.T) {
	c, ts := newEventsClued(t, nil)
	tk := mintTicket(t, ts, tokenP1, "p1")
	url := ts.URL + pathEvents + "?topics=story&ticket=" + tk
	origin := http.Header{"Origin": {"https://example.com"}}
	hub := c.Hub()

	s := ssetest.Get(t, url, origin)
	if s.Resp.StatusCode != http.StatusOK || s.Resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("first: %d %v", s.Resp.StatusCode, s.Resp.Header)
	}
	if f := s.Next(t); f.Event != "ready" {
		t.Fatalf("ready %+v", f)
	}
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p2", Project: "p2"}, "other-project")
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p1", Project: "p1"}, "one")
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p1", Project: "p1"}, "m1")
	if got := sseSubjects(t, s, "m1"); len(got) != 1 || got[0] != "one" {
		t.Fatalf("first stream: %v", got)
	}
	last := s.LastID
	s.Close()
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p1", Project: "p1"}, "two")

	h := http.Header{"Origin": {"https://example.com"}, "Last-Event-ID": {last}}
	r := ssetest.Get(t, url, h)
	if r.Resp.StatusCode != http.StatusOK || r.Resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("reconnect: %d %v", r.Resp.StatusCode, r.Resp.Header)
	}
	if v := r.Resp.Header.Get("Access-Control-Allow-Credentials"); v != "" {
		t.Errorf("allows credentials: %q", v)
	}
	r.Next(t) // ready
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p1", Project: "p1"}, "m2")
	if got := sseSubjects(t, r, "m2"); len(got) != 1 || got[0] != "two" {
		t.Fatalf("resumed stream: %v, want two", got)
	}
}

// As TestRevokedProjectEndsWithRevoked, over SSE: a shared project the
// caller loses is revoked with stream.revoked, and nothing of it follows.
func TestSSERevoked(t *testing.T) {
	var refuseP1 atomic.Bool
	c, ts := newEventsClued(t, func(_ context.Context, _ auth.Principal, project string) (string, error) {
		if project == "p1" && refuseP1.Load() {
			return "", fmt.Errorf("%w: removed from the workspace", ErrProjectForbidden)
		}
		return "ws__" + project, nil
	})
	h := http.Header{"Authorization": {"Bearer " + tokenStar}, ProjectHeader: {"p0"}}
	s := ssetest.Get(t, ts.URL+pathEvents+"?topics=story&scope=account&projects=p1,p3", h)
	if s.Resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", s.Resp.StatusCode, s.Body(t))
	}
	s.Next(t) // ready
	hub := c.Hub()
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p1", Project: "p1"}, "before")
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p3", Project: "p3"}, "marker1")
	if got := sseSubjects(t, s, "marker1"); len(got) != 1 || got[0] != "before" {
		t.Fatalf("before the revoke: %v", got)
	}

	refuseP1.Store(true)
	for {
		f := s.Next(t)
		if f.Event == events.TypeStreamRevoked {
			if f.HasID || !strings.Contains(f.Data, `"project":"p1"`) {
				t.Fatalf("revoked frame %+v", f)
			}
			break
		}
		if f.HasID {
			t.Fatalf("event before stream.revoked: %+v", f)
		}
	}
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p1", Project: "p1"}, "after")
	publish(t, hub, "cloud.clued.story.updated", events.Route{Namespace: "ws__p3", Project: "p3"}, "marker2")
	if got := sseSubjects(t, s, "marker2"); len(got) != 0 {
		t.Fatalf("events after the revoke: %v", got)
	}
}
