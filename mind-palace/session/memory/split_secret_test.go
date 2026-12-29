package memory

import (
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// splitForms are records in which a private span begins or ends within a
// credential: "hidden" is in the span, and "MADEUP" in the part around it, which
// no rule knows alone.
func splitForms(t *testing.T, open, end string) map[string]recorded {
	const claude, codex = session.AgentClaudeCode, session.AgentCodex
	login := "https://me:MADEUP" + open + "hidden@host/ and more" + end + " tail"
	token := "ghp_" + "MADEUP" + open + "hidden" + strings.Repeat("0a", 20) + end
	message := func(role, text string) string {
		return jsonText(t, map[string]any{"type": role, "message": map[string]any{"role": role, "content": text}})
	}
	task := claudeCall(t, "Task", map[string]any{"description": "shown", "prompt": "look"})
	return map[string]recorded{
		"a login in a prompt":           {claude, []string{message("user", "shown "+login)}, "shown"},
		"a token in a reply":            {claude, []string{message("assistant", "shown "+token)}, "shown"},
		"a login in a command":          {claude, []string{claudeCall(t, "Bash", map[string]any{"command": "echo shown; git clone " + login})}, "shown"},
		"a login in a Codex list":       {codex, []string{codexFunction(t, "shell", map[string]any{"command": []string{"bash", "-lc", "echo shown " + login}})}, "shown"},
		"a login in a script":           {codex, []string{codexCall(t, "exec", "text('shown "+login+"')")}, "text("},
		"a token in a file's name":      {claude, []string{claudeCall(t, "Read", map[string]any{"file_path": "/r/shown/" + token + "/a.txt"})}, "a.txt"},
		"a login in a task's result":    {claude, []string{task, claudeResult(t, nil, "shown "+login, false)}, "shown"},
		"the end of a login":            {claude, []string{message("user", "shown "+open+"https://me:hidden"+end+"MADEUP@host/")}, "shown"},
		"a closing tag alone":           {claude, []string{message("user", "shown https://me:MADEUP"+end+"MADEUP@host/")}, "shown"},
		"a name that a pattern matches": {claude, []string{message("user", "shown MADEUP-client"+open+"-hidden"+end)}, "shown"},
	}
}

var splitTags = map[string][2]string{"literal": {"<private>", "</private>"}, "escaped": {`\u003cprivate\u003e`, `\u003c/private\u003e`}}

// TestNothingAroundATagInACredentialReachesMemory: nothing of a span, and nothing
// that the rules know with the span in its place, gets to an engine or into a
// record, whether or not capture masked the session.
func TestNothingAroundATagInACredentialReachesMemory(t *testing.T) {
	masks, errs := redact.New([]string{`MADEUP-client-hidden`})
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	for spelling, tags := range splitTags {
		for name, r := range splitForms(t, tags[0], tags[1]) {
			t.Run(name+", "+spelling, func(t *testing.T) {
				for of, text := range memoryTextsMasked(t, seedRecorded(t, r, "shown https://me:MADEUP"+tags[0]+"hidden@host/", false), masks) {
					for _, part := range []string{"MADEUP", "hidden"} {
						if at := strings.Index(text, part); at >= 0 {
							t.Errorf("LEAK %s: %.90q", of, text[max(0, at-40):])
						}
					}
					if !strings.Contains(text, r.shown) && of != "extract note, stored" {
						t.Errorf("%s: no %q in %s", of, r.shown, text)
					}
				}
			})
		}
	}
}

// A note that somebody writes loses the credential too, a private one also what
// its tags hold of it.
func TestANoteWithATagInACredential(t *testing.T) {
	for spelling, tags := range splitTags {
		svc := newService(seedRecorded(t, recorded{agent: session.AgentClaudeCode}, "", false), &clock{t: day1})
		text := "shown https://me:MADEUP" + tags[0] + "hidden@host/ and more" + tags[1] + " tail"
		for private, want := range map[bool]string{
			false: "shown https://[REDACTED:url-login] tail",
			true:  "shown https://[REDACTED:url-login]@host/ and more tail",
		} {
			note, err := svc.Remember(ctx, "p", "note", text, private)
			must(t, err)
			if note.Text != want {
				t.Errorf("%s, private %v: %q, want %q", spelling, private, note.Text, want)
			}
		}
	}
}
