package clientcfg

import (
	"strings"
	"sync"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/service"
)

// On a shared project an expected updated is compared with the server's copy:
// of two members who read the same version one passes, and the other's
// refusal is a Conflict with the current updated.
func TestSharedProjectUpdateExpected(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newSharedServer(t, sharedWorkspaces)
	members := []*Opened{openAt(t, s, t.TempDir(), t.TempDir()), openAt(t, s, t.TempDir(), t.TempDir())}
	d, err := members[0].Palace.Plans().Create(ctx, planInput(t), "")
	if err != nil {
		t.Fatal(err)
	}
	read := d.FrontMatter.Updated
	for round := range 10 {
		errs := make([]error, len(members))
		var wg sync.WaitGroup
		for i, m := range members {
			wg.Go(func() {
				_, errs[i] = m.Palace.Plans().UpdateExpected(ctx, d.ID(), d.Content+"\nMember "+string(rune('A'+i))+".\n", read)
			})
		}
		wg.Wait()
		srv, err := s.st["team__thing"].Get(ctx, "plan", d.ID())
		if err != nil {
			t.Fatal(err)
		}
		refused := errs[0]
		if refused == nil {
			refused = errs[1]
		}
		if (errs[0] == nil) == (errs[1] == nil) || !service.IsKind(refused, service.KindConflict) || !strings.Contains(refused.Error(), srv.FrontMatter.Updated) {
			t.Fatalf("round %d: %v; want one pass and one Conflict that names %s", round, errs, srv.FrontMatter.Updated)
		}
		read = srv.FrontMatter.Updated
	}
}

// A hand edit of the file that the server does not have yet leaves updated as
// it was. An expected updated refuses to replace it, unless the content sent
// is that edit.
func TestSharedProjectUpdateExpectedKeepsAHandEdit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newSharedServer(t, sharedWorkspaces)
	root := t.TempDir()
	plans := openAt(t, s, root, t.TempDir()).Palace.Plans()
	d, err := plans.Create(ctx, planInput(t), "")
	if err != nil {
		t.Fatal(err)
	}
	const edit = "A hand edit made after the plan was read."
	path := handEdit(t, root, d, edit)
	_, err = plans.UpdateExpected(ctx, d.ID(), d.Content+"\nMine.\n", d.FrontMatter.Updated)
	if !service.IsKind(err, service.KindConflict) || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), d.FrontMatter.Updated) {
		t.Fatalf("err = %v, want a Conflict that names the file and the updated", err)
	}
	if !fileHas(t, path, edit) {
		t.Error("the refused update lost the hand edit")
	}
	if srv, _ := s.st["team__thing"].Get(ctx, "plan", d.ID()); srv.Content != d.Content {
		t.Error("the refused update changed the server's copy")
	}
	if _, err := plans.UpdateExpected(ctx, d.ID(), d.Content+"\n"+edit+"\n", d.FrontMatter.Updated); err != nil {
		t.Errorf("sending the edit itself: %v", err)
	}
}
