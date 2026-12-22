package events

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// AsyncAPIPath is the repository-relative path of the AsyncAPI document.
const AsyncAPIPath = "docs/events/asyncapi.yaml"

//go:generate go run ./internal/genagentevent

const envelopeFile = "envelope.json"

//go:embed schemas/v1/*.json
var schemaFS embed.FS

// Schema returns the JSON Schema of an event type.
func Schema(typ string) ([]byte, bool) {
	if _, ok := Lookup(typ); !ok {
		return nil, false
	}
	b, err := schemaFS.ReadFile("schemas/v1/" + Short(typ) + ".json")
	if err != nil {
		return nil, false
	}
	return b, true
}

// EnvelopeSchema returns the JSON Schema of the envelope (envelope.json).
func EnvelopeSchema() []byte {
	b, err := schemaFS.ReadFile("schemas/v1/" + envelopeFile)
	if err != nil {
		panic("events: the embedded envelope schema is missing: " + err.Error())
	}
	return b
}

var (
	compileOnce sync.Once
	compiler    *jsonschema.Compiler
	compileErr  error
	// compileMu serialises Compile: the compiler is not safe for concurrent
	// use (a compiled schema's Validate is).
	compileMu sync.Mutex
)

// compileSchema compiles (or returns the compiled) schema at url.
func compileSchema(c *jsonschema.Compiler, url string) (*jsonschema.Schema, error) {
	compileMu.Lock()
	defer compileMu.Unlock()
	return c.Compile(url)
}

func schemaCompiler() (*jsonschema.Compiler, error) {
	compileOnce.Do(func() {
		c := jsonschema.NewCompiler()
		entries, err := schemaFS.ReadDir("schemas/v1")
		if err != nil {
			compileErr = err
			return
		}
		for _, e := range entries {
			b, err := schemaFS.ReadFile("schemas/v1/" + e.Name())
			if err != nil {
				compileErr = err
				return
			}
			doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
			if err != nil {
				compileErr = fmt.Errorf("events: schema %s: %w", e.Name(), err)
				return
			}
			if err := c.AddResource(SchemaBase+e.Name(), doc); err != nil {
				compileErr = fmt.Errorf("events: schema %s: %w", e.Name(), err)
				return
			}
		}
		compiler = c
	})
	return compiler, compileErr
}

// ValidateEvent checks a serialized event against the envelope schema and
// then its data against the type's schema. Preview and notice data are
// checked against the schema's $defs.preview or $defs.notice.
func ValidateEvent(raw []byte) error {
	c, err := schemaCompiler()
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("events: event is not JSON: %w", err)
	}
	env, err := compileSchema(c, SchemaBase+envelopeFile)
	if err != nil {
		return err
	}
	if err := env.Validate(inst); err != nil {
		return fmt.Errorf("events: envelope: %w", err)
	}
	var head struct {
		Type    string          `json:"type"`
		Schema  string          `json:"dataschema"`
		Payload Tier            `json:"cluedpayload"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return err
	}
	if _, ok := Lookup(head.Type); !ok {
		return fmt.Errorf("%w: %q", ErrUnknownType, head.Type)
	}
	if want := SchemaBase + Short(head.Type) + ".json"; head.Schema != want {
		return fmt.Errorf("events: dataschema %q does not match type %s (want %q)", head.Schema, head.Type, want)
	}
	target := SchemaBase + Short(head.Type) + ".json"
	switch head.Payload {
	case TierPreview:
		target += "#/$defs/preview"
	case TierNotice:
		target += "#/$defs/notice"
	}
	sch, err := compileSchema(c, target)
	if err != nil {
		return err
	}
	data, err := jsonschema.UnmarshalJSON(bytes.NewReader(head.Data))
	if err != nil {
		return errors.New("events: data is not JSON")
	}
	if head.Payload != TierFull {
		if _, ok := data.(map[string]any); !ok {
			return fmt.Errorf("events: %s data of %s is not an object", head.Payload, head.Type)
		}
	}
	if err := sch.Validate(data); err != nil {
		return fmt.Errorf("events: data of %s: %w", head.Type, err)
	}
	return nil
}
