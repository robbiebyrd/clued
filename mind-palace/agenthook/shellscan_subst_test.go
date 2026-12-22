package agenthook

import (
	"strings"
	"testing"
)

// Controller ruling after security review 3: a heredoc in a command
// substitution is read through to its consumer (the command inside), and
// is data only when the substitution is the text argument of a command that
// takes text (git commit, git tag, gh, mind-palace).
func TestHeredocsInACommandSubstitution(t *testing.T) {
	for in, inert := range map[string]bool{
		"git commit -m \"$(cat <<'EOF'\nz\nEOF\n)\"":                 true,
		"git -C . commit -s -m \"$(cat <<'EOF'\nz\nEOF\n)\"":         true,
		"gh pr create --title t --body \"$(cat <<'EOF'\nz\nEOF\n)\"": true,
		"mind-palace story log x \"$(cat <<'EOF'\nz\nEOF\n)\"":       true,
		"git commit -m $(cat <<'EOF'\nz\nEOF\n)":                     true,
		"x=$(cat <<'EOF'\nz\nEOF\n); $x":                             false,
		"x=\"$(cat <<'EOF'\nz\nEOF\n)\"":                             false,
		"echo \"$(cat <<'EOF'\nz\nEOF\n)\" | bash":                   false,
		"bash -c \"$(cat <<'EOF'\nz\nEOF\n)\"":                       false,
		"$(cat <<'EOF'\nz\nEOF\n)":                                   false,
		"git apply \"$(cat <<'EOF'\nz\nEOF\n)\"":                     false,
		"git commit -m \"$(bash <<'EOF'\nz\nEOF\n)\"":                false,
		"git commit -m \"x $(cat <<'EOF'\nz\nEOF\n)\"":               true,
		"git commit -m \"$(echo $(cat <<'EOF'\nz\nEOF\n))\"":         false,
		"git commit -m \"`cat <<'EOF'\nz\nEOF\n`\"":                  false,
		"git commit -m \"$(\ncat <<'EOF'\nz\nEOF\n)\"":               false,
		"git commit -m \"$(cat <<'EOF' | tr a b\nz\nEOF\n)\"":        false,
	} {
		s := ScanShell(in)
		if !s.Settled || len(s.Heredocs) != 1 {
			t.Fatalf("%q: %+v", in, s)
		}
		if got := s.Inert(s.Heredocs[0]); got != inert {
			t.Errorf("%q: inert = %v, want %v (outer %q)", in, got, inert, s.Heredocs[0].Outer)
		}
	}
}

// An unquoted body loses its text but keeps the expansions bash runs.
func TestStrippedKeepsTheExpansionsOfAnUnquotedBody(t *testing.T) {
	s := ScanShell("cat <<EOF\ntext $(rm a) more `rm b` and ${x:-$(rm c)}\nplain\nEOF\necho done")
	got := s.Stripped(nil)
	for _, want := range []string{"$(rm a)", "`rm b`", "${x:-$(rm c)}", "echo done"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lost %q", got, want)
		}
	}
	for _, gone := range []string{"text", "plain"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q kept %q", got, gone)
		}
	}
	if got := ScanShell("cat <<'EOF'\n$(rm a)\nEOF").Stripped(nil); strings.Contains(got, "rm a") {
		t.Errorf("quoted body kept: %q", got)
	}
}
