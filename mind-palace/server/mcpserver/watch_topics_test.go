package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/ops"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream"
	"github.com/robbiebyrd/clued/mind-palace/service"
)

const typePlanCreated = "cloud.clued.plan.created"

// topicSession connects to a single-palace server whose topic mode runs on
// a single-tenant hub the test publishes to.
func topicSession(t *testing.T) (*mcp.ClientSession, events.Hub) {
	t.Helper()
	hub := events.NewHub(events.HubOptions{SingleTenant: true})
	sess, _, _ := connectWith(t, &Options{Hub: hub})
	return sess, hub
}

func publishPlans(t *testing.T, hub events.Hub, route events.Route, n int) {
	t.Helper()
	for range n {
		e, err := events.Build(events.Spec{Type: typePlanCreated, Route: route, Subject: "p", At: time.Unix(0, 0), Data: map[string]any{"x": 1}})
		if err != nil {
			t.Error(err)
			return
		}
		hub.Publish(e)
	}
}

type watchOut struct {
	Events   []map[string]any `json:"events"`
	Next     map[string]any   `json:"next"`
	TimedOut bool             `json:"timedOut"`
}

func watchTopics(t *testing.T, sess *mcp.ClientSession, args map[string]any) watchOut {
	t.Helper()
	res, body := call(t, sess, "watch", args)
	if res.IsError || body["ok"] != true {
		t.Fatalf("watch: %+v", body)
	}
	r, _ := body["result"].(map[string]any)
	var out watchOut
	out.TimedOut, _ = r["timedOut"].(bool)
	out.Next, _ = r["next"].(map[string]any)
	for _, e := range r["events"].([]any) {
		out.Events = append(out.Events, e.(map[string]any))
	}
	return out
}

func TestWatchTopicsReturnsCloudEvents(t *testing.T) {
	sess, hub := topicSession(t)
	go func() {
		time.Sleep(200 * time.Millisecond)
		publishPlans(t, hub, events.Route{}, 1)
	}()
	out := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "timeoutSeconds": 5})
	if out.TimedOut || len(out.Events) != 1 {
		t.Fatalf("got %+v", out)
	}
	e := out.Events[0]
	if e["specversion"] != "1.0" || e["type"] != typePlanCreated || e["cluedtopic"] != "plan" {
		t.Errorf("envelope %+v", e)
	}
	if out.Next["epoch"] != hub.Epoch() || out.Next["seq"] != e["cluedseq"] {
		t.Errorf("next %+v, event seq %v", out.Next, e["cluedseq"])
	}
}

func TestWatchTopicsTimesOutWithNext(t *testing.T) {
	sess, hub := topicSession(t)
	publishPlans(t, hub, events.Route{}, 2)
	out := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "timeoutSeconds": 0.3})
	if !out.TimedOut || len(out.Events) != 0 {
		t.Fatalf("got %+v", out)
	}
	if out.Next["epoch"] != hub.Epoch() || out.Next["seq"] != float64(2) {
		t.Errorf("next %+v", out.Next)
	}
}

func TestWatchNextLosesNothing(t *testing.T) {
	sess, hub := topicSession(t)
	first := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "timeoutSeconds": 0.2})
	publishPlans(t, hub, events.Route{}, 3)
	a := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "since": first.Next, "timeoutSeconds": 2})
	publishPlans(t, hub, events.Route{}, 2)
	b := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "since": a.Next, "timeoutSeconds": 2})
	c := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "since": b.Next, "timeoutSeconds": 0.2})
	if len(a.Events) != 3 || len(b.Events) != 2 || len(c.Events) != 0 {
		t.Fatalf("got %d, %d, %d events", len(a.Events), len(b.Events), len(c.Events))
	}
	seen := map[any]bool{}
	for _, e := range append(a.Events, b.Events...) {
		if seen[e["cluedseq"]] {
			t.Errorf("seq %v delivered twice", e["cluedseq"])
		}
		seen[e["cluedseq"]] = true
	}
}

func TestWatchCapsAt500(t *testing.T) {
	sess, hub := topicSession(t)
	start := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "timeoutSeconds": 0.2})
	publishPlans(t, hub, events.Route{}, 1200)
	var counts []int
	next := start.Next
	for range 3 {
		out := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "since": next, "timeoutSeconds": 5})
		counts = append(counts, len(out.Events))
		next = out.Next
	}
	if counts[0] != 500 || counts[1] != 500 || counts[2] != 200 {
		t.Fatalf("counts %v", counts)
	}
}

func TestWatchSinceAcceptsObject(t *testing.T) {
	sess, hub := topicSession(t)
	publishPlans(t, hub, events.Route{}, 3)
	str := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "since": hub.Epoch() + ":1", "timeoutSeconds": 2})
	obj := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "since": map[string]any{"epoch": hub.Epoch(), "seq": 1}, "timeoutSeconds": 2})
	if len(str.Events) != 2 || len(obj.Events) != 2 {
		t.Fatalf("string form %d events, object form %d", len(str.Events), len(obj.Events))
	}
}

func TestWatchGapIsReturned(t *testing.T) {
	sess, hub := topicSession(t)
	publishPlans(t, hub, events.Route{}, 1)
	out := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "since": "other-epoch:1", "timeoutSeconds": 2})
	if len(out.Events) != 1 || out.Events[0]["type"] != events.TypeStreamGap {
		t.Fatalf("got %+v", out)
	}
	if out.Next["epoch"] != hub.Epoch() || out.Next["seq"] != float64(1) {
		t.Errorf("next %+v", out.Next)
	}
}

func TestWatchSinceAheadOfHubLosesNothing(t *testing.T) {
	sess, hub := topicSession(t)
	publishPlans(t, hub, events.Route{}, 2)
	out := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "since": hub.Epoch() + ":7", "timeoutSeconds": 2})
	if len(out.Events) != 1 || out.Events[0]["type"] != events.TypeStreamGap || out.Next["seq"] != float64(2) {
		t.Fatalf("got %+v", out)
	}
	publishPlans(t, hub, events.Route{}, 8)
	again := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "since": out.Next, "timeoutSeconds": 2})
	if len(again.Events) != 8 {
		t.Fatalf("lost events: got %d, want 8", len(again.Events))
	}
}

func TestOverflowFirst(t *testing.T) {
	gap := events.CloudEvent{Type: events.TypeStreamGap, Data: []byte(`{"reason":"overflow","first_seq":10,"last_seq":20}`)}
	if n, ok := overflowFirst(gap); !ok || n != 10 {
		t.Errorf("overflow: %d %v", n, ok)
	}
	gap.Data = []byte(`{"reason":"too_old","oldest_seq":4}`)
	if _, ok := overflowFirst(gap); ok {
		t.Error("too_old is not an overflow")
	}
}

// revokable shares project "x" until revoked is set.
type revokable struct{ revoked atomic.Bool }

func (r *revokable) Viewer(*http.Request) (events.Viewer, error) {
	return events.Viewer{Account: "acc", Project: "p", Namespace: "ns-p"}, nil
}

func (r *revokable) Shared(_ context.Context, projects []string) (map[string]string, error) {
	if r.revoked.Load() {
		return nil, eventstream.ErrForbidden
	}
	out := map[string]string{}
	for _, p := range projects {
		out[p] = "ns-" + p
	}
	return out, nil
}

func TestWatchRevokedShareEndsCall(t *testing.T) {
	hub := events.NewHub(events.HubOptions{})
	res := &revokable{}
	sess, _, _ := connectWith(t, &Options{Hub: hub, Resolver: res, Recheck: 20 * time.Millisecond})
	go func() {
		time.Sleep(300 * time.Millisecond)
		res.revoked.Store(true)
	}()
	start := time.Now()
	out := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "scope": "account", "projects": []string{"x"}, "timeoutSeconds": 30})
	if len(out.Events) != 1 || out.Events[0]["type"] != events.TypeStreamRevoked || time.Since(start) > 10*time.Second {
		t.Fatalf("got %+v after %v", out, time.Since(start))
	}
	// Nothing of the revoked project reaches a later call.
	publishPlans(t, hub, events.Route{Account: "other", Namespace: "ns-x", Project: "x"}, 1)
	after := watchTopics(t, sess, map[string]any{"topics": []string{"plan"}, "since": out.Next, "timeoutSeconds": 0.3})
	if len(after.Events) != 0 {
		t.Errorf("after revoke: %+v", after.Events)
	}
}

func TestWatchTopicsErrors(t *testing.T) {
	sess, _ := topicSession(t)
	for name, args := range map[string]map[string]any{
		"unknown topic": {"topics": []string{"nope"}},
		"bad since":     {"topics": []string{"plan"}, "since": "x"},
		"bad scope":     {"topics": []string{"plan"}, "scope": "galaxy"},
		"forbidden":     {"topics": []string{"plan"}, "scope": "account", "projects": []string{"other"}},
	} {
		res, body := call(t, sess, "watch", args)
		if !res.IsError || body["ok"] != false {
			t.Errorf("%s: want an error, got %+v", name, body)
		}
	}
	// No hub: topic mode is off, legacy still works.
	plain, _, _ := connect(t, "")
	if res, _ := call(t, plain, "watch", map[string]any{"topics": []string{"plan"}}); !res.IsError {
		t.Error("topic mode without a hub must be refused")
	}
}

func TestWatchLegacyUnchanged(t *testing.T) {
	sess, _ := topicSession(t)
	res, body := call(t, sess, "watch", map[string]any{"timeoutSeconds": 0.2})
	r, _ := body["result"].(map[string]any)
	if res.IsError || r["timedOut"] != true || len(r) != 2 {
		t.Fatalf("legacy result %+v", body)
	}
	if _, ok := r["next"]; ok {
		t.Error("legacy result has next")
	}
}

type twoHeaders struct{ next http.RoundTripper }

func (h twoHeaders) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Palace", "p")
	return h.next.RoundTrip(r)
}

func TestWatchMultiUsesHeaderProject(t *testing.T) {
	hub := events.NewHub(events.HubOptions{})
	palace := newPalace(t)
	res := eventstream.ViewerFunc(func(r *http.Request) (events.Viewer, error) {
		p := r.Header.Get("X-Clued-Project")
		return events.Viewer{Account: "acc", Project: p, Namespace: "ns-" + p}, nil
	})
	m := NewMulti(func(*http.Request) (*service.Palace, error) { return palace, nil }, ops.All(), &Options{Hub: hub, Resolver: res})
	t.Cleanup(m.Close)
	ts := httptest.NewServer(m.Handler())
	t.Cleanup(ts.Close)
	connect := func(project string) *mcp.ClientSession {
		hc := &http.Client{Transport: headerTransport{header: http.Header{"X-Clued-Project": {project}}, next: http.DefaultTransport}}
		sess, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: ts.URL, HTTPClient: hc}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { sess.Close() })
		return sess
	}
	a, b := connect("a"), connect("b")
	publishPlans(t, hub, events.Route{Account: "acc", Namespace: "ns-a", Project: "a"}, 2)
	publishPlans(t, hub, events.Route{Account: "acc", Namespace: "ns-b", Project: "b"}, 1)
	// since predates the events, so replay delivers what each project sees.
	since := hub.Epoch() + ":0"
	oa := watchTopics(t, a, map[string]any{"topics": []string{"plan"}, "since": since, "timeoutSeconds": 2})
	ob := watchTopics(t, b, map[string]any{"topics": []string{"plan"}, "since": since, "timeoutSeconds": 2})
	if len(oa.Events) != 2 || len(ob.Events) != 1 {
		t.Fatalf("a sees %d, b sees %d", len(oa.Events), len(ob.Events))
	}
	if oa.Events[0]["cluedproject"] != "a" || ob.Events[0]["cluedproject"] != "b" {
		t.Errorf("projects %v, %v", oa.Events[0]["cluedproject"], ob.Events[0]["cluedproject"])
	}
}
