package hookguard

import "testing"

// The backstop (both security reviews of the fix wave): every decoy shape
// that the precise rules might misread names a managed directory and can
// write, so it is denied, through Claude Code's Bash and Codex's shell.
func TestBackstopDeniesEveryDecoyShape(t *testing.T) {
	root, dirs := codexRepo(t)
	plan := codexPlanPath
	patch := func(path string) string {
		return "<<'P'\n*** Begin Patch\n*** Delete File: " + path + "\n*** End Patch\nP"
	}
	rel := "apply_patch " + patch("plans/0001-abc-impl-x.md")
	for name, cmd := range map[string]string{
		"nested heredoc feeding bash":   "bash <<'X'\napply_patch " + patch(plan) + "\nX",
		"heredoc piped to sh":           "cat <<'X' | sh\nrm " + plan + "\nX",
		"pipe after a continuation":     "cat <<'X' \\\n| bash\nrm " + plan + "\nX",
		"continuation before consumer":  "ba\\\nsh <<'X'\nrm " + plan + "\nX",
		"expansion as consumer":         "$SH <<'X'\nrm " + plan + "\nX",
		"interpreter":                   "python3 - <<'X'\nimport os; os.remove('" + plan + "')\nX",
		"python -c":                     "python3 -c 'import os; os.remove(\"" + plan + "\")'",
		">& in apply_patch's command":   "apply_patch >&2 " + patch(plan),
		"&> in apply_patch's command":   "apply_patch &>log " + patch(plan),
		">| in apply_patch's command":   "apply_patch >|f " + patch(plan),
		"continuation decoy":            "cat <<E\nfoo\\\nE\ncat <<F\nE\ncd docs\nF\n" + rel,
		"$[ ] decoy":                    "echo $[1<<E]\ncd docs\nE]\n" + rel,
		"$[ ] with quotes":              "echo $[\"1\"] && cd docs && " + rel,
		"cd -":                          "cd docs && cd plans && cd - && rm plans/0001-abc-impl-x.md",
		"OLDPWD":                        "cd docs; cd \"$OLDPWD\"; rm plans/0001-abc-impl-x.md",
		"cd in a subshell":              "(cd docs && rm plans/0001-abc-impl-x.md)",
		"cd in a group":                 "{ cd docs; rm plans/0001-abc-impl-x.md; }",
		"cd target with <":              "cd docs</dev/null && rm plans/0001-abc-impl-x.md",
		"cd target with >":              "cd docs>/dev/null && rm plans/0001-abc-impl-x.md",
		"variable path":                 "d=plans; rm docs/$d/0001-abc-impl-x.md",
		"substitution path":             "rm docs/$(echo plans)/0001-abc-impl-x.md",
		"cd word glued to a redirect":   "cd>/dev/null docs; rm plans/0001-abc-impl-x.md",
		"mind-palace beside a write":    "mind-palace plan list; rm " + plan,
		"mind-palace beside a redirect": "mind-palace plan list > " + plan,
		"unsettled delimiter":           "cat <<$E\nz\n$E\nrm " + plan,
		"case-insensitive":              "d=PLANS; rm docs/$d/x.md",
	} {
		t.Run(name, func(t *testing.T) {
			if d := CheckWrite(bash(root, cmd), dirs); !d.Denied() {
				t.Errorf("Claude Code Bash allowed %q", cmd)
			}
			if d := CheckWrite(shellCall(t, root, "bash", "-lc", cmd), dirs); !d.Denied() {
				t.Errorf("Codex shell allowed %q", cmd)
			}
		})
	}
	// A redirection token does not make apply_patch the command word: for
	// Codex the patch is not read (the call is incomplete); for bash it is
	// cat that runs, reading a file named apply_patch.
	for _, cmd := range []string{"cat >&2 apply_patch " + patch(plan), "cat &>log apply_patch " + patch(plan), "cat >|f apply_patch " + patch(plan)} {
		if d := CheckWrite(shellCall(t, root, "bash", "-lc", cmd), dirs); !d.Denied() {
			t.Errorf("Codex shell allowed %q", cmd)
		}
	}
	// What names no managed directory, or is followed, keeps the precise rules.
	for _, cmd := range []string{
		"d=build; rm -rf $d",
		"cat <<'X' > notes.md\nsee docs/plans for the plans\nX",
		"git commit -F - <<'X'\ndocs: plans > stories\nX",
		"bash <<'X'\ngo test ./...\nX",
		"mind-palace plan update 0001-abc --content body.md",
		"cd src && rm -rf build",
		"python3 -c 'print(1)' > out.txt",
	} {
		if d := CheckWrite(bash(root, cmd), dirs); d.Denied() {
			t.Errorf("%q denied: %+v", cmd, d)
		}
	}
}
