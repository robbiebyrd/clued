package redact_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// LineExcluded says of a line what the store does with it.
func TestLineExcludedIsWhatTheStoreDoes(t *testing.T) {
	bash := func(input map[string]any) any {
		return map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant",
			"content": []any{map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": input}}}}
	}
	excluded := 0
	for i, line := range []any{
		map[string]any{"type": "user", "cwd": "/secret/x"},
		map[string]any{"type": "user", "cwd": "/w"},
		map[string]any{"type": "user", "cwd": "file:///secret/x"},
		map[string]any{"type": "user", "cwd": "file://%zz"},
		map[string]any{"type": "user", "cwd": "../secret"},
		map[string]any{"type": "user", "cwd": "sub"},
		map[string]any{"type": "user"},
		map[string]any{"raw": "no JSON, /secret"},
		"text",
		nil,
		bash(map[string]any{"command": "ls /secret"}),
		bash(map[string]any{"command": "ls", "workdir": "/secret"}),
		bash(map[string]any{"command": "ls", "working_directory": "../secret"}),
	} {
		for _, cwd := range []string{"/w", "/secret/y", ""} {
			t.Run(fmt.Sprintf("%d in %q", i, cwd), func(t *testing.T) {
				inner := memsession.New()
				st, err := redact.FromConfig(inner, session.Config{ExcludePaths: []string{"/secret"}}, redact.OnePerson())
				must(t, err)
				if cwd != "" {
					must(t, inner.UpsertSession(context.Background(), session.Session{SessionID: "s1", AccountID: account, Cwd: cwd, LastSeen: time.Now()}))
				}
				store := redact.Excluding(st)
				got := store.LineExcluded(line, cwd)
				if store.SessionExcluded(account, "s1") {
					t.Error("the question marks the session")
				}
				must(t, st.UpsertTranscriptLines(context.Background(), []session.TranscriptLine{{SessionID: "s1", AccountID: account, Line: line}}))
				if dropped := store.SessionExcluded(account, "s1"); got != dropped {
					t.Errorf("LineExcluded = %v, the store excludes the session: %v", got, dropped)
				}
				if got {
					excluded++
				}
			})
		}
	}
	if excluded == 0 {
		t.Error("no line is excluded")
	}
}

func TestExcluding(t *testing.T) {
	r, _ := redact.New(nil)
	inner := memsession.New()
	paths := redact.Wrap(inner, nil, redact.Paths{"/secret"})
	if redact.Excluding(inner) != nil || redact.Excluding(nil) != nil || redact.Excluding(redact.Wrap(inner, r, nil)) != nil {
		t.Error("a store without excluded folders is given")
	}
	if redact.Excluding(agentstore.Wrap(paths, nil)) != paths {
		t.Error("the store is not found inside another")
	}
}
