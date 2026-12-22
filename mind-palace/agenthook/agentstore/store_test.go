package agentstore_test

import (
	"context"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

type recorder struct {
	session.Store
	got []session.Doc
}

func (r *recorder) InsertHookEvent(_ context.Context, ev session.Doc) error {
	r.got = append(r.got, ev)
	return nil
}

func insert(t *testing.T, ev session.Doc, adapters map[string]agenthook.Adapter) session.Doc {
	t.Helper()
	r := &recorder{}
	if err := agentstore.Wrap(r, adapters).InsertHookEvent(context.Background(), ev); err != nil || len(r.got) != 1 {
		t.Fatalf("insert: %v, %d stored", err, len(r.got))
	}
	return r.got[0]
}

func TestUndecodableAndUnknownAgentsGetKindOther(t *testing.T) {
	adapters := map[string]agenthook.Adapter{"claude-code": claudecode.New()}
	for name, ev := range map[string]session.Doc{
		"unknown agent": {"hook_event_name": "Stop", "clued_agent": "nope"},
		"bad payload":   {"hook_event_name": "PreToolUse", "tool_input": make(chan int)},
	} {
		ae, _ := insert(t, ev, adapters)["agent_event"].(map[string]any)
		if ae["kind"] != "other" || ae["native"] != ev["hook_event_name"] {
			t.Errorf("%s: agent_event = %v", name, ae)
		}
	}
}

func TestExistingAgentEventIsKept(t *testing.T) {
	ev := session.Doc{"hook_event_name": "Stop", "agent_event": map[string]any{"v": 1, "kind": "x"}}
	if ae := insert(t, ev, nil)["agent_event"].(map[string]any); ae["kind"] != "x" {
		t.Errorf("agent_event replaced: %v", ae)
	}
}

func TestInputIsNotMutated(t *testing.T) {
	ev := session.Doc{"hook_event_name": "Stop", "session_id": "s"}
	insert(t, ev, map[string]agenthook.Adapter{"claude-code": claudecode.New()})
	if _, ok := ev["agent_event"]; ok {
		t.Errorf("caller's document changed")
	}
}
