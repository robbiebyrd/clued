package events

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Payload tiers (the cluedpayload extension).
type Tier string

const (
	TierFull    Tier = "full"
	TierPreview Tier = "preview"
	TierNotice  Tier = "notice"
)

// ErrUnknownType is returned by Build for a type missing from the catalogue.
var ErrUnknownType = errors.New("events: unknown event type")

// Route says who may receive an event; it is never serialized.
type Route struct {
	// Account owns the event; "" means shared (single-tenant hubs only).
	Account string
	// Namespace is the store key the event belongs to.
	Namespace string
	// Project is the project slug.
	Project string
	// Session is the session id, for session-scoped events.
	Session string
}

// Fetch tells a consumer how to read the full state behind an event.
type Fetch struct {
	REST string    `json:"rest,omitempty"`
	MCP  *FetchMCP `json:"mcp,omitempty"`
}

// FetchMCP names an MCP tool call that returns the full state.
type FetchMCP struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args,omitempty"`
}

// CloudEvent is the CloudEvents 1.0 envelope with clued's extensions.
type CloudEvent struct {
	SpecVersion     string          `json:"specversion"`
	ID              string          `json:"id"`
	Source          string          `json:"source"`
	Type            string          `json:"type"`
	Subject         string          `json:"subject,omitempty"`
	Time            time.Time       `json:"time"`
	DataContentType string          `json:"datacontenttype"`
	DataSchema      string          `json:"dataschema"`
	Data            json.RawMessage `json:"data"`
	Seq             int64           `json:"cluedseq"`
	Epoch           string          `json:"cluedepoch"`
	Topic           string          `json:"cluedtopic"`
	Project         string          `json:"cluedproject,omitempty"`
	Session         string          `json:"cluedsession,omitempty"`
	Payload         Tier            `json:"cluedpayload"`

	Route Route `json:"-"`
}

// MarshalJSON writes Time as UTC with millisecond precision.
func (e CloudEvent) MarshalJSON() ([]byte, error) {
	type plain CloudEvent
	return json.Marshal(struct {
		plain
		Time string `json:"time"`
	}{plain(e), e.Time.UTC().Format("2006-01-02T15:04:05.000Z")})
}

// Spec is what a producer hands to Build.
type Spec struct {
	Type    string
	Route   Route
	Subject string
	At      time.Time
	// Data is the full payload.
	Data any
	// Preview replaces Data when it exceeds MaxFullBytes; it must encode to
	// a JSON object. Fetch is merged into it.
	Preview any
	Fetch   *Fetch
}

// Build makes an envelope from a spec. ID, Seq and Epoch are left for the hub.
func Build(s Spec) (CloudEvent, error) {
	ti, ok := Lookup(s.Type)
	if !ok {
		return CloudEvent{}, fmt.Errorf("%w: %q", ErrUnknownType, s.Type)
	}
	raw, err := json.Marshal(s.Data)
	if err != nil {
		return CloudEvent{}, fmt.Errorf("events: encode data of %s: %w", s.Type, err)
	}
	tier := TierFull
	if len(raw) > MaxFullBytes {
		obj := map[string]any{}
		tier = TierNotice
		if s.Preview != nil {
			pr, err := json.Marshal(s.Preview)
			if err != nil {
				return CloudEvent{}, fmt.Errorf("events: encode preview of %s: %w", s.Type, err)
			}
			if err := json.Unmarshal(pr, &obj); err != nil || obj == nil {
				return CloudEvent{}, fmt.Errorf("events: preview of %s is not a JSON object", s.Type)
			}
			tier = TierPreview
		}
		encode := func() error {
			if s.Fetch != nil {
				obj["fetch"] = s.Fetch
			}
			var err error
			raw, err = json.Marshal(obj)
			return err
		}
		if tier == TierNotice {
			obj["subject"] = s.Subject
		}
		if err := encode(); err != nil {
			return CloudEvent{}, fmt.Errorf("events: encode %s of %s: %w", tier, s.Type, err)
		}
		if tier == TierPreview && len(raw) > MaxFullBytes {
			// A preview built from unbounded producer values is still too
			// large: fall back to the notice.
			tier = TierNotice
			obj = map[string]any{"subject": s.Subject}
			if err := encode(); err != nil {
				return CloudEvent{}, fmt.Errorf("events: encode %s of %s: %w", tier, s.Type, err)
			}
		}
	}
	return CloudEvent{
		SpecVersion:     "1.0",
		Source:          sourceOf(s.Route.Project),
		Type:            s.Type,
		Subject:         s.Subject,
		Time:            s.At.UTC().Truncate(time.Millisecond),
		DataContentType: "application/json",
		DataSchema:      SchemaBase + Short(s.Type) + ".json",
		Data:            raw,
		Topic:           ti.Topic,
		Project:         s.Route.Project,
		Session:         s.Route.Session,
		Payload:         tier,
		Route:           s.Route,
	}, nil
}

// sourceOf is the CloudEvents source of an event in project ("" = account
// scope).
func sourceOf(project string) string {
	if project == "" {
		return "/accounts/self"
	}
	return "/projects/" + project
}

// InProject is e placed in project: its route, cluedproject and source.
// An empty project leaves e at account scope.
func (e CloudEvent) InProject(project string) CloudEvent {
	if project == "" {
		return e
	}
	e.Route.Project = project
	e.Project = project
	e.Source = sourceOf(project)
	return e
}
