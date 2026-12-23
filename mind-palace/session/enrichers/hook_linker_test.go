package enrichers

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

func insertHookEvent(t *testing.T, store *memsession.Store, sessionID, toolName, toolUseID string) {
	t.Helper()
	ev := session.Doc{"session_id": sessionID, "tool_name": toolName, "tool_use_id": toolUseID, "created_at": time.Now(),
		"agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.pre", "tool": map[string]any{"name": toolName, "call_id": toolUseID}}}
	if err := store.InsertHookEvent(context.Background(), ev); err != nil {
		t.Fatalf("InsertHookEvent: %v", err)
	}
}

func hookLinkerOf(t *testing.T, store *memsession.Store, doc session.Doc) hookLinkerResult {
	t.Helper()
	r, err := HookLinker.Enrich(context.Background(), doc, store)
	if err != nil {
		t.Fatalf("Enrich: %v", err)
	}
	return r.(hookLinkerResult)
}

func TestHookLinkerMetadata(t *testing.T) {
	if HookLinker.Name != "hook-linker" || HookLinker.Collection != "transcript_lines" {
		t.Fatalf("name/collection = %q/%q", HookLinker.Name, HookLinker.Collection)
	}
	if !HookLinker.Enabled || HookLinker.BatchLimit != 20 {
		t.Fatalf("enabled/batch = %v/%d", HookLinker.Enabled, HookLinker.BatchLimit)
	}
}

func TestHookLinkerMatchesAllDocs(t *testing.T) {
	if !HookLinker.Matches(session.Doc{}) || !HookLinker.Matches(session.Doc{"anything": 1}) {
		t.Fatal("expected match")
	}
}

func TestHookLinkerEmptyForLineWithoutToolUse(t *testing.T) {
	r := hookLinkerOf(t, memsession.New(), session.Doc{"line": map[string]any{"display": "hello", "sessionId": "x"}})
	if r.ToolUseIDs == nil || r.HookEventIDs == nil || len(r.ToolUseIDs) != 0 || len(r.HookEventIDs) != 0 {
		t.Fatalf("got %#v", r)
	}
	if got := jsonString(t, r); got != `{"tool_use_ids":[],"hook_event_ids":[]}` {
		t.Fatalf("got %s", got)
	}
}

func TestHookLinkerLinksAttachmentToolUseID(t *testing.T) {
	store := memsession.New()
	insertHookEvent(t, store, "sess-hook-test", "Bash", "test-tuid-1")
	insertHookEvent(t, store, "sess-hook-test", "Bash", "other")

	r := hookLinkerOf(t, store, session.Doc{
		"session_id": "sess-hook-test",
		"line":       map[string]any{"attachment": map[string]any{"type": "hook_success", "toolUseID": "test-tuid-1", "hookEvent": "PostToolUse"}},
	})
	if !reflect.DeepEqual(r.ToolUseIDs, []string{"test-tuid-1"}) || len(r.HookEventIDs) != 1 {
		t.Fatalf("got %#v", r)
	}
	want, _ := store.HookEventIDsByToolUse(context.Background(), "", "sess-hook-test", []string{"test-tuid-1"})
	if !reflect.DeepEqual(r.HookEventIDs, want) {
		t.Fatalf("ids = %v, want %v", r.HookEventIDs, want)
	}
}

func TestHookLinkerLinksAssistantToolUseBlocks(t *testing.T) {
	store := memsession.New()
	insertHookEvent(t, store, "sess-hook-test-2", "Read", "test-tuid-2")

	r := hookLinkerOf(t, store, session.Doc{
		"session_id": "sess-hook-test-2",
		"line":       lineWithAssistantBlocks(map[string]any{"type": "tool_use", "id": "test-tuid-2", "name": "Read", "input": map[string]any{"file_path": "/x"}}),
	})
	if !reflect.DeepEqual(r.ToolUseIDs, []string{"test-tuid-2"}) || len(r.HookEventIDs) != 1 {
		t.Fatalf("got %#v", r)
	}
}

func TestHookLinkerNoMatchingHookEvent(t *testing.T) {
	r := hookLinkerOf(t, memsession.New(), session.Doc{
		"session_id": "no-session",
		"line":       map[string]any{"attachment": map[string]any{"type": "hook_success", "toolUseID": "nonexistent-id"}},
	})
	if !reflect.DeepEqual(r.ToolUseIDs, []string{"nonexistent-id"}) || r.HookEventIDs == nil || len(r.HookEventIDs) != 0 {
		t.Fatalf("got %#v", r)
	}
}

func TestHookLinkerDeduplicatesToolUseIDs(t *testing.T) {
	line := lineWithAssistantBlocks(map[string]any{"type": "tool_use", "id": "duplicate-id", "name": "Bash", "input": map[string]any{}})
	line["attachment"] = map[string]any{"type": "hook_success", "toolUseID": "duplicate-id"}
	r := hookLinkerOf(t, memsession.New(), session.Doc{"session_id": "sess-dedup", "line": line})
	if !reflect.DeepEqual(r.ToolUseIDs, []string{"duplicate-id"}) {
		t.Fatalf("got %#v", r.ToolUseIDs)
	}
}

func TestHookLinkerKeepsFirstSeenOrder(t *testing.T) {
	line := lineWithAssistantBlocks(
		map[string]any{"type": "tool_use", "id": "b"},
		map[string]any{"type": "tool_use", "id": "c"},
	)
	line["attachment"] = map[string]any{"toolUseID": "a"}
	r := hookLinkerOf(t, memsession.New(), session.Doc{"session_id": "s", "line": line})
	if !reflect.DeepEqual(r.ToolUseIDs, []string{"a", "b", "c"}) {
		t.Fatalf("got %#v", r.ToolUseIDs)
	}
}

func TestHookLinkerOnlyLinksSameSession(t *testing.T) {
	store := memsession.New()
	insertHookEvent(t, store, "other-session", "Bash", "shared-id")
	r := hookLinkerOf(t, store, session.Doc{
		"session_id": "this-session",
		"line":       map[string]any{"attachment": map[string]any{"toolUseID": "shared-id"}},
	})
	if len(r.HookEventIDs) != 0 {
		t.Fatalf("got %#v", r)
	}
}

// TestHookLinkerLinksSameAccount stores each agent's hook event as its hook
// sends it, once per account under the same session and call id: a line links
// only its own account's event, and a line stored without an account only the
// event stored without one.
func TestHookLinkerLinksSameAccount(t *testing.T) {
	for _, tc := range []struct {
		name  string
		event session.Doc
		line  map[string]any
	}{
		{"claude-code", session.Doc{"hook_event_name": "PreToolUse", "tool_name": "Read", "tool_input": map[string]any{"file_path": "/x"}, "tool_use_id": "call-1"},
			lineWithAssistantBlocks(map[string]any{"type": "tool_use", "id": "call-1", "name": "Read"})},
		{"codex", session.Doc{"hook_event_name": "PreToolUse", "clued_agent": "codex", "turn_id": "t", "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}, "tool_use_id": "call-1"},
			lineWithAssistantBlocks(map[string]any{"type": "tool_use", "id": "call-1", "name": "Bash"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, store := context.Background(), memsession.New()
			w := agentstore.Wrap(store, map[string]agenthook.Adapter{"claude-code": claudecode.New(), "codex": codex.New()})
			accounts := []string{"acc-a", "acc-b", ""}
			for _, account := range accounts {
				ev := session.Doc{"session_id": "s", "created_at": time.Now()}
				for k, v := range tc.event {
					ev[k] = v
				}
				if account != "" {
					ev["account_id"] = account
				}
				if err := w.InsertHookEvent(ctx, ev); err != nil {
					t.Fatal(err)
				}
			}
			stored, err := store.Unenriched(ctx, "hook_events", "probe", 10)
			if err != nil || len(stored) != len(accounts) {
				t.Fatalf("stored = %v, %v", stored, err)
			}
			idOf := map[string]string{}
			for _, d := range stored {
				account, _ := d.String("account_id")
				idOf[account], _ = d.String("_id")
			}
			for _, account := range accounts {
				doc := session.Doc{"session_id": "s", "line": tc.line}
				if account != "" {
					doc["account_id"] = account
				}
				if got, want := hookLinkerOf(t, store, doc).HookEventIDs, []string{idOf[account]}; !reflect.DeepEqual(got, want) {
					t.Errorf("account %q: linked %v, want %v", account, got, want)
				}
			}
			foreign := session.Doc{"session_id": "s", "account_id": "acc-c", "line": tc.line}
			if got := hookLinkerOf(t, store, foreign).HookEventIDs; len(got) != 0 {
				t.Errorf("an account without events is linked to %v", got)
			}
		})
	}
}

func TestHookLinkerIgnoresNonStringIDs(t *testing.T) {
	r := hookLinkerOf(t, memsession.New(), session.Doc{"session_id": "s", "line": lineWithAssistantBlocks(
		map[string]any{"type": "tool_use", "id": 7},
		map[string]any{"type": "text", "id": "not-a-tool-use"},
	)})
	if len(r.ToolUseIDs) != 0 {
		t.Fatalf("got %#v", r.ToolUseIDs)
	}
}
