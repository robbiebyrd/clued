package enrichers

import (
	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// decodeHook decodes a stored hook-event document through its agent's
// adapter, never reading the stored agent_event projection (an older writer
// has none). It reports false for a clued record, an unknown agent or a
// payload the adapter rejects.
func decodeHook(doc session.Doc) (*agenthook.Event, bool) {
	ev, err := agentstore.Decode(doc)
	return ev, err == nil && ev != nil
}
