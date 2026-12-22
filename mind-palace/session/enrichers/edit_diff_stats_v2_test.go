package enrichers

import (
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// statsOf runs edit-diff-stats-v2 on a Claude Code PostToolUse document.
func statsOf(t *testing.T, tool string, input map[string]any, response map[string]any) []map[string]any {
	t.Helper()
	doc := session.Doc{"hook_event_name": "PostToolUse", "session_id": "s", "tool_name": tool, "tool_input": input}
	if response != nil {
		doc["tool_response"] = response
	}
	return filesOf(t, EditDiffStatsV2, doc)
}

func expectStats(t *testing.T, got map[string]any, path, op string, added, removed int, span string) {
	t.Helper()
	want := map[string]any{"file_path": path, "op": op, "lines_added": added, "lines_removed": removed, "net_change": added - removed, "span": span}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %s = %#v, want %#v (entry %v)", path, k, got[k], v, got)
		}
	}
}

func TestEditDiffStatsV2NameAndCollection(t *testing.T) {
	if EditDiffStatsV2.Name != "edit-diff-stats-v2" || EditDiffStatsV2.Collection != "hook_events" || !EditDiffStatsV2.Enabled {
		t.Errorf("unexpected metadata: %+v", EditDiffStatsV2)
	}
}

func TestEditDiffStatsV2MatchesPostToolUseThatChangesFiles(t *testing.T) {
	for _, tool := range []string{"Write", "Edit"} {
		doc := session.Doc{"hook_event_name": "PostToolUse", "tool_name": tool, "tool_input": map[string]any{"file_path": "/a.go"}}
		if !EditDiffStatsV2.Matches(doc) {
			t.Errorf("%s should match", tool)
		}
	}
	for name, doc := range map[string]session.Doc{
		"read":          {"hook_event_name": "PostToolUse", "tool_name": "Read", "tool_input": map[string]any{"file_path": "/a.go"}},
		"pre":           {"hook_event_name": "PreToolUse", "tool_name": "Edit", "tool_input": map[string]any{"file_path": "/a.go"}},
		"bash":          {"hook_event_name": "PostToolUse", "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}},
		"empty":         {},
		"clued record":  {"hook_event_name": "LimitsSampled", "tool_name": "Edit", "tool_input": map[string]any{"file_path": "/a.go"}},
		"unknown agent": {"hook_event_name": "PostToolUse", "clued_agent": "nope", "tool_name": "Edit", "tool_input": map[string]any{"file_path": "/a.go"}},
	} {
		if EditDiffStatsV2.Matches(doc) {
			t.Errorf("%s should not match", name)
		}
	}
}

func TestEditDiffStatsV2EditCountsOldAndNewLines(t *testing.T) {
	got := statsOf(t, "Edit", map[string]any{"file_path": "/a.go", "old_string": "line1\nline2\nline3", "new_string": "line1\nline2"}, nil)
	if len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	expectStats(t, got[0], "/a.go", "edit", 2, 3, "")
	got = statsOf(t, "Edit", map[string]any{"file_path": "/a.go", "old_string": "a", "new_string": "a\nb\nc"}, nil)
	expectStats(t, got[0], "/a.go", "edit", 3, 1, "")
	got = statsOf(t, "Edit", map[string]any{"file_path": "/a.go", "old_string": "", "new_string": ""}, nil)
	expectStats(t, got[0], "/a.go", "edit", 0, 0, "")
}

func TestEditDiffStatsV2WriteCountsContent(t *testing.T) {
	got := statsOf(t, "Write", map[string]any{"file_path": "/x.ts", "content": "a\nb\nc"}, nil)
	expectStats(t, got[0], "/x.ts", "write", 3, 0, "")
	got = statsOf(t, "Write", map[string]any{"file_path": "/x.ts", "content": "a\n"}, nil)
	expectStats(t, got[0], "/x.ts", "write", 2, 0, "") // a trailing newline starts one more line, as ever
	got = statsOf(t, "Write", map[string]any{"file_path": "/x.ts", "content": ""}, nil)
	expectStats(t, got[0], "/x.ts", "write", 0, 0, "")
}

func TestEditDiffStatsV2HunksGiveTheCountsAndTheSpan(t *testing.T) {
	got := statsOf(t, "Edit", map[string]any{"file_path": "/repo/a.go", "old_string": "b", "new_string": "c\nd"},
		map[string]any{"filePath": "/repo/a.go", "structuredPatch": []any{
			map[string]any{"oldStart": 10.0, "oldLines": 1.0, "newStart": 10.0, "newLines": 2.0, "lines": []any{"-b", "+c", "+d"}},
			map[string]any{"oldStart": 30.0, "oldLines": 2.0, "newStart": 31.0, "newLines": 2.0, "lines": []any{" x", "-y", "+z"}},
		}})
	if len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	// Hunk totals beat the old_string/new_string counts (1 and 2 lines).
	expectStats(t, got[0], "/repo/a.go", "edit", 3, 2, "L10-32")
}

func TestEditDiffStatsV2MultiEditIsOneEntryWithTheTotals(t *testing.T) {
	edits := []any{map[string]any{"old_string": "a", "new_string": "b\nc"}, map[string]any{"old_string": "d\ne", "new_string": "f"}}
	got := statsOf(t, "MultiEdit", map[string]any{"file_path": "/a.go", "edits": edits}, nil)
	if len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	expectStats(t, got[0], "/a.go", "edit", 3, 3, "")

	// With the patch, its totals count once (it rides on one of the edits).
	got = statsOf(t, "MultiEdit", map[string]any{"file_path": "/a.go", "edits": edits}, map[string]any{"structuredPatch": []any{
		map[string]any{"oldStart": 1.0, "oldLines": 3.0, "newStart": 1.0, "newLines": 3.0, "lines": []any{"-a", "+b", " m", "-c", "+d"}},
	}})
	if len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	expectStats(t, got[0], "/a.go", "edit", 2, 2, "L1-3")
}

func TestFileTrackerV2MultiEditIsOneEntry(t *testing.T) {
	edits := []any{map[string]any{"old_string": "a", "new_string": "b"}, map[string]any{"old_string": "c", "new_string": "d"}}
	if files := trackedFiles(t, "MultiEdit", map[string]any{"file_path": "/a.go", "edits": edits}); len(files) != 1 {
		t.Errorf("got %v", files)
	}
}

func TestEditDiffStatsV2CodexPatchOfThreeFilesCountsEachFile(t *testing.T) {
	patch := "*** Begin Patch\n*** Update File: calc.py\n@@\n def add(a, b):\n+    \"\"\"Add.\"\"\"\n+    x = 1\n-    pass\n     return a + b\n" +
		"*** Add File: hello.txt\n+hello\n+world\n*** Delete File: notes.txt\n*** End Patch"
	doc := session.Doc{
		"hook_event_name": "PostToolUse", "clued_agent": "codex", "session_id": "s", "turn_id": "t", "tool_use_id": "c1",
		"tool_name": "apply_patch", "tool_input": map[string]any{"command": patch},
		"tool_response": "Success. Updated the following files:\nA hello.txt\n",
	}
	got := filesOf(t, EditDiffStatsV2, doc)
	if len(got) != 3 {
		t.Fatalf("got %v", got)
	}
	expectStats(t, got[0], "calc.py", "edit", 2, 1, "")
	expectStats(t, got[1], "hello.txt", "write", 3, 0, "") // "hello\nworld\n": the trailing newline counts, as for a Write
	expectStats(t, got[2], "notes.txt", "delete", 0, 0, "")
}

func TestEditDiffStatsV2MetadataOnlyAndRedactedGiveZeroCounts(t *testing.T) {
	for name, input := range map[string]map[string]any{
		"metadata only": {"file_path": "/a.go"},
		"redacted":      {"file_path": "/a.go", "old_string": "", "new_string": ""},
	} {
		got := statsOf(t, "Edit", input, nil)
		if len(got) != 1 {
			t.Fatalf("%s: %v", name, got)
		}
		expectStats(t, got[0], "/a.go", "edit", 0, 0, "")
	}
	got := statsOf(t, "Write", map[string]any{"file_path": "/a.go"}, nil)
	expectStats(t, got[0], "/a.go", "write", 0, 0, "")
}

func TestEditDiffStatsV2DeleteAndMoveCountNothing(t *testing.T) {
	doc := session.Doc{
		"hook_event_name": "PostToolUse", "clued_agent": "codex", "session_id": "s", "turn_id": "t", "tool_use_id": "c1",
		"tool_name": "apply_patch", "tool_input": map[string]any{"command": "*** Begin Patch\n*** Delete File: a.txt\n*** Update File: b.md\n*** Move to: c/b.md\n@@\n x\n*** End Patch"},
	}
	got := filesOf(t, EditDiffStatsV2, doc)
	if len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	expectStats(t, got[0], "a.txt", "delete", 0, 0, "")
	expectStats(t, got[1], "c/b.md", "move", 0, 0, "")
}

func TestEditDiffStatsV2EnrichesADocumentWithoutAProjection(t *testing.T) {
	// An older writer stored no agent_event; a stored one is never read.
	doc := session.Doc{
		"hook_event_name": "PostToolUse", "session_id": "s", "tool_name": "Write", "tool_input": map[string]any{"file_path": "/a.go", "content": "a\nb"},
		"agent_event": map[string]any{"v": 1, "kind": "tool.post", "tool": map[string]any{"files": []any{}}},
	}
	got := filesOf(t, EditDiffStatsV2, doc)
	expectStats(t, got[0], "/a.go", "write", 2, 0, "")
}
