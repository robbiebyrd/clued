// Package docsource implements prime.DocSource over the mind-palace plan and
// story services, opened for one project root the way the CLI opens them.
package docsource

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxsource"
	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/model"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/store"

	// The default configuration stores documents in files; the driver
	// registers itself on import.
	_ "github.com/robbiebyrd/clued/mind-palace/store/filestore"
)

// configFiles are the mind-palace config file names Open looks for directly
// in the project root, in order.
var configFiles = []string{"mind-palace.config.yaml", "mind-palace.config.yml", "mind-palace.config.json"}

// activeStatuses are the story statuses the STORIES section shows.
var activeStatuses = []string{"pending", "ready", "in_progress"}

// Source reads plans and stories from a palace.
type Source struct {
	palace *service.Palace
	store  store.Store // closed by Close; nil when the palace was supplied
}

var (
	_ prime.DocSource     = (*Source)(nil)
	_ ctxsource.DocLookup = (*Source)(nil)
)

// New wraps an existing palace. Close is then a no-op.
func New(p *service.Palace) *Source { return &Source{palace: p} }

// Open opens the palace of the project at root. It returns nil, nil, without
// creating anything, when root holds neither a mind-palace config file nor
// the plans directory (the configured one, docs/plans by default). The
// config file in root is loaded when present, otherwise the defaults are
// used; relative plan and story directories are resolved against root.
func Open(ctx context.Context, root string) (*Source, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	var cfg *config.Config
	if path := findConfig(root); path != "" {
		if cfg, err = config.Load(path); err != nil {
			return nil, err
		}
	} else {
		cfg = config.Default()
		if !isDir(resolveAgainst(root, cfg.Plans.Dir)) {
			return nil, nil
		}
	}
	cfg.Plans.Dir = resolveAgainst(root, cfg.Plans.Dir)
	cfg.Stories.Dir = resolveAgainst(root, cfg.Stories.Dir)

	// The same opener as the CLI, so remote mode appends the clued server
	// here too; this source only reads, so the server is not probed.
	opened, err := clientcfg.Open(ctx, root, cfg, session.LoadConfig(session.DefaultConfigPath()), clientcfg.Options{})
	if err != nil {
		return nil, err
	}
	return &Source{palace: opened.Palace, store: opened.Store}, nil
}

// Lazy is Open put off until the first read, so that whoever wires a report
// does not wait for the palace to open (it compiles the document schemas)
// before the other sources start. Every read of a project with no palace, or
// one that does not open, is ctxsource.ErrNoDocs.
type Lazy struct {
	root string

	mu     sync.Mutex
	opened bool // opened, or tried to, or closed
	src    *Source
}

var (
	_ prime.DocSource     = (*Lazy)(nil)
	_ ctxsource.DocLookup = (*Lazy)(nil)
)

// OpenLazy is the source of the project at root, not opened yet.
func OpenLazy(root string) *Lazy { return &Lazy{root: root} }

func (l *Lazy) open(ctx context.Context) (*Source, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.opened {
		l.opened = true
		if src, err := Open(ctx, l.root); err == nil {
			l.src = src
		}
	}
	if l.src == nil {
		return nil, ctxsource.ErrNoDocs
	}
	return l.src, nil
}

// ActiveStories is Source.ActiveStories.
func (l *Lazy) ActiveStories(ctx context.Context) ([]prime.DocSummary, error) {
	s, err := l.open(ctx)
	if err != nil {
		return nil, err
	}
	return s.ActiveStories(ctx)
}

// ActivePlans is Source.ActivePlans.
func (l *Lazy) ActivePlans(ctx context.Context) ([]prime.DocSummary, error) {
	s, err := l.open(ctx)
	if err != nil {
		return nil, err
	}
	return s.ActivePlans(ctx)
}

// PlanContent is Source.PlanContent.
func (l *Lazy) PlanContent(ctx context.Context, id string) (string, error) {
	s, err := l.open(ctx)
	if err != nil {
		return "", err
	}
	return s.PlanContent(ctx, id)
}

// Summaries is Source.Summaries.
func (l *Lazy) Summaries(ctx context.Context, kind string, ids []string) ([]prime.DocSummary, error) {
	s, err := l.open(ctx)
	if err != nil {
		return nil, err
	}
	return s.Summaries(ctx, kind, ids)
}

// Close closes what a read opened; a read after it finds no documents.
func (l *Lazy) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	src := l.src
	l.opened, l.src = true, nil
	if src == nil {
		return nil
	}
	return src.Close()
}

// findConfig returns the first config file present directly in root, or "".
func findConfig(root string) string {
	for _, name := range configFiles {
		path := filepath.Join(root, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// resolveAgainst joins a relative path onto base; absolute paths and empty
// strings are returned unchanged.
func resolveAgainst(base, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(base, p)
}

// ActiveStories lists the pending, ready and in_progress stories by id.
func (s *Source) ActiveStories(ctx context.Context) ([]prime.DocSummary, error) {
	return s.list(ctx, s.palace.Stories(), activeStatuses)
}

// ActivePlans lists the in_progress plans by id, then the ready ones by id.
func (s *Source) ActivePlans(ctx context.Context) ([]prime.DocSummary, error) {
	svc := s.palace.Plans()
	docs, err := s.list(ctx, svc, []string{"in_progress", "ready"})
	if err != nil {
		return nil, err
	}
	// The ready ones follow; within each status the id order is kept.
	ready, _ := svc.KindConfig().NormalizeStatus("ready")
	sort.SliceStable(docs, func(i, j int) bool { return docs[i].Status != ready && docs[j].Status == ready })
	return docs, nil
}

// PlanContent returns the Markdown content of one plan.
func (s *Source) PlanContent(ctx context.Context, id string) (string, error) {
	return s.palace.Plans().GetContent(ctx, id)
}

// Summaries returns the documents of kind ("plan" or "story") among ids, in
// any status, archived included, by id. An id the palace does not hold is
// left out, so the caller can tell a document that is gone. One List reads
// the store once, however many ids.
func (s *Source) Summaries(ctx context.Context, kind string, ids []string) ([]prime.DocSummary, error) {
	svc, err := s.palace.Service(kind)
	if err != nil {
		return nil, err
	}
	out := []prime.DocSummary{}
	if len(ids) == 0 {
		return out, nil
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[model.NormalizeID(id)] = true
	}
	docs, err := svc.List(ctx, service.ListFilter{IncludeArchived: true})
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		if fm := d.FrontMatter; want[fm.ID] {
			out = append(out, prime.DocSummary{ID: fm.ID, Type: fm.Type, Status: fm.Status, Title: fm.Title})
		}
	}
	return out, nil
}

// Close closes the store Open opened; it is a no-op for a Source made by New.
func (s *Source) Close() error {
	if s.store == nil {
		return nil
	}
	err := s.store.Close()
	s.store = nil
	return err
}

// list returns the summaries in any of statuses, by id as the service
// orders them. One List reads the store once, however many statuses.
func (s *Source) list(ctx context.Context, svc *service.Service, statuses []string) ([]prime.DocSummary, error) {
	docs, err := svc.List(ctx, service.ListFilter{Statuses: statuses})
	if err != nil {
		return nil, err
	}
	out := make([]prime.DocSummary, 0, len(docs))
	for _, d := range docs {
		fm := d.FrontMatter
		out = append(out, prime.DocSummary{ID: fm.ID, Type: fm.Type, Status: fm.Status, Title: fm.Title})
	}
	return out, nil
}
