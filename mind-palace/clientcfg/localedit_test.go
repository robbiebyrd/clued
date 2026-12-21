package clientcfg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/model"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/store"
)

// sharedWorkspaces binds team__thing to a workspace, so a client of
// newSharedServer opens it server-primary.
const sharedWorkspaces = `{"workspaces":[{"id":"w1","name":"Team","role":"member","projects":["team__thing"]}]}`

// openAt opens a client of s on the repository at root, keeping its
// local-edit state under stateDir: a later openAt with the same root and
// stateDir is the next command run in that checkout.
func openAt(t *testing.T, s *sharedServer, root, stateDir string) *Opened {
	t.Helper()
	cfg := config.Default()
	cfg.Plans.Dir = filepath.Join(root, "docs", "plans")
	cfg.Stories.Dir = filepath.Join(root, "docs", "stories")
	cfg.Remote.Project = "team/thing"
	o, err := Open(ctx, root, cfg, session.Config{ServerURL: s.srv.URL, ServerToken: "tok"}, Options{Probe: true, StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = o.Close() })
	if o.Remote == nil || !o.Remote.Shared {
		t.Fatalf("remote = %+v, want a shared project", o.Remote)
	}
	return o
}

func planInput(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../testdata/create-dsgn.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// handEdit changes the body of the plan's file the way the Edit tool does:
// a line appended to the body, the front matter untouched.
func handEdit(t *testing.T, root string, d *model.Document, line string) string {
	t.Helper()
	path := filepath.Join(root, "docs", "plans", filepath.FromSlash(d.Path))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, []byte("\n"+line+"\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func fileHas(t *testing.T, path, s string) bool {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(raw), s)
}

// A body edit made to the file of a shared project's plan survives the
// next setter: it reaches the server before the setter applies, and the
// fan-out write that follows keeps it in the file.
func TestSharedProjectKeepsAHandEditAcrossASetter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newSharedServer(t, sharedWorkspaces)
	root, state := t.TempDir(), t.TempDir()
	created, err := openAt(t, s, root, state).Palace.Plans().Create(ctx, planInput(t), "")
	if err != nil {
		t.Fatal(err)
	}
	const edit = "A hand edit that must not be lost."
	path := handEdit(t, root, created, edit)

	o := openAt(t, s, root, state) // the next command in this checkout
	if _, err := o.Palace.Plans().SetStatus(ctx, created.ID(), "validated", false); err != nil {
		t.Fatalf("SetStatus: %v", err)
	}
	if !fileHas(t, path, edit) {
		t.Error("the setter's fan-out overwrote the hand edit in the file")
	}
	srv, err := s.st["team__thing"].Get(ctx, "plan", created.ID())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(srv.Content, edit) || srv.FrontMatter.Status != "validated" {
		t.Errorf("server copy: status %q, has edit %v; want validated with the edit", srv.FrontMatter.Status, strings.Contains(srv.Content, edit))
	}
}

// Get after a hand edit returns the edited body, not the server's older
// one.
func TestSharedProjectGetSeesAHandEdit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newSharedServer(t, sharedWorkspaces)
	root, state := t.TempDir(), t.TempDir()
	created, err := openAt(t, s, root, state).Palace.Plans().Create(ctx, planInput(t), "")
	if err != nil {
		t.Fatal(err)
	}
	const edit = "## 9: A section added by hand"
	handEdit(t, root, created, edit)

	o := openAt(t, s, root, state)
	got, err := o.Palace.Plans().Get(ctx, created.ID())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Content, edit) {
		t.Errorf("Get returned the server's old body:\n%s", got.Content)
	}
	// The section check of set-progress sees the section too.
	if _, err := o.Palace.Plans().SetProgress(ctx, created.ID(), "9", "in_progress"); err != nil {
		t.Errorf("SetProgress on the hand-added section: %v", err)
	}
	if rep, err := o.Palace.Plans().Validate(ctx, created.ID()); err != nil || !rep.Valid {
		t.Errorf("Validate = %+v, %v", rep, err)
	}
}

// When another workspace member changed the server's copy after the hand
// edit was made on it, the setter fails with a conflict that names the
// document and the update command, and writes nothing: the file keeps the
// edit and the server keeps the other change. Update with the file then
// sends the edit.
func TestSharedProjectHandEditConflictsWithAnotherMembersWrite(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newSharedServer(t, sharedWorkspaces)
	root, state := t.TempDir(), t.TempDir()
	created, err := openAt(t, s, root, state).Palace.Plans().Create(ctx, planInput(t), "")
	if err != nil {
		t.Fatal(err)
	}
	const edit = "A hand edit made while someone else changes the plan."
	path := handEdit(t, root, created, edit)

	other := openAt(t, s, t.TempDir(), t.TempDir()) // another member's checkout
	other.Palace.SetClock(func() time.Time { return time.Now().Add(time.Minute) })
	if _, err := other.Palace.Plans().SetPriority(ctx, created.ID(), "2"); err != nil {
		t.Fatal(err)
	}

	o := openAt(t, s, root, state)
	_, err = o.Palace.Plans().SetStatus(ctx, created.ID(), "validated", false)
	if !service.IsKind(err, service.KindConflict) {
		t.Fatalf("SetStatus = %v, want a Conflict", err)
	}
	for _, want := range []string{created.ID(), path, "mind-palace plan update " + created.ID() + " --content", "git restore"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("conflict message lacks %q:\n%v", want, err)
		}
	}
	if !fileHas(t, path, edit) {
		t.Error("the conflict lost the hand edit in the file")
	}
	srv, _ := s.st["team__thing"].Get(ctx, "plan", created.ID())
	if strings.Contains(srv.Content, edit) || srv.FrontMatter.Status != created.FrontMatter.Status || srv.FrontMatter.Priority != "2" {
		t.Errorf("server copy changed by the refused setter: status %q, priority %q", srv.FrontMatter.Status, srv.FrontMatter.Priority)
	}
	// Reads say so too.
	if _, err := o.Palace.Plans().Get(ctx, created.ID()); !service.IsKind(err, service.KindConflict) {
		t.Errorf("Get = %v, want a Conflict", err)
	}

	// The resolution the message names: update with the file.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.Palace.Plans().Update(ctx, created.ID(), string(raw)); err != nil {
		t.Fatalf("Update with the file: %v", err)
	}
	if _, err := o.Palace.Plans().SetStatus(ctx, created.ID(), "validated", false); err != nil {
		t.Fatalf("SetStatus after the update: %v", err)
	}
	srv, _ = s.st["team__thing"].Get(ctx, "plan", created.ID())
	if !strings.Contains(srv.Content, edit) || srv.FrontMatter.Priority != "2" || srv.FrontMatter.Status != "validated" {
		t.Errorf("server copy after the resolution: priority %q, status %q, has edit %v", srv.FrontMatter.Priority, srv.FrontMatter.Status, strings.Contains(srv.Content, edit))
	}
	if !fileHas(t, path, edit) {
		t.Error("the file lost the edit after the resolution")
	}
}

// Without a record (the first command after an upgrade) a file equal to
// the server's copy is not pushed, and a file with the server's updated
// and another body is.
func TestSharedProjectWithoutARecordComparesWithTheServer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newSharedServer(t, sharedWorkspaces)
	root, state := t.TempDir(), t.TempDir()
	created, err := openAt(t, s, root, state).Palace.Plans().Create(ctx, planInput(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(state); err != nil {
		t.Fatal(err)
	}
	got, err := openAt(t, s, root, state).Palace.Plans().Get(ctx, created.ID())
	if err != nil {
		t.Fatal(err)
	}
	if got.FrontMatter.Updated != created.FrontMatter.Updated {
		t.Errorf("an unchanged file was pushed: updated %q, want %q", got.FrontMatter.Updated, created.FrontMatter.Updated)
	}

	if err := os.RemoveAll(state); err != nil {
		t.Fatal(err)
	}
	const edit = "An edit from before the upgrade."
	handEdit(t, root, created, edit)
	got, err = openAt(t, s, root, state).Palace.Plans().Get(ctx, created.ID())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Content, edit) {
		t.Error("an edit on the server's version was not pushed")
	}
}

// A file replaced by an older version of the document (a git checkout of
// another branch) is not a hand edit: it is neither pushed nor kept, the
// next write replaces it with the server's copy as before.
func TestSharedProjectOlderFileIsReplacedNotPushed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newSharedServer(t, sharedWorkspaces)
	root, state := t.TempDir(), t.TempDir()
	o := openAt(t, s, root, state)
	created, err := o.Palace.Plans().Create(ctx, planInput(t), "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "docs", "plans", filepath.FromSlash(created.Path))
	older, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	o.Palace.SetClock(func() time.Time { return time.Now().Add(time.Minute) })
	if _, err := o.Palace.Plans().SetPriority(ctx, created.ID(), "2"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, older, 0o644); err != nil { // git checkout of an older copy
		t.Fatal(err)
	}
	o = openAt(t, s, root, state)
	o.Palace.SetClock(func() time.Time { return time.Now().Add(2 * time.Minute) })
	if _, err := o.Palace.Plans().SetStatus(ctx, created.ID(), "validated", false); err != nil {
		t.Fatal(err)
	}
	srv, _ := s.st["team__thing"].Get(ctx, "plan", created.ID())
	if srv.FrontMatter.Priority != "2" || srv.FrontMatter.Status != "validated" {
		t.Errorf("server copy: priority %q, status %q; the older file was pushed over it", srv.FrontMatter.Priority, srv.FrontMatter.Status)
	}
	if !fileHas(t, path, `priority: "2"`) {
		t.Error("the older file was not replaced by the server's copy")
	}
}

// Open leaves a marker for the write guard while the project is shared,
// and removes it once the server says it is not.
func TestSharedMarkerFollowsTheServersAnswer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, state := t.TempDir(), t.TempDir()
	plans := filepath.Join(root, "docs", "plans")
	openAt(t, newSharedServer(t, sharedWorkspaces), root, state)
	info, ok := store.SharedRoot(state, plans)
	if !ok || info.Project != "team__thing" || info.Workspace != "Team" || info.Primary != RemoteStoreName {
		t.Fatalf("marker = %+v, %v", info, ok)
	}
	if _, ok := store.SharedRoot(state, filepath.Join(root, "docs", "stories")); !ok {
		t.Error("no marker for the stories root")
	}

	cfg := config.Default()
	cfg.Plans.Dir = plans
	cfg.Stories.Dir = filepath.Join(root, "docs", "stories")
	cfg.Remote.Project = "team/thing"
	o, err := Open(ctx, root, cfg, session.Config{ServerURL: newSharedServer(t, `[]`).srv.URL, ServerToken: "tok"}, Options{Probe: true, StateDir: state})
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	if _, ok := store.SharedRoot(state, plans); ok {
		t.Error("the marker survived an answer that the project is not shared")
	}
}

// Two commands of one checkout that push the same hand edit (two agents)
// do not conflict: the second finds its edit on the server already.
func TestSharedProjectSameEditPushedTwiceIsNoConflict(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newSharedServer(t, sharedWorkspaces)
	root, state := t.TempDir(), t.TempDir()
	created, err := openAt(t, s, root, state).Palace.Plans().Create(ctx, planInput(t), "")
	if err != nil {
		t.Fatal(err)
	}
	const edit = "One edit, two agents."
	path := handEdit(t, root, created, edit)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(state, store.ScopeOf(filepath.Join(root, "docs", "plans")), "docs", created.ID()+".json")
	rec, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	second := openAt(t, s, root, state)
	if _, err := openAt(t, s, root, state).Palace.Plans().Get(ctx, created.ID()); err != nil {
		t.Fatal(err)
	}
	// The second agent read the file and its record before the first one
	// rewrote them: put both back as it saw them.
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record, rec, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := second.Palace.Plans().Get(ctx, created.ID())
	if err != nil {
		t.Fatalf("second push of the same edit: %v", err)
	}
	if !strings.Contains(got.Content, edit) {
		t.Error("the edit is missing")
	}
}

// A hand edit that would not pass update (here: it drops a step that has
// progress) is not pushed: the command fails naming the file and update,
// and neither the file nor the server changes.
func TestSharedProjectInvalidHandEditIsNotPushed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newSharedServer(t, sharedWorkspaces)
	root, state := t.TempDir(), t.TempDir()
	created, err := openAt(t, s, root, state).Palace.Stories().Create(ctx, storyInput(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(created.FrontMatter.Progress) == 0 {
		t.Fatal("the story has no progress keys to orphan")
	}
	path := filepath.Join(root, "docs", "stories", filepath.FromSlash(created.Path))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), "### 1: ", "### Step one: ", 1)
	if edited == string(raw) {
		t.Fatalf("no step 1 heading in:\n%s", raw)
	}
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = openAt(t, s, root, state).Palace.Stories().SetPriority(ctx, created.ID(), "2")
	if !service.IsKind(err, service.KindValidation) || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "story update") {
		t.Fatalf("SetPriority = %v, want a ValidationError naming the file and update", err)
	}
	if got, _ := os.ReadFile(path); string(got) != edited {
		t.Error("the file changed")
	}
	if srv, _ := s.st["team__thing"].Get(ctx, "story", created.ID()); srv.FrontMatter.Priority == "2" || srv.FrontMatter.Updated != created.FrontMatter.Updated {
		t.Error("the server copy changed")
	}
}

// Only the body of a hand edit reaches the server: a status changed in the
// file's front matter by hand (outside the write-guard, e.g. with a shell
// edit) is not pushed, so the workflow's setters stay the only way to move
// a status; the body edit made with it still is, and the fan-out rewrites
// the file's front matter from the server's.
func TestSharedProjectHandEditPushesTheBodyOnly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newSharedServer(t, sharedWorkspaces)
	root, state := t.TempDir(), t.TempDir()
	created, err := openAt(t, s, root, state).Palace.Plans().Create(ctx, planInput(t), "")
	if err != nil {
		t.Fatal(err)
	}
	const edit = "A body edit made with a forged status."
	path := handEdit(t, root, created, edit)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	forged := strings.Replace(string(raw), "status: "+created.FrontMatter.Status+"\n", "status: ready\n", 1)
	if forged == string(raw) {
		t.Fatalf("no status line %q in the file", created.FrontMatter.Status)
	}
	if err := os.WriteFile(path, []byte(forged), 0o644); err != nil {
		t.Fatal(err)
	}

	o := openAt(t, s, root, state)
	got, err := o.Palace.Plans().Get(ctx, created.ID())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Content, edit) {
		t.Error("the body edit was not pushed")
	}
	srv, err := s.st["team__thing"].Get(ctx, "plan", created.ID())
	if err != nil {
		t.Fatal(err)
	}
	if srv.FrontMatter.Status != created.FrontMatter.Status {
		t.Errorf("server status = %q, want %q: a hand-edited status was pushed", srv.FrontMatter.Status, created.FrontMatter.Status)
	}
	if !strings.Contains(srv.Content, edit) {
		t.Error("server copy lacks the body edit")
	}
	if fileHas(t, path, "status: ready\n") {
		t.Error("the file still carries the forged status after the push's fan-out")
	}
}
