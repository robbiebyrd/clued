package enrichers

import (
	"context"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/structpatch"
)

func changesFile(op agenthook.FileOpKind) bool {
	switch op {
	case agenthook.OpWrite, agenthook.OpEdit, agenthook.OpDelete, agenthook.OpMove:
		return true
	}
	return false
}

// EditDiffStatsV2 counts, per file a finished tool call wrote, edited,
// deleted or moved, the lines it added and removed, and names the span the
// edit touched when the call's response carried a structuredPatch. The
// result is {"files": [{file_path, op, lines_added, lines_removed,
// net_change, span}]}. A call stored without its content (metadata only, or
// redacted) gives zero counts and no span.
var EditDiffStatsV2 = session.Enricher{
	Name:       "edit-diff-stats-v2",
	Collection: "hook_events",
	Enabled:    true,
	Matches: func(doc session.Doc) bool {
		ev, ok := decodeHook(doc)
		if !ok || ev.Kind != agenthook.KindToolPost || ev.Tool == nil {
			return false
		}
		for _, f := range ev.Tool.Files {
			if changesFile(f.Op) {
				return true
			}
		}
		return false
	},
	Enrich: func(_ context.Context, doc session.Doc, _ session.Lookup) (any, error) {
		ev, ok := decodeHook(doc)
		if !ok || ev.Tool == nil {
			return map[string]any{"files": []any{}}, nil
		}
		span := ""
		if s, ok := structpatch.Parse(doc.ToolResponse()["structuredPatch"]); ok {
			span = s.Span
		}
		// A file is a path: ops on one path within the call (a MultiEdit's
		// edits) merge into one entry, so a reader finds the call's real
		// totals for it. The patch rides on one op of the file; the others
		// add nothing of their own.
		patched := map[string]bool{}
		for _, f := range ev.Tool.Files {
			if len(f.Hunks) > 0 {
				patched[f.Path] = true
			}
		}
		files := []any{}
		byPath := map[string]map[string]any{}
		for _, f := range ev.Tool.Files {
			if !changesFile(f.Op) {
				continue
			}
			added, removed := opLines(f, patched[f.Path])
			entry := byPath[f.Path]
			if entry == nil {
				entry = map[string]any{"file_path": f.Path, "op": string(f.Op), "lines_added": 0, "lines_removed": 0, "net_change": 0, "span": ""}
				byPath[f.Path] = entry
				files = append(files, entry)
			}
			entry["lines_added"] = entry["lines_added"].(int) + added
			entry["lines_removed"] = entry["lines_removed"].(int) + removed
			entry["net_change"] = entry["lines_added"].(int) - entry["lines_removed"].(int)
			if len(f.Hunks) > 0 {
				entry["span"] = span
			}
		}
		return map[string]any{"files": files}, nil
	},
}

func init() { session.Register(EditDiffStatsV2) }

// opLines is what one op added and removed: the hunks' totals when it has
// them; nothing when another op of the same file carries the patch; else
// the lines of New for a write, the lines of New and Old for an edit.
func opLines(f agenthook.FileOp, filePatched bool) (added, removed int) {
	if len(f.Hunks) > 0 {
		for _, h := range f.Hunks {
			added += len(h.Added)
			removed += len(h.Removed)
		}
		return added, removed
	}
	if filePatched {
		return 0, 0
	}
	switch f.Op {
	case agenthook.OpWrite:
		return countTextLines(f.New), 0
	case agenthook.OpEdit:
		return countTextLines(f.New), countTextLines(f.Old)
	}
	return 0, 0
}

// countTextLines counts newline-separated lines; the empty string has none and
// a trailing newline starts one more.
func countTextLines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}
