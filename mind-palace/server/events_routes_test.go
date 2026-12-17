package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/ops"
)

// get sends an unauthenticated GET with a foreign Origin.
func getPublic(t *testing.T, url string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("Origin", "https://elsewhere.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

func TestTypesAndSchemaRoutes(t *testing.T) {
	clued, _, _, _ := newCluedServer(t)
	serve := httptest.NewServer(New(nil, ops.All(), Options{HTTP: true}).Handler)
	t.Cleanup(serve.Close)
	for name, base := range map[string]string{"clued": clued.URL, "serve": serve.URL} {
		t.Run(name, func(t *testing.T) {
			// Public: no bearer, any origin, never credentials.
			resp, raw := getPublic(t, base+PathEventTypes)
			if resp.StatusCode != http.StatusOK || resp.Header.Get("Access-Control-Allow-Origin") != "*" || resp.Header.Get("Access-Control-Allow-Credentials") != "" {
				t.Fatalf("types: %d %v %s", resp.StatusCode, resp.Header, raw)
			}
			var env struct {
				OK     bool `json:"ok"`
				Result []struct {
					Type       string `json:"type"`
					Topic      string `json:"topic"`
					HighVolume bool   `json:"high_volume"`
					DataSchema string `json:"dataschema"`
				} `json:"result"`
			}
			if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
				t.Fatalf("types envelope %s: %v", raw, err)
			}
			want := events.Types()
			if len(env.Result) != len(want) {
				t.Fatalf("types lists %d, catalogue has %d", len(env.Result), len(want))
			}
			for i, ti := range want {
				got := env.Result[i]
				if got.Type != ti.Type || got.Topic != ti.Topic || got.HighVolume != ti.HighVolume ||
					got.DataSchema != events.SchemaBase+events.Short(ti.Type)+".json" {
					t.Errorf("row %d = %+v, want %+v", i, got, ti)
				}
				schema, _ := events.Schema(ti.Type)
				resp, body := getPublic(t, base+PathEventSchemas+events.Short(ti.Type)+".json")
				if resp.StatusCode != http.StatusOK || !bytes.Equal(body, schema) ||
					resp.Header.Get("Content-Type") != "application/schema+json" || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
					t.Errorf("schema of %s: %d %q", ti.Type, resp.StatusCode, resp.Header.Get("Content-Type"))
				}
			}
			resp, body := getPublic(t, base+PathEventSchemas+"envelope.json")
			if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"$id": "`+events.SchemaBase+`envelope.json"`)) {
				t.Errorf("envelope schema: %d %s", resp.StatusCode, body)
			}
			for _, bad := range []string{"cloud.clued.story.created.json", "story.created", "nope.nope.json", "..%2Fschemas.go", "%2e%2e.json", "story.created.json.json"} {
				resp, body := getPublic(t, base+PathEventSchemas+bad)
				var e struct {
					OK    bool `json:"ok"`
					Error struct {
						Kind string `json:"kind"`
					} `json:"error"`
				}
				if resp.StatusCode != http.StatusNotFound || json.Unmarshal(body, &e) != nil || e.OK || e.Error.Kind != "not_found" {
					t.Errorf("%s: %d %s", bad, resp.StatusCode, body)
				}
			}
		})
	}
}

// The unauthenticated /health of a shared server carries the hub's
// counters only when the operator opts in: they sum every account's
// traffic. A single-tenant hub (mind-palace serve) reports them.
func TestHealthReportsEventStats(t *testing.T) {
	def, _, _, _ := newCluedServer(t)
	if _, raw := getPublic(t, def.URL+PathHealth); bytes.Contains(raw, []byte(`"events"`)) {
		t.Errorf("default clued server health: %s", raw)
	}
	ts, c, _, _ := newCluedServerWith(t, func(o *CluedOptions) { o.HealthEventStats = true })
	c.Hub().Publish(mustBuild(t, events.Route{Namespace: "a", Project: "a"}))
	_, raw := getPublic(t, ts.URL+PathHealth)
	var body struct {
		OK     bool `json:"ok"`
		Events *struct {
			Published  uint64 `json:"published"`
			Delivered  uint64 `json:"delivered"`
			Dropped    uint64 `json:"dropped"`
			Replayed   uint64 `json:"replayed"`
			Refused    uint64 `json:"refused"`
			RingEvents int    `json:"ring_events"`
			RingBytes  int64  `json:"ring_bytes"`
			Streams    int    `json:"streams"`
		} `json:"events"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || !body.OK || body.Events == nil {
		t.Fatalf("health %s: %v", raw, err)
	}
	if body.Events.Published != 1 || body.Events.RingEvents != 1 || body.Events.RingBytes <= 0 {
		t.Errorf("events = %+v", *body.Events)
	}

	// mind-palace serve's /health reports its hub too, and none without one.
	hub := events.NewHub(events.HubOptions{SingleTenant: true})
	withHub := httptest.NewServer(New(nil, ops.All(), Options{HTTP: true, Hub: hub}).Handler)
	t.Cleanup(withHub.Close)
	_, raw = getPublic(t, withHub.URL+PathHealth)
	if !bytes.Contains(raw, []byte(`"events":{"published":0`)) {
		t.Errorf("serve health with a hub: %s", raw)
	}
	shared := httptest.NewServer(New(nil, ops.All(), Options{HTTP: true, Hub: events.NewHub(events.HubOptions{})}).Handler)
	t.Cleanup(shared.Close)
	if _, raw = getPublic(t, shared.URL+PathHealth); bytes.Contains(raw, []byte(`"events"`)) {
		t.Errorf("multi-tenant hub without opting in: %s", raw)
	}
	optIn := httptest.NewServer(New(nil, ops.All(), Options{HTTP: true, Hub: events.NewHub(events.HubOptions{}), HealthEventStats: true}).Handler)
	t.Cleanup(optIn.Close)
	if _, raw = getPublic(t, optIn.URL+PathHealth); !bytes.Contains(raw, []byte(`"events":{`)) {
		t.Errorf("multi-tenant hub, opted in: %s", raw)
	}
	without := httptest.NewServer(New(nil, ops.All(), Options{HTTP: true}).Handler)
	t.Cleanup(without.Close)
	_, raw = getPublic(t, without.URL+PathHealth)
	if bytes.Contains(raw, []byte(`"events"`)) {
		t.Errorf("serve health without a hub: %s", raw)
	}
}

func mustBuild(t *testing.T, r events.Route) events.CloudEvent {
	t.Helper()
	e, err := events.Build(events.Spec{Type: "cloud.clued.story.deleted", Route: r, Subject: "0001-abc", Data: map[string]any{"operation": "delete"}})
	if err != nil {
		t.Fatal(err)
	}
	return e
}
