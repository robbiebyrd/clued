package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/ops"
	"github.com/robbiebyrd/clued/mind-palace/server"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream/ssetest"
	"github.com/robbiebyrd/clued/mind-palace/server/httpapi"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

// topicEnv is a `mind-palace serve`-shaped server (a fixed palace bridged
// to a single-tenant hub) with its service API mounted.
type topicEnv struct {
	url    string
	palace *service.Palace
	hub    events.Hub
}

func newTopicEnv(t *testing.T, o events.HubOptions) *topicEnv {
	t.Helper()
	palace, err := service.NewPalace(config.Default(), memstore.New(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	o.Epoch, o.SingleTenant = "ep", true
	hub := events.NewHub(o)
	srv := server.New(palace, ops.All(), server.Options{HTTP: true, Hub: hub})
	t.Cleanup(srv.Close)
	ts := httptest.NewServer(srv.Handler)
	t.Cleanup(ts.Close)
	return &topicEnv{url: ts.URL + httpapi.Prefix + "/events", palace: palace, hub: hub}
}

// publish sends a story.updated for subject straight to the hub.
func (e *topicEnv) publish(t *testing.T, subject string) {
	t.Helper()
	ev, err := events.Build(events.Spec{Type: "cloud.clued.story.updated", Subject: subject, At: time.Unix(0, 0),
		Data: map[string]any{"id": subject}})
	if err != nil {
		t.Fatal(err)
	}
	e.hub.Publish(ev)
}

type sseEvent struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Subject string `json:"subject"`
	Seq     int64  `json:"cluedseq"`
	Epoch   string `json:"cluedepoch"`
	Spec    string `json:"specversion"`
}

func decode(t *testing.T, f ssetest.Frame) sseEvent {
	t.Helper()
	var e sseEvent
	if err := json.Unmarshal([]byte(f.Data), &e); err != nil {
		t.Fatalf("frame data %q: %v", f.Data, err)
	}
	return e
}

type readyData struct {
	Epoch  string   `json:"epoch"`
	Seq    int64    `json:"seq"`
	Topics []string `json:"topics"`
	Scope  string   `json:"scope"`
}

func ready(t *testing.T, s *ssetest.Stream) readyData {
	t.Helper()
	if s.Resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", s.Resp.StatusCode, s.Body(t))
	}
	f := s.Next(t)
	var d readyData
	if f.Event != "ready" || f.HasID || json.Unmarshal([]byte(f.Data), &d) != nil {
		t.Fatalf("first frame %+v, want ready without an id", f)
	}
	return d
}

func TestSSETopicStream(t *testing.T) {
	e := newTopicEnv(t, events.HubOptions{})
	s := ssetest.Get(t, e.url+"?topics=story,plan", nil)
	if ct := s.Resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type %q", ct)
	}
	d := ready(t, s)
	if d.Epoch != "ep" || d.Seq != 0 || strings.Join(d.Topics, ",") != "story,plan" || d.Scope != "project" {
		t.Errorf("ready %+v", d)
	}
	input, err := os.ReadFile("../../testdata/create-story.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.palace.Stories().Create(t.Context(), input, ""); err != nil {
		t.Fatal(err)
	}
	f := s.Next(t)
	ev := decode(t, f)
	if f.Event != "cloud.clued.story.created" || ev.Type != f.Event || ev.Spec != "1.0" ||
		!f.HasID || f.ID != fmt.Sprintf("ep:%d", ev.Seq) || ev.Seq != 1 || ev.ID != "ep-1" {
		t.Fatalf("frame %+v / %+v", f, ev)
	}
	// Narrowed by type and subject.
	n := ssetest.Get(t, e.url+"?topics=story&types=cloud.clued.story.upd*&subjects=b,c", nil)
	ready(t, n)
	for _, sub := range []string{"a", "b", "c"} {
		e.publish(t, sub)
	}
	if got := decode(t, n.Next(t)).Subject; got != "b" {
		t.Errorf("first narrowed event %q, want b", got)
	}
	if got := decode(t, n.Next(t)).Subject; got != "c" {
		t.Errorf("second narrowed event %q, want c", got)
	}
}

// collect reads frames until a real event with subject marker and returns
// the frames before it.
func collect(t *testing.T, s *ssetest.Stream, marker string) []ssetest.Frame {
	t.Helper()
	var got []ssetest.Frame
	for {
		f := s.Next(t)
		if f.HasID && decode(t, f).Subject == marker {
			return got
		}
		got = append(got, f)
	}
}

func TestSSELastEventIDResume(t *testing.T) {
	e := newTopicEnv(t, events.HubOptions{})
	s := ssetest.Get(t, e.url+"?topics=story", nil)
	ready(t, s)
	e.publish(t, "one")
	if f := s.Next(t); decode(t, f).Subject != "one" {
		t.Fatalf("first %+v", f)
	}
	last := s.LastID
	s.Close()
	e.publish(t, "two")
	e.publish(t, "three")

	// An EventSource reconnects to the same URL with Last-Event-ID; it wins
	// over ?since=.
	r := ssetest.Get(t, e.url+"?topics=story&since=ep:0", http.Header{"Last-Event-ID": {last}})
	ready(t, r)
	var subjects []string
	for {
		f := r.Next(t)
		if f.Event == events.TypeStreamResumed {
			if f.HasID {
				t.Errorf("stream.resumed carries id %q", f.ID)
			}
			break
		}
		subjects = append(subjects, decode(t, f).Subject)
	}
	if strings.Join(subjects, ",") != "two,three" {
		t.Fatalf("replayed %v, want two,three", subjects)
	}
	if r.LastID != "ep:3" {
		t.Errorf("Last-Event-ID after the resume %q, want ep:3", r.LastID)
	}
	e.publish(t, "four")
	if got := decode(t, r.Next(t)).Subject; got != "four" {
		t.Errorf("live after the resume %q", got)
	}
}

func TestSSESinceParam(t *testing.T) {
	e := newTopicEnv(t, events.HubOptions{})
	for _, sub := range []string{"one", "two", "three"} {
		e.publish(t, sub)
	}
	s := ssetest.Get(t, e.url+"?topics=story&since=ep:1", nil)
	ready(t, s)
	e.publish(t, "marker")
	var subjects []string
	resumed := false
	for _, f := range collect(t, s, "marker") {
		if f.Event == events.TypeStreamResumed {
			resumed = true
			continue
		}
		subjects = append(subjects, decode(t, f).Subject)
	}
	if strings.Join(subjects, ",") != "two,three" || !resumed {
		t.Fatalf("since=ep:1: %v resumed=%v", subjects, resumed)
	}
	// A position of another epoch is a gap (restart), then live events.
	g := ssetest.Get(t, e.url+"?topics=story&since=other:7", nil)
	ready(t, g)
	if f := g.Next(t); f.Event != events.TypeStreamGap || f.HasID || !strings.Contains(f.Data, `"reason":"restart"`) {
		t.Fatalf("since of another epoch: %+v", f)
	}
}

// A request without topic parameters is the legacy stream, byte for byte:
// the same frames as the service API without a hub.
func TestSSELegacyUnchanged(t *testing.T) {
	e := newTopicEnv(t, events.HubOptions{})
	legacy := httptest.NewServer(httpapi.Handler(e.palace, ops.All()))
	t.Cleanup(legacy.Close)
	for _, q := range []string{"?kind=story", "", "?stories=x,y", "?project=p&kind=story"} {
		a := ssetest.Get(t, e.url+q, nil)
		b := ssetest.Get(t, legacy.URL+httpapi.Prefix+"/events"+q, nil)
		fa, fb := a.Next(t), b.Next(t)
		if fa.Raw != fb.Raw || fa.Event != "ready" {
			t.Fatalf("%s ready %q, today %q", q, fa.Raw, fb.Raw)
		}
		if a.Resp.Header.Get("Content-Type") != b.Resp.Header.Get("Content-Type") {
			t.Errorf("%s headers %v, today %v", q, a.Resp.Header, b.Resp.Header)
		}
		a.Close()
		b.Close()
	}
	a := ssetest.Get(t, e.url+"?kind=story", nil)
	b := ssetest.Get(t, legacy.URL+httpapi.Prefix+"/events?kind=story", nil)
	a.Next(t)
	b.Next(t)
	input, err := os.ReadFile("../../testdata/create-story.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.palace.Stories().Create(t.Context(), input, ""); err != nil {
		t.Fatal(err)
	}
	fa, fb := a.Next(t), b.Next(t)
	if fa.Raw != fb.Raw || fa.Event != "story.created" || fa.HasID {
		t.Fatalf("legacy frame %q, today %q", fa.Raw, fb.Raw)
	}
}

type envelope struct {
	OK    bool `json:"ok"`
	Error *struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
	} `json:"error"`
}

func TestSSEBadTopic400(t *testing.T) {
	e := newTopicEnv(t, events.HubOptions{})
	var many []string
	for i := range 33 {
		many = append(many, fmt.Sprintf("p%d", i))
	}
	for _, q := range []string{
		"topics=nope",
		"topics=story&scope=galaxy",
		"topics=story&types=a*b",
		"types=cloud.clued.story.*", // topic mode without topics
		"topics=story&since=nope",
		"topics=story&scope=account&projects=" + strings.Join(many, ","),
	} {
		s := ssetest.Get(t, e.url+"?"+q, nil)
		body := s.Body(t)
		var env envelope
		if err := json.Unmarshal([]byte(body), &env); err != nil {
			t.Fatalf("%s: not an envelope: %s", q, body)
		}
		if s.Resp.StatusCode != http.StatusBadRequest || env.OK || env.Error == nil || env.Error.Kind != service.KindBadRequest {
			t.Errorf("%s: %d %s, want 400 %s", q, s.Resp.StatusCode, body, service.KindBadRequest)
		}
	}
	s := ssetest.Get(t, e.url+"?topics=story", http.Header{"Last-Event-ID": {"garbage"}})
	if s.Resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad Last-Event-ID: %d %s", s.Resp.StatusCode, s.Body(t))
	}
	// Account scope naming a project the default resolver shares none of.
	s = ssetest.Get(t, e.url+"?topics=story&scope=account&projects=x", nil)
	if body := s.Body(t); s.Resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `"forbidden"`) {
		t.Errorf("account projects: %d %s", s.Resp.StatusCode, body)
	}
}

// Without a hub the service API refuses topic mode rather than serving the
// legacy stream to a client that asked for topics.
func TestSSETopicModeNotEnabled(t *testing.T) {
	palace, err := service.NewPalace(config.Default(), memstore.New(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(httpapi.Handler(palace, ops.All()))
	t.Cleanup(ts.Close)
	s := ssetest.Get(t, ts.URL+httpapi.Prefix+"/events?topics=story", nil)
	if body := s.Body(t); s.Resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, service.KindBadRequest) {
		t.Errorf("no hub: %d %s", s.Resp.StatusCode, body)
	}
}
