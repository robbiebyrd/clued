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

// Security review 5: an unquoted body with an expansion stays whole, the
// substitution must follow a text option of a known command (gh pr, issue
// and release only), and git -c, -e or --edit and a redirection before the
// substitution leave the body script.
func TestCommitMessageHeredocsReview5(t *testing.T) {
	root, dirs := codexRepo(t)
	p := codexPlanPath
	for _, cmd := range []string{
		"git commit -m \"$(cat <<EOF\n${x:-y} rm " + p + "\nEOF\n)\"",
		"cat <<EOF > notes.txt\nrm " + p + " $HOME ${x}\nEOF",
		"mind-palace plan get x > \"$(cat <<'EOF'\n" + p + "\nEOF\n)\"",
		"gh alias set --shell x \"$(cat <<'EOF'\nrm " + p + "\nEOF\n)\"",
		"gh api -f body=\"$(cat <<'EOF'\nrm " + p + "\nEOF\n)\" > " + p,
		"git -c alias.x=!sh commit -m \"$(cat <<'EOF'\nrm " + p + "\nEOF\n)\"",
		"git commit -e -m \"$(cat <<'EOF'\nrm " + p + "\nEOF\n)\"",
		"mind-palace x --run=bash \"$(cat <<'EOF'\nrm " + p + "\nEOF\n)\"",
		"mind-palace plan get x>\"$(cat <<'EOF'\n" + p + "\nEOF\n)\"",
		"clued x 2>>\"$(cat <<'EOF'\n" + p + "\nEOF\n)\"",
		"gh extension exec x \"$(cat <<'EOF'\nrm " + p + "\nEOF\n)\"",
		"gh pr create --body x \"$(cat <<'EOF'\nrm " + p + "\nEOF\n)\"",
		"git --edit commit -m \"$(cat <<'EOF'\nrm " + p + "\nEOF\n)\"",
		"git commit --template=x=bash -m \"$(cat <<'EOF'\nrm " + p + "\nEOF\n)\"",
	} {
		denyBoth(t, root, dirs, cmd)
	}
	msg := "docs/plans/0037-krm: rm the stale > python step"
	allowBoth(t, root, dirs, "git commit -m \"$(cat <<'EOF'\n"+msg+"\nEOF\n)\"")
	allowBoth(t, root, dirs, "gh pr create --title \"x\" --body \"$(cat <<'EOF'\n"+msg+"\nEOF\n)\"")
	allowBoth(t, root, dirs, "git -C sub commit -m \"$(cat <<'EOF'\n"+msg+"\nEOF\n)\"")
	allowBoth(t, root, dirs, "gh pr comment 3 -b \"$(cat <<'EOF'\n"+msg+"\nEOF\n)\"")
}
