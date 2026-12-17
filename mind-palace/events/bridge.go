package events

import (
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/model"
)

// docTimestamp is the layout of Event.At (model.TimestampLayout).
const docTimestamp = model.TimestampLayout

// defaultOperation is the operation of an event whose writer named none.
const defaultOperation = "store"

// docData is the full payload of a plan or story event.
type docData struct {
	Operation string          `json:"operation"`
	Document  *model.Document `json:"document"`
}

// docPreview is the payload of a plan or story event too large for full.
type docPreview struct {
	Operation   string             `json:"operation"`
	FrontMatter *model.FrontMatter `json:"frontMatter"`
	Path        string             `json:"path,omitempty"`
}

// opData is the notice payload of a delete and of a template event.
type opData struct {
	Operation string `json:"operation"`
}

// FromDocEvent maps a palace event ("<kind>.<action>", "template.*") to its
// CloudEvent for route r: a plan or story write is full ({operation,
// document}) or, past MaxFullBytes, a preview ({operation, frontMatter,
// path} with the fetch block); a delete and every template event is a
// notice ({operation}) whose subject is the document or template id.
func FromDocEvent(e Event, r Route) (CloudEvent, error) {
	op := e.Operation
	if op == "" {
		op = defaultOperation
	}
	at, err := time.Parse(docTimestamp, e.At)
	if err != nil {
		at = time.Now()
	}
	typ := TypePrefix + e.Type
	switch e.Type {
	case TemplateUpdated, TemplateDeleted:
		return notice(Spec{Type: typ, Route: r, Subject: e.TemplateID, At: at}, op)
	}
	if strings.HasSuffix(e.Type, "."+ActionDeleted) || e.Document == nil {
		return notice(Spec{Type: typ, Route: r, Subject: e.ID, At: at}, op)
	}
	d := e.Document
	id := d.ID()
	if e.Kind == "" {
		e.Kind, _, _ = strings.Cut(e.Type, ".")
	}
	// The service API's route takes the kind's plural (/api/v1/plans/{id});
	// the MCP get tool takes the id as "document".
	collection := e.Kind
	if k, ok := kind.Get(e.Kind); ok {
		collection = k.Plural
	}
	return Build(Spec{
		Type:    typ,
		Route:   r,
		Subject: id,
		At:      at,
		Data:    docData{Operation: op, Document: d},
		Preview: docPreview{Operation: op, FrontMatter: &d.FrontMatter, Path: d.Path},
		Fetch: &Fetch{
			REST: "GET /api/v1/" + collection + "/" + id,
			MCP:  &FetchMCP{Tool: e.Kind + "_get", Args: map[string]any{"document": id}},
		},
	})
}

// notice builds an event whose data is only the operation, tagged notice.
func notice(s Spec, op string) (CloudEvent, error) {
	s.Data = opData{Operation: op}
	ce, err := Build(s)
	if err != nil {
		return CloudEvent{}, err
	}
	ce.Payload = TierNotice
	return ce, nil
}

// Bridge republishes every event of bus to p as a CloudEvent routed with r
// (an event that does not map is dropped). It is built on Bus.Observe, so
// no event is lost to a full subscriber buffer. stop ends it.
func Bridge(bus *Bus, p Publisher, r Route) (stop func()) {
	return bus.Observe(func(e Event) {
		if ce, err := FromDocEvent(e, r); err == nil {
			p.Publish(ce)
		}
	})
}
