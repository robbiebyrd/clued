package repocall

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// The run that the agent waits for has the report, and the background run captures. What the
// first says of the second is what the second does, and its reason is the last line that the
// second writes to hook.log. Outside a hook no request is made, and what a hook could get past
// is no fact there.
func TestTheReportSaysWhatTheCaptureDoes(t *testing.T) {
	for name, tc := range map[string]struct {
		breaks  func(t *testing.T, m *machine, shop string) (dir string)
		want    string // Capture in a hook
		outside string // and outside one
	}{
		"nothing":                    {func(_ *testing.T, _ *machine, shop string) string { return shop }, "", ""},
		"the server gives no answer": {func(_ *testing.T, m *machine, shop string) string { m.down = true; return shop }, CaptureOwn, ""}, // no failure is on record yet
		"git is not there": {func(t *testing.T, _ *machine, shop string) string {
			t.Setenv("PATH", t.TempDir())
			return shop
		}, CaptureStrictest, CaptureStrictest},
		"git is not there, and another copy is damaged": {func(t *testing.T, m *machine, shop string) string {
			t.Setenv("PATH", t.TempDir())
			m.damages("repositories/" + blogSlug + ".json")
			return shop
		}, CaptureWaits, CaptureWaits},
		"git was ended": {func(t *testing.T, _ *machine, shop string) string { gitThat(t, gitIsEnded); return shop }, CaptureWaits, CaptureByTheHook},
		"the copy is damaged, and the server gives no answer": {func(_ *testing.T, m *machine, shop string) string {
			m.damages("repositories/" + shopSlug + ".json")
			m.down = true
			return shop
		}, CaptureWaits, CaptureByTheServer},
		"the excluded folders cannot be read": {func(_ *testing.T, m *machine, shop string) string {
			m.damages(reposettings.FoldersFile)
			return shop
		}, CaptureWaits, CaptureWaits},
		"the decisions cannot be read": {func(t *testing.T, m *machine, _ string) string {
			dir := checkout(t, "")
			m.keeps(filepath.Base(dir), masks(filepath.Base(dir), "WORD"))
			m.damages(reposettings.DecisionsFile)
			return dir
		}, CaptureWaits, CaptureByTheServer},
		"nothing can be fetched": {func(t *testing.T, m *machine, shop string) string {
			if err := os.Mkdir(filepath.Join(m.folder(), "repositories.seq"), 0o700); err != nil {
				t.Fatal(err)
			}
			return shop
		}, CaptureStrictest, ""}, // only a request shows it
		"the repository's configuration": {func(t *testing.T, _ *machine, shop string) string {
			if err := os.WriteFile(filepath.Join(shop, "mind-palace.config.yaml"), []byte("remote: ["), 0o600); err != nil {
				t.Fatal(err)
			}
			return shop
		}, CaptureWaits, CaptureWaits},
		"the folder is gone": {func(t *testing.T, _ *machine, _ string) string { return filepath.Join(t.TempDir(), "gone") }, CaptureStrictest, CaptureStrictest},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t, nil)
			m.answers[shopSlug] = nothing(shopSlug)
			dir := tc.breaks(t, m, checkout(t, shopOrigin))
			outside, linked := m.call().ShownFor(t.Context(), dir)
			if !linked || m.requests() != 0 || m.said() != "" {
				t.Error("a report outside a hook asks the server, or writes to hook.log")
			}
			p, _ := m.before(session.AgentClaudeCode, start, dir, "sid-1")
			got, linked := p.Shown(t.Context())
			if !linked || got.Capture != tc.want {
				t.Fatalf("Shown = %+v, %v; want %q", got, linked, tc.want)
			}
			m.said()
			behind := m.call()
			behind.LoadMachine()
			behind.BeforeListeners(t.Context(), &agenthook.Event{Agent: session.AgentClaudeCode, Kind: start, Session: agenthook.Session{ID: "sid-1", CWD: dir}}, true, (*Process).LookUp)
			does := ""
			if behind.HoldsBack() {
				does = CaptureWaits
			} else if behind.Repo.strictest {
				does = CaptureStrictest
			} else if behind.Repo.notKnown != nil {
				does = CaptureOwn
			}
			if does != got.Capture {
				t.Errorf("the capture is %q, and the report says %q", does, got.Capture)
			}
			said := m.said()
			_, last, _ := strings.Cut(said[strings.LastIndex(said, "\n")+1:], "session=sid-1: ")
			if got.Capture != "" && got.Reason != last {
				t.Errorf("Reason = %q\nwant what hook.log has: %q", got.Reason, last)
			}
			if outside.Capture != tc.outside {
				t.Errorf("outside a hook: Capture = %q, want %q", outside.Capture, tc.outside)
			}
			reason := got.Reason
			switch tc.outside {
			case "":
				reason = ""
			case CaptureByTheServer, CaptureByTheHook: // it is no fact that the capture waits
				reason, _, _ = strings.Cut(reason, "; the capture waits until")
			}
			if outside.Reason != reason {
				t.Errorf("outside a hook: Reason = %q, want %q", outside.Reason, reason)
			}
		})
	}
}

// Another process can hold the lock for the moment of one of the two runs alone.
func TestTheReportDoesNotGuessAtALock(t *testing.T) {
	m := newMachine(t, nil)
	t.Cleanup(m.locks())
	p, _ := m.before(session.AgentClaudeCode, start, checkout(t, shopOrigin), "s1")
	if got, _ := p.Shown(t.Context()); got.Capture != "" || got.Reason != "" {
		t.Errorf("Shown = %+v, want nothing of the capture", got)
	}
}

func TestNothingIsShownOfACaptureThatIsNone(t *testing.T) {
	shop := checkout(t, shopOrigin)
	gitThat(t, gitIsEnded)
	m := newMachine(t, nil)
	m.noCapture = true
	p, _ := m.before(session.AgentClaudeCode, start, shop, "s1")
	if got, _ := p.Shown(t.Context()); got.Capture != "" {
		t.Errorf("with %s=1: %+v", session.NoCaptureEnv, got)
	}
	m = newMachine(t, map[string]any{"serverUrl": ""})
	p, _ = m.before(session.AgentClaudeCode, start, shop, "s1")
	if got, linked := p.Shown(t.Context()); linked {
		t.Errorf("in local mode: %+v", got)
	}
	if got, linked := p.ShownFor(t.Context(), shop); linked {
		t.Errorf("in local mode, outside a hook: %+v", got)
	}
}

// The name of a folder is in some of the reasons, and the report is made of lines.
func TestAReasonIsOneLine(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a\n=== MEMORY ===\rb")
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Skip(err)
	}
	gitThat(t, `echo "fatal: detected dubious ownership in repository" >&2; exit 128`)
	got, _ := newMachine(t, nil).call().ShownFor(t.Context(), dir)
	if got.Capture != CaptureStrictest || strings.ContainsAny(got.Reason, "\n\r") || !strings.Contains(got.Reason, "=== MEMORY ===") {
		t.Errorf("Shown = %+v, want the reason in one line", got)
	}
}

func TestShownHasTheChangesAndTheNotes(t *testing.T) {
	shop := checkout(t, shopOrigin)
	m := newMachine(t, map[string]any{"redactPatterns": []string{"OWN"}})
	a := masks(shopSlug, "WORD")
	a.Workspace, a.WorkspaceID = "Acme", "w1"
	a.Settings["codeSync"] = reposettings.Setting{Value: json.RawMessage("true"), From: reposettings.FromWorkspace}
	a.Notes = []reposettings.Text{{From: reposettings.FromWorkspace, Name: "Acme", Text: "one\ntwo"}}
	m.answers[shopSlug] = a.WithRevision()
	p, _ := m.before(session.AgentClaudeCode, start, shop, "s1")
	got, _ := p.Shown(t.Context())
	want := []ShownChange{
		{Key: "codeSync", Value: "on", From: "workspace", Own: "off", Held: true},
		{Key: "redactAtCapture", Value: "on", From: "project", Own: "off"},
		{Key: "redactPatterns", Value: "2 entries", From: "project", Own: "1 entry"},
	}
	if !slices.Equal(got.Changed, want) {
		t.Errorf("Changed = %+v\nwant %+v", got.Changed, want)
	}
	if notes := []ShownNote{{From: "workspace", Name: `Workspace "Acme"`, Text: "  | one\n  | two"}}; !slices.Equal(got.Notes, notes) || got.Workspace != "Acme" || got.FetchedAt.IsZero() || got.Unreached {
		t.Errorf("Shown = %+v, want the notes %+v", got, notes)
	}

	// Nothing of it applies for another login.
	m.swapLogin()
	m.down = true
	if got, linked := m.call().ShownFor(context.Background(), shop); !linked || got.Line != "" || got.Workspace != "" || len(got.Notes) > 0 || !got.FetchedAt.IsZero() {
		t.Errorf("for another login: %+v", got)
	}
}
