package codex

import (
	"path"
	"regexp"
	"strings"
)

var shells = map[string]bool{"bash": true, "zsh": true, "sh": true, "dash": true, "ksh": true, "fish": true}

var safeWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// CommandString renders a Codex argv as the command a person would type: a
// shell wrapper (`bash -lc "cmd"`) gives its script, anything else the
// arguments joined with single quotes where needed.
func CommandString(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	if len(argv) == 3 && shells[path.Base(argv[0])] && isCommandFlag(argv[1]) {
		return argv[2]
	}
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = quote(a)
	}
	return strings.Join(parts, " ")
}

// isCommandFlag reports whether a shell flag group such as -c or -lc runs a script.
func isCommandFlag(f string) bool {
	return len(f) >= 2 && f[0] == '-' && f[1] != '-' && strings.ContainsRune(f, 'c')
}

func quote(a string) string {
	if safeWord.MatchString(a) {
		return a
	}
	return "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
}
