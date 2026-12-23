package summary

import (
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

// command is a call that holds its result, as Codex writes a command that a
// script ran.
func command(id, text string, isError bool, result session.Doc) query.Activity {
	return query.Activity{Kind: "bash", Label: "exec_command", Detail: text, ToolName: "exec_command", ToolUseID: id, IsError: isError, Result: result}
}

func resultOf(id string, isError bool, result session.Doc) query.Activity {
	summary, _ := result["summary"].(string)
	return query.Activity{Kind: "result", Label: "result", Detail: summary, ToolUseID: id, IsError: isError, Result: result}
}

// errorsIn are the unresolved errors of the activities, oldest first.
func errorsIn(t *testing.T, acts ...query.Activity) string {
	t.Helper()
	slices.Reverse(acts) // Material takes the newest first
	_, rest, ok := strings.Cut(Material("s1", acts), sectionErrors+"\n")
	if !ok {
		return ""
	}
	list, _, _ := strings.Cut(rest, "\n"+sectionTimeline)
	return list
}

var (
	exit0   = session.Doc{"tool": "bash", "summary": "exit 0, 1 lines", "exit_code": 0}
	exit1   = session.Doc{"tool": "bash", "summary": "exit 1, 3 lines", "exit_code": 1}
	running = session.Doc{"tool": "bash", "summary": "1 lines, [running]", "status": record.StatusRunning}
)

func TestFailureOnOneLineIsListed(t *testing.T) {
	const want = "- bash exec_command go test ./...: exit 1, 3 lines"
	if got := errorsIn(t, command("exec-1", "go test ./...", true, exit1)); got != want {
		t.Errorf("errors = %q, want %q", got, want)
	}
	// One failure on two lines, one with the exit code alone, is one error.
	if got := errorsIn(t, command("c-1", "go test ./...", false, nil),
		resultOf("c-1", true, session.Doc{"summary": "exit 1", "exit_code": 1}), resultOf("c-1", true, exit1)); got != want {
		t.Errorf("errors = %q, want %q", got, want)
	}
	// Without a summary the failure is still told.
	if got, want := errorsIn(t, command("exec-2", "make", true, nil)), "- bash exec_command make: failed"; got != want {
		t.Errorf("errors = %q, want %q", got, want)
	}
}

func TestLaterSuccessClearsIt(t *testing.T) {
	const want = "- bash exec_command go test ./...: exit 1, 3 lines"
	failed := command("exec-1", "go test ./...", true, exit1)
	for name, c := range map[string]struct {
		later []query.Activity
		want  string
	}{
		"the same command on one line":  {[]query.Activity{command("exec-2", "go test ./...", false, exit0)}, ""},
		"the same command on two lines": {[]query.Activity{command("c-2", "go test ./...", false, nil), resultOf("c-2", false, exit0)}, ""},
		"another command":               {[]query.Activity{command("exec-2", "go vet ./...", false, exit0)}, want},
		"one that has no result yet":    {[]query.Activity{command("c-2", "go test ./...", false, nil)}, want},
		"one that still runs":           {[]query.Activity{command("c-2", "go test ./...", false, nil), resultOf("c-2", false, running)}, want},
		"a script's that still runs":    {[]query.Activity{command("exec-2", "go test ./...", false, running)}, want},
		"the output of the failed call": {[]query.Activity{resultOf("exec-1", false, session.Doc{"summary": "3 lines"})}, want},
		"one that ran and then ended": {[]query.Activity{command("c-2", "go test ./...", false, nil), resultOf("c-2", false, running),
			resultOf("c-2", false, session.Doc{"summary": "exit 0", "exit_code": 0})}, ""},
	} {
		if got := errorsIn(t, append([]query.Activity{failed}, c.later...)...); got != c.want {
			t.Errorf("%s: errors = %q, want %q", name, got, c.want)
		}
	}
}

// TestMaterialMasksBeforeItCuts: half a credential is not recognised as one,
// so a text that is cut inside it must be masked first.
func TestMaterialMasksBeforeItCuts(t *testing.T) {
	secret := "sk-ant-api03-" + strings.Repeat("TESTFAKE", 5)
	const private = "<private>the cat is called Example</private>"
	for _, hidden := range []string{secret, private} {
		for _, c := range []struct {
			name  string
			chars int
			acts  func(text string) []session.Doc
		}{
			{"first request", requestChars, func(text string) []session.Doc { return []session.Doc{user(text), user("go on")} }},
			{"last reply", replyChars, func(text string) []session.Doc { return []session.Doc{user("a"), user("b"), reply(text)} }},
			{"commit", rowChars, func(text string) []session.Doc {
				return []session.Doc{user("a"), user("b"), call("commit", "Bash", text, "c1")}
			}},
			{"failed command", 80, func(text string) []session.Doc {
				return []session.Doc{user("a"), user("b"), call("bash", "Bash", text, "b1"), res("b1", "FAIL", true)}
			}},
			{"error", rowChars, func(text string) []session.Doc {
				return []session.Doc{user("a"), user("b"), call("bash", "Bash", "make", "b1"), res("b1", text, true)}
			}},
		} {
			for _, inside := range []int{4, 12, len(hidden) / 2, len(hidden) - 1} {
				st := memsession.New()
				addSession(t, st, account, "s1", "/w/a", "", t0, c.acts(strings.Repeat("é", c.chars-inside-1)+" "+hidden+" and more")...)
				eng := &fakeEngine{answer: "note"}
				if _, err := newService(st, t0).Summarize(ctx, "s1", eng, ""); err != nil {
					t.Fatal(err)
				}
				for _, part := range []string{hidden[:min(inside, 12)], "TESTFAKE", "the cat"} {
					if strings.Contains(eng.prompts[0], part) {
						t.Errorf("%s cut %d characters into %.9s…: the prompt has %q", c.name, inside, hidden, part)
					}
				}
			}
		}
	}
}
