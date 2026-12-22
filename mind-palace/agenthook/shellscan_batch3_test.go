package agenthook

import "testing"

// Security review of 0bf697e, item 1: git, sort and xxd are inert only in
// the forms that read a heredoc as data (git apply and git am write files,
// sort -o and xxd -r or an output operand write one).
func TestInertConsumersAreReadByTheirArguments(t *testing.T) {
	for in, inert := range map[string]bool{
		"git commit -F - <<'X'\nz\nX":                   true,
		"git commit -s --file=- <<'X'\nz\nX":            true,
		"git -c a=b commit -F- <<'X'\nz\nX":             true,
		"git tag -a v1 -F - <<'X'\nz\nX":                true,
		"git hash-object -w --stdin <<'X'\nz\nX":        true,
		"git apply <<'X'\nz\nX":                         false,
		"git am <<'X'\nz\nX":                            false,
		"git apply --index - <<'X'\nz\nX":               false,
		"git <<'X'\nz\nX":                               false,
		"git --work-tree=x apply <<'X'\nz\nX":           false,
		"git commit -m x <<'X'\nz\nX":                   false,
		"sort -u <<'X'\nz\nX":                           true,
		"sort -o out.txt <<'X'\nz\nX":                   false,
		"sort -uo out.txt <<'X'\nz\nX":                  false,
		"sort <<'X' --output=out.txt\nz\nX":             false,
		"sort <<'X' -o out.txt\nz\nX":                   false,
		"xxd <<'X'\nz\nX":                               true,
		"xxd - <<'X'\nz\nX":                             true,
		"xxd -r <<'X'\nz\nX":                            false,
		"xxd -rp <<'X'\nz\nX":                           false,
		"xxd - out.bin <<'X'\nz\nX":                     false,
		"xxd <<'X' > out.hex\nz\nX":                     true,
		"mind-palace plan create --input - <<'X'\nz\nX": true,
	} {
		s := ScanShell(in)
		if !s.Settled || len(s.Heredocs) != 1 {
			t.Fatalf("%q: %+v", in, s)
		}
		if got := s.Inert(s.Heredocs[0]); got != inert {
			t.Errorf("%q: inert = %v, want %v", in, got, inert)
		}
	}
}

// Security review of 0bf697e, item 2: a command or process substitution on
// the heredoc's line, a shell named through quotes, or a pipe the scanner
// saw (also after a $'…' string a re-parse misread) makes the body
// something that may run.
func TestHeredocLinesThatMayRunTheBody(t *testing.T) {
	for _, in := range []string{
		"cat <<'X' > >(ba\"sh\")\nz\nX",
		"cat <<'X' > >(python3)\nz\nX",
		"cat <<'X' >(tee y)\nz\nX",
		"x=$(cat <<'X'\nz\nX\n); $x",
		"cat <<'X' $(true)\nz\nX",
		"cat <<'X' `true`\nz\nX",
		"cat $'a\\'b' <<'X' | python3\nz\nX",
		"cat <<'X' && ba\"sh\" y\nz\nX",
		"cat <<'X' |& python3\nz\nX",
		"cat <<'X' |\nz\nX\npython3",
	} {
		s := ScanShell(in)
		if !s.Settled || len(s.Heredocs) != 1 {
			t.Fatalf("%q: %+v", in, s)
		}
		if s.Inert(s.Heredocs[0]) {
			t.Errorf("%q read as inert (piped %v)", in, s.Heredocs[0].Piped)
		}
	}
	for in, piped := range map[string]bool{
		"cat <<'X' || true\nz\nX":      false,
		"cat <<'X' >|f\nz\nX":          false,
		"echo 'a|b' <<'X'\nz\nX":       false,
		"a | b\ncat <<'X'\nz\nX":       false,
		"cat $'a\\'b' <<'X' | y\nz\nX": true,
		"cat <<'X' <(true)\nz\nX":      true,
	} {
		s := ScanShell(in)
		if !s.Settled || len(s.Heredocs) != 1 {
			t.Fatalf("%q: %+v", in, s)
		}
		if got := s.Heredocs[0].Piped; got != piped {
			t.Errorf("%q: piped = %v, want %v", in, got, piped)
		}
	}
}
