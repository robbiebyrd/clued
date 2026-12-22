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
		"git commit -m \"x $(cat <<'EOF'\nz\nEOF\n)\"":               false,
		// Security review 5: the substitution must follow a text option.
		"gh pr create --body=\"$(cat <<'EOF'\nz\nEOF\n)\"":                 true,
		"gh issue comment 1 -b \"$(cat <<'EOF'\nz\nEOF\n)\"":               true,
		"gh release create v1 --notes \"$(cat <<'EOF'\nz\nEOF\n)\"":        true,
		"git commit --message=\"$(cat <<'EOF'\nz\nEOF\n)\"":                true,
		"git commit -F \"$(cat <<'EOF'\nz\nEOF\n)\"":                       false,
		"git commit -m x \"$(cat <<'EOF'\nz\nEOF\n)\"":                     false,
		"git -c core.editor=x commit -m \"$(cat <<'EOF'\nz\nEOF\n)\"":      false,
		"git commit -e -m \"$(cat <<'EOF'\nz\nEOF\n)\"":                    false,
		"git commit --edit -m \"$(cat <<'EOF'\nz\nEOF\n)\"":                false,
		"gh api -f body=\"$(cat <<'EOF'\nz\nEOF\n)\"":                      false,
		"gh alias set x \"$(cat <<'EOF'\nz\nEOF\n)\"":                      false,
		"gh pr create \"$(cat <<'EOF'\nz\nEOF\n)\"":                        false,
		"mind-palace plan get x > \"$(cat <<'EOF'\nz\nEOF\n)\"":            false,
		"mind-palace plan get x 2> \"$(cat <<'EOF'\nz\nEOF\n)\"":           false,
		"mind-palace x --run=bash \"$(cat <<'EOF'\nz\nEOF\n)\"":            false,
		"mind-palace plan get x>\"$(cat <<'EOF'\nz\nEOF\n)\"":              false,
		"clued x 2>>\"$(cat <<'EOF'\nz\nEOF\n)\"":                          false,
		"mind-palace x '>'\"$(cat <<'EOF'\nz\nEOF\n)\"":                    false,
		"mind-palace plan update x --content \"$(cat <<'EOF'\nz\nEOF\n)\"": true,
		"gh pr edit 1 -t \"$(cat <<'EOF'\nz\nEOF\n)\"":                     true,
		"gh repo create x --description \"$(cat <<'EOF'\nz\nEOF\n)\"":      false,
		"gh extension exec x \"$(cat <<'EOF'\nz\nEOF\n)\"":                 false,
		"gh pr create --body x \"$(cat <<'EOF'\nz\nEOF\n)\"":               false,
		"git -C sub commit -m \"$(cat <<'EOF'\nz\nEOF\n)\"":                true,
		"git --no-pager tag -a v1 -m \"$(cat <<'EOF'\nz\nEOF\n)\"":         true,
		"git -c=x commit -m \"$(cat <<'EOF'\nz\nEOF\n)\"":                  false,
		"git log -m \"$(cat <<'EOF'\nz\nEOF\n)\"":                          false,
		"git commit --template=x=bash -m \"$(cat <<'EOF'\nz\nEOF\n)\"":     false,
		"git commit -m \"$(echo $(cat <<'EOF'\nz\nEOF\n))\"":               false,
		"git commit -m \"`cat <<'EOF'\nz\nEOF\n`\"":                        false,
		"git commit -m \"$(\ncat <<'EOF'\nz\nEOF\n)\"":                     false,
		"git commit -m \"$(cat <<'EOF' | tr a b\nz\nEOF\n)\"":              false,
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

// Security review 5, item 1: an unquoted body holding a $(, a ${ or a
// backquote (continuations joined) stays whole; any other body goes.
func TestStrippedKeepsAnUnquotedBodyWithExpansions(t *testing.T) {
	for in, kept := range map[string]bool{
		"cat <<EOF\ntext $(rm a)\nEOF":     true,
		"cat <<EOF\ntext `rm a`\nEOF":      true,
		"cat <<EOF\ntext ${x:-a}\nEOF":     true,
		"cat <<EOF\ntext $\\\n(rm a)\nEOF": true,
		"cat <<EOF\ntext $x plain\nEOF":    false,
		"cat <<'EOF'\ntext $(rm a)\nEOF":   false,
		"cat <<\"EOF\"\ntext `rm a`\nEOF":  false,
	} {
		got := ScanShell(in).Stripped(nil)
		if strings.Contains(got, "text") != kept {
			t.Errorf("%q: stripped to %q, body kept should be %v", in, got, kept)
		}
	}
}
