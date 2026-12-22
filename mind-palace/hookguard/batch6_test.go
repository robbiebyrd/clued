package hookguard

import "testing"

// Security review 6: a commented-out expansion in a kept heredoc body, a
// substitution glued to a redirection, git -e in an option cluster or an
// abbreviation, and git's global options in any form before apply, am or
// clean when the backstop is the rule that decides.
func TestReview6(t *testing.T) {
	root, dirs := codexRepo(t)
	p := codexPlanPath
	msg := func(open string) string { return "\"$(cat <<" + open + "\nrm " + p + "\nEOF\n)\"" }
	patch := " <<'P'\n--- a/" + p + "\n+++ b/" + p + "\n@@ -1 +1 @@\n-a\n+b\nP"
	for _, cmd := range []string{
		"cat <<EOF\n# t $(rm docs/p*/0001-abc-impl-x.md)\nEOF",
		"cat <<EOF > notes.txt\nx #$(rm " + p + ")\nEOF",
		"mind-palace plan get x a>docs/\"$(cat <<'EOF'\nplans/0001-abc-impl-x.md\nEOF\n)\"",
		"mind-palace plan get x > docs/\"$(cat <<'EOF'\nplans/0001-abc-impl-x.md\nEOF\n)\"",
		"git commit -ae -m " + msg("'EOF'"),
		"git commit --ed -m " + msg("'EOF'"),
		"git -C \"my dir\" apply" + patch,
		"git --work-tree \"a b\" apply" + patch,
		"git -C . apply" + patch,
		"git --work-tree=x apply" + patch,
		"d=plans; git -C \"a b\" clean -fdx docs/$d",
	} {
		denyBoth(t, root, dirs, cmd)
	}
	// The looser git form is the backstop's only: the precise rules still
	// read a commit message as text.
	allowBoth(t, root, dirs, "git commit -m \"fix rm the plans\"")
	allowBoth(t, root, dirs, "git commit -m \"apply the plans fix\"")
	allowBoth(t, root, dirs, "git commit -a -m \"$(cat <<'EOF'\ndocs/plans: rm the stale > python step\nEOF\n)\"")
}
