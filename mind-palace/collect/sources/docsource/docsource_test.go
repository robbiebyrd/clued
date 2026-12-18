package docsource

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/markdown"
	"github.com/robbiebyrd/clued/mind-palace/model"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/storeapi"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

var ctx = context.Background()

func memPalace(t *testing.T) *service.Palace {
	t.Helper()
	p, err := service.NewPalace(config.Default(), memstore.New(""), events.New())
	if err != nil {
		t.Fatalf("NewPalace: %v", err)
	}
	return p
}

// createStory makes a story in the given status; its one acceptance
// criterion is done so complete passes the criteria gate.
func createStory(t *testing.T, p *service.Palace, status, title string) *model.Document {
	t.Helper()
	input := fmt.Sprintf(`{
	  "frontMatter": {"title": %q, "purpose": "p", "type": "task", "status": %q, "priority": "P2", "effort": "S"},
	  "body": {
	    "problemStatement": {"statement": "s", "issue": "i", "impact": "x"},
	    "steps": [{"number": "1", "name": "Do", "description": "it."}],
	    "acceptanceCriteria": [{"text": "done", "state": %q}],
	    "files": [{"path": "a.go"}]
	  }
	}`, title, status, markdown.StateDone)
	d, err := p.Stories().Create(ctx, json.RawMessage(input), "")
	if err != nil {
		t.Fatalf("create %s story: %v", status, err)
	}
	return d
}

func createPlan(t *testing.T, p *service.Palace, status, title string) *model.Document {
	t.Helper()
	input := fmt.Sprintf(`{"frontMatter":{"title":%q,"type":"drft","status":%q,"priority":"1"},"body":{"summary":{"goal":"g","problem":"p"},"design":{}}}`, title, status)
	d, err := p.Plans().Create(ctx, json.RawMessage(input), "")
	if err != nil {
		t.Fatalf("create %s plan: %v", status, err)
	}
	return d
}

func ids(docs []prime.DocSummary) []string {
	out := make([]string, len(docs))
	for i, d := range docs {
		out[i] = d.ID
	}
	return out
}

func TestActiveStories(t *testing.T) {
	p := memPalace(t)
	// Created out of status order so the result is visibly sorted by id.
	var want []string
	for _, status := range []string{"in_progress", "complete", "ready", "blocked", "rejected", "pending", "archived", "validated", "ready"} {
		d := createStory(t, p, status, "Story "+status)
		if status == "pending" || status == "ready" || status == "in_progress" {
			want = append(want, d.ID())
		}
	}
	// ids are allocated in sequence, so creation order is id order.
	got, err := New(p).ActiveStories(ctx)
	if err != nil {
		t.Fatalf("ActiveStories: %v", err)
	}
	if strings.Join(ids(got), ",") != strings.Join(want, ",") {
		t.Fatalf("ActiveStories ids = %v, want %v", ids(got), want)
	}
	first := got[0]
	if first.Type != "task" || first.Status != "in_progress" || first.Title != "Story in_progress" {
		t.Errorf("first summary = %+v", first)
	}
	for _, d := range got {
		if d.Status != "pending" && d.Status != "ready" && d.Status != "in_progress" {
			t.Errorf("status %q is not active", d.Status)
		}
	}
}

func TestActiveStoriesEmptyPalace(t *testing.T) {
	got, err := New(memPalace(t)).ActiveStories(ctx)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("ActiveStories on an empty palace = %#v, %v; want empty non-nil", got, err)
	}
}

func TestActivePlans(t *testing.T) {
	p := memPalace(t)
	ready1 := createPlan(t, p, "ready", "Ready one")
	prog1 := createPlan(t, p, "in_progress", "Progress one")
	createPlan(t, p, "pending", "Pending")
	prog2 := createPlan(t, p, "in_progress", "Progress two")
	ready2 := createPlan(t, p, "ready", "Ready two")
	createPlan(t, p, "complete", "Complete")

	src := New(p)
	got, err := src.ActivePlans(ctx)
	if err != nil {
		t.Fatalf("ActivePlans: %v", err)
	}
	want := []string{prog1.ID(), prog2.ID(), ready1.ID(), ready2.ID()}
	if strings.Join(ids(got), ",") != strings.Join(want, ",") {
		t.Fatalf("ActivePlans ids = %v, want %v", ids(got), want)
	}
	if got[0].Type != "drft" || got[0].Status != "in_progress" || got[0].Title != "Progress one" {
		t.Errorf("first summary = %+v", got[0])
	}

	content, err := src.PlanContent(ctx, prog1.ID())
	if err != nil {
		t.Fatalf("PlanContent: %v", err)
	}
	if !strings.HasPrefix(content, "# Progress one") {
		t.Errorf("PlanContent = %q, want the Markdown starting with the H1", content)
	}
	if content != prog1.Content {
		t.Errorf("PlanContent differs from the created document's content")
	}
	if _, err := src.PlanContent(ctx, "9999-zzz"); err == nil {
		t.Errorf("PlanContent of a missing plan succeeded")
	}
	if err := src.Close(); err != nil {
		t.Errorf("Close of a New source: %v", err)
	}
}

// countingStore counts the List calls of each kind.
type countingStore struct {
	store.Store
	mu    sync.Mutex
	lists map[string]int
}

func (c *countingStore) List(ctx context.Context, kind string) ([]*model.Document, error) {
	c.mu.Lock()
	c.lists[kind]++
	c.mu.Unlock()
	return c.Store.List(ctx, kind)
}

// TestActiveDocumentsListTheStoreOnce pins that the stories and the plans
// are each read from the store once, not once per status: every List reads
// and parses every document of its kind.
func TestActiveDocumentsListTheStoreOnce(t *testing.T) {
	cs := &countingStore{Store: memstore.New(""), lists: map[string]int{}}
	p, err := service.NewPalace(config.Default(), cs, events.New())
	if err != nil {
		t.Fatal(err)
	}
	createStory(t, p, "ready", "Ready")
	createPlan(t, p, "ready", "Ready")
	cs.lists = map[string]int{}
	src := New(p)
	if _, err := src.ActiveStories(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := src.ActivePlans(ctx); err != nil {
		t.Fatal(err)
	}
	if cs.lists["story"] != 1 || cs.lists["plan"] != 1 {
		t.Fatalf("List calls = %v, want one per kind", cs.lists)
	}
}

// writePlan renders a plan created in a memstore palace to a file, exactly
// as the file store would write it.
func writePlan(t *testing.T, dir, status, title string) *model.Document {
	t.Helper()
	d := createPlan(t, memPalace(t), status, title)
	text, err := markdown.RenderDocument(d)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, d.Path), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestOpenWithoutPalaceIsNil(t *testing.T) {
	root := t.TempDir()
	src, err := Open(ctx, root)
	if err != nil || src != nil {
		t.Fatalf("Open(empty root) = %v, %v; want nil, nil", src, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("Open created entries in the root: %v", entries)
	}
	// A docs directory without a plans directory does not count either.
	if err := os.MkdirAll(filepath.Join(root, "docs", "stories"), 0o755); err != nil {
		t.Fatal(err)
	}
	if src, err := Open(ctx, root); err != nil || src != nil {
		t.Fatalf("Open(root with docs/stories only) = %v, %v; want nil, nil", src, err)
	}
	if _, err := os.Stat(filepath.Join(root, "docs", "plans")); !os.IsNotExist(err) {
		t.Errorf("docs/plans exists after Open: %v", err)
	}
}

func TestOpenPlansDir(t *testing.T) {
	root := t.TempDir()
	plan := writePlan(t, filepath.Join(root, "docs", "plans"), "in_progress", "File plan")
	writePlan(t, filepath.Join(root, "docs", "plans"), "pending", "Idle plan")

	src, err := Open(ctx, root)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src == nil {
		t.Fatal("Open returned nil for a root with docs/plans")
	}
	defer src.Close()

	got, err := src.ActivePlans(ctx)
	if err != nil {
		t.Fatalf("ActivePlans: %v", err)
	}
	if len(got) != 1 || got[0].ID != plan.ID() || got[0].Status != "in_progress" || got[0].Title != "File plan" {
		t.Fatalf("ActivePlans = %+v, want the in_progress plan %s", got, plan.ID())
	}
	content, err := src.PlanContent(ctx, plan.ID())
	if err != nil || !strings.HasPrefix(content, "# File plan") {
		t.Errorf("PlanContent = %q, %v", content, err)
	}
	stories, err := src.ActiveStories(ctx)
	if err != nil || len(stories) != 0 {
		t.Errorf("ActiveStories = %v, %v; want none", stories, err)
	}
	if dir := src.palace.Config().Plans.Dir; dir != filepath.Join(root, "docs", "plans") {
		t.Errorf("plans dir = %q, want it under the root", dir)
	}
	if err := src.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestOpenConfigFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "mind-palace.config.yaml"), []byte("plans:\n  dir: notes/plans\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := writePlan(t, filepath.Join(root, "notes", "plans"), "ready", "Noted plan")
	// A plan in the default directory is not this project's.
	writePlan(t, filepath.Join(root, "docs", "plans"), "in_progress", "Stray plan")

	src, err := Open(ctx, root)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src == nil {
		t.Fatal("Open returned nil for a root with a config file")
	}
	defer src.Close()

	if dir := src.palace.Config().Plans.Dir; dir != filepath.Join(root, "notes", "plans") {
		t.Errorf("plans dir = %q, want %q", dir, filepath.Join(root, "notes", "plans"))
	}
	if dir := src.palace.Config().Stories.Dir; dir != filepath.Join(root, "docs", "stories") {
		t.Errorf("stories dir = %q, want the default under the root", dir)
	}
	got, err := src.ActivePlans(ctx)
	if err != nil {
		t.Fatalf("ActivePlans: %v", err)
	}
	if len(got) != 1 || got[0].ID != plan.ID() || got[0].Status != "ready" {
		t.Fatalf("ActivePlans = %+v, want only the ready plan %s", got, plan.ID())
	}
}

func TestOpenConfigFileWithoutPlansDir(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "mind-palace.config.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := Open(ctx, root)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src == nil {
		t.Fatal("Open returned nil although a config file exists")
	}
	defer src.Close()
	got, err := src.ActivePlans(ctx)
	if err != nil || len(got) != 0 {
		t.Errorf("ActivePlans = %v, %v; want none", got, err)
	}
}

// remoteStub resolves the test token to a principal allowed everywhere.
type remoteStub struct{}

func (remoteStub) Lookup(raw string) (auth.Principal, bool) {
	if raw != "docsource-token" {
		return auth.Principal{}, false
	}
	return auth.Principal{Name: "test", AccountID: "acct", Projects: []string{"*"}}, true
}

func TestOpenAppendsRemoteStoreInRemoteMode(t *testing.T) {
	var mu sync.Mutex
	stores := map[string]*memstore.Store{}
	h := storeapi.Handler(storeapi.Options{Open: func(_ context.Context, project string) (store.Store, error) {
		mu.Lock()
		defer mu.Unlock()
		s, ok := stores[project]
		if !ok {
			s = memstore.New(project)
			stores[project] = s
		}
		return s, nil
	}})
	srv := httptest.NewServer(auth.Middleware(remoteStub{})(h))
	defer srv.Close()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLUED_SERVER_URL", srv.URL)
	t.Setenv("CLUED_SERVER_TOKEN", "docsource-token")

	root := filepath.Join(t.TempDir(), "my-notes")
	plan := writePlan(t, filepath.Join(root, "docs", "plans"), "in_progress", "File plan")

	src, err := Open(ctx, root)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src == nil {
		t.Fatal("Open returned nil for a root with docs/plans")
	}
	defer src.Close()
	if names := strings.Join(src.palace.StoreNames(), ","); names != "file (file),clued-server (clued)" {
		t.Errorf("stores = %q, want the file store first and clued-server second", names)
	}
	defs := src.palace.Config().Storage
	if len(defs) != 2 || defs[1].Name != "clued-server" || defs[1].Options["project"] != "my-notes" {
		t.Errorf("storage definitions = %+v, want clued-server for project my-notes (the directory name) second", defs)
	}
	if len(defs) == 2 && defs[1].Options["token"] != "" {
		t.Error("the configuration carries the server token")
	}
	// Reads come from the file store; the server has nothing yet.
	got, err := src.ActivePlans(ctx)
	if err != nil || len(got) != 1 || got[0].ID != plan.ID() {
		t.Errorf("ActivePlans = %+v, %v; want the file plan %s", got, err, plan.ID())
	}
	mu.Lock()
	remote, opened := stores["my-notes"]
	mu.Unlock()
	if opened {
		// A connectivity probe is allowed; a write is not.
		if docs, _ := remote.List(ctx, kind.Plan); len(docs) != 0 {
			t.Errorf("the read-only source wrote %d plans to the server", len(docs))
		}
	}
}

func TestOpenWithoutServerURLHasOnlyTheFileStore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLUED_SERVER_URL", "")
	root := t.TempDir()
	writePlan(t, filepath.Join(root, "docs", "plans"), "ready", "Plan")
	src, err := Open(ctx, root)
	if err != nil || src == nil {
		t.Fatalf("Open = %v, %v", src, err)
	}
	defer src.Close()
	if names := strings.Join(src.palace.StoreNames(), ","); names != "file (file)" {
		t.Errorf("stores = %q, want only the file store", names)
	}
}

func TestSummaries(t *testing.T) {
	p := memPalace(t)
	done := createStory(t, p, "complete", "Done one")
	createStory(t, p, "ready", "Not asked for")
	archived := createStory(t, p, "archived", "Put away")
	plan := createPlan(t, p, "in_progress", "A plan")
	src := New(p)

	// Any status, archived included, in id order whatever the order asked;
	// an id the palace does not hold is left out for the caller to judge.
	got, err := src.Summaries(ctx, "story", []string{archived.ID(), "9999-zzz", done.ID()})
	if err != nil {
		t.Fatalf("Summaries: %v", err)
	}
	if strings.Join(ids(got), ",") != done.ID()+","+archived.ID() {
		t.Fatalf("ids = %v, want %s,%s", ids(got), done.ID(), archived.ID())
	}
	if got[0] != (prime.DocSummary{ID: done.ID(), Type: "task", Status: "complete", Title: "Done one"}) {
		t.Errorf("first = %+v", got[0])
	}
	if got[1].Status != "archived" {
		t.Errorf("archived = %+v", got[1])
	}

	plans, err := src.Summaries(ctx, "plan", []string{plan.ID(), done.ID()})
	if err != nil || len(plans) != 1 || plans[0].ID != plan.ID() || plans[0].Status != "in_progress" {
		t.Fatalf("plans = %+v, %v; want only the plan", plans, err)
	}

	if none, err := src.Summaries(ctx, "story", nil); err != nil || none == nil || len(none) != 0 {
		t.Fatalf("no ids = %#v, %v; want empty non-nil", none, err)
	}
	if _, err := src.Summaries(ctx, "epic", []string{done.ID()}); err == nil {
		t.Fatal("an unknown kind gave no error")
	}
}
