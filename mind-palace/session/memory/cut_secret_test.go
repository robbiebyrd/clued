package memory

import (
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/digest"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// Made-up secrets, put together here so that no scanner takes them for real
// ones: a private key much longer than the text that an activity keeps, a token,
// and a name that only a pattern of the user knows, as a whole.
var (
	madeUpPEM   = "-----BEGIN PRIVATE KEY-----\n" + strings.Repeat(strings.Repeat("MADEUP0a", 8)+"\n", 12) + "-----END PRIVATE KEY-----"
	madeUpToken = "ghp_" + "MADEUP" + strings.Repeat("0a", 20)
	madeUpName  = "MADEUP-client-of-ours"
)

// cutForms are texts in which the end of an activity's detail, after 300 bytes,
// or the choice of a first line or a file's name, takes a part of a secret.
func cutForms(t *testing.T) map[string]recorded {
	const claude, codex = session.AgentClaudeCode, session.AgentCodex
	across := func(secret string) string { return "shown " + strings.Repeat("x", 280) + " " + secret + " end" }
	// Of a command a prompt has less than the activity, so the text begins early
	// and goes on past both cuts.
	long := func(before, after string) any {
		return map[string]any{"cmd": "shown " + strings.Repeat("x", 60) + " " + before + strings.Repeat("MADEUP ", 50) + after + " end"}
	}
	key := "cat > key.pem <<'EOF'\n" + madeUpPEM + "\nEOF\necho shown"
	message := func(role, text string) string {
		return jsonText(t, map[string]any{"type": role, "message": map[string]any{"role": role, "content": text}})
	}
	task := claudeCall(t, "Task", map[string]any{"description": "shown", "prompt": "look"})
	return map[string]recorded{
		"a key in a command":              {claude, []string{claudeCall(t, "Bash", map[string]any{"command": key})}, "shown"},
		"a key in a Codex command":        {codex, []string{codexFunction(t, "exec_command", map[string]any{"cmd": key})}, "cat >"},
		"a key in a script":               {codex, []string{codexCall(t, "exec", "text(`"+madeUpPEM+"`)")}, "text("},
		"a key in a prompt":               {claude, []string{message("user", "shown "+madeUpPEM)}, "shown"},
		"a key in a task's result":        {claude, []string{task, claudeResult(t, nil, "shown "+madeUpPEM, false)}, "shown"},
		"a key in an error on one line":   {claude, []string{task, claudeResult(t, "Error: shown "+strings.ReplaceAll(madeUpPEM, "\n", " "), "Error", true)}, "shown"},
		"a token in a task's result":      {claude, []string{task, claudeResult(t, nil, across(madeUpToken), false)}, "shown"},
		"a token in the text of a result": {claude, []string{task, claudeResult(t, across(madeUpToken), "Error", true)}, "shown"},
		"a token in a reply":              {claude, []string{message("assistant", across(madeUpToken))}, "shown"},
		"a name in a task's result":       {claude, []string{task, claudeResult(t, nil, across(madeUpName), false)}, "shown"},
		"a name in a reply":               {claude, []string{message("assistant", across(madeUpName))}, "shown"},
		"a name of two lines":             {claude, []string{task, claudeResult(t, "MADEUP first\nof ours", "Error", true)}, "shown"},
		"a name in a path":                {claude, []string{claudeCall(t, "Read", map[string]any{"file_path": "/r/clients/MADEUP.txt"})}, "Read"},
		"a name in quotes, Codex":         {codex, []string{codexFunction(t, "exec_command", long(`password = "`, `of ours"`))}, "shown"},
		"a name over two lines, Codex":    {codex, []string{codexFunction(t, "exec_command", long("token:\n  ", "of ours"))}, "shown"},
	}
}

// TestNoPartOfASecretReachesMemory: with redactAtCapture off, a secret that a
// stored activity holds a part of gets to no engine and into no record: the
// rules read the whole line. What the timeline shows is what it shows of a
// session that capture masked.
func TestNoPartOfASecretReachesMemory(t *testing.T) {
	masks, errs := redact.New([]string{`MADEUP-client-of-ours`, `MADEUP first\nof ours`, `clients/\w+`, `password\s*=\s*"[^"]+"`, `token:\s+[\w ]+of ours`})
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	for name, r := range cutForms(t) {
		t.Run(name, func(t *testing.T) {
			st := seedRecorded(t, r, "", false)
			texts := memoryTextsMasked(t, st, masks)
			digests := &digest.Service{Store: st, AccountID: account, Query: &query.Service{Store: st, AccountID: account}, Redact: masks}
			p, err := digest.Range(day1.Format("2006-01-02"), day1.AddDate(0, 0, 1).Format("2006-01-02"))
			must(t, err)
			var prompts []string
			d, err := digests.Generate(ctx, p, digest.Options{}, echo{&prompts}, "", false)
			must(t, err)
			texts["digest of a range, prompt"], texts["digest of a range, stored"] = prompts[0], d.Text
			for of, text := range texts {
				if at := strings.Index(text, "MADEUP"); at >= 0 {
					t.Errorf("LEAK %s: %.60q", of, text[max(0, at-30):])
				}
				if !strings.Contains(text, r.shown) && of != "extract note, stored" {
					t.Errorf("%s: no %q in %s", of, r.shown, text)
				}
			}
		})
	}
}

// TestCutTextIsThatOfAMaskedLine: the rows of the note are those of the session
// as capture masks it.
func TestCutTextIsThatOfAMaskedLine(t *testing.T) {
	for name, r := range cutForms(t) {
		if strings.HasPrefix(name, "a name") {
			continue // capture has no pattern here
		}
		got := memoryTexts(t, seedRecorded(t, r, "", false))["session note, prompt"]
		if want := memoryTexts(t, seedRecorded(t, r, "", true))["session note, prompt"]; got != want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want)
		}
	}
}
