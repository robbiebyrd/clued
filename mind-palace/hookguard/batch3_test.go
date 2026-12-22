package hookguard

import "testing"

// denyBoth asserts that Claude Code's Bash and Codex's shell both deny cmd.
func denyBoth(t *testing.T, root string, dirs Dirs, cmd string) {
	t.Helper()
	if d := CheckWrite(bash(root, cmd), dirs); !d.Denied() {
		t.Errorf("Claude Code Bash allowed %q", cmd)
	}
	if d := CheckWrite(shellCall(t, root, "bash", "-lc", cmd), dirs); !d.Denied() {
		t.Errorf("Codex shell allowed %q", cmd)
	}
}

// allowBoth asserts that neither agent's shell call is denied.
func allowBoth(t *testing.T, root string, dirs Dirs, cmd string) {
	t.Helper()
	if d := CheckWrite(bash(root, cmd), dirs); d.Denied() {
		t.Errorf("Claude Code Bash denied %q: %s", cmd, d.Reason)
	}
	if d := CheckWrite(shellCall(t, root, "bash", "-lc", cmd), dirs); d.Denied() {
		t.Errorf("Codex shell denied %q: %s", cmd, d.Reason)
	}
}

// Security review of 0bf697e, item 1: git apply, git am, sort -o and xxd -r
// or with an output operand write files, so their heredoc is not data.
func TestHeredocWritersAreNotInert(t *testing.T) {
	root, dirs := codexRepo(t)
	plan := codexPlanPath
	for _, cmd := range []string{
		"git apply <<'X'\n--- a/" + plan + "\n+++ b/" + plan + "\n@@ -1 +1 @@\n-a\n+b\nX",
		"git am <<'X'\nSubject: x\n\ndiff --git a/" + plan + " b/" + plan + "\nX",
		"git apply " + plan + ".diff",
		"sort -o " + plan + " <<'X'\nz\nX",
		"sort <<'X' --output=" + plan + "\nz\nX",
		"xxd -r - " + plan + " <<'X'\n00000000: 6869\nX",
		"xxd -r <<'X' > " + plan + "\n00000000: 6869\nX",
	} {
		denyBoth(t, root, dirs, cmd)
	}
	allowBoth(t, root, dirs, "git commit -F - <<'X'\ndocs: plans > stories, rm the old ones\nX")
	allowBoth(t, root, dirs, "sort -u <<'X' > notes.txt\nplans\nX")
}

// Security review of 0bf697e, item 2: a heredoc whose line holds a process
// or command substitution, a shell named through quotes, or a pipe after a
// $'…' string is not data: its body is checked.
func TestHeredocBodiesThatMayRunAreChecked(t *testing.T) {
	root, dirs := codexRepo(t)
	rm := "rm " + codexPlanPath
	for _, cmd := range []string{
		"cat <<'X' > >(ba\"sh\")\n" + rm + "\nX",
		"cat <<'X' > >(python3)\nimport os; os.remove('" + codexPlanPath + "')\nX",
		"cat $'a\\'b' <<'X' | python3\nimport os; os.remove('" + codexPlanPath + "')\nX",
		"x=$(cat <<'X'\n" + rm + "\nX\n); $x",
		"`cat <<'X'\n" + rm + "\nX\n`",
		"cat <<'X' && b\"as\"h -c \"$(cat)\"\n" + rm + "\nX",
	} {
		denyBoth(t, root, dirs, cmd)
	}
}

// Security review of 0bf697e, item 3: the mind-palace exemption reads
// comments and $'…' as bash does, and a quote left open exempts nothing.
func TestMindPalaceExemptionReadsQuotingAsBash(t *testing.T) {
	root, dirs := codexRepo(t)
	rm := "rm " + codexPlanPath
	for _, cmd := range []string{
		"mind-palace plan list # '\n" + rm,
		"mind-palace plan list $'\\'' ; " + rm,
		"mind-palace plan list \"; " + rm,
		"mind-palace plan get \"$(" + rm + ")\"",
	} {
		denyBoth(t, root, dirs, cmd)
	}
	allowBoth(t, root, dirs, "mind-palace plan update 0001-abc --content body.md # plans/x.md")
	allowBoth(t, root, dirs, "mind-palace plan list $'a\\'b' && echo done > out.txt")
}

// Security review of 0bf697e, item 4: the script is read once as bash reads
// its words (continuations joined, quotes and escapes resolved) before any
// rule, so a split or quoted directory name is still the name.
func TestQuotedAndEscapedPathsAreNormalised(t *testing.T) {
	root, dirs := codexRepo(t)
	for _, cmd := range []string{
		`rm docs/pl\ans/0001-abc-impl-x.md`,
		`rm docs/"pl""ans"/0001-abc-impl-x.md`,
		`rm docs/pl'an's/0001-abc-impl-x.md`,
		`rm docs/$'pl'ans/0001-abc-impl-x.md`,
		"rm docs/pl\\\nans/0001-abc-impl-x.md",
		`echo x > docs/pl\ans/new.md`,
		`echo x > "docs/pl"ans/new.md`,
		`cd do\cs && rm pl"ans"/0001-abc-impl-x.md`,
		`r\m docs/plans/0001-abc-impl-x.md`,
		`"rm" docs/plans/0001-abc-impl-x.md`,
	} {
		denyBoth(t, root, dirs, cmd)
	}
	allowBoth(t, root, dirs, `rm "build/out file.txt"`)
}

// Security review of 0bf697e, item 5, as the controller ruled: a write whose
// path is a glob, a brace list or an expansion is denied when its literal
// parts can reach a managed directory, followed or not; a bare pattern with
// no directory part (*.tmp, "$tmp") is not enough.
func TestPatternPathsThatCanReachAManagedDirectory(t *testing.T) {
	root, dirs := codexRepo(t)
	for _, cmd := range []string{
		"rm docs/p*/0001-abc-impl-x.md",
		"rm -rf docs/{plans,x}/y",
		"rm docs/pl?ns/x.md",
		"rm docs/[p]lans/x.md",
		"rm docs/$d/0001-abc-impl-x.md",
		"rm docs/${d}/0001-abc-impl-x.md",
		"rm docs/$(echo p)*/x.md",
		"cd docs && rm -rf p*",
		"rm -rf do*",
		"rm -rf docs/sto*",
		"cp x docs/superpowers/p*/y.md",
		`cd "$X" && rm -rf docs/p*`,
		`cd "$X" && rm -rf */pl*/*`,
		"echo x > docs/p*/y.md",
	} {
		denyBoth(t, root, dirs, cmd)
	}
	for _, cmd := range []string{
		"rm -f *.o",
		"rm -rf build/*",
		"rm docs/*.md",
		`rm -f "$tmp"`,
		"rm -rf $TMPDIR/x",
		"cd $X && rm *.tmp",
		"cp src/*.go /tmp/",
		"rm -rf src/{a,b}",
		"ls docs/p* && echo ok",
	} {
		allowBoth(t, root, dirs, cmd)
	}
}
