package service

import (
	"context"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

// ownRepository is a repository without a remote.
func ownRepository(context.Context, string) Visibility { return VisibilityLocal }

func TestSessionIDsDecideWhatIsCredited(t *testing.T) {
	const always, auto, never = config.SessionIDsAlways, config.SessionIDsAuto, config.SessionIDsNever
	for _, tc := range []struct {
		setting    string
		visibility Visibility
		want       bool
	}{
		{auto, VisibilityLocal, true},
		{auto, VisibilityPrivate, true},
		{auto, VisibilityPublic, false},
		{auto, VisibilityUnknown, false},
		{"", VisibilityPublic, false},
		{" Auto ", VisibilityPrivate, true},
		{always, VisibilityPublic, true},
		{always, VisibilityUnknown, true},
		{never, VisibilityLocal, false},
		{never, VisibilityPrivate, false},
	} {
		cfg := config.Default()
		cfg.SessionIDs = tc.setting
		var asked []string
		p, err := NewPalace(cfg, memstore.New("mem"), nil, WithSession(sessionA, func(_ context.Context, k string) Visibility {
			asked = append(asked, k)
			return tc.visibility
		}))
		if err != nil {
			t.Fatal(err)
		}
		s := p.Plans()
		d := create(t, s, "create-impl.json")
		if got := sessionsOf(t, s, d.ID()); (len(got) == 1) != tc.want {
			t.Errorf("%q, %s: sessions = %v", tc.setting, tc.visibility, got)
		}
		wantAsked := []string{kind.Plan}
		if tc.setting == always || tc.setting == never {
			wantAsked = nil
		}
		if !equal(asked, wantAsked) {
			t.Errorf("%q, %s: asked %v, want %v", tc.setting, tc.visibility, asked, wantAsked)
		}
	}
}

func TestIDsInADocumentStay(t *testing.T) {
	st := memstore.New("mem")
	p := create(t, plansWith(t, st, WithSession(sessionA, ownRepository)), "create-impl.json")
	asked := 0
	public := func(context.Context, string) Visibility { asked++; return VisibilityPublic }
	b := plansWith(t, st, WithSession(sessionB, public))
	if _, err := b.SetPriority(ctx, p.ID(), "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Update(ctx, p.ID(), "# T\n\nNew content.\n"); err != nil {
		t.Fatal(err)
	}
	if got := sessionsOf(t, b, p.ID()); !equal(got, []string{sessionA}) {
		t.Errorf("sessions = %v", got)
	}
	// Reads, and writes of a session the document lists, need no answer.
	asked = 0
	a := plansWith(t, st, WithSession(sessionA, public))
	if _, err := a.SetPriority(ctx, p.ID(), "2"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.List(ctx, ListFilter{}); err != nil {
		t.Fatal(err)
	}
	if asked != 0 {
		t.Errorf("asked %d times", asked)
	}
}

func TestAVisibilityNobodyAnswersIsUnknown(t *testing.T) {
	s := plansWith(t, memstore.New("mem"), WithSession(sessionA, nil))
	if got := sessionsOf(t, s, create(t, s, "create-impl.json").ID()); got != nil {
		t.Errorf("sessions = %v", got)
	}
}
