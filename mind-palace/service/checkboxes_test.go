package service

import (
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/markdown"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

func TestSetCheckboxOnAPlan(t *testing.T) {
	s, _, _ := newService(t)
	p := create(t, s, "create-impl.json")
	boxes := markdown.Checkboxes(p.Content)
	if len(boxes) == 0 || boxes[0].State != markdown.StateOpen {
		t.Fatalf("plan checkboxes: %+v", boxes)
	}
	first := boxes[0]
	d, err := s.SetCheckbox(ctx, p.ID(), 1, "done", first.Text)
	if err != nil {
		t.Fatal(err)
	}
	if got := markdown.Checkboxes(d.Content)[0]; got.State != markdown.StateDone || got.Text != first.Text {
		t.Errorf("after done: %+v", got)
	}
	lines := strings.Split(d.Content, "\n")
	before := strings.Split(p.Content, "\n")
	if len(lines) != len(before) {
		t.Fatalf("line count changed")
	}
	for i := range lines {
		if i != first.Line && lines[i] != before[i] {
			t.Errorf("line %d changed: %q", i, lines[i])
		}
	}
	if d.FrontMatter.Updated == p.FrontMatter.Updated {
		t.Error("updated not bumped")
	}
	got, _ := s.Get(ctx, p.ID())
	if markdown.Checkboxes(got.Content)[0].State != markdown.StateDone {
		t.Error("not saved")
	}
	d, err = s.SetCheckbox(ctx, p.ID(), 1, "unchecked", "")
	if err != nil || markdown.Checkboxes(d.Content)[0].State != markdown.StateOpen {
		t.Errorf("untick: %v", err)
	}
}

func TestSetCheckboxOnACriterionMatchesSetCriterion(t *testing.T) {
	plans, _, _ := newService(t)
	stories := plans.Palace().Stories()
	a := createStory(t, stories, "")
	b := createStory(t, stories, "")
	boxes := markdown.Checkboxes(a.Content)
	last := boxes[len(boxes)-1]
	if last.Text != "Empty POST returns 400" {
		t.Fatalf("last checkbox: %+v", last)
	}
	viaBox, err := stories.SetCheckbox(ctx, a.ID(), last.Index, "done", last.Text)
	if err != nil {
		t.Fatal(err)
	}
	viaCriterion, err := stories.SetCriterion(ctx, b.ID(), 2, "done")
	if err != nil {
		t.Fatal(err)
	}
	body := func(c string) string { return c[strings.Index(c, "## Acceptance Criteria"):] }
	if body(viaBox.Content) != body(viaCriterion.Content) {
		t.Errorf("setCheckbox:\n%s\nsetCriterion:\n%s", body(viaBox.Content), body(viaCriterion.Content))
	}
}

func TestSetCheckboxErrors(t *testing.T) {
	s, _, _ := newService(t)
	p := create(t, s, "create-impl.json")
	if _, err := s.SetCheckbox(ctx, p.ID(), 999, "done", ""); !IsKind(err, KindUnknownCheckbox) {
		t.Errorf("unknown index: %v", err)
	}
	if _, err := s.SetCheckbox(ctx, p.ID(), 1, "done", "not the text"); !IsKind(err, KindConflict) {
		t.Errorf("changed text: %v", err)
	}
	if _, err := s.SetCheckbox(ctx, p.ID(), 1, "maybe", ""); !IsKind(err, KindBadRequest) {
		t.Errorf("bad state: %v", err)
	}
	if _, err := s.SetCheckbox(ctx, "9999-zzz", 1, "done", ""); !IsKind(err, KindNotFound) {
		t.Errorf("unknown document: %v", err)
	}
	got, _ := s.Get(ctx, p.ID())
	if got.FrontMatter.Updated != p.FrontMatter.Updated {
		t.Error("a refused write saved")
	}
	if (&Error{Kind: KindUnknownCheckbox}).HTTPStatus() != 400 {
		t.Error("UnknownCheckbox is not 400")
	}
	found := false
	for _, k := range Kinds {
		found = found || k == KindUnknownCheckbox
	}
	if !found {
		t.Error("UnknownCheckbox missing from Kinds")
	}
}

func TestSetCheckboxStampsSession(t *testing.T) {
	s := plansWith(t, memstore.New("mem"))
	p := create(t, s, "create-impl.json")
	stamped := plansWith(t, s.Palace().Store(), WithSession(sessionA))
	if _, err := stamped.SetCheckbox(ctx, p.ID(), 1, "done", ""); err != nil {
		t.Fatal(err)
	}
	if got := sessionsOf(t, s, p.ID()); !equal(got, []string{sessionA}) {
		t.Errorf("sessions = %v", got)
	}
}
