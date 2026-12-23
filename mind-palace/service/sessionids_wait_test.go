package service

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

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
		if m.Type.NumOut() != 2 || m.Type.Out(0) != doc || slices.Contains([]string{"Get", "Resolve", "Create"}, m.Name) {
			continue // Create has TestACreateDuringTheQuestionGetsItsOwnNumber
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
		"a setter":   func(ctx context.Context, s *Service, id string) error { return onlyErr(s.SetOrder(ctx, id, 3)) },
		"a read":     func(ctx context.Context, s *Service, id string) error { return onlyErr(s.Get(ctx, id)) }, // sends the hand edit
		"a deletion": func(ctx context.Context, s *Service, id string) error { _, err := s.Delete(ctx, id, false); return err },
	} {
		t.Run(name, func(t *testing.T) {
			server, files := &countingStore{Store: memstore.New("server")}, &countingStore{Store: memstore.New("files")}
			st := store.NewMulti(server, files)
			st.TrackLocal(files, store.NewLocalState(t.TempDir(), map[string]string{kind.Plan: "plans", kind.Story: "stories"}))
			id := create(t, plansWith(t, st), "create-impl.json").ID()
			editByHand(t, files, id)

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

// editByHand appends a line to the plan in files, its front matter untouched.
func editByHand(t *testing.T, files store.Store, id string) {
	t.Helper()
	d, err := files.Get(ctx, kind.Plan, id)
	if err != nil {
		t.Fatal(err)
	}
	d.Content += "\n" + byHand + "\n"
	if err := files.Put(ctx, d); err != nil {
		t.Fatal(err)
	}
}
