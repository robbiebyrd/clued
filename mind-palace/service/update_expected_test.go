package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/model"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/filestore"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

func TestUpdateExpectedPassesWithTheCurrentUpdated(t *testing.T) {
	plans, _, _ := newService(t)
	story := createStory(t, plans.Palace().Stories(), "")
	for _, c := range []struct {
		s *Service
		d *model.Document
	}{{plans, create(t, plans, "create-impl.json")}, {plans.Palace().Stories(), story}} {
		content := c.d.Content + "\nMore.\n"
		got, err := c.s.UpdateExpected(ctx, c.d.ID(), content, c.d.FrontMatter.Updated)
		if err != nil {
			t.Fatalf("%s: %v", c.d.Kind, err)
		}
		if got.Content != content || got.FrontMatter.Updated == c.d.FrontMatter.Updated {
			t.Errorf("%s: updated %q, content:\n%s", c.d.Kind, got.FrontMatter.Updated, got.Content)
		}
		// The updated it returned is what the next one names, in any form.
		at, err := time.Parse(time.RFC3339Nano, got.FrontMatter.Updated)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.s.UpdateExpected(ctx, c.d.ID(), c.d.Content, at.In(time.FixedZone("", 7200)).Format(time.RFC3339Nano)); err != nil {
			t.Errorf("%s: the returned updated in another zone: %v", c.d.Kind, err)
		}
	}
}

func TestUpdateExpectedRefusesAnOlderUpdated(t *testing.T) {
	s, mem, fs := newService(t)
	p := create(t, s, "create-impl.json")
	now, err := s.Update(ctx, p.ID(), p.Content+"\nThe other session's words.\n")
	if err != nil {
		t.Fatal(err)
	}
	path := fs.AbsPath(kind.Plan, now.Path)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.UpdateExpected(ctx, p.ID(), p.Content+"\nMine.\n", p.FrontMatter.Updated)
	if !IsKind(err, KindConflict) {
		t.Fatalf("a stale update = %v, want a Conflict", err)
	}
	for _, want := range []string{p.ID(), "changed since it was read", now.FrontMatter.Updated} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the message lacks %q: %v", want, err)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("the refused update changed the file:\n%s", after)
	}
	if d, _ := mem.Get(ctx, kind.Plan, p.ID()); d.Content != now.Content {
		t.Error("the refused update changed the copy")
	}
	// Without an expected updated nothing is compared.
	if _, err := s.Update(ctx, p.ID(), p.Content); err != nil {
		t.Errorf("Update: %v", err)
	}
}

func TestUpdateExpectedErrors(t *testing.T) {
	s, _, _ := newService(t)
	p := create(t, s, "create-impl.json")
	for _, expected := range []string{"", " ", "yesterday"} {
		if _, err := s.UpdateExpected(ctx, p.ID(), p.Content, expected); !IsKind(err, KindBadRequest) {
			t.Errorf("expected %q: %v, want BadRequest", expected, err)
		}
	}
	if _, err := s.UpdateExpected(ctx, "9999-zzz", p.Content, p.FrontMatter.Updated); !IsKind(err, KindNotFound) {
		t.Errorf("an unknown plan: %v", err)
	}
	if got, _ := s.Get(ctx, p.ID()); got.FrontMatter.Updated != p.FrontMatter.Updated {
		t.Error("a refused update saved")
	}
}

// Within one millisecond the clock gives the same updated twice; the write
// still changes it, so a second writer that read the first version is refused.
func TestUpdateExpectedAlwaysChangesUpdated(t *testing.T) {
	s, _, _ := newService(t)
	at := time.Date(2026, 9, 9, 14, 7, 5, 0, time.UTC)
	s.SetClock(func() time.Time { return at })
	p := create(t, s, "create-impl.json")
	if _, err := s.UpdateExpected(ctx, p.ID(), p.Content+"\nOne.\n", p.FrontMatter.Updated); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateExpected(ctx, p.ID(), p.Content+"\nTwo.\n", p.FrontMatter.Updated); !IsKind(err, KindConflict) {
		t.Errorf("the second update = %v, want a Conflict", err)
	}
}

// writtenBehind is a store in which someone else, who takes no lock, writes
// between the service's read and its write.
type writtenBehind struct {
	store.Store
	write func()
}

func (s *writtenBehind) PutIf(ctx context.Context, d *model.Document, prev string) error {
	s.write()
	return store.PutIf(ctx, s.Store, d, prev)
}

func TestUpdateExpectedRefusesAWriteMadeAfterItsRead(t *testing.T) {
	mem := memstore.New("mem")
	st := &writtenBehind{Store: mem}
	s := plansWith(t, st)
	p := create(t, s, "create-impl.json")
	theirs := p.Clone()
	theirs.FrontMatter.Updated = "2031-01-01T00:00:00.000Z"
	theirs.Content += "\nTheirs.\n"
	st.write = func() {
		if err := mem.Put(ctx, theirs); err != nil {
			t.Error(err)
		}
	}
	_, err := s.UpdateExpected(ctx, p.ID(), p.Content+"\nMine.\n", p.FrontMatter.Updated)
	if !IsKind(err, KindConflict) || !strings.Contains(err.Error(), theirs.FrontMatter.Updated) {
		t.Errorf("err = %v, want a Conflict with the current updated", err)
	}
	if got, _ := mem.Get(ctx, kind.Plan, p.ID()); got.Content != theirs.Content {
		t.Error("the other write was overwritten")
	}
}

// Of several updates at once that name the same updated exactly one passes.
// Each service has its own palace and file store, as two processes have, so
// only the lock file is between them.
func TestUpdateExpectedConcurrentOnlyOnePasses(t *testing.T) {
	root := t.TempDir()
	open := func() *Service {
		fs := filestore.New("file", map[string]string{kind.Plan: filepath.Join(root, "plans"), kind.Story: filepath.Join(root, "stories")})
		if err := fs.Init(ctx); err != nil {
			t.Fatal(err)
		}
		s, err := New(kind.Plan, config.Default(), store.NewMulti(fs), events.New())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	writers := []*Service{open(), open(), open()}
	p := create(t, writers[0], "create-impl.json")
	for round := range 100 {
		start := make(chan struct{})
		got := make([]*model.Document, len(writers))
		errs := make([]error, len(writers))
		var wg sync.WaitGroup
		for i, s := range writers {
			wg.Go(func() {
				<-start
				got[i], errs[i] = s.UpdateExpected(ctx, p.ID(), p.Content+"\nWriter "+string(rune('A'+i))+".\n", p.FrontMatter.Updated)
			})
		}
		close(start)
		wg.Wait()
		var passed *model.Document
		for i, err := range errs {
			switch {
			case err == nil && passed != nil:
				t.Fatalf("round %d: two updates passed", round)
			case err == nil:
				passed = got[i]
			case !IsKind(err, KindConflict):
				t.Fatalf("round %d: %v, want a Conflict", round, err)
			}
		}
		if passed == nil {
			t.Fatalf("round %d: no update passed: %v", round, errs)
		}
		stored, err := writers[0].Get(ctx, p.ID())
		if err != nil {
			t.Fatal(err)
		}
		if stored.Content != passed.Content {
			t.Fatalf("round %d: stored is not what passed", round)
		}
		p.FrontMatter.Updated = stored.FrontMatter.Updated
	}
}
