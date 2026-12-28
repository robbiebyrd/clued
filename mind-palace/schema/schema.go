// Package schema validates create input and stored front matter against each
// kind's JSON Schema (draft 2020-12). The embedded schemas' enumerations are
// replaced at load time with the configured types, statuses, priorities and
// efforts so configuration and validation never disagree.
package schema

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/kind"
)

//go:embed plan.schema.json
var planSchemaJSON []byte

//go:embed story.schema.json
var storySchemaJSON []byte

// Raw returns the unmodified embedded schema for a kind.
func Raw(k string) []byte {
	switch k {
	case kind.Story:
		return append([]byte(nil), storySchemaJSON...)
	default:
		return append([]byte(nil), planSchemaJSON...)
	}
}

func schemaURL(k string) string { return "https://clued.dev/schemas/" + k + ".schema.json" }

// Validator holds the schemas for one kind and configuration, compiled at
// the first validation: a palace that is only read, as at a session's start,
// does not pay for them.
type Validator struct {
	kind string
	doc  map[string]any

	once   sync.Once
	err    error // compiling failed: a mistake in the embedded schema
	create *jsonschema.Schema
	stored *jsonschema.Schema
	fm     *jsonschema.Schema
	body   *jsonschema.Schema
}

// New prepares a kind's schema with the configuration's enumerations applied.
func New(k string, cfg *config.KindConfig) (*Validator, error) {
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(Raw(k)))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode embedded %s schema: %w", k, err)
	}
	if cfg != nil {
		typeDef := "planType"
		if k == kind.Story {
			typeDef = "storyType"
		}
		patchEnum(doc, []string{"$defs", typeDef}, cfg.TypeNames())
		patchEnum(doc, []string{"$defs", "status"}, cfg.StatusNames())
		patchEnum(doc, []string{"$defs", "frontMatter", "properties", "priority"}, cfg.PriorityValues())
		patchEnum(doc, []string{"$defs", "frontMatter", "properties", "effort"}, cfg.EffortNames())
		// Keep the conditional sections for the built-in types only when
		// those types are still configured.
		filterTypeConditions(doc, cfg.TypeNames())
	}
	return &Validator{kind: k, doc: doc}, nil
}

// Compile compiles the schemas once; later calls return the same error. A
// caller that validates checks it first, so that a schema that does not
// compile is not reported as a fault of the document. An error is a mistake
// in the embedded schema: what New changes in it for a configuration (the
// enumerations of strings, the conditions on a type) leaves it a schema.
func (v *Validator) Compile() error {
	v.once.Do(func() {
		c := jsonschema.NewCompiler()
		c.AssertFormat()
		url := schemaURL(v.kind)
		if v.err = c.AddResource(url, v.doc); v.err != nil {
			return
		}
		for _, s := range []struct {
			to         **jsonschema.Schema
			name, frag string
		}{
			{&v.create, "create", ""},
			{&v.stored, "stored front matter", "#/$defs/storedFrontMatter"},
			{&v.fm, "front matter", "#/$defs/frontMatter"},
			{&v.body, "body", "#/$defs/body"},
		} {
			var err error
			if *s.to, err = c.Compile(url + s.frag); err != nil {
				v.err = fmt.Errorf("compile %s %s schema: %w", v.kind, s.name, err)
				return
			}
		}
	})
	return v.err
}

// validate checks instance against the schema s points at.
func (v *Validator) validate(s **jsonschema.Schema, instance any) []string {
	if err := v.Compile(); err != nil {
		return []string{err.Error()}
	}
	return problems((*s).Validate(toInstance(instance)))
}

// Kind returns the kind this validator checks.
func (v *Validator) Kind() string { return v.kind }

// JSON returns the effective (patched) schema document.
func (v *Validator) JSON() []byte {
	b, _ := json.MarshalIndent(v.doc, "", "  ")
	return b
}

// ValidateCreate checks a create input (slug, frontMatter, body).
func (v *Validator) ValidateCreate(instance any) []string {
	return v.validate(&v.create, instance)
}

// ValidateStoredFrontMatter checks the front matter of a written document.
func (v *Validator) ValidateStoredFrontMatter(instance any) []string {
	return v.validate(&v.stored, instance)
}

// ValidateFrontMatter checks front matter without requiring managed fields.
func (v *Validator) ValidateFrontMatter(instance any) []string {
	return v.validate(&v.fm, instance)
}

// ValidateBody checks a body.
func (v *Validator) ValidateBody(instance any) []string {
	return v.validate(&v.body, instance)
}

// toInstance converts any Go value into the generic JSON form the validator
// expects (maps, slices, json.Number, strings, bools, nil).
func toInstance(x any) any {
	b, err := json.Marshal(x)
	if err != nil {
		return x
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		return x
	}
	return inst
}

var printer = message.NewPrinter(language.English)

// problems flattens a validation error into "location: message" strings by
// walking the error tree: every leaf failure is reported with the JSON
// pointer of the offending value.
func problems(err error) []string {
	if err == nil {
		return nil
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return []string{err.Error()}
	}
	seen := map[string]bool{}
	var list []string
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			loc := "/" + strings.Join(e.InstanceLocation, "/")
			msg := loc + ": " + e.ErrorKind.LocalizedString(printer)
			if !seen[msg] {
				seen[msg] = true
				list = append(list, msg)
			}
			return
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	if len(list) == 0 {
		list = append(list, ve.Error())
	}
	sort.Strings(list)
	return list
}

func patchEnum(doc map[string]any, path []string, values []string) {
	node := any(doc)
	for _, key := range path {
		m, ok := node.(map[string]any)
		if !ok {
			return
		}
		node = m[key]
	}
	m, ok := node.(map[string]any)
	if !ok {
		return
	}
	enum := make([]any, len(values))
	for i, v := range values {
		enum[i] = v
	}
	m["enum"] = enum
}

func filterTypeConditions(doc map[string]any, types []string) {
	all, ok := doc["allOf"].([]any)
	if !ok {
		return
	}
	known := map[string]bool{}
	for _, t := range types {
		known[t] = true
	}
	var kept []any
	for _, cond := range all {
		m, _ := cond.(map[string]any)
		typ := conditionType(m)
		if typ == "" || known[typ] {
			kept = append(kept, cond)
		}
	}
	if len(kept) == 0 {
		delete(doc, "allOf") // an allOf must not be empty
		return
	}
	doc["allOf"] = kept
}

// RequiredParts lists the parts of body.design that the creation schema
// requires of a document of type typ, in the schema's order.
func (v *Validator) RequiredParts(typ string) []string {
	all, _ := v.doc["allOf"].([]any)
	var out []string
	for _, cond := range all {
		m, _ := cond.(map[string]any)
		if typ == "" || conditionType(m) != typ {
			continue
		}
		node := m
		for _, key := range []string{"then", "properties", "body", "properties", "design"} {
			node, _ = node[key].(map[string]any)
		}
		required, _ := node["required"].([]any)
		for _, r := range required {
			if part, ok := r.(string); ok {
				out = append(out, part)
			}
		}
	}
	return out
}

func conditionType(cond map[string]any) string {
	ifm, _ := cond["if"].(map[string]any)
	props, _ := ifm["properties"].(map[string]any)
	fm, _ := props["frontMatter"].(map[string]any)
	fmProps, _ := fm["properties"].(map[string]any)
	t, _ := fmProps["type"].(map[string]any)
	s, _ := t["const"].(string)
	return s
}
