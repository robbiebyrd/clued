package enrichers

import (
	"context"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

type toolClassResult struct {
	Category   string `json:"category" bson:"category"`
	IsReadOnly bool   `json:"is_read_only" bson:"is_read_only"`
}

var toolClasses = map[agenthook.ToolKind]toolClassResult{
	agenthook.ToolFileRead:  {"file_read", true},
	agenthook.ToolFileWrite: {"file_write", false},
	agenthook.ToolFileEdit:  {"file_edit", false},
	agenthook.ToolShell:     {"shell_exec", false},
	agenthook.ToolFetch:     {"web_fetch", true},
	agenthook.ToolSearch:    {"code_search", true},
	agenthook.ToolTask:      {"agent_dispatch", false},
}

// ToolClassifier sorts each tool call into a category and read-only flag.
var ToolClassifier = session.Enricher{
	Name:       "tool-classifier",
	Collection: "hook_events",
	Enabled:    true,
	Matches: func(doc session.Doc) bool {
		ev, ok := decodeHook(doc)
		return ok && ev.Kind == agenthook.KindToolPre
	},
	Enrich: func(_ context.Context, doc session.Doc, _ session.Lookup) (any, error) {
		if ev, ok := decodeHook(doc); ok && ev.Tool != nil {
			if class, known := toolClasses[ev.Tool.Kind]; known {
				return class, nil
			}
		}
		return toolClassResult{Category: "other"}, nil
	},
}

func init() { session.Register(ToolClassifier) }
