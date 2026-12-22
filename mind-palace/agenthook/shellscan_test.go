package agenthook

import "testing"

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
		if got := StripHeredocBodies(c.in); got != c.want {
			t.Errorf("%s: got %q want %q", name, got, c.want)
		}
	}
}
