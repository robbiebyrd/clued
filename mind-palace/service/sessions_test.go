package service

import (
	"encoding/json"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

const (
	sessionA = "352f2a42-91c8-4af2-a448-4a4af0bcfac6"
	sessionB = "bbbbbbbb-0000"
)

// plansWith returns the plan service of a palace over st with the options.
func plansWith(t *testing.T, st store.Store, opts ...PalaceOption) *Service {
	t.Helper()
	p, err := NewPalace(config.Default(), st, nil, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return p.Plans()
}

func sessionsOf(t *testing.T, s *Service, id string) []string {
	t.Helper()
	d, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return d.FrontMatter.Sessions
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestCreateStampsSession(t *testing.T) {
	s := plansWith(t, memstore.New("mem"), WithSession(sessionA, ownRepository))
	p := create(t, s, "create-impl.json")
	if got := sessionsOf(t, s, p.ID()); !equal(got, []string{sessionA}) {
		t.Errorf("sessions = %v", got)
	}
	if s.Palace().Session() != sessionA {
		t.Errorf("Session() = %q", s.Palace().Session())
	}
}

func TestEveryWriteStampsOnce(t *testing.T) {
	s := plansWith(t, memstore.New("mem"), WithSession(sessionA, ownRepository))
	p := create(t, s, "create-impl.json")
	if _, err := s.SetPriority(ctx, p.ID(), "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTag(ctx, p.ID(), "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, p.ID(), "# T\n\nNew content.\n"); err != nil {
		t.Fatal(err)
	}
	if got := sessionsOf(t, s, p.ID()); !equal(got, []string{sessionA}) {
		t.Errorf("sessions = %v", got)
	}
}

func TestSecondSessionAppends(t *testing.T) {
	st := memstore.New("mem")
	a := plansWith(t, st, WithSession(sessionA, ownRepository))
	p := create(t, a, "create-impl.json")
	b := plansWith(t, st, WithSession(sessionB, ownRepository))
	if _, err := b.SetPriority(ctx, p.ID(), "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetPriority(ctx, p.ID(), "2"); err != nil {
		t.Fatal(err)
	}
	if got := sessionsOf(t, a, p.ID()); !equal(got, []string{sessionA, sessionB}) {
		t.Errorf("sessions = %v", got)
	}
}

func TestReadsNeverStamp(t *testing.T) {
	st := memstore.New("mem")
	p := create(t, plansWith(t, st), "create-impl.json")
	s := plansWith(t, st, WithSession(sessionA, ownRepository))
	if _, err := s.List(ctx, ListFilter{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Validate(ctx, p.ID()); err != nil {
		t.Fatal(err)
	}
	d, err := s.Get(ctx, p.ID())
	if err != nil {
		t.Fatal(err)
	}
	if d.FrontMatter.Sessions != nil || d.FrontMatter.Updated != p.FrontMatter.Updated {
		t.Errorf("a read wrote: sessions %v, updated %s", d.FrontMatter.Sessions, d.FrontMatter.Updated)
	}
}

func TestNoSessionNoStamp(t *testing.T) {
	for name, opts := range map[string][]PalaceOption{
		"none":   nil,
		"empty":  {WithSession("", ownRepository)},
		"spaces": {WithSession("bad id!", ownRepository)},
		"short":  {WithSession("abc", ownRepository)},
	} {
		s := plansWith(t, memstore.New("mem"), opts...)
		p := create(t, s, "create-impl.json")
		if got := sessionsOf(t, s, p.ID()); got != nil {
			t.Errorf("%s: sessions = %v", name, got)
		}
	}
}

func TestCreateInputCannotSetSessions(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal(input(t, "create-dsgn.json"), &raw); err != nil {
		t.Fatal(err)
	}
	raw["frontMatter"].(map[string]any)["sessions"] = []any{"cccccccc-1"}
	in, _ := json.Marshal(raw)
	s := plansWith(t, memstore.New("mem"))
	p, err := s.Create(ctx, in, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := sessionsOf(t, s, p.ID()); got != nil {
		t.Errorf("without a session: %v", got)
	}
	s = plansWith(t, memstore.New("mem"), WithSession(sessionA, ownRepository))
	p, err = s.Create(ctx, in, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := sessionsOf(t, s, p.ID()); !equal(got, []string{sessionA}) {
		t.Errorf("with a session: %v", got)
	}
}

func TestPatchCannotChangeSessions(t *testing.T) {
	s := plansWith(t, memstore.New("mem"), WithSession(sessionA, ownRepository))
	p := create(t, s, "create-impl.json")
	_, err := s.PatchFrontMatter(ctx, p.ID(), map[string]any{"sessions": []any{}}, false)
	if AsError(err).Kind != KindImmutableField {
		t.Fatalf("err = %v", err)
	}
	for _, k := range []string{kind.Plan, kind.Story} {
		kd, _ := kind.Get(k)
		found := false
		for _, f := range kd.Immutable {
			found = found || f == "sessions"
		}
		if !found {
			t.Errorf("%s: sessions is not immutable", k)
		}
	}
}

func TestUpdateKeepsSessions(t *testing.T) {
	s := plansWith(t, memstore.New("mem"), WithSession(sessionA, ownRepository))
	p := create(t, s, "create-impl.json")
	doc := "---\nid: " + p.ID() + "\ntitle: T\nsessions:\n  - cccccccc-1\n---\n# T\n\nBody.\n"
	if _, err := s.Update(ctx, p.ID(), doc); err != nil {
		t.Fatal(err)
	}
	if got := sessionsOf(t, s, p.ID()); !equal(got, []string{sessionA}) {
		t.Errorf("sessions = %v", got)
	}
}
