package enrichers

import (
	"context"
	"regexp"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// FileTrackerV2 records each file a tool call is about to touch (neutral
// ops: read, list, write, edit, delete, move), with its language and what
// kind of artifact it is. The result is {"files": [{file_path, op, language,
// artifact_type}]}, one entry per file the call names.
var FileTrackerV2 = session.Enricher{
	Name:       "file-tracker-v2",
	Collection: "hook_events",
	Enabled:    true,
	Matches: func(doc session.Doc) bool {
		ev, ok := decodeHook(doc)
		return ok && ev.Kind == agenthook.KindToolPre && ev.Tool != nil && len(ev.Tool.Files) > 0
	},
	Enrich: func(_ context.Context, doc session.Doc, _ session.Lookup) (any, error) {
		ev, ok := decodeHook(doc)
		if !ok || ev.Tool == nil {
			return map[string]any{"files": []any{}}, nil
		}
		files := make([]any, 0, len(ev.Tool.Files))
		seen := map[string]bool{}
		for _, f := range ev.Tool.Files {
			if seen[f.Path] {
				continue // one entry per file: a path
			}
			seen[f.Path] = true
			entry := map[string]any{"file_path": f.Path, "op": string(f.Op), "language": nil, "artifact_type": nil}
			if p := nonEmpty(session.ExtToLang(f.Path)); p != nil {
				entry["language"] = *p
			}
			if p := nonEmpty(detectArtifact(f.Path)); p != nil {
				entry["artifact_type"] = *p
			}
			files = append(files, entry)
		}
		return map[string]any{"files": files}, nil
	},
}

func init() { session.Register(FileTrackerV2) }

var (
	testDirSegment   = regexp.MustCompile(`/tests?/`)
	specDirSegment   = regexp.MustCompile(`/specs?/`)
	planDirSegment   = regexp.MustCompile(`/plans?/`)
	testFilePattern  = regexp.MustCompile(`\.(test|spec)\.[^.]+$`)
	specFilename     = regexp.MustCompile(`\b(spec|design|architecture)\b`)
	planFilename     = regexp.MustCompile(`\b(plan|roadmap|todo)\b`)
	configExtensions = map[string]bool{".json": true, ".yaml": true, ".yml": true, ".toml": true, ".env": true}
	sourceExtensions = map[string]bool{
		".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
		".py": true, ".rb": true, ".go": true, ".rs": true, ".java": true, ".c": true, ".cpp": true, ".cs": true,
		".sh": true, ".bash": true, ".html": true, ".css": true, ".scss": true, ".vue": true, ".svelte": true,
		".sql": true, ".graphql": true,
	}
)

// detectArtifact classifies a path as plan, spec, doc, test, config or code;
// "" when it is none of them. Directory context beats filename keywords.
func detectArtifact(path string) string {
	if path == "" {
		return ""
	}
	lower := hookEventLower(path)
	base := lower[strings.LastIndex(lower, "/")+1:]
	ext := ""
	if dot := strings.LastIndex(base, "."); dot >= 0 {
		ext = base[dot:]
	}

	switch {
	case testDirSegment.MatchString(lower):
		return "test"
	case specDirSegment.MatchString(lower):
		return "spec"
	case planDirSegment.MatchString(lower):
		return "plan"
	case testFilePattern.MatchString(lower):
		return "test"
	case specFilename.MatchString(base):
		return "spec"
	case planFilename.MatchString(base):
		return "plan"
	case ext == ".md" || ext == ".mdx":
		return "doc"
	case configExtensions[ext]:
		return "config"
	case sourceExtensions[ext]:
		return "code"
	}
	return ""
}

// nonEmpty returns a pointer to s, or nil (stored as null) when s is empty.
func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
