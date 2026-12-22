package plugin_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type hookEntry struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Async   *bool  `json:"async"`
	Timeout int    `json:"timeout"`
}

type hookGroup struct {
	Matcher string      `json:"matcher"`
	Hooks   []hookEntry `json:"hooks"`
}

const writeGuardMatcher = "Write|Edit|MultiEdit|NotebookEdit|Bash|EnterPlanMode|ExitPlanMode"

// hookRunCommand is what hooks.json runs for every synchronous hook: the
// listeners registered in the binary (write guard, peer guard, stop guard,
// status review, prime) are picked by the event, not by the hook entry.
const hookRunCommand = `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" hook run --agent claude-code`

func TestHooksJSONRunsTheListenersAsABlockingPreToolUse(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Hooks map[string][]hookGroup `json:"hooks"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	var guard *hookGroup
	for i, g := range doc.Hooks["PreToolUse"] {
		for _, h := range g.Hooks {
			if h.Command == hookRunCommand {
				guard = &doc.Hooks["PreToolUse"][i]
			}
		}
	}
	if guard == nil {
		t.Fatal("guard group missing from PreToolUse")
	}
	if guard.Matcher != writeGuardMatcher {
		t.Errorf("matcher = %q", guard.Matcher)
	}
	if len(guard.Hooks) != 1 {
		t.Fatalf("hooks = %d, want 1", len(guard.Hooks))
	}
	h := guard.Hooks[0]
	if h.Type != "command" || h.Command != hookRunCommand {
		t.Errorf("hook = %+v", h)
	}
	if h.Async != nil {
		t.Error("a blocking hook must not set async")
	}
}

// readHooksJSON parses the plugin's hooks/hooks.json.
func readHooksJSON(t *testing.T) map[string][]hookGroup {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Hooks map[string][]hookGroup `json:"hooks"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Hooks
}

// findHook returns the hook under event whose command has the given suffix.
func findHook(groups []hookGroup, suffix string) *hookEntry {
	for _, g := range groups {
		for i, h := range g.Hooks {
			if strings.HasSuffix(h.Command, suffix) {
				return &g.Hooks[i]
			}
		}
	}
	return nil
}

func TestHooksJSONRunsStopGuardSynchronouslyOnStop(t *testing.T) {
	hooks := readHooksJSON(t)
	h := findHook(hooks["Stop"], "/scripts/clued\" hook run --agent claude-code")
	if h == nil {
		t.Fatal("hook run missing from Stop (the stop guard)")
	}
	if h.Type != "command" || !strings.HasPrefix(h.Command, `"${CLAUDE_PLUGIN_ROOT}/scripts/clued"`) {
		t.Errorf("hook = %+v", *h)
	}
	if h.Async != nil {
		t.Error("a blocking hook must not set async")
	}
	if findHook(hooks["Stop"], "/hooks/event-relay\"") == nil {
		t.Error("Stop must still be relayed to the daemon")
	}
}

// Status review and prime answer SessionStart, the review also each prompt
// (throttled by the binary), all through one synchronous hook run: an async
// hook's output is not added as context.
func TestHooksJSONRunsTheSynchronousListenersOnSessionStartAndPrompts(t *testing.T) {
	hooks := readHooksJSON(t)
	for _, ev := range []string{"SessionStart", "UserPromptSubmit", "Stop", "PreToolUse"} {
		n := 0
		for _, g := range hooks[ev] {
			for _, h := range g.Hooks {
				if h.Command == hookRunCommand {
					n++
					if h.Async != nil || h.Type != "command" {
						t.Errorf("%s: %+v, want a synchronous command hook", ev, h)
					}
				}
			}
		}
		if n != 1 {
			t.Errorf("%s runs `hook run` %d times, want once", ev, n)
		}
	}
	for ev, groups := range hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				for _, old := range []string{" hook status-review", " hook prime", " hook stop-guard", " hook write-guard", " hook peer-guard", " hook relay"} {
					if strings.Contains(h.Command, old) {
						t.Errorf("%s still registers the removed subcommand: %q", ev, h.Command)
					}
				}
			}
		}
	}
}

func TestHooksJSONRunsNoClaudeRememberIngest(t *testing.T) {
	hooks := readHooksJSON(t)
	for ev, groups := range hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				if strings.Contains(h.Command, "memory-ingest") {
					t.Errorf("%s still runs %s", ev, h.Command)
				}
			}
		}
	}
	if len(hooks["SessionEnd"]) != 1 || findHook(hooks["SessionEnd"], "/hooks/event-relay\"") == nil {
		t.Errorf("SessionEnd = %+v, want only the relay (it starts the memory run)", hooks["SessionEnd"])
	}
}
