package cli

import (
	"strings"
	"testing"
)

func TestSessionLinks(t *testing.T) {
	sessionEnv(t, seedSessions(t))
	t.Setenv("CLAUDE_SESSION_ID", "")
	r := runSession(t, "links", "s1", "--add", "ACME-1", "--title", "Log in")
	if r.code != 0 || !strings.Contains(r.stdout, "ACME-1") || !strings.Contains(r.stdout, "Log in") {
		t.Fatalf("add: %+v", r)
	}
	t.Setenv("CLAUDE_SESSION_ID", "s1") // the default session
	r = runSession(t, "links", "--add", "o/r#7", "--add", "https://www.figma.com/design/abc/Name", "--remove", "ACME-1")
	if r.code != 0 || strings.Contains(r.stdout, "ACME-1") || !strings.Contains(r.stdout, "o/r#7") || !strings.Contains(r.stdout, "figma") {
		t.Fatalf("change: %+v", r)
	}
	for _, args := range [][]string{
		{"links", "--title", "x"},
		{"links", "--add", "A-1", "--add", "B-1", "--kind", "ticket"},
		{"links", "--add", "some words"},
		{"links", "--remove", "ACME-404"},
	} {
		if r := runSession(t, args...); r.code == 0 {
			t.Errorf("%v: %+v", args, r)
		}
	}
	// No session of this directory was captured.
	t.Setenv("CLAUDE_SESSION_ID", "")
	if r := runSession(t, "links"); r.code == 0 || !strings.Contains(r.stdout+r.stderr, "name one") {
		t.Errorf("no session: %+v", r)
	}
}
