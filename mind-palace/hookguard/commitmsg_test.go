package hookguard

import "testing"

// Controller ruling after security review 3: the body of a heredoc whose
// consumer is inert is data, also when the heredoc sits in a command
// substitution that is the message of git commit or the body of gh (the
// consumer is the cat inside); a quoted body goes whole, an unquoted one
// keeps its $( … ), ` … ` and ${ … } expansions, which bash runs.
func TestCommitMessageHeredocsAreData(t *testing.T) {
	root, dirs := codexRepo(t)
	msg := "write guard: docs/plans/0037-krm step 3; rm the stale > python step\n\nCo-Authored-By: x"
	for _, cmd := range []string{
		"git commit -m \"$(cat <<'EOF'\n" + msg + "\nEOF\n)\"",
		"gh pr create --title \"x\" --body \"$(cat <<'EOF'\n" + msg + "\nEOF\n)\"",
		"git commit -s -m \"$(cat <<\"EOF\"\n" + msg + "\nEOF\n)\"",
		"git commit -m \"$(cat <<EOF\n" + msg + "\nEOF\n)\"",
		"cat <<EOF > notes.txt\nsee docs/plans and rm x > y\nEOF",
	} {
		allowBoth(t, root, dirs, cmd)
	}
	rm := "$(rm " + codexPlanPath + ")"
	for _, cmd := range []string{
		"git commit -m \"$(cat <<EOF\nmsg " + rm + "\nEOF\n)\"",
		"gh pr create --body \"$(cat <<EOF\nmsg `rm " + codexPlanPath + "`\nEOF\n)\"",
		"cat <<EOF > notes.txt\n${x:-" + rm + "}\nEOF",
		"bash <<'EOF'\nrm " + codexPlanPath + "\nEOF",
		"cat <<'EOF' > " + codexPlanPath + "\nhi\nEOF",
		"cat <<'EOF' > docs/plans/new.md\nhi\nEOF",
		"x=\"$(cat <<'EOF'\nrm " + codexPlanPath + "\nEOF\n)\"; $x",
		"echo \"$(cat <<'EOF'\nrm " + codexPlanPath + "\nEOF\n)\" | bash",
		"bash -c \"$(cat <<'EOF'\nrm " + codexPlanPath + "\nEOF\n)\"",
		"$(cat <<'EOF'\nrm " + codexPlanPath + "\nEOF\n)",
	} {
		denyBoth(t, root, dirs, cmd)
	}
}
