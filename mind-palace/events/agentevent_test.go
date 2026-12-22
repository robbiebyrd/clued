package events_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agenthooktest"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
)

func readJSON(t *testing.T, path string) any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return v
}

func TestHookSchemasCarryAgentEvent(t *testing.T) {
	want := readJSON(t, "schemas/v1/agent-event.json")
	paths, _ := filepath.Glob("schemas/v1/hook.*.json")
	if len(paths) == 0 {
		t.Fatal("no hook schemas")
	}
	for _, p := range paths {
		s := readJSON(t, p).(map[string]any)
		got := s["properties"].(map[string]any)["agent_event"]
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: properties.agent_event differs from agent-event.json (run go generate ./events/)", p)
		}
	}
}

func agentEventSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	b, err := os.ReadFile("schemas/v1/agent-event.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("https://example.test/agent-event.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("https://example.test/agent-event.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestProjectionValidatesAgainstSchema(t *testing.T) {
	schema := agentEventSchema(t)
	n := 0
	for _, c := range []struct {
		dir string
		a   agenthook.Adapter
	}{
		{"../agenthook/claudecode/testdata/payloads", claudecode.New()},
		{"../agenthook/codex/testdata/payloads", codex.New()},
	} {
		paths, _ := filepath.Glob(filepath.Join(c.dir, "*.json"))
		if len(paths) == 0 {
			t.Fatalf("no fixtures in %s", c.dir)
		}
		for _, p := range paths {
			b, _ := os.ReadFile(p)
			ev, err := c.a.Decode(b, agenthooktest.Now)
			if err != nil || ev == nil {
				continue // a fixture of a malformed payload
			}
			raw, _ := json.Marshal(agenthook.Projection(ev))
			inst, _ := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
			if err := schema.Validate(inst); err != nil {
				t.Errorf("%s: %v\n%s", p, err, raw)
			}
			n++
		}
	}
	if n < 20 {
		t.Errorf("only %d fixtures validated", n)
	}
}

func TestAgentEventSchemaRejectsUnknownFields(t *testing.T) {
	schema := agentEventSchema(t)
	for name, raw := range map[string]string{
		"top":  `{"v":1,"prompt":"x"}`,
		"tool": `{"v":1,"tool":{"input":"x"}}`,
		"kind": `{"v":1,"kind":"nope"}`,
	} {
		inst, _ := jsonschema.UnmarshalJSON(bytes.NewReader([]byte(raw)))
		if err := schema.Validate(inst); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
