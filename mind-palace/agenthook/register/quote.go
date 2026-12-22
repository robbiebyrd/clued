// Package register turns the listener registry into what an agent's hook
// registration needs: Claude Code's hooks/hooks.json and the shell commands
// both agents run.
package register

import "strings"

// Quote returns s as one POSIX shell word. A word of safe characters stays
// as it is; anything else (a space, a quote, a `$`, an empty string) is
// wrapped in single quotes, each embedded single quote written as `'\”`.
// The result depends on s alone, so the same input gives the same command
// (and the same Codex DefinitionHash) on every install.
func Quote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !safeWordRune(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func safeWordRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return strings.ContainsRune("_@%+=:,./-", r)
}

// Command joins words into one shell command line, each quoted with Quote.
func Command(words ...string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = Quote(w)
	}
	return strings.Join(q, " ")
}
