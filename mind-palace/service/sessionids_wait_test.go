package service

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/markdown"
	"github.com/robbiebyrd/clued/mind-palace/model"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

// writeOp is one write operation on a document: a story that links the plan
// planID, or a plan. prepare runs before it, without a session.
type writeOp struct {
	kind    string // "" is a story
	prepare func(s *Service, id string) error
	run     func(s *Service, id, planID string) error
}

func onlyErr(_ *model.Document, err error) error { return err }

// writeOps has every method of a Service that saves a document it read.
var writeOps = map[string]writeOp{
	"SetCheckbox": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetCheckbox(ctx, id, 1, "done", markdown.Guard{}))
	}},
	"AddPlanLink": {run: func(s *Service, id, planID string) error {
		return onlyErr(s.AddPlanLink(ctx, id, planID, "depends", []string{"1.1"}))
	}},
	"SetPlanSections": {run: func(s *Service, id, planID string) error {
		return onlyErr(s.SetPlanSections(ctx, id, planID, []string{"1.1"}))
	}},
	"RemovePlanLink": {run: func(s *Service, id, planID string) error {
		return onlyErr(s.RemovePlanLink(ctx, id, planID, ""))
	}},
	"AddStoryLink": {kind: kind.Plan, run: func(s *Service, id, _ string) error {
		return onlyErr(s.AddStoryLink(ctx, id, "0002-abc", "included"))
	}},
	"RemoveStoryLink": {kind: kind.Plan, run: func(s *Service, id, _ string) error {
		return onlyErr(s.RemoveStoryLink(ctx, id, "0001-abc", ""))
	}},
	"AddSpec": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.AddSpec(ctx, id, "x.md"))
	}},
	"RemoveSpec": {
		prepare: func(s *Service, id string) error { return onlyErr(s.AddSpec(ctx, id, "x.md")) },
		run:     func(s *Service, id, _ string) error { return onlyErr(s.RemoveSpec(ctx, id, "x.md")) },
	},
	"SetWebLink": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetWebLink(ctx, id, "wiki", "https://example.com"))
	}},
	"RemoveWebLink": {
		prepare: func(s *Service, id string) error {
			return onlyErr(s.SetWebLink(ctx, id, "wiki", "https://example.com"))
		},
		run: func(s *Service, id, _ string) error { return onlyErr(s.RemoveWebLink(ctx, id, "wiki")) },
	},
	"SetRepo": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetRepo(ctx, id, "", "~/x", ""))
	}},
	"ClearRepo": {
		prepare: func(s *Service, id string) error { return onlyErr(s.SetRepo(ctx, id, "", "~/x", "")) },
		run:     func(s *Service, id, _ string) error { return onlyErr(s.ClearRepo(ctx, id)) },
	},
	"AddFile": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.AddFile(ctx, id, "x.go"))
	}},
	"RemoveFile": {
		prepare: func(s *Service, id string) error { return onlyErr(s.AddFile(ctx, id, "x.go")) },
		run:     func(s *Service, id, _ string) error { return onlyErr(s.RemoveFile(ctx, id, "x.go")) },
	},
	"SetCriterion": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetCriterion(ctx, id, 1, "done"))
	}},
	"AddCriterion": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.AddCriterion(ctx, id, "more", ""))
	}},
	"RemoveCriterion": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.RemoveCriterion(ctx, id, 1))
	}},
	"AppendWorkLog": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.AppendWorkLog(ctx, id, "did it"))
	}},
	"SetProgress": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetProgress(ctx, id, "1", "in_progress"))
	}},
	"AddProgressStory": {kind: kind.Plan, run: func(s *Service, id, _ string) error {
		return onlyErr(s.AddProgressStory(ctx, id, "1", "0001-abc"))
	}},
	"RemoveProgressStory": {
		kind:    kind.Plan,
		prepare: func(s *Service, id string) error { return onlyErr(s.AddProgressStory(ctx, id, "1", "0001-abc")) },
		run:     func(s *Service, id, _ string) error { return onlyErr(s.RemoveProgressStory(ctx, id, "1", "0001-abc")) },
	},
	"RemoveProgress": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.RemoveProgress(ctx, id, "1"))
	}},
	"SetTags": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetTags(ctx, id, []string{"x"}))
	}},
	"AddTag": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.AddTag(ctx, id, "x"))
	}},
	"RemoveTag": {
		prepare: func(s *Service, id string) error { return onlyErr(s.AddTag(ctx, id, "x")) },
		run:     func(s *Service, id, _ string) error { return onlyErr(s.RemoveTag(ctx, id, "x")) },
	},
	"SetMilestone": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetMilestone(ctx, id, "beta"))
	}},
	"SetDueDate": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetDueDate(ctx, id, "2026-03-01"))
	}},
	"SetPlannedDates": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetPlannedDates(ctx, id, "2026-03-01", "2026-03-02"))
	}},
	"SetOrder": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetOrder(ctx, id, 3))
	}},
	"SetAssignee": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetAssignee(ctx, id, "github:octocat"))
	}},
	"SetTitle": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetTitle(ctx, id, "Other", true))
	}},
	"SetPurpose": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetPurpose(ctx, id, "Other"))
	}},
	"SetType": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetType(ctx, id, "chore"))
	}},
	"SetStatus": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetStatus(ctx, id, "in_progress", false))
	}},
	"SetPriority": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetPriority(ctx, id, "0"))
	}},
	"SetEffort": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.SetEffort(ctx, id, "Large"))
	}},
	"ClearEffort": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.ClearEffort(ctx, id))
	}},
	"PatchFrontMatter": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.PatchFrontMatter(ctx, id, map[string]any{"purpose": "Other"}, false))
	}},
	"Claim": {run: func(s *Service, id, _ string) error {
		return onlyErr(s.Claim(ctx, id, "github:octocat", false))
	}},
	"Update": {run: func(s *Service, id, _ string) error {
		d, err := s.Get(ctx, id)
		if err != nil {
			return err
		}
		return onlyErr(s.Update(ctx, id, d.Content+"\nMore.\n"))
	}},
}

// The visibility may take seconds to learn. An operation asks before it
// reads the document, so what somebody else writes meanwhile is kept.
func TestAWriteDuringTheQuestionIsKept(t *testing.T) {
	typ, doc := reflect.TypeFor[*Service](), reflect.TypeFor[*model.Document]()
	for i := range typ.NumMethod() {
		m := typ.Method(i)
		if m.Type.NumOut() != 2 || m.Type.Out(0) != doc || slices.Contains([]string{"Get", "Resolve", "Create", "UpdateExpected"}, m.Name) {
			// Create has TestACreateDuringTheQuestionGetsItsOwnNumber,
			// UpdateExpected TestAnExpectedUpdateRefusesAWriteDuringTheQuestion.
			continue
		}
		t.Run(m.Name, func(t *testing.T) {
			op, ok := writeOps[m.Name]
			if !ok {
				t.Fatal("not in writeOps")
			}
			if op.kind == "" {
				op.kind = kind.Story
			}
			st := memstore.New("mem")
			other, err := NewPalace(config.Default(), st, nil)
			if err != nil {
				t.Fatal(err)
			}
			planID := create(t, other.Plans(), "create-impl.json").ID()
			id := planID
			if op.kind == kind.Story {
				id = createStory(t, other.Stories(), `, "links": {"plans": [["`+planID+`", "included", ["1"]]]}`).ID()
			}
			theirs, _ := other.Service(op.kind)
			if op.prepare != nil {
				if err := op.prepare(theirs, id); err != nil {
					t.Fatal(err)
				}
			}
			asked := 0
			p, err := NewPalace(config.Default(), st, nil, WithSession(sessionA, func(context.Context, string) Visibility {
				asked++
				if _, err := theirs.PatchFrontMatter(ctx, id, map[string]any{"milestone": "meanwhile", "order": 7}, false); err != nil {
					t.Error(err)
				}
				return VisibilityPrivate
			}))
			if err != nil {
				t.Fatal(err)
			}
			mine, _ := p.Service(op.kind)
			if err := op.run(mine, id, planID); err != nil {
				t.Fatal(err)
			}
			got, err := theirs.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			fm := got.FrontMatter
			if (fm.Milestone != "meanwhile" && m.Name != "SetMilestone") || (fm.Order != 7 && m.Name != "SetOrder") {
				t.Errorf("the other write is lost: milestone %q, order %d", fm.Milestone, fm.Order)
			}
			if !equal(fm.Sessions, []string{sessionA}) {
				t.Errorf("sessions = %v", fm.Sessions)
			}
			if asked != 1 {
				t.Errorf("asked %d times", asked)
			}
		})
	}
}

// What somebody else writes during the question changes updated, so an update
// that expects the one read before is refused.
func TestAnExpectedUpdateRefusesAWriteDuringTheQuestion(t *testing.T) {
	st := memstore.New("mem")
	other := plansWith(t, st)
	p := create(t, other, "create-impl.json")
	other.SetClock(func() time.Time { return time.Now().Add(time.Minute) })
	s := plansWith(t, st, WithSession(sessionA, func(context.Context, string) Visibility {
		if _, err := other.SetOrder(ctx, p.ID(), 7); err != nil {
			t.Error(err)
		}
		return VisibilityPrivate
	}))
	if _, err := s.UpdateExpected(ctx, p.ID(), p.Content+"\nMore.\n", p.FrontMatter.Updated); !IsKind(err, KindConflict) {
		t.Errorf("err = %v, want a Conflict", err)
	}
	if got, _ := other.Get(ctx, p.ID()); got.FrontMatter.Order != 7 || got.Content != p.Content {
		t.Errorf("order %d, content changed %v", got.FrontMatter.Order, got.Content != p.Content)
	}
}

func TestACreateDuringTheQuestionGetsItsOwnNumber(t *testing.T) {
	st := memstore.New("mem")
	var first *model.Document
	s := plansWith(t, st, WithSession(sessionA, func(context.Context, string) Visibility {
		first = create(t, plansWith(t, st), "create-impl.json")
		return VisibilityPrivate
	}))
	second := create(t, s, "create-impl.json")
	if a, b := model.SequenceOf(first.ID()), model.SequenceOf(second.ID()); a != 1 || b != 2 {
		t.Errorf("numbers %d and %d, want 1 and 2", a, b)
	}
}

// On a shared project a story's write also sends a hand edit of the plan it
// links. What that needs to know is asked before the story is read too.
func TestAWriteThatSendsALinkedPlansEditAsksFirst(t *testing.T) {
	server, files := memstore.New("server"), memstore.New("files")
	st := store.NewMulti(server, files)
	st.TrackLocal(files, store.NewLocalState(t.TempDir(), map[string]string{kind.Plan: "plans", kind.Story: "stories"}))
	other, err := NewPalace(config.Default(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan := create(t, other.Plans(), "create-impl.json")
	id := createStory(t, other.Stories(), "").ID()
	edited, err := files.Get(ctx, kind.Plan, plan.ID())
	if err != nil {
		t.Fatal(err)
	}
	edited.Content += "\nBy hand.\n"
	if err := files.Put(ctx, edited); err != nil {
		t.Fatal(err)
	}
	p, err := NewPalace(config.Default(), st, nil, WithSession(sessionA, func(_ context.Context, k string) Visibility {
		if k == kind.Plan {
			if _, err := other.Stories().SetOrder(ctx, id, 7); err != nil {
				t.Error(err)
			}
		}
		return VisibilityPrivate
	}))
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Stories().AddPlanLink(ctx, id, plan.ID(), "included", []string{"1"})
	if err != nil {
		t.Fatal(err)
	}
	if got.FrontMatter.Order != 7 {
		t.Error("the write to the story made meanwhile is lost")
	}
	sent, err := server.Get(ctx, kind.Plan, plan.ID())
	if err != nil || !strings.Contains(sent.Content, "By hand.") || !equal(sent.FrontMatter.Sessions, []string{sessionA}) {
		t.Errorf("the plan on the server: %+v, %v", sent, err)
	}
}

// countingStore counts the documents read from and written to it.
type countingStore struct {
	store.Store
	calls int
}

func (c *countingStore) Get(ctx context.Context, k, id string) (*model.Document, error) {
	c.calls++
	return c.Store.Get(ctx, k, id)
}

func (c *countingStore) List(ctx context.Context, k string) ([]*model.Document, error) {
	c.calls++
	return c.Store.List(ctx, k)
}

func (c *countingStore) Put(ctx context.Context, d *model.Document) error {
	c.calls++
	return c.Store.Put(ctx, d)
}

// An operation given up while the visibility is asked about ends there: it
// does not go on without the id. The cases are the callers of startWrite.
func TestAnOperationCancelledDuringTheQuestionDoesNothing(t *testing.T) {
	for name, run := range map[string]func(ctx context.Context, s *Service, id string) error{
		"Create": func(ctx context.Context, s *Service, _ string) error {
			return onlyErr(s.Create(ctx, input(t, "create-impl.json"), ""))
		},
		"Update": func(ctx context.Context, s *Service, id string) error {
			return onlyErr(s.Update(ctx, id, "# T\n\nNew.\n"))
		},
		"UpdateExpected": func(ctx context.Context, s *Service, id string) error {
			return onlyErr(s.UpdateExpected(ctx, id, "# T\n\nNew.\n", "2026-01-31"))
		},
		"a setter":   func(ctx context.Context, s *Service, id string) error { return onlyErr(s.SetOrder(ctx, id, 3)) },
		"a read":     func(ctx context.Context, s *Service, id string) error { return onlyErr(s.Get(ctx, id)) }, // sends the hand edit
		"a deletion": func(ctx context.Context, s *Service, id string) error { _, err := s.Delete(ctx, id, false); return err },
	} {
		t.Run(name, func(t *testing.T) {
			server, files := &countingStore{Store: memstore.New("server")}, &countingStore{Store: memstore.New("files")}
			st := store.NewMulti(server, files)
			st.TrackLocal(files, store.NewLocalState(t.TempDir(), map[string]string{kind.Plan: "plans", kind.Story: "stories"}))
			id := create(t, plansWith(t, st), "create-impl.json").ID()
			editByHand(t, files, kind.Plan, id)

			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			s := plansWith(t, st, WithSession(sessionA, func(context.Context, string) Visibility {
				cancel()
				server.calls, files.calls = 0, 0
				return VisibilityUnknown
			}))
			if err := run(ctx, s, id); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want the context's", err)
			}
			if server.calls+files.calls != 0 {
				t.Errorf("%d calls to the server's store and %d to the files after the cancellation", server.calls, files.calls)
			}
		})
	}
}

const byHand = "By hand."

// editByHand appends a line to the document in files, its front matter untouched.
func editByHand(t *testing.T, files store.Store, kindName, id string) {
	t.Helper()
	d, err := files.Get(ctx, kindName, id)
	if err != nil {
		t.Fatal(err)
	}
	d.Content += "\n" + byHand + "\n"
	if err := files.Put(ctx, d); err != nil {
		t.Fatal(err)
	}
}

// unrecordedEdit is a shared project's store on a machine without a record of
// its files (the first command after an upgrade): the server, the files and
// both together, with a plan and a story that depends on it, one of them
// (kind edited) edited by hand. theirs is another member, a minute ahead.
func unrecordedEdit(t *testing.T, edited string) (st *store.MultiStore, server, files store.Store, theirs *Palace, storyID, planID string) {
	t.Helper()
	server, files = memstore.New("server"), memstore.New("files")
	both, err := NewPalace(config.Default(), store.NewMulti(server, files), nil)
	if err != nil {
		t.Fatal(err)
	}
	planID = create(t, both.Plans(), "create-impl.json").ID()
	storyID = createStory(t, both.Stories(), `, "links": {"plans": [["`+planID+`", "depends"]]}`).ID()
	id := storyID
	if edited == kind.Plan {
		id = planID
	}
	editByHand(t, files, edited, id)
	if theirs, err = NewPalace(config.Default(), server, nil); err != nil {
		t.Fatal(err)
	}
	theirs.SetClock(func() time.Time { return time.Now().Add(time.Minute) })
	st = store.NewMulti(server, files)
	st.TrackLocal(files, store.NewLocalState(t.TempDir(), map[string]string{kind.Plan: "plans", kind.Story: "stories"}))
	return st, server, files, theirs, storyID, planID
}

// Another member may write the document while the visibility is asked about.
// A hand edit nothing is recorded of is then a conflict, now and at the next
// command, and never another version of the document that a write replaces.
func TestAnUnrecordedHandEditConflictsWithAWriteDuringTheQuestion(t *testing.T) {
	withPlan := func(planID string) []any { return []any{[]any{planID, "included", []any{"1"}}} }
	for name, tc := range map[string]struct {
		edited string
		run    func(p *Palace, storyID, planID string) error
	}{
		"a write":    {kind.Story, func(p *Palace, id, _ string) error { return onlyErr(p.Stories().SetOrder(ctx, id, 3)) }},
		"a read":     {kind.Story, func(p *Palace, id, _ string) error { return onlyErr(p.Stories().Get(ctx, id)) }},
		"a deletion": {kind.Story, func(p *Palace, id, _ string) error { _, err := p.Stories().Delete(ctx, id, true); return err }},
		"AddPlanLink": {kind.Plan, func(p *Palace, id, planID string) error {
			return onlyErr(p.Stories().AddPlanLink(ctx, id, planID, "included", []string{"1"}))
		}},
		"SetPlanSections": {kind.Plan, func(p *Palace, id, planID string) error {
			return onlyErr(p.Stories().SetPlanSections(ctx, id, planID, []string{"1"}))
		}},
		"a patch of plans": {kind.Plan, func(p *Palace, id, planID string) error {
			return onlyErr(p.Stories().PatchFrontMatter(ctx, id, map[string]any{"plans": withPlan(planID)}, false))
		}},
		"a patch of links": {kind.Plan, func(p *Palace, id, planID string) error {
			return onlyErr(p.Stories().PatchFrontMatter(ctx, id, map[string]any{"links": map[string]any{"plans": withPlan(planID)}}, false))
		}},
		"Create": {kind.Plan, func(p *Palace, _, planID string) error {
			return onlyErr(p.Stories().Create(ctx, storyJSON(`, "links": {"plans": [["`+planID+`", "included", ["1"]]]}`), ""))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			st, server, files, theirs, storyID, planID := unrecordedEdit(t, tc.edited)
			id := storyID
			if tc.edited == kind.Plan {
				id = planID
			}
			asked := false
			p, err := NewPalace(config.Default(), st, nil, WithSession(sessionA, func(context.Context, string) Visibility {
				if !asked {
					asked = true
					other, _ := theirs.Service(tc.edited)
					if _, err := other.SetOrder(ctx, id, 7); err != nil {
						t.Error(err)
					}
				}
				return VisibilityPrivate
			}))
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := tc.run(p, storyID, planID); !IsKind(err, KindConflict) {
					t.Errorf("error = %v, want a Conflict", err)
				}
			}
			if d, err := files.Get(ctx, tc.edited, id); err != nil || !strings.Contains(d.Content, byHand) {
				t.Errorf("the edit is gone from the file: %v", err)
			}
			if d, err := server.Get(ctx, tc.edited, id); err != nil || d.FrontMatter.Order != 7 || strings.Contains(d.Content, byHand) {
				t.Errorf("the other member's write is gone from the server: %v", err)
			}
		})
	}
}

// Without another write the edit is sent, linked plans included.
func TestAnUnrecordedHandEditIsSent(t *testing.T) {
	st, server, _, _, id, planID := unrecordedEdit(t, kind.Plan)
	p, err := NewPalace(config.Default(), st, nil, WithSession(sessionA, ownRepository))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Stories().AddPlanLink(ctx, id, planID, "included", []string{"1"}); err != nil {
		t.Fatal(err)
	}
	if d, err := server.Get(ctx, kind.Plan, planID); err != nil || !strings.Contains(d.Content, byHand) || !equal(d.FrontMatter.Sessions, []string{sessionA}) {
		t.Errorf("the plan on the server: %+v, %v", d, err)
	}
}

// unreadablePlans has plan files that cannot be parsed, as with a merge
// conflict marker in the front matter.
type unreadablePlans struct{ store.Store }

func (s unreadablePlans) Get(ctx context.Context, k, id string) (*model.Document, error) {
	if k == kind.Plan {
		return nil, errors.New("front matter: yaml: line 2")
	}
	return s.Store.Get(ctx, k, id)
}

// Clearing the sections of a plan link does not look at the plan.
func TestClearingPlanSectionsNeedsNoReadablePlan(t *testing.T) {
	_, server, files, _, id, planID := unrecordedEdit(t, kind.Story)
	files = unreadablePlans{files}
	st := store.NewMulti(server, files)
	st.TrackLocal(files, store.NewLocalState(t.TempDir(), map[string]string{kind.Plan: "plans", kind.Story: "stories"}))
	p, err := NewPalace(config.Default(), st, nil, WithSession(sessionA, ownRepository))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Stories().SetPlanSections(ctx, id, planID, nil); err != nil {
		t.Error(err)
	}
}
