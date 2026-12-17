package session

import "testing"

func TestWarmRoot(t *testing.T) {
	for _, tc := range []struct {
		name  string
		event Doc
		root  string
		ok    bool
	}{
		{"SessionStart", Doc{"hook_event_name": "SessionStart", "cwd": "/work/a"}, "/work/a", true},
		{"UserPromptSubmit", Doc{"hook_event_name": "UserPromptSubmit", "cwd": "/work/a"}, "/work/a", true},
		{"PostToolUse", Doc{"hook_event_name": "PostToolUse", "cwd": "/work/a"}, "/work/a", true},
		{"FileChanged", Doc{"hook_event_name": "FileChanged", "cwd": "/work/a"}, "/work/a", true},
		{"Stop", Doc{"hook_event_name": "Stop", "cwd": "/work/a"}, "/work/a", true},
		{"CwdChanged", Doc{"hook_event_name": "CwdChanged", "cwd": "/work/a", "new_cwd": "/work/b"}, "/work/b", true},
		{"cleaned", Doc{"hook_event_name": "Stop", "cwd": "/work/a/../b/"}, "/work/b", true},
		{"CwdChanged without new_cwd", Doc{"hook_event_name": "CwdChanged", "cwd": "/work/a"}, "", false},
		{"CwdChanged relative new_cwd", Doc{"hook_event_name": "CwdChanged", "cwd": "/work/a", "new_cwd": "b"}, "", false},
		{"SessionEnd", Doc{"hook_event_name": "SessionEnd", "cwd": "/work/a"}, "", false},
		{"SubagentStop", Doc{"hook_event_name": "SubagentStop", "cwd": "/work/a"}, "", false},
		{"PreToolUse", Doc{"hook_event_name": "PreToolUse", "cwd": "/work/a"}, "", false},
		{"WorktreeRemove", Doc{"hook_event_name": "WorktreeRemove", "cwd": "/work/a"}, "", false},
		{"no name", Doc{"cwd": "/work/a"}, "", false},
		{"relative cwd", Doc{"hook_event_name": "Stop", "cwd": "work/a"}, "", false},
		{"missing cwd", Doc{"hook_event_name": "Stop"}, "", false},
		{"cwd not a string", Doc{"hook_event_name": "Stop", "cwd": 7}, "", false},
		{"nil event", nil, "", false},
	} {
		root, ok := WarmRoot(tc.event)
		if root != tc.root || ok != tc.ok {
			t.Errorf("%s: WarmRoot = %q, %v, want %q, %v", tc.name, root, ok, tc.root, tc.ok)
		}
	}
}
