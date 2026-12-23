// Package agentlinetest checks neutral records against ATIF v2.0's own JSON
// Schemas, for the tests of every agent's adapter.
package agentlinetest

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

//go:embed testdata/atif-v2.0/*.schema.json
var schemas embed.FS

const schemaURL = "https://atif.dev/schema/v2.0/"

var recordSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	files, err := fs.Glob(schemas, "testdata/atif-v2.0/*.schema.json")
	if err != nil {
		return nil, err
	}
	for _, name := range files {
		raw, err := schemas.ReadFile(name)
		if err != nil {
			return nil, err
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		if err := c.AddResource(schemaURL+path.Base(name), doc); err != nil {
			return nil, err
		}
	}
	return c.Compile(schemaURL + "atif-record.schema.json")
})

// Validate reports the first event of r that is no valid ATIF event. An
// event is one payload of a line, so it is first given what ATIF wants
// around it: the ids and a time. The facts of an Extension go into an
// extension record.
func Validate(r record.Record) error {
	schema, err := recordSchema()
	if err != nil {
		return err
	}
	for i, e := range r.Events {
		raw, err := json.Marshal(complete(i, e))
		if err != nil {
			return fmt.Errorf("event %d: %w", i, err)
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
		if err != nil {
			return fmt.Errorf("event %d: %w", i, err)
		}
		if err := schema.Validate(doc); err != nil {
			return fmt.Errorf("event %d: %w", i, err)
		}
		if n := payloads(e); n != 1 {
			return fmt.Errorf("event %d has %d payloads, want 1", i, n)
		}
		if err := checkRules(e); err != nil {
			return fmt.Errorf("event %d: %w", i, err)
		}
	}
	return nil
}

// complete is the event as an ATIF record.
func complete(i int, e record.Event) map[string]any {
	const trajectory = "trajectory-1"
	if e.Extension != nil && payloads(e) == 1 {
		return map[string]any{"type": "extension", "trajectory_id": trajectory,
			"extension": map[string]any{"namespace": record.Namespace, "data": e.Extension}}
	}
	event := struct {
		record.Event
		EventID   string `json:"event_id"`
		Timestamp string `json:"timestamp"`
	}{e, fmt.Sprintf("event-%d", i), "2026-01-15T10:00:00Z"}
	if e.Session != nil {
		return map[string]any{"type": "event", "session_id": "session-1", "event": event}
	}
	return map[string]any{"type": "event", "trajectory_id": trajectory, "event": event}
}

func payloads(e record.Event) int {
	n := 0
	for _, set := range []bool{e.Session != nil, e.Trajectory != nil, e.Step != nil, e.Action != nil, e.Extension != nil} {
		if set {
			n++
		}
	}
	return n
}

// checkRules are the rules of ATIF and of the design a schema cannot say.
func checkRules(e record.Event) error {
	if e.Action != nil && e.Action.Name == "" && e.Action.Output == nil && e.Action.Canonical == nil && e.Action.Extensions == nil {
		return fmt.Errorf("the update of action %s says nothing", e.Action.ActionID)
	}
	if e.Step == nil {
		return nil
	}
	if m := e.Step.Metrics; m != nil && m.InputTokens < m.CacheReadTokens+m.CacheWriteTokens {
		return fmt.Errorf("the input tokens do not include the cached ones")
	}
	var named, held []string
	for _, p := range e.Step.Content {
		if p.Type == record.PartAction {
			named = append(named, p.ActionID)
		}
	}
	for _, a := range e.Step.Actions {
		held = append(held, a.ActionID)
		if a.Extensions != nil && a.Output == nil {
			return fmt.Errorf("the call %s carries an extension", a.ActionID)
		}
	}
	if strings.Join(named, "\n") != strings.Join(held, "\n") {
		return fmt.Errorf("the content names the actions %q, the step holds %q", named, held)
	}
	return nil
}
