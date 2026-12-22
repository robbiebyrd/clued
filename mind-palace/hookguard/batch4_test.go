package hookguard

import "testing"

// Security review 4, item 1: a backslash-newline is a continuation only
// where bash reads one; an escaped backslash at the end of a line leaves
// the newline, so the next line is a command of its own.
func TestEscapedBackslashAtTheEndOfALine(t *testing.T) {
	root, dirs := codexRepo(t)
	denyBoth(t, root, dirs, "echo a\\\\\nrm "+codexPlanPath)
	denyBoth(t, root, dirs, "echo \"a\\\\\"\nrm "+codexPlanPath)
	denyBoth(t, root, dirs, "rm docs/pl\\\nans/0001-abc-impl-x.md")
	denyBoth(t, root, dirs, "rm \"docs/pl\\\nans/0001-abc-impl-x.md\"")
	for in, want := range map[string]string{
		"a\\\\\nb 'c\\\nd' # e\\\nf": "a\\\nb c\\\nd # e\\\nf",
		"a\\\n#b \"c\"":              "a#b c",      // joined: one word, no comment
		"a \\\n#b \"c\"":             "a #b \"c\"", // joined: a comment
		"''#b \"c\"":                 "#b c",       // a quote before: a word
		"\"a\\\nb\" $'c\\\nd'":       "ab c\nd",
	} {
		if got := normalizeShell(in); got != want {
			t.Errorf("normalizeShell(%q) = %q, want %q", in, got, want)
		}
	}
}

// Security review 4, item 4: git's global options may stand between git and
// a writing subcommand.
func TestGitGlobalOptionsBeforeAWritingSubcommand(t *testing.T) {
	root, dirs := codexRepo(t)
	patch := " <<'X'\n--- a/" + codexPlanPath + "\n+++ b/" + codexPlanPath + "\n@@ -1 +1 @@\n-a\n+b\nX"
	for _, cmd := range []string{
		"git -C . apply" + patch,
		"git -c a=b apply" + patch,
		"git --no-pager am" + patch,
		"git -C . rm " + codexPlanPath,
		"git -c core.x=y mv " + codexPlanPath + " /tmp/x.md",
	} {
		denyBoth(t, root, dirs, cmd)
	}
	allowBoth(t, root, dirs, "git -c a=b commit -m \"rm the old plans\"")
	allowBoth(t, root, dirs, "git -C . log -- docs/plans")
}

// Security review 4, item 5: sort takes any abbreviation of --output.
func TestSortOutputAbbreviations(t *testing.T) {
	root, dirs := codexRepo(t)
	for _, cmd := range []string{
		"sort --out=" + codexPlanPath + " <<'X'\nz\nX",
		"sort --o " + codexPlanPath + " <<'X'\nz\nX",
		"sort --outp=" + codexPlanPath + " notes.txt",
	} {
		denyBoth(t, root, dirs, cmd)
	}
}

// Security review 4, item 6: bracket expressions as bash reads them
// ([!x], POSIX classes) match any one character, and a pattern path.Match
// cannot read counts as a match.
func TestBracketExpressionsFailClosed(t *testing.T) {
	root, dirs := codexRepo(t)
	for _, cmd := range []string{
		"rm docs/[!x]lans/0001-abc-impl-x.md",
		"rm docs/[^x]lans/0001-abc-impl-x.md",
		"rm docs/[[:alpha:]]lans/0001-abc-impl-x.md",
		"rm docs/[]p]lans/0001-abc-impl-x.md",
		"rm docs/pla[ns/0001-abc-impl-x.md",
	} {
		denyBoth(t, root, dirs, cmd)
	}
	allowBoth(t, root, dirs, "rm -f build/[ab].o")
	for in, want := range map[string]string{"[!x]lans": "?lans", "[[:alpha:]]x": "?x", "[]a]b": "?b", "a[bc": "a*", "[x": "*"} {
		if got := bracketsToAny(in); got != want {
			t.Errorf("bracketsToAny(%q) = %q, want %q", in, got, want)
		}
	}
}
