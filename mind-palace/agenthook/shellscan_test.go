package agenthook

import (
	"strings"
	"testing"
)

func TestStripHeredocBodies(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"plain":        {"cat <<EOF\nbody\nEOF\nnext", "cat <<EOF\nEOF\nnext"},
		"quoted":       {"cat <<'EOF'\nbody\nEOF\nnext", "cat <<'EOF'\nEOF\nnext"},
		"dquoted":      {"cat <<\"EOF\"\nbody\nEOF\nnext", "cat <<\"EOF\"\nEOF\nnext"},
		"dash":         {"cat <<-EOF\n\tbody\n\tEOF\nnext", "cat <<-EOF\n\tEOF\nnext"},
		"hyphen name":  {"cat <<'A-B'\nz\nA-B\ncd x", "cat <<'A-B'\nA-B\ncd x"},
		"two":          {"cat <<A <<B\n1\nA\n2\nB\nend", "cat <<A <<B\nA\nB\nend"},
		"unterminated": {"cat <<EOF\nbody\ncd x", "cat <<EOF\nbody\ncd x"},
		"in quotes":    {"echo '<<X'\ncd d\nX", "echo '<<X'\ncd d\nX"},
		"comment":      {"# <<X\ncd d\nX", "# <<X\ncd d\nX"},
		"arithmetic":   {"echo $((1<<N))\ncd d\nN", "echo $((1<<N))\ncd d\nN"},
		"here-string":  {"cat <<<X\ncd d\nX", "cat <<<X\ncd d\nX"},
	} {
		if got, ok := StripHeredocBodies(c.in); got != c.want || !ok {
			t.Errorf("%s: got %q, %v want %q", name, got, ok, c.want)
		}
	}
}

// The delimiter is the whole word after quote removal, as bash takes it.
func TestHeredocDelimiterIsTheWholeWordUnquoted(t *testing.T) {
	for in, want := range map[string]struct {
		delim  string
		quoted bool
	}{
		"cat <<E\"F\"":     {"EF", true},
		"cat <<'E'F":       {"EF", true},
		"cat <<\"E F\"":    {"E F", true},
		"cat <<E\\F":       {"EF", true},
		"cat <<\\EOF":      {"EOF", true},
		"cat <<EOF;":       {"EOF", false},
		"cat << EOF >x":    {"EOF", false},
		"cat <<-'A-B'|x":   {"A-B", true},
		"cat <<\"a\\\"b\"": {`a"b`, true},
	} {
		s := ScanShell(in + "\n")
		if !s.Settled || len(s.Heredocs) != 1 || s.Heredocs[0].Delim != want.delim || s.Heredocs[0].Quoted != want.quoted {
			t.Errorf("%q: %+v", in, s)
		}
	}
}

func TestDecoyTerminatorsAreReadAsBashReadsThem(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"embedded quotes":   {"cat <<E\"F\"\nEF\ncd d\nE", "cat <<E\"F\"\nEF\ncd d\nE"},
		"escaped <<":        {"echo \\<<E\ncd d\nE", "echo \\<<E\ncd d\nE"},
		"multi-line string": {"echo \"\ncat <<E\n\"\ncd d\nE", "echo \"\ncat <<E\n\"\ncd d\nE"},
		"inside $()":        {"x=$(cat <<E\nb\nE\n)\ncd d", "x=$(cat <<E\nE\n)\ncd d"},
		"comment after":     {"cat <<E # c\nb\nE\ncd d", "cat <<E # c\nE\ncd d"},
		"no blank match":    {"cat <<E\nb\nE \nE\ncd d", ""},
	} {
		got, ok := StripHeredocBodies(c.in)
		if c.want == "" {
			if ok {
				t.Errorf("%s: settled: %q", name, got)
			}
			continue
		}
		if got != c.want || !ok {
			t.Errorf("%s: got %q, %v want %q", name, got, ok, c.want)
		}
	}
}

func TestUnsettledScripts(t *testing.T) {
	for _, in := range []string{
		"cat <<$E\nx\n$E",
		"cat <<$'E'\nx\nE",
		"cat <<`e`\nx\n",
		"cat <<\nx",
		"cat <<'E\nF'\nx",
		"cat <<E \"\nx\"\nE",
		"cat <<E\nx\n E\nE\n",
		"cat <<E\nx\nE)\nE\n",
		"cat <<E\nx\nE\necho \"",
		"cat <<E\n$(cat <<F)\nE\nF",
	} {
		if _, ok := StripHeredocBodies(in); ok {
			t.Errorf("%q settled", in)
		}
	}
}

// Security review of 0e2777d, items 5 and 6: a backslash-newline joins the
// lines of an unquoted body before the terminator is compared, and a << in
// $[ ] arithmetic or an array subscript is no heredoc.
func TestContinuationsAndBracketsAreReadAsBashReadsThem(t *testing.T) {
	// bash: "foo\" + "E" is the line "fooE", not the terminator; the body
	// ends at the next E, and cd d runs.
	in := "cat <<E\nfoo\\\nE\ncat <<F\nE\ncd d\nF"
	if got, ok := StripHeredocBodies(in); !ok || !strings.Contains(got, "cd d") {
		t.Errorf("continuation: %q, %v", got, ok)
	}
	// A quoted heredoc has no continuations.
	if got, ok := StripHeredocBodies("cat <<'E'\nfoo\\\nE\ncd d"); !ok || got != "cat <<'E'\nE\ncd d" {
		t.Errorf("quoted: %q, %v", got, ok)
	}
	// $[ ] is arithmetic: its brackets are tracked, and a << (or quoting, or
	// a substitution) inside it is not settled.
	if got, ok := StripHeredocBodies("echo $[1+2] && cat <<E\nz\nE\ncd d"); !ok || got != "echo $[1+2] && cat <<E\nE\ncd d" {
		t.Errorf("$[ ]: %q, %v", got, ok)
	}
	for _, in := range []string{"echo $[1<<E]\ncd d\nE]", "echo $[$(x)]", "echo $[\"1\"]", "echo $[`x`]", "echo $[${a}]"} {
		if _, ok := StripHeredocBodies(in); ok {
			t.Errorf("%q settled", in)
		}
	}
	for _, in := range []string{
		"a[1<<E]=1\ncd d\nE]=1",  // a << inside a subscript
		"cat <<E]\ncd d\nE]",     // a ] in the delimiter word
		"cat <<-E\n\tx\\\n\tE\n", // a continuation in a <<- body
	} {
		if got, ok := StripHeredocBodies(in); ok {
			t.Errorf("%q settled: %q", in, got)
		}
	}
	// The test command and globs are not subscripts.
	if _, ok := StripHeredocBodies("[ -f x ] && cat <<E\nz\nE\nls [a-z]*"); !ok {
		t.Error("[ test ] unsettled")
	}
}

func TestSimpleCommand(t *testing.T) {
	for before, want := range map[string]string{
		"apply_patch ":               "apply_patch",
		"cd x && apply_patch ":       "apply_patch",
		"echo 'a;b' | apply_patch ":  "apply_patch",
		"if true; then apply_patch ": "apply_patch",
		"( apply_patch ":             "apply_patch",
		"echo apply_patch ":          "echo apply_patch",
		"FOO=1 apply_patch ":         "FOO=1 apply_patch",
		"echo \"x; apply_patch ":     "",
		"cat >&2 apply_patch ":       "cat >&2 apply_patch",
		"cat &>log apply_patch ":     "cat &>log apply_patch",
		"cat >|f apply_patch ":       "cat >|f apply_patch",
		"{ apply_patch ":             "apply_patch",
		"x{y apply_patch ":           "x{y apply_patch",
		"a \\\n apply_patch ":        "a apply_patch",
	} {
		if got := strings.Join(SimpleCommand(before), " "); got != want {
			t.Errorf("%q: %q, want %q", before, got, want)
		}
	}
}

// A heredoc's command line is its logical line (backslash-newlines joined),
// and its body is data only for a known inert consumer with no pipe.
func TestHeredocConsumers(t *testing.T) {
	for in, inert := range map[string]bool{
		"cat <<'X'\nz\nX":             true,
		"cat <<'X' > f.md\nz\nX":      true,
		"git commit -F - <<'X'\nz\nX": true,
		"bash <<'X'\nz\nX":            false,
		"cat <<'X' | sh\nz\nX":        false,
		"cat <<'X' \\\n| bash\nz\nX":  false,
		"b\\\nash <<'X'\nz\nX":        false,
		"\"cat\" <<'X'\nz\nX":         true,
		"$C <<'X'\nz\nX":              false,
		"python3 - <<'X'\nz\nX":       false,
		"FOO=1 cat <<'X'\nz\nX":       false,
		"cat <<'X' || true\nz\nX":     true,
		"cat <<'X' >|f\nz\nX":         true,
	} {
		s := ScanShell(in)
		if !s.Settled || len(s.Heredocs) != 1 {
			t.Fatalf("%q: %+v", in, s)
		}
		if got := s.Inert(s.Heredocs[0]); got != inert {
			t.Errorf("%q: inert = %v (before %q after %q)", in, got, s.Heredocs[0].Before, s.Heredocs[0].After)
		}
	}
}
