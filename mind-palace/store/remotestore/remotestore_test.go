package remotestore

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/model"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/storeapi"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
	"github.com/robbiebyrd/clued/mind-palace/store/storetest"
)

const (
	testToken   = "test-token"
	testProject = "github.com__owner__repo"
)

// stubSource resolves testToken to a principal allowed on every project
// whose slug starts with testProject.
type stubSource struct{}

func (stubSource) Lookup(raw string) (auth.Principal, bool) {
	if raw != testToken {
		return auth.Principal{}, false
	}
	return auth.Principal{Name: "test", AccountID: "acct", Projects: []string{"*"}}, true
}

// opener hands out one memstore per project.
type opener struct {
	mu     sync.Mutex
	stores map[string]*memstore.Store
}

func (o *opener) Open(_ context.Context, project string) (store.Store, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	s, ok := o.stores[project]
	if !ok {
		s = memstore.New(project)
		o.stores[project] = s
	}
	return s, nil
}

// newServer starts storeapi behind auth.Middleware with a memstore per
// project.
func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	o := &opener{stores: map[string]*memstore.Store{}}
	h := storeapi.Handler(storeapi.Options{
		Open: o.Open,
		Allow: func(r *http.Request, project string) bool {
			p, ok := auth.FromContext(r.Context())
			return ok && auth.AllowProject(p, project)
		},
	})
	srv := httptest.NewServer(auth.Middleware(stubSource{})(h))
	t.Cleanup(srv.Close)
	return srv
}

func def(url, token, project string) config.StorageDef {
	opts := map[string]string{}
	if url != "" {
		opts[OptionURL] = url
	}
	if token != "" {
		opts[OptionToken] = token
	}
	if project != "" {
		opts[OptionProject] = project
	}
	return config.StorageDef{Name: "clued-server", Kind: Driver, Options: opts}
}

var projectSeq atomic.Int64

func TestConformance(t *testing.T) {
	srv := newServer(t)
	storetest.Run(t, func(t *testing.T) store.Store {
		// A fresh project per store so every suite starts empty.
		project := fmt.Sprintf("%s-%d", testProject, projectSeq.Add(1))
		s, err := store.Open(def(srv.URL, testToken, project), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Init(context.Background()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	})
}

func TestRegistered(t *testing.T) {
	if !slices.Contains(store.Drivers(), Driver) {
		t.Fatalf("driver %q not registered: %v", Driver, store.Drivers())
	}
}

func TestNameAndDriver(t *testing.T) {
	s, err := New(def("https://clued.example", testToken, testProject))
	if err != nil {
		t.Fatal(err)
	}
	if s.Name() != "clued-server" || s.Driver() != "clued" {
		t.Errorf("name %q driver %q", s.Name(), s.Driver())
	}
	if s.Project() != testProject {
		t.Errorf("project %q", s.Project())
	}
	if err := s.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
	// An empty name falls back to the driver name.
	d := def("https://clued.example", testToken, testProject)
	d.Name = ""
	s, err = New(d)
	if err != nil {
		t.Fatal(err)
	}
	if s.Name() != "clued" {
		t.Errorf("default name %q", s.Name())
	}
}

func TestMissingOptions(t *testing.T) {
	cases := map[string]config.StorageDef{
		"url":     def("", testToken, testProject),
		"token":   def("https://clued.example", "", testProject),
		"project": def("https://clued.example", testToken, ""),
	}
	for name, d := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := store.Open(d, nil); err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("expected error naming %q, got %v", name, err)
			}
		})
	}
	t.Run("bad project slug", func(t *testing.T) {
		if _, err := New(def("https://clued.example", testToken, "../etc")); err == nil {
			t.Fatal("expected an error for an invalid project slug")
		}
	})
	t.Run("bad url", func(t *testing.T) {
		_, err := New(def("http://clued.example", testToken, testProject))
		if !errors.Is(err, remote.ErrInsecureURL) {
			t.Fatalf("expected ErrInsecureURL, got %v", err)
		}
		d := def("http://clued.example", testToken, testProject)
		d.Options[OptionInsecure] = "true"
		if _, err := New(d); err != nil {
			t.Fatalf("insecure override: %v", err)
		}
	})
	t.Run("bad caFile", func(t *testing.T) {
		d := def("https://clued.example", testToken, testProject)
		d.Options[OptionCAFile] = t.TempDir() + "/missing.pem"
		if _, err := New(d); err == nil {
			t.Fatal("expected an error for a missing CA file")
		}
	})
}

func TestInit(t *testing.T) {
	ctx := context.Background()
	srv := newServer(t)

	t.Run("ok", func(t *testing.T) {
		s, err := New(def(srv.URL, testToken, testProject))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Init(ctx); err != nil {
			t.Fatalf("init: %v", err)
		}
	})
	t.Run("wrong token", func(t *testing.T) {
		s, err := New(def(srv.URL, "nope", testProject))
		if err != nil {
			t.Fatal(err)
		}
		err = s.Init(ctx)
		if !errors.Is(err, remote.ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized, got %v", err)
		}
	})
	t.Run("unreachable", func(t *testing.T) {
		dead := httptest.NewServer(http.NotFoundHandler())
		url := dead.URL
		dead.Close()
		s, err := New(def(url, testToken, testProject))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Init(ctx); err == nil {
			t.Fatal("expected an error for an unreachable server")
		}
	})
}

func TestNotFoundMapping(t *testing.T) {
	ctx := context.Background()
	srv := newServer(t)
	s, err := New(def(srv.URL, testToken, testProject+"-nf"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, kind.Plan, "0001-aaa"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("get: %v", err)
	}
	if err := s.Delete(ctx, kind.Plan, "0001-aaa"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("delete: %v", err)
	}
	if _, err := s.GetTemplate(ctx, kind.Story, "x"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("get template: %v", err)
	}
	if err := s.DeleteTemplate(ctx, kind.Story, "x"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("delete template: %v", err)
	}
	// Other failures are not ErrNotFound.
	if _, err := s.List(ctx, "bogus"); err == nil || errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown kind: %v", err)
	}
	if err := s.Put(ctx, &model.Document{Kind: kind.Plan}); err == nil || errors.Is(err, store.ErrNotFound) {
		t.Errorf("put without id: %v", err)
	}
}

func TestForbiddenProject(t *testing.T) {
	ctx := context.Background()
	o := &opener{stores: map[string]*memstore.Store{}}
	h := storeapi.Handler(storeapi.Options{
		Open:  o.Open,
		Allow: func(r *http.Request, project string) bool { return project == testProject },
	})
	srv := httptest.NewServer(auth.Middleware(stubSource{})(h))
	defer srv.Close()
	s, err := New(def(srv.URL, testToken, "github.com__other__repo"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Init(ctx); !errors.Is(err, remote.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestPutSendsTheUpdatedLastRead(t *testing.T) {
	srv := newServer(t)
	ctx := context.Background()
	open := func() *Store {
		s, err := New(def(srv.URL, testToken, testProject+"-ifmatch"))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	a, b, blind := open(), open(), open()
	d := &model.Document{Kind: kind.Story, Path: model.FileName("0001-abc", "feat", "x"), FrontMatter: model.FrontMatter{
		ID: "0001-abc", Title: "First", Type: "feat", Status: "pending", Priority: "2",
		Created: "2026-01-01T00:00:00.000Z", Updated: "2026-01-01T00:00:00.000Z",
	}, Content: "# First\n"}
	if err := a.Put(ctx, d); err != nil {
		t.Fatal(err)
	}
	ra, err := a.Get(ctx, kind.Story, "0001-abc")
	if err != nil {
		t.Fatal(err)
	}
	rb, _ := b.Get(ctx, kind.Story, "0001-abc")

	// B writes first; A's write over its stale read is refused.
	rb.FrontMatter.Title, rb.FrontMatter.Updated = "By B", "2026-01-02T00:00:00.000Z"
	if err := b.Put(ctx, rb); err != nil {
		t.Fatalf("B's put: %v", err)
	}
	ra.FrontMatter.Title, ra.FrontMatter.Updated = "By A", "2026-01-03T00:00:00.000Z"
	if err := a.Put(ctx, ra); !errors.Is(err, store.ErrPrecondition) {
		t.Fatalf("A's put over a stale read = %v, want store.ErrPrecondition", err)
	}
	// B's own follow-up write carries its last write and succeeds.
	rb.FrontMatter.Updated = "2026-01-04T00:00:00.000Z"
	if err := b.Put(ctx, rb); err != nil {
		t.Fatalf("B's second put: %v", err)
	}
	// A store that never read the document writes it unconditionally
	// (the server as a fan-out copy of a local primary).
	d.FrontMatter.Title, d.FrontMatter.Updated = "Blind", "2026-01-05T00:00:00.000Z"
	if err := blind.Put(ctx, d); err != nil {
		t.Fatalf("unconditional put: %v", err)
	}
	// After reading again A writes.
	ra, _ = a.Get(ctx, kind.Story, "0001-abc")
	if ra.FrontMatter.Title != "Blind" {
		t.Fatalf("A reads %q", ra.FrontMatter.Title)
	}
	ra.FrontMatter.Updated = "2026-01-06T00:00:00.000Z"
	if err := a.Put(ctx, ra); err != nil {
		t.Fatalf("A's put after a fresh read: %v", err)
	}
}

// TestForcedWritesSendTheForceHeader: a write the service was told to
// force reaches the server with storeapi.ForceHeader, so a server that
// enforces the workflow itself (clued-cloud's BeforePut) gives way too;
// every other write goes without it.
func TestForcedWritesSendTheForceHeader(t *testing.T) {
	var mu sync.Mutex
	var forced []bool
	o := &opener{stores: map[string]*memstore.Store{}}
	h := storeapi.Handler(storeapi.Options{
		Open: o.Open,
		// The server's own workflow: pending may not jump to complete
		// unless the write is forced.
		BeforePut: func(ctx context.Context, prev, next *model.Document) error {
			mu.Lock()
			forced = append(forced, storeapi.Forced(ctx))
			mu.Unlock()
			if prev != nil && prev.FrontMatter.Status == "pending" && next.FrontMatter.Status == "complete" && !storeapi.Forced(ctx) {
				return errors.New("pending cannot move to complete")
			}
			return nil
		},
	})
	srv := httptest.NewServer(auth.Middleware(stubSource{})(h))
	t.Cleanup(srv.Close)
	rs, err := New(def(srv.URL, testToken, testProject+"-force"))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := service.New(kind.Plan, config.Default(), store.NewMulti(rs), events.New())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	in, err := os.ReadFile("../../testdata/create-dsgn.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := svc.Create(ctx, in, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.FrontMatter.Status != "pending" {
		t.Fatalf("created as %q", p.FrontMatter.Status)
	}
	if _, err := svc.SetStatus(ctx, p.ID(), "complete", false); !service.IsKind(err, service.KindInvalidTransition) {
		t.Fatalf("unforced SetStatus = %v, want InvalidTransition", err)
	}
	got, err := svc.SetStatus(ctx, p.ID(), "complete", true)
	if err != nil {
		t.Fatalf("forced SetStatus = %v", err)
	}
	if got.FrontMatter.Status != "complete" {
		t.Errorf("status = %q", got.FrontMatter.Status)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []bool{false, true}; !slices.Equal(forced, want) {
		t.Errorf("forced per PUT = %v, want %v (the create, then the forced status)", forced, want)
	}
	if h := putHeader(ctx, "", false); h != nil {
		t.Errorf("unforced, unconditional put headers = %v, want none", h)
	}
	h2 := putHeader(store.WithForce(ctx), "2026-01-01T00:00:00.000Z", true)
	if h2.Get(storeapi.ForceHeader) != "1" || h2.Get("If-Match") == "" {
		t.Errorf("forced conditional put headers = %v", h2)
	}
}

func TestRemoteWriteCarriesOperation(t *testing.T) {
	var mu sync.Mutex
	var ops []string
	o := &opener{stores: map[string]*memstore.Store{}}
	h := storeapi.Handler(storeapi.Options{
		Open: o.Open,
		AfterWrite: func(_ context.Context, w storeapi.Write) {
			mu.Lock()
			defer mu.Unlock()
			kindOf := w.Kind
			if w.Template {
				kindOf += "-template"
			}
			if w.Deleted {
				kindOf += "-deleted"
			}
			ops = append(ops, kindOf+":"+w.Operation)
		},
	})
	srv := httptest.NewServer(auth.Middleware(stubSource{})(h))
	t.Cleanup(srv.Close)
	rs, err := New(def(srv.URL, testToken, testProject+"-ops"))
	if err != nil {
		t.Fatal(err)
	}
	palace, err := service.NewPalace(config.Default(), store.NewMulti(rs), events.New())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	in, err := os.ReadFile("../../testdata/create-story.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := palace.Stories().Create(ctx, in, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := palace.Stories().SetStatus(ctx, s.ID(), "in_progress", false); err != nil {
		t.Fatal(err)
	}
	if _, err := palace.Stories().CreateTemplate(ctx, "bug", "# t\n"); err != nil {
		t.Fatal(err)
	}
	if err := palace.Stories().DeleteTemplate(ctx, "bug"); err != nil {
		t.Fatal(err)
	}
	if _, err := palace.Stories().Delete(ctx, s.ID(), true); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"story:create", "story:setStatus", "story-template:putTemplate", "story-template-deleted:deleteTemplate", "story-deleted:delete"}
	if !slices.Equal(ops, want) {
		t.Fatalf("operations the server saw = %v, want %v", ops, want)
	}
}
