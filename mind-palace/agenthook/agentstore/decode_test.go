package agentstore_test

import (
	"errors"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

func TestDecodeStoredPicksAdapterByCluedAgent(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	codex := session.Doc{
		"_id": "x", "account_id": "a", "host": "h", "created_at": at, "enrichments": map[string]any{},
		"agent_event": map[string]any{"v": 1}, "clued_agent": "codex",
		"session_id": "s1", "hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_use_id": "c1",
		"tool_input": map[string]any{"command": "ls"}, "cwd": "/repo", "turn_id": "t1",
	}
	ev, err := agentstore.Decode(codex)
	if err != nil || ev.Agent != "codex" || ev.Kind != agenthook.KindToolPre || !ev.Time.Equal(at) {
		t.Fatalf("codex: %+v, %v", ev, err)
	}
	if ev.Tool == nil || ev.Tool.Command != "ls" {
		t.Errorf("codex tool = %+v", ev.Tool)
	}

	cc := session.Doc{"session_id": "s1", "hook_event_name": "Stop", "created_at": at}
	if ev, err = agentstore.Decode(cc); err != nil || ev.Agent != "claude-code" || ev.Kind != agenthook.KindAgentStop {
		t.Errorf("no clued_agent: %+v, %v", ev, err)
	}
}

func TestDecodeStoredCluedRecord(t *testing.T) {
	for _, n := range session.CluedRecordNames {
		if _, err := agentstore.Decode(session.Doc{"hook_event_name": n}); !errors.Is(err, agentstore.ErrCluedRecord) {
			t.Errorf("%s: err = %v", n, err)
		}
	}
}

func TestDecodeStoredUnknownAgent(t *testing.T) {
	if _, err := agentstore.Decode(session.Doc{"hook_event_name": "Stop", "clued_agent": "nope"}); err == nil || errors.Is(err, agentstore.ErrCluedRecord) {
		t.Errorf("err = %v", err)
	}
}

func TestDecodeStoredMetadataOnlyFile(t *testing.T) {
	doc := session.Doc{
		"session_id": "s1", "hook_event_name": "PostToolUse", "tool_name": "Edit", "tool_use_id": "c1",
		"tool_input": map[string]any{"file_path": "/repo/a.txt"}, "created_at": "2026-01-02T03:04:05Z",
	}
	ev, err := agentstore.Decode(doc)
	if err != nil || ev.Tool == nil || len(ev.Tool.Files) != 1 {
		t.Fatalf("%+v, %v", ev, err)
	}
	if f := ev.Tool.Files[0]; f.Path != "/repo/a.txt" || f.Op != agenthook.OpEdit || f.Old != "" || f.New != "" {
		t.Errorf("file = %+v", f)
	}
	if ev.Time.IsZero() {
		t.Error("string created_at not parsed")
	}
}
