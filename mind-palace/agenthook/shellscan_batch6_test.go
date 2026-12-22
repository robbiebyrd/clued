package agenthook

import (
	"strings"
	"testing"
)

// Security review 6, item 1: in an unquoted body kept whole, a # that
// starts a word is not left to read as a shell comment, which would hide the
// expansion after it from the guard.
func TestStrippedNeutralisesCommentsInKeptBodies(t *testing.T) {
	for _, in := range []string{
		"cat <<EOF\n# t $(rm a)\nEOF",
		"cat <<EOF\nx #`rm a`\nEOF",
		"cat <<EOF\nx;#${y:-$(rm a)}\nEOF",
	} {
		got := ScanShell(in).Stripped(nil)
		if !strings.Contains(got, "rm a") {
			t.Fatalf("%q: body dropped: %q", in, got)
		}
		for _, l := range strings.Split(got, "\n") {
			if strings.Contains(l, "rm a") && strings.Contains(l, "#") {
				t.Errorf("%q: kept line %q still holds a #", in, l)
			}
		}
	}
	// A quoted body still goes whole; one without an expansion too.
	for _, in := range []string{"cat <<'EOF'\n# $(rm a)\nEOF", "cat <<EOF\n# rm a\nEOF"} {
		if got := ScanShell(in).Stripped(nil); strings.Contains(got, "rm a") {
			t.Errorf("%q: body kept: %q", in, got)
		}
	}
}

// Security review 6, items 2 and 3: a substitution in a word that holds a
// < or > is a redirection's target, whatever the command; git's -e and
// --edit are caught in short-option clusters and abbreviations.
func TestTakesTextReview6(t *testing.T) {
	sub := "\"$(cat <<'EOF'\nz\nEOF\n)\""
	for in, inert := range map[string]bool{
		"mind-palace x a>b" + sub:           false,
		"mind-palace x a>b/" + sub:          false,
		"mind-palace x > b" + sub:           false,
		"mind-palace x <a " + sub:           false,
		"clued x 'a>'b" + sub:               false,
		"git commit -m x>" + sub:            false,
		"git commit > -m" + sub:             false,
		"gh pr create > x --body " + sub:    false,
		"git commit -ae -m " + sub:          false,
		"git commit -se -m " + sub:          false,
		"git commit --ed -m " + sub:         false,
		"git commit --e -m " + sub:          false,
		"git tag -a -ef x -m " + sub:        false,
		"git commit -a -m " + sub:           true,
		"git commit -s --no-edit -m " + sub: true,
		"mind-palace x " + sub:              true,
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
