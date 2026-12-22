package enrichers

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

type bashOutcomeResult struct {
	Success     bool `json:"success" bson:"success"`
	HasError    bool `json:"has_error" bson:"has_error"`
	OutputLines int  `json:"output_lines" bson:"output_lines"`
	Truncated   bool `json:"truncated" bson:"truncated"`
}

// BashOutcome records whether a Bash call wrote to stderr and how much it printed.
var BashOutcome = session.Enricher{
	Name:       "bash-outcome",
	Collection: "hook_events",
	Enabled:    true,
	Matches: func(doc session.Doc) bool {
		ev, ok := decodeHook(doc)
		return ok && ev.Kind == agenthook.KindToolPost && ev.Tool != nil && ev.Tool.Kind == agenthook.ToolShell
	},
	Enrich: func(_ context.Context, doc session.Doc, _ session.Lookup) (any, error) {
		ev, ok := decodeHook(doc)
		if !ok || ev.Tool == nil {
			return bashOutcomeResult{Success: true}, nil
		}
		stdout, success := shellOutput(ev.Tool)
		return bashOutcomeResult{
			Success:     success,
			HasError:    !success,
			OutputLines: countTextLines(stdout),
			Truncated:   strings.Contains(stdout, "[truncated]"),
		}, nil
	},
}

func init() { session.Register(BashOutcome) }

// isFalsy mirrors JavaScript truthiness for decoded JSON/BSON values.
func isFalsy(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case float64:
		return x == 0
	case int:
		return x == 0
	case int32:
		return x == 0
	case int64:
		return x == 0
	}
	return false
}

// shellOutput reads a finished shell call's output and whether it succeeded.
// Claude Code's output is an object with stdout and stderr (stderr written
// is a failure, as ever). Codex's is a string, "Exit code: N ... Output:"
// followed by the output; a non-zero exit is a failure.
func shellOutput(t *agenthook.Tool) (stdout string, success bool) {
	success = t.Error == ""
	var object map[string]any
	if json.Unmarshal(t.Output, &object) == nil && object != nil {
		stdout, _ = object["stdout"].(string)
		return stdout, success && isFalsy(object["stderr"])
	}
	var text string
	if json.Unmarshal(t.Output, &text) != nil {
		return "", success
	}
	if m := codexExit.FindStringSubmatch(text); m != nil {
		success = success && m[1] == "0"
		text = text[len(m[0]):]
	}
	return text, success
}

var codexExit = regexp.MustCompile(`^Exit code: (-?\d+)\nWall time:[^\n]*\nOutput:\n`)
