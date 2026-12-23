package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"

	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/mcprepo"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
)

// callPalaces are the palaces `mcp` opens for the tool calls whose _meta
// names a repository other than the server's working directory (Codex;
// story 0263-xg5). Each is opened once, as the CLI opens one for that
// directory (config discovered from it, the clued server's project of it in
// remote mode), and kept until the server stops.
//
// They are keyed by everything that tells two palaces apart (palaceKey):
// the config file, the resolved plans and stories directories, the
// directory's git root and, in remote mode, the clued server project the
// open path computes for the directory. Two repositories under one ancestor
// config therefore get palaces of their own. A key equal to the startup
// directory's is the bound palace (App.palace), except on a server started
// inside a Codex plugin cache, whose bound palace is never used for calls.
type callPalaces struct {
	app      *App
	startKey string // "" when the bound palace must not serve calls

	mu     sync.Mutex
	opened map[string]*clientcfg.Opened
	closed bool
}

// newCallPalaces returns the cache for a server started in startDir; unbound
// says the bound palace is not the caller's (a Codex plugin cache).
func newCallPalaces(ctx context.Context, a *App, startDir string, unbound bool) *callPalaces {
	p := &callPalaces{app: a, opened: map[string]*clientcfg.Opened{}}
	if !unbound {
		p.startKey = a.palaceKey(ctx, startDir, a.cfg)
	}
	return p
}

// For is mcpserver.Options.PalaceFor: the palace of the directory resolved
// for the call (nil for the bound palace), or the call's refusal.
func (p *callPalaces) For(ctx context.Context) (*service.Palace, error) {
	res, ok := mcprepo.FromContext(ctx)
	if !ok {
		return nil, nil
	}
	if res.Err != nil {
		return nil, res.Err
	}
	if res.Source == mcprepo.SourceCwd && p.startKey != "" {
		return nil, nil
	}
	return p.get(ctx, res.Dir)
}

func (p *callPalaces) get(ctx context.Context, dir string) (*service.Palace, error) {
	cfg, err := p.app.loadConfigIn(dir)
	if err != nil {
		return nil, err
	}
	key := p.app.palaceKey(ctx, dir, cfg)
	if p.startKey != "" && key == p.startKey {
		return nil, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, &service.Error{Kind: service.KindStorage, Message: "the MCP server is shutting down"}
	}
	if o, ok := p.opened[key]; ok {
		return o.Palace, nil
	}
	o, err := p.app.openPalace(ctx, dir, cfg)
	if err != nil {
		return nil, err
	}
	p.opened[key] = o
	return o.Palace, nil
}

// Close closes every palace opened for calls.
func (p *callPalaces) Close() {
	p.mu.Lock()
	opened := p.opened
	p.opened, p.closed = nil, true
	p.mu.Unlock()
	for _, o := range opened {
		_ = o.Close()
	}
}

// palaceKey identifies the palace App.openPalace would open for dir with
// cfg: the config file (cfg.Source), the resolved plans and stories
// directories, the git root of dir (dir itself outside a repository) and,
// in remote mode, the clued server project clientcfg.Open computes for dir
// (remote.project, else the git origin, else the directory name). Paths
// have their symbolic links followed.
func (a *App) palaceKey(ctx context.Context, dir string, cfg *config.Config) string {
	if cfg == nil {
		cfg = config.Default()
	}
	root := gitinfo.Root(ctx, dir)
	if root == "" {
		root = dir
	}
	project := ""
	if !a.localOnly && a.sessionConfig().Remote() {
		project = clientcfg.ResolveProject(ctx, dir, cfg.Remote.Project).Slug
	}
	b, _ := json.Marshal([]string{
		canonicalPath(cfg.Source), canonicalPath(cfg.Plans.Dir), canonicalPath(cfg.Stories.Dir),
		canonicalPath(root), project,
	})
	return string(b)
}

// canonicalPath is p absolute with its symbolic links followed ("" stays "").
func canonicalPath(p string) string {
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}
