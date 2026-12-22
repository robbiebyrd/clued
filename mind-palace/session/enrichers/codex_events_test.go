package enrichers

import (
	"context"
	"reflect"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// Codex events stored between the plan 1 and plan 2 releases were marked
// skipped for good by enrichers that knew only Claude Code's names; these
// run the five hook-event enrichers on Codex documents.

func codexDoc(event string, fields session.Doc) session.Doc {
	doc := session.Doc{"hook_event_name": event, "clued_agent": "codex", "session_id": "s", "turn_id": "t"}
	for k, v := range fields {
		doc[k] = v
	}
	return doc
}

func enrichOf(t *testing.T, e session.Enricher, doc session.Doc) any {
	t.Helper()
	if !e.Matches(doc) {
		t.Fatalf("%s does not match %v", e.Name, doc)
	}
	got, err := e.Enrich(context.Background(), doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCodexShellEventIsMatchedByBashBinaries(t *testing.T) {
	doc := codexDoc("PreToolUse", session.Doc{"tool_use_id": "c1", "tool_name": "Bash", "tool_input": map[string]any{"command": "cd x && go test ./... | tee out"}})
	got := enrichOf(t, BashBinaries, doc).(binariesResult)
	if want := []string{"go", "tee"}; !reflect.DeepEqual(got.Binaries, want) {
		t.Errorf("got %v, want %v", got.Binaries, want)
	}
}

func TestCodexShellEventIsMatchedByBashOutcome(t *testing.T) {
	post := func(output any) session.Doc {
		return codexDoc("PostToolUse", session.Doc{"tool_use_id": "c1", "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}, "tool_response": output})
	}
	ok := enrichOf(t, BashOutcome, post("Exit code: 0\nWall time: 0.1 seconds\nOutput:\nREADME.md\ncalc.py\n")).(bashOutcomeResult)
	if want := (bashOutcomeResult{Success: true, OutputLines: 3}); ok != want {
		t.Errorf("success: got %+v, want %+v", ok, want)
	}
	failed := enrichOf(t, BashOutcome, post("Exit code: 2\nWall time: 0.1 seconds\nOutput:\nls: cannot access 'x'\n")).(bashOutcomeResult)
	if want := (bashOutcomeResult{HasError: true, OutputLines: 2}); failed != want {
		t.Errorf("failure: got %+v, want %+v", failed, want)
	}
	if BashOutcome.Matches(codexDoc("PreToolUse", session.Doc{"tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}})) {
		t.Error("a PreToolUse has no outcome")
	}
}

func TestCodexToolEventIsMatchedByToolClassifier(t *testing.T) {
	for tool, want := range map[string]toolClassResult{
		"Bash":        {"shell_exec", false},
		"apply_patch": {"file_edit", false},
		"web_search":  {"web_fetch", true},
		"unknown":     {"other", false},
	} {
		doc := codexDoc("PreToolUse", session.Doc{"tool_use_id": "c1", "tool_name": tool, "tool_input": map[string]any{"command": "x"}})
		if got := enrichOf(t, ToolClassifier, doc).(toolClassResult); got != want {
			t.Errorf("%s: got %+v, want %+v", tool, got, want)
		}
	}
}

func TestCodexPromptIsMatchedByPromptFeatures(t *testing.T) {
	doc := codexDoc("UserPromptSubmit", session.Doc{"prompt": "fix the failing test in the parser please"})
	got := enrichOf(t, PromptFeatures, doc).(promptFeaturesResult)
	if got.WordCount != 8 || got.Intent == nil || *got.Intent != "instruction" || !got.LooksLikeTaskStart {
		t.Errorf("got %+v", got)
	}
}

func TestCodexSessionModelIsTheHookModel(t *testing.T) {
	doc := codexDoc("SessionStart", session.Doc{"model": "gpt-6-luna", "source": "startup"})
	got := enrichOf(t, HookModel, doc).(ModelResult)
	if want := (ModelResult{Model: "gpt-6-luna", Source: ModelSourceEvent}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestClaudeCodeShellOutcomeKeepsItsShape(t *testing.T) {
	post := func(response map[string]any) session.Doc {
		return session.Doc{"hook_event_name": "PostToolUse", "session_id": "s", "tool_name": "Bash", "tool_input": map[string]any{"command": "go test"}, "tool_response": response}
	}
	got := enrichOf(t, BashOutcome, post(map[string]any{"stdout": "a\nb[truncated]", "stderr": ""})).(bashOutcomeResult)
	if want := (bashOutcomeResult{Success: true, OutputLines: 2, Truncated: true}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	got = enrichOf(t, BashOutcome, post(map[string]any{"stdout": "", "stderr": "boom"})).(bashOutcomeResult)
	if want := (bashOutcomeResult{HasError: true}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestHookEnrichersDoNotMatchCluedRecordsOrUnknownAgents(t *testing.T) {
	for _, e := range []session.Enricher{BashBinaries, BashOutcome, ToolClassifier, PromptFeatures} {
		for _, doc := range []session.Doc{
			{"hook_event_name": "LimitsSampled", "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}, "prompt": "hi"},
			{"hook_event_name": "PreToolUse", "clued_agent": "nope", "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}},
		} {
			if e.Matches(doc) {
				t.Errorf("%s matched %v", e.Name, doc)
			}
		}
	}
}
