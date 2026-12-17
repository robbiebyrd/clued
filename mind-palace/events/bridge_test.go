package events

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/model"
)

func TestObserveIsSynchronous(t *testing.T) {
	b := New()
	slow := b.Subscribe(Filter{}, 1) // never read: full after one event
	defer slow.Close()
	var seen int
	remove := b.Observe(func(Event) { seen++ })
	for i := 0; i < 1000; i++ {
		b.Publish(Event{Type: "plan.updated", Kind: "plan", ID: "0001-aaa"})
		if seen != i+1 {
			t.Fatalf("after Publish %d the observer has seen %d: it is not called inside Publish", i+1, seen)
		}
	}
	if len(slow.C) != 1 {
		t.Fatalf("subscriber buffer = %d, want it full at 1 (dropping)", len(slow.C))
	}
	remove()
	b.Publish(Event{Type: "plan.updated", Kind: "plan", ID: "0001-aaa"})
	if seen != 1000 {
		t.Fatalf("observer called after remove: %d", seen)
	}
}

func docOf(kindName, id, content string) *model.Document {
	return &model.Document{Kind: kindName, Path: id + ".md", Content: content, FrontMatter: model.FrontMatter{
		ID: id, Title: "A " + kindName, Type: "dsgn", Status: "draft", Priority: "2",
		Created: "2026-10-01T10:00:00.000Z", Updated: "2026-10-01T10:00:00.000Z", Tags: []string{},
	}}
}

// validated marshals the event and runs it through ValidateEvent once the
// hub's stamps (id, seq, epoch) are on it, as the wire carries it.
func validated(t *testing.T, ce CloudEvent) {
	t.Helper()
	ce.ID, ce.Epoch, ce.Seq = "ep-1", "ep", 1
	raw, err := json.Marshal(ce)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateEvent(raw); err != nil {
		t.Fatalf("%s (%s) does not validate: %v\n%s", ce.Type, ce.Payload, err, raw)
	}
}

func TestFromDocEventMapsTypes(t *testing.T) {
	route := Route{Namespace: "ns", Project: "proj"}
	at := "2026-12-17T10:00:00.000Z"

	full, err := FromDocEvent(Event{Type: "plan.updated", Kind: "plan", ID: "0001-aaa", Operation: "setStatus",
		Document: docOf("plan", "0001-aaa", "body"), At: at}, route)
	if err != nil {
		t.Fatal(err)
	}
	if full.Type != "cloud.clued.plan.updated" || full.Subject != "0001-aaa" || full.Payload != TierFull || full.Route != route || full.Topic != "plan" {
		t.Errorf("full = %+v", full)
	}
	var data struct {
		Operation string          `json:"operation"`
		Document  *model.Document `json:"document"`
	}
	if err := json.Unmarshal(full.Data, &data); err != nil || data.Operation != "setStatus" || data.Document == nil || data.Document.ID() != "0001-aaa" {
		t.Errorf("full data = %s (%v)", full.Data, err)
	}
	validated(t, full)

	big, err := FromDocEvent(Event{Type: "plan.created", Kind: "plan", ID: "0002-bbb", Operation: "create",
		Document: docOf("plan", "0002-bbb", strings.Repeat("x", 30<<10)), At: at}, route)
	if err != nil {
		t.Fatal(err)
	}
	if big.Payload != TierPreview || len(big.Data) > MaxFullBytes {
		t.Fatalf("30 KiB plan: tier %s, %d bytes", big.Payload, len(big.Data))
	}
	var pv struct {
		Operation   string             `json:"operation"`
		FrontMatter *model.FrontMatter `json:"frontMatter"`
		Path        string             `json:"path"`
		Fetch       *Fetch             `json:"fetch"`
	}
	if err := json.Unmarshal(big.Data, &pv); err != nil {
		t.Fatal(err)
	}
	if pv.Operation != "create" || pv.FrontMatter == nil || pv.FrontMatter.ID != "0002-bbb" || pv.Path != "0002-bbb.md" {
		t.Errorf("preview = %s", big.Data)
	}
	if pv.Fetch == nil || pv.Fetch.REST != "GET /api/v1/plans/0002-bbb" || pv.Fetch.MCP == nil || pv.Fetch.MCP.Tool != "plan_get" || pv.Fetch.MCP.Args["document"] != "0002-bbb" {
		t.Errorf("fetch = %+v", pv.Fetch)
	}
	validated(t, big)
	// The REST hint is the service API's own route: plural kinds.
	bigStory, err := FromDocEvent(Event{Type: "story.updated", Kind: "story", ID: "0003-ccc", Operation: "update",
		Document: docOf("story", "0003-ccc", strings.Repeat("x", 30<<10)), At: at}, route)
	if err != nil {
		t.Fatal(err)
	}
	var spv struct {
		Fetch *Fetch `json:"fetch"`
	}
	if err := json.Unmarshal(bigStory.Data, &spv); err != nil || spv.Fetch == nil || spv.Fetch.REST != "GET /api/v1/stories/0003-ccc" || spv.Fetch.MCP.Tool != "story_get" || spv.Fetch.MCP.Args["document"] != "0003-ccc" {
		t.Errorf("story fetch = %s (%v)", bigStory.Data, err)
	}

	del, err := FromDocEvent(Event{Type: "plan.deleted", Kind: "plan", ID: "0001-aaa", Operation: "delete", At: at}, route)
	if err != nil {
		t.Fatal(err)
	}
	if del.Type != "cloud.clued.plan.deleted" || del.Payload != TierNotice || del.Subject != "0001-aaa" || string(del.Data) != `{"operation":"delete"}` {
		t.Errorf("delete = %+v data %s", del, del.Data)
	}
	validated(t, del)

	tpl, err := FromDocEvent(Event{Type: TemplateUpdated, Kind: "story", TemplateID: "default", At: at}, route)
	if err != nil {
		t.Fatal(err)
	}
	if tpl.Type != "cloud.clued.template.updated" || tpl.Subject != "default" || tpl.Payload != TierNotice || tpl.Topic != "template" {
		t.Errorf("template = %+v", tpl)
	}
	validated(t, tpl)
	tdel, err := FromDocEvent(Event{Type: TemplateDeleted, Kind: "story", TemplateID: "default", Operation: "deleteTemplate", At: at}, route)
	if err != nil || tdel.Type != "cloud.clued.template.deleted" {
		t.Fatalf("template delete = %+v, %v", tdel, err)
	}
	validated(t, tdel)

	if _, err := FromDocEvent(Event{Type: "weird.thing"}, route); err == nil {
		t.Error("an unknown event type mapped")
	}
}

type recorder struct {
	mu  sync.Mutex
	got []CloudEvent
}

func (r *recorder) Publish(e CloudEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, e)
}

func (r *recorder) types() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.got {
		out = append(out, e.Type)
	}
	return out
}

func TestBridgeForwardsAndStops(t *testing.T) {
	bus := New()
	rec := &recorder{}
	route := Route{Namespace: "ns", Project: "p"}
	stop := Bridge(bus, rec, route)
	bus.Publish(Event{Type: "story.created", Kind: "story", ID: "0001-aaa", Document: docOf("story", "0001-aaa", "b"), At: time.Now().UTC().Format(model.TimestampLayout)})
	bus.Publish(Event{Type: "story.deleted", Kind: "story", ID: "0001-aaa"})
	if got := strings.Join(rec.types(), ","); got != "cloud.clued.story.created,cloud.clued.story.deleted" {
		t.Fatalf("forwarded %s", got)
	}
	if rec.got[0].Route != route {
		t.Errorf("route = %+v", rec.got[0].Route)
	}
	stop()
	bus.Publish(Event{Type: "story.deleted", Kind: "story", ID: "0002-bbb"})
	if len(rec.types()) != 2 {
		t.Fatalf("an event arrived after stop: %v", rec.types())
	}
}

func TestBridgeFeedsAHub(t *testing.T) {
	h := NewHub(HubOptions{Epoch: "ep"})
	s := h.Subscribe(Viewer{Namespace: "ns", Project: "p"})
	defer s.Close()
	if _, err := s.Add(Selector{Topics: []string{"story"}}, nil); err != nil {
		t.Fatal(err)
	}
	bus := New()
	defer Bridge(bus, h, Route{Namespace: "ns", Project: "p"})()
	bus.Publish(Event{Type: "story.updated", Kind: "story", ID: "0001-aaa", Operation: "setStatus", Document: docOf("story", "0001-aaa", "b")})
	select {
	case e := <-s.C:
		if e.Type != "cloud.clued.story.updated" || e.Subject != "0001-aaa" || e.Seq == 0 {
			t.Errorf("event = %+v", e)
		}
	case <-time.After(guard):
		t.Fatal("the hub stream got nothing")
	}
}
