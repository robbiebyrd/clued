package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

func TestSessionLinks(t *testing.T) {
	sessionEnv(t, seedSessions(t))
	t.Setenv("CLAUDE_SESSION_ID", "")
	r := runSession(t, "links", "s1", "--add", "ACME-1", "--title", "Log in")
	if r.code != 0 || !strings.Contains(r.stdout, "ACME-1") || !strings.Contains(r.stdout, "Log in") {
		t.Fatalf("add: %+v", r)
	}
	t.Setenv("CLAUDE_SESSION_ID", "s1") // the default session
	r = runSession(t, "links", "--add", "o/r#7", "--add", "https://www.figma.com/design/abc/Name", "--remove", "ACME-1")
	if r.code != 0 || strings.Contains(r.stdout, "ACME-1") || !strings.Contains(r.stdout, "o/r#7") || !strings.Contains(r.stdout, "figma") {
		t.Fatalf("change: %+v", r)
	}
	for _, args := range [][]string{
		{"links", "--title", "x"},
		{"links", "--add", "A-1", "--add", "B-1", "--kind", "ticket"},
		{"links", "--add", "some words"},
		{"links", "--remove", "ACME-404"},
	} {
		if r := runSession(t, args...); r.code == 0 {
			t.Errorf("%v: %+v", args, r)
		}
	}
	// No session of this directory was captured.
	t.Setenv("CLAUDE_SESSION_ID", "")
	if r := runSession(t, "links"); r.code == 0 || !strings.Contains(r.stdout+r.stderr, "name one") {
		t.Errorf("no session: %+v", r)
	}
}

// The report and the templates open the store themselves. They leave out the
// ticket of a branch that masking hides, as session links does.
func TestTheReportLeavesOutAHiddenTicketOfTheBranch(t *testing.T) {
	root := gitTree(t)
	st := memsession.New()
	sessionEnv(t, st)
	t.Setenv("CLAUDE_SESSION_ID", "")
	cwd := filepath.ToSlash(root)
	if err := st.UpsertSession(context.Background(), session.Session{SessionID: "s1", AccountID: testAccount, Cwd: cwd, ProjectPath: cwd,
		GitBranch: "feature/HID-12-rename", LastSeen: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for config, shown := range map[string]bool{
		`{"redactPatterns":["HID-\\d+"]}`:                        true,
		`{"redactAtCapture":true,"redactPatterns":["HID-\\d+"]}`: false,
	} {
		dir := t.TempDir()
		path, templates := filepath.Join(dir, "config.json"), filepath.Join(dir, "context-templates")
		if err := os.Mkdir(templates, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(templates, "linked.tmpl"), []byte("links:{{range .Links.Items}} {{.ID}}{{end}}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		report := answerOf(t, runContext(t, root, "--config", path, "prime"))
		if _, section, _ := strings.Cut(report, "=== LINKS ===\n"); strings.Contains(section, "HID-12") != shown {
			t.Errorf("%s: the report has the ticket: %v\n%s", config, !shown, report)
		}
		if r := runContext(t, root, "--config", path, "render", "linked"); !strings.Contains(r.stdout, "links:") || strings.Contains(r.stdout, "HID-12") != shown {
			t.Errorf("%s: the template has the ticket: %v\n%+v", config, !shown, r)
		}
		if r := runSessionConfig(t, path, "links", "s1"); r.code != 0 || strings.Contains(r.stdout, "HID-12") != shown {
			t.Errorf("%s: session links has the ticket: %v\n%+v", config, !shown, r)
		}
	}
}
