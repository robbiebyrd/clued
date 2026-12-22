package hookguard

import "testing"

// Re-review N-1: a command that writes only by redirection has only its
// redirection targets checked as pattern paths, &N and /dev/null skipped,
// so a glob read of the managed directories with a stderr redirect stays a
// read; a write command's own pattern arguments are still checked.
func TestGlobReadsWithARedirectAreReads(t *testing.T) {
	root, dirs := codexRepo(t)
	for _, cmd := range []string{
		"ls docs/plans/*.md 2>/dev/null",
		"cat docs/plans/0001*.md 2>/dev/null",
		"grep -l foo docs/plans/*.md 2>/dev/null | head",
		"head -5 docs/plans/*.md 2>&1",
		"wc -l docs/plans/*.md > /tmp/x",
		"git diff -- 'docs/plans/*' > /tmp/d",
		"cat docs/plans/*.md >&2",
	} {
		allowBoth(t, root, dirs, cmd)
	}
	for _, cmd := range []string{
		"cat x > " + codexPlanPath,
		"cat x > docs/p*/y.md",
		"cat x >docs/{plans,x}/y.md",
		"cat x &>docs/p*/y.md",
		"cat x >| docs/pl?ns/y.md",
		"tee docs/plans/*.md < x",
		"rm docs/plans/*.md 2>/dev/null",
	} {
		denyBoth(t, root, dirs, cmd)
	}
}

// Re-review N-6: an expansion puts a command in the backstop's mode only in
// a path position of a write (an argument of a write command, sed's script
// aside, or a redirection's target); xxd writes a file only with an output
// operand.
func TestBackstopExpansionsOnlyInWritePaths(t *testing.T) {
	root, dirs := codexRepo(t)
	for _, cmd := range []string{
		"xxd docs/plans/0001-abc-impl-x.md | head",
		"for f in docs/plans/*.md; do head -3 \"$f\"; done 2>/dev/null",
		"echo \"$HOME\" > /tmp/x; ls docs/plans",
		"sed -i \"s/$OLD/plans/\" README.md",
		"sed -i.bak -E \"s/$OLD/plans/g\" README.md",
	} {
		allowBoth(t, root, dirs, cmd)
	}
	for _, cmd := range []string{
		"d=plans; rm docs/$d/0001-abc-impl-x.md",
		"p=" + codexPlanPath + "; rm \"$p\"",
		"p=" + codexPlanPath + "; echo x > \"$p\"",
		"p=" + codexPlanPath + "; sed -i s/a/b/ \"$p\"",
		"p=" + codexPlanPath + "; sed -i -e s/a/b/ \"$p\"",
		"sed -i -e \"s/$OLD/x/\" docs/plans/0001-abc-impl-x.md",
		"xxd -r - " + codexPlanPath + " <<'X'\n00\nX",
		"xxd -r x.hex " + codexPlanPath,
	} {
		denyBoth(t, root, dirs, cmd)
	}
}
