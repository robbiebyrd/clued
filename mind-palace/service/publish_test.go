package service

import (
	"context"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/model"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

func bareDoc(k, id string) *model.Document {
	return &model.Document{Kind: k, Path: id + ".md", Content: "# " + id + "\n", FrontMatter: model.FrontMatter{
		ID: id, Title: id, Type: "feat", Status: "ready", Priority: "2",
		Created: "2026-10-01T10:00:00.000Z", Updated: "2026-10-01T10:00:00.000Z", Tags: []string{},
	}}
}

func TestPublishSyncedEmitsCreatedAndUpdated(t *testing.T) {
	c := context.Background()
	src := memstore.New("src")
	for _, id := range []string{"0001-new", "0002-old"} {
		if err := src.Put(c, bareDoc(kind.Story, id)); err != nil {
			t.Fatal(err)
		}
	}
	if err := src.PutTemplate(c, &model.Template{Kind: kind.Story, ID: "bug", Content: "# t\n"}); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	p, err := NewPalace(config.Default(), memstore.New("dst"), bus)
	if err != nil {
		t.Fatal(err)
	}
	sub := bus.Subscribe(events.Filter{}, 16)
	defer sub.Close()

	rep := &store.SyncReport{
		Documents: map[string]*store.KindSync{
			kind.Story: {Copied: []string{"0001-new"}, Overwritten: []string{"0002-old"}},
			kind.Plan:  {},
		},
		Templates: []string{"story/bug"},
	}
	p.PublishSynced(src, rep, "github-sync")

	var got []events.Event
	for len(sub.C) > 0 {
		got = append(got, <-sub.C)
	}
	if len(got) != 3 {
		t.Fatalf("got %d events: %+v", len(got), got)
	}
	want := []struct{ typ, id, tpl string }{
		{"story.created", "0001-new", ""}, {"story.updated", "0002-old", ""}, {events.TemplateUpdated, "", "bug"},
	}
	for i, w := range want {
		e := got[i]
		if e.Type != w.typ || e.ID != w.id || e.TemplateID != w.tpl || e.Operation != "github-sync" {
			t.Errorf("event %d = %+v, want %+v", i, e, w)
		}
		if w.tpl == "" && (e.Document == nil || e.Document.ID() != w.id) {
			t.Errorf("event %d carries no document: %+v", i, e)
		}
	}
}

func TestPublishStoredRemovedTemplate(t *testing.T) {
	bus := events.New()
	p, _ := NewPalace(config.Default(), memstore.New("m"), bus)
	sub := bus.Subscribe(events.Filter{}, 8)
	defer sub.Close()
	p.PublishStored(bareDoc(kind.Plan, "0001-aaa"), true, "create")
	p.PublishStored(bareDoc(kind.Plan, "0001-aaa"), false, "setStatus")
	p.PublishRemoved(kind.Plan, "0001-aaa", "delete")
	p.PublishTemplate(kind.Plan, "default", true, "deleteTemplate")
	var types []string
	for len(sub.C) > 0 {
		e := <-sub.C
		types = append(types, e.Type+":"+e.Operation)
	}
	want := []string{"plan.created:create", "plan.updated:setStatus", "plan.deleted:delete", "template.deleted:deleteTemplate"}
	if len(types) != len(want) {
		t.Fatalf("got %v", types)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Errorf("event %d = %s, want %s", i, types[i], want[i])
		}
	}
}

// opStore records the operation each write carried on its context.
type opStore struct {
	store.Store
	ops []string
}

func (o *opStore) Put(ctx context.Context, d *model.Document) error {
	o.ops = append(o.ops, "put:"+store.Operation(ctx))
	return o.Store.Put(ctx, d)
}

func (o *opStore) Delete(ctx context.Context, k, id string) error {
	o.ops = append(o.ops, "delete:"+store.Operation(ctx))
	return o.Store.Delete(ctx, k, id)
}

func TestServiceSetsTheStoreOperation(t *testing.T) {
	o := &opStore{Store: memstore.New("m")}
	p, err := NewPalace(config.Default(), o, nil)
	if err != nil {
		t.Fatal(err)
	}
	d := create(t, p.Plans(), "create-impl.json")
	if _, err := p.Plans().SetStatus(ctx, d.ID(), "in_progress", false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Plans().Delete(ctx, d.ID(), true); err != nil {
		t.Fatal(err)
	}
	want := []string{"put:create", "put:setStatus", "delete:delete"}
	if len(o.ops) != len(want) {
		t.Fatalf("operations %v, want %v", o.ops, want)
	}
	for i := range want {
		if o.ops[i] != want[i] {
			t.Errorf("operations %v, want %v", o.ops, want)
			break
		}
	}
}
