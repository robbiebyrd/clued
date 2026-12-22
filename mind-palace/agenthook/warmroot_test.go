package agenthook

import "testing"

func TestWarmRoot(t *testing.T) {
	at := func(k Kind, cwd string) *Event { return &Event{Kind: k, Session: Session{CWD: cwd}} }
	for _, tc := range []struct {
		name  string
		event *Event
		root  string
		ok    bool
	}{
		{"session.start", at(KindSessionStart, "/work/a"), "/work/a", true},
		{"prompt.submitted", at(KindPromptSubmitted, "/work/a"), "/work/a", true},
		{"tool.post", at(KindToolPost, "/work/a"), "/work/a", true},
		{"file.edited", at(KindFileEdited, "/work/a"), "/work/a", true},
		{"agent.stop", at(KindAgentStop, "/work/a"), "/work/a", true},
		{"cwd.changed is the new directory", at(KindCwdChanged, "/work/b"), "/work/b", true},
		{"cleaned", at(KindAgentStop, "/work/a/../b/"), "/work/b", true},
		{"cwd.changed without a directory", at(KindCwdChanged, ""), "", false},
		{"cwd.changed relative", at(KindCwdChanged, "b"), "", false},
		{"session.end", at(KindSessionEnd, "/work/a"), "", false},
		{"subagent.stop", at(KindSubagentStop, "/work/a"), "", false},
		{"tool.pre", at(KindToolPre, "/work/a"), "", false},
		{"worktree.remove", at(KindWorktreeRemove, "/work/a"), "", false},
		{"no kind", at("", "/work/a"), "", false},
		{"relative cwd", at(KindAgentStop, "work/a"), "", false},
		{"missing cwd", at(KindAgentStop, ""), "", false},
		{"nil event", nil, "", false},
	} {
		root, ok := WarmRoot(tc.event)
		if root != tc.root || ok != tc.ok {
			t.Errorf("%s: WarmRoot = %q, %v, want %q, %v", tc.name, root, ok, tc.root, tc.ok)
		}
	}
}
