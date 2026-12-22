package agentstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// ErrCluedRecord is returned by Decode for a record clued wrote itself
// (session.CluedRecordNames), which no agent adapter decodes.
var ErrCluedRecord = errors.New("agentstore: clued's own record")

// storeFields are the fields the store adds to the agent's payload; they
// are not part of what an adapter decodes.
var storeFields = []string{"_id", "account_id", "host", "created_at", "enrichments", "agent_event", "clued_agent"}

// Decode turns a stored hook-event document back into the neutral event:
// the document without the store's own fields is the agent's payload, handed
// to the adapter named by clued_agent ("claude-code" when absent) with
// created_at as the time. A clued record gives ErrCluedRecord.
func Decode(doc session.Doc) (*agenthook.Event, error) {
	name, _ := doc.String("hook_event_name")
	if isClued(name) {
		return nil, ErrCluedRecord
	}
	agent, _ := doc.String("clued_agent")
	if agent == "" {
		agent = defaultAgent
	}
	a, ok := adapters.Default()[agent]
	if !ok {
		return nil, fmt.Errorf("agentstore: no adapter for agent %q", agent)
	}
	payload := make(map[string]any, len(doc))
	for k, v := range doc {
		payload[k] = v
	}
	for _, k := range storeFields {
		delete(payload, k)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return a.Decode(raw, createdAt(doc["created_at"]))
}

// createdAt reads a stored created_at: a time, or an RFC 3339 string.
func createdAt(v any) time.Time {
	switch t := v.(type) {
	case time.Time:
		return t
	case string:
		if p, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return p
		}
	}
	return time.Time{}
}
