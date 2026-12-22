package register_test

import (
	"os/exec"
	"runtime"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/register"
)

func TestQuoteIsStableAndRunsThroughTheShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell quoting")
	}
	for _, tc := range []struct{ in, want string }{
		{"/usr/bin/clued", "/usr/bin/clued"},
		{"/Users/Jo Smith/clued", `'/Users/Jo Smith/clued'`},
		{"/data/it's here", `'/data/it'\''s here'`},
		{`/data/say "hi"`, `'/data/say "hi"'`},
		{`/d/$HOME;rm`, `'/d/$HOME;rm'`},
		{"", "''"},
		{"/d/a\nb", "'/d/a\nb'"},
		{"/d/`id`", "'/d/`id`'"},
		{"/Users/Jösé/日本", "'/Users/Jösé/日本'"},
	} {
		if got := register.Quote(tc.in); got != tc.want {
			t.Errorf("Quote(%q) = %s, want %s", tc.in, got, tc.want)
		}
		// The same input, the same command: a hash over it is stable.
		if register.Quote(tc.in) != register.Quote(tc.in) {
			t.Errorf("Quote(%q) is not deterministic", tc.in)
		}
		// The shell reads it back as the one word it was given.
		out, err := exec.Command("sh", "-c", "printf %s "+register.Quote(tc.in)).Output()
		if err != nil || string(out) != tc.in {
			t.Errorf("sh read %q back as %q (%v)", tc.in, out, err)
		}
	}
}

func TestCommandQuotesEveryWord(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell quoting")
	}
	words := []string{"/Users/Jo Smith/it's/clued", "hook", "run", "--config", `/p/a "b"/config.json`}
	cmd := register.Command(words...)
	want := `'/Users/Jo Smith/it'\''s/clued' hook run --config '/p/a "b"/config.json'`
	if cmd != want {
		t.Fatalf("Command = %s\nwant      %s", cmd, want)
	}
	out, err := exec.Command("sh", "-c", `for a in `+cmd+`; do printf '[%s]' "$a"; done`).Output()
	wantOut := "[/Users/Jo Smith/it's/clued][hook][run][--config][/p/a \"b\"/config.json]"
	if err != nil || string(out) != wantOut {
		t.Errorf("sh split it as %q (%v)", out, err)
	}
}
