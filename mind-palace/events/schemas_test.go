package events

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"
)

func schemaFiles(t *testing.T) []string {
	t.Helper()
	paths, err := filepath.Glob("schemas/v1/*.json")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range paths {
		out = append(out, filepath.Base(p))
	}
	sort.Strings(out)
	return out
}

func TestEveryTypeHasSchema(t *testing.T) {
	var want []string
	for _, ti := range Types() {
		want = append(want, Short(ti.Type)+".json")
	}
	var got []string
	for _, f := range schemaFiles(t) {
		if f != "envelope.json" && f != "agent-event.json" {
			got = append(got, f)
		}
	}
	sort.Strings(want)
	if strings.Join(want, ",") != strings.Join(got, ",") {
		t.Fatalf("schema files differ from catalogue\nwant %v\n got %v", want, got)
	}
	for _, ti := range Types() {
		if _, ok := Schema(ti.Type); !ok {
			t.Errorf("Schema(%s) not found", ti.Type)
		}
	}
	if _, ok := Schema("cloud.clued.nope.nope"); ok {
		t.Error("Schema of an unknown type returned ok")
	}
}

func TestSchemaIDsMatchDataschema(t *testing.T) {
	for _, ti := range Types() {
		raw, ok := Schema(ti.Type)
		if !ok {
			t.Fatalf("no schema for %s", ti.Type)
		}
		var s struct {
			ID string `json:"$id"`
		}
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		if want := SchemaBase + Short(ti.Type) + ".json"; s.ID != want {
			t.Errorf("%s: $id %q, want %q", ti.Type, s.ID, want)
		}
	}
}

func goldens(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, ti := range Types() {
		b, err := os.ReadFile(filepath.Join("testdata", "golden", Short(ti.Type)+".json"))
		if err != nil {
			t.Fatalf("golden for %s: %v", ti.Type, err)
		}
		out[ti.Type] = b
	}
	return out
}

func TestGoldensValidate(t *testing.T) {
	for typ, raw := range goldens(t) {
		if err := ValidateEvent(raw); err != nil {
			t.Errorf("%s: %v", typ, err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		if m["type"] != typ {
			t.Errorf("golden type %v, want %s", m["type"], typ)
		}
		m["specversion"] = "0.3"
		bad, _ := json.Marshal(m)
		if err := ValidateEvent(bad); err == nil {
			t.Errorf("%s: specversion 0.3 validated", typ)
		}
	}
}

func TestValidateEventRejects(t *testing.T) {
	raw := goldens(t)["cloud.clued.session.state_changed"]
	mutate := func(f func(m map[string]any)) []byte {
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		f(m)
		b, _ := json.Marshal(m)
		return b
	}
	cases := map[string][]byte{
		"not json":                   []byte("{"),
		"missing data":               mutate(func(m map[string]any) { delete(m, "data") }),
		"bad data":                   mutate(func(m map[string]any) { m["data"] = map[string]any{"to": 3} }),
		"unknown type":               mutate(func(m map[string]any) { m["type"] = "cloud.clued.nope.nope" }),
		"negative seq":               mutate(func(m map[string]any) { m["cluedseq"] = -1 }),
		"dataschema of another type": mutate(func(m map[string]any) { m["dataschema"] = SchemaBase + "session.started.json" }),
		"bad tier":                   mutate(func(m map[string]any) { m["cluedpayload"] = "huge" }),
		"notice non-obj":             mutate(func(m map[string]any) { m["cluedpayload"] = "notice"; m["data"] = "x" }),
		"preview non-obj":            mutate(func(m map[string]any) { m["cluedpayload"] = "preview"; m["data"] = []any{} }),
	}
	for name, b := range cases {
		if err := ValidateEvent(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	ok := mutate(func(m map[string]any) {
		m["cluedpayload"] = "notice"
		m["data"] = map[string]any{"subject": "s"}
	})
	if err := ValidateEvent(ok); err != nil {
		t.Errorf("notice with object data: %v", err)
	}
}

func TestAsyncAPIListsEveryType(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", AsyncAPIPath))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		AsyncAPI string `yaml:"asyncapi"`
		Channels map[string]struct {
			Address  string         `yaml:"address"`
			Bindings map[string]any `yaml:"bindings"`
			Messages map[string]any `yaml:"messages"`
		} `yaml:"channels"`
		Operations map[string]struct {
			Action string `yaml:"action"`
		} `yaml:"operations"`
		Components struct {
			Messages map[string]struct {
				ContentType string `yaml:"contentType"`
				Payload     struct {
					Ref string `yaml:"$ref"`
				} `yaml:"payload"`
			} `yaml:"messages"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(doc.AsyncAPI, "3.") {
		t.Errorf("asyncapi %q", doc.AsyncAPI)
	}
	ch, ok := doc.Channels["events"]
	if !ok || ch.Address != "/ws" {
		t.Fatalf("channel events = %+v", ch)
	}
	if _, ok := ch.Bindings["ws"]; !ok {
		t.Error("channel events has no ws binding")
	}
	if doc.Operations["subscribe"].Action != "send" || doc.Operations["receiveEvent"].Action != "receive" {
		t.Errorf("operations = %+v", doc.Operations)
	}
	for _, ti := range Types() {
		n := strings.ReplaceAll(Short(ti.Type), ".", "_")
		if _, ok := ch.Messages[n]; !ok {
			t.Errorf("channel events lists no message %s", n)
		}
	}
	want := map[string]bool{}
	for _, ti := range Types() {
		want[strings.ReplaceAll(Short(ti.Type), ".", "_")] = true
	}
	for k, m := range doc.Components.Messages {
		if !want[k] {
			t.Errorf("message %s has no catalogue type", k)
			continue
		}
		delete(want, k)
		if m.ContentType != "application/cloudevents+json" {
			t.Errorf("%s: contentType %q", k, m.ContentType)
		}
	}
	for k := range want {
		t.Errorf("type %s missing from the AsyncAPI document", k)
	}
	for _, ti := range Types() {
		m, ok := doc.Components.Messages[strings.ReplaceAll(Short(ti.Type), ".", "_")]
		if !ok {
			continue
		}
		wantRef := "../../mind-palace/events/schemas/v1/" + Short(ti.Type) + ".json"
		if m.Payload.Ref != wantRef {
			t.Errorf("%s: payload ref %q, want %q", ti.Type, m.Payload.Ref, wantRef)
		}
		if _, err := os.Stat(filepath.Join("..", "..", "docs", "events", m.Payload.Ref)); err != nil {
			t.Errorf("%s: payload ref target: %v", ti.Type, err)
		}
	}
}

// ValidateEvent is called from many goroutines (one per stream of the
// conformance suite); compiling the schemas must not race.
func TestValidateEventConcurrently(t *testing.T) {
	gs := goldens(t)
	var wg sync.WaitGroup
	for range 8 {
		for typ, raw := range gs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := ValidateEvent(raw); err != nil {
					t.Errorf("%s: %v", typ, err)
				}
			}()
		}
	}
	wg.Wait()
}
