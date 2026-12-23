package service

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/markdown"
	"github.com/robbiebyrd/clued/mind-palace/store/filestore"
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
	d, err := s.SetCheckbox(ctx, p.ID(), 1, "done", markdown.Guard{Text: &first.Text})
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
	d, err = s.SetCheckbox(ctx, p.ID(), 1, "unchecked", markdown.Guard{})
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
	viaBox, err := stories.SetCheckbox(ctx, a.ID(), last.Index, "done", markdown.Guard{Text: &last.Text})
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
	if _, err := s.SetCheckbox(ctx, p.ID(), 999, "done", markdown.Guard{}); !IsKind(err, KindUnknownCheckbox) {
		t.Errorf("unknown index: %v", err)
	}
	other := "not the text"
	if _, err := s.SetCheckbox(ctx, p.ID(), 1, "done", markdown.Guard{Text: &other}); !IsKind(err, KindConflict) {
		t.Errorf("changed text: %v", err)
	}
	n := len(markdown.Checkboxes(p.Content))
	if _, err := s.SetCheckbox(ctx, p.ID(), 1, "done", markdown.Guard{Count: n + 1}); !IsKind(err, KindConflict) || !strings.Contains(err.Error(), "checkboxes, not") {
		t.Errorf("another count: %v", err)
	}
	if _, err := s.SetCheckbox(ctx, p.ID(), 1, "maybe", markdown.Guard{}); !IsKind(err, KindBadRequest) {
		t.Errorf("bad state: %v", err)
	}
	if _, err := s.SetCheckbox(ctx, "9999-zzz", 1, "done", markdown.Guard{}); !IsKind(err, KindNotFound) {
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
	stamped := plansWith(t, s.Palace().Store(), WithSession(sessionA, ownRepository))
	if _, err := stamped.SetCheckbox(ctx, p.ID(), 1, "done", markdown.Guard{}); err != nil {
		t.Fatal(err)
	}
	if got := sessionsOf(t, s, p.ID()); !equal(got, []string{sessionA}) {
		t.Errorf("sessions = %v", got)
	}
}

// Two writers ticking different boxes at once must both land: the
// read-modify-write runs under the document's lock.
func TestSetCheckboxConcurrentWritesBothLand(t *testing.T) {
	root := t.TempDir()
	open := func() *Service {
		fs := filestore.New("file", map[string]string{kind.Plan: filepath.Join(root, "plans"), kind.Story: filepath.Join(root, "stories")})
		if err := fs.Init(ctx); err != nil {
			t.Fatal(err)
		}
		s, err := New(kind.Plan, config.Default(), fs, events.New())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	a, b := open(), open()
	for round := 0; round < 20; round++ {
		p := create(t, a, "create-impl.json")
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, s := range []*Service{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = s.SetCheckbox(ctx, p.ID(), i+1, "done", markdown.Guard{})
			}()
		}
		wg.Wait()
		if errs[0] != nil || errs[1] != nil {
			t.Fatal(errs)
		}
		got, _ := a.Get(ctx, p.ID())
		boxes := markdown.Checkboxes(got.Content)
		if boxes[0].State != markdown.StateDone || boxes[1].State != markdown.StateDone {
			t.Fatalf("round %d: a tick was lost: %+v %+v", round, boxes[0], boxes[1])
		}
	}
}
