package codex_test

import (
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
)

func TestCommandString(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"bash", "-lc", "ls -la"}, "ls -la"},
		{[]string{"zsh", "-c", "echo hi"}, "echo hi"},
		{[]string{"git", "commit", "-m", "a b"}, "git commit -m 'a b'"},
		{[]string{"sh"}, "sh"},
		{nil, ""},
		{[]string{"echo", "it's", ""}, `echo 'it'\''s' ''`},
	} {
		if got := codex.CommandString(c.argv); got != c.want {
			t.Errorf("%q = %q, want %q", c.argv, got, c.want)
		}
	}
}
