package cli

import (
	"context"
	"os"
	"path/filepath"
	"sync"

	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/mcprepo"
	"github.com/robbiebyrd/clued/mind-palace/service"
)

// callPalaces are the palaces `mcp` opens for the tool calls whose _meta
// names a repository other than the server's working directory (Codex;
// story 0263-xg5). Each is opened once, as the CLI opens one for that
// directory (config discovered from it, the clued server's project of it in
// remote mode), and kept until the server stops. They are keyed by the
// directory's config root, the folder of the config file discovery found,
// else by the directory itself; a key equal to the startup directory's is
// the bound palace (App.palace).
type callPalaces struct {
	app      *App
	startKey string

	mu     sync.Mutex
	opened map[string]*clientcfg.Opened
	closed bool
}

func newCallPalaces(a *App, startDir string) *callPalaces {
	return &callPalaces{app: a, startKey: a.palaceKey(startDir, a.cfg), opened: map[string]*clientcfg.Opened{}}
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
	if res.Source == mcprepo.SourceCwd {
		return nil, nil
	}
	return p.get(ctx, res.Dir)
}

func (p *callPalaces) get(ctx context.Context, dir string) (*service.Palace, error) {
	cfg, err := p.app.loadConfigIn(dir)
	if err != nil {
		return nil, err
	}
	key := p.app.palaceKey(dir, cfg)
	if key == p.startKey {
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

// palaceKey is the folder of the config file discovered for dir, or dir
// itself when none was discovered or the config was named (--config,
// MIND_PALACE_CONFIG, PLAN_CONFIG: every directory would share it, while
// the remote project still comes from the directory), with symbolic links
// followed.
func (a *App) palaceKey(dir string, cfg *config.Config) string {
	named := a.configPath != "" || os.Getenv(config.EnvConfig) != "" || os.Getenv(config.LegacyEnvConfig) != ""
	key := dir
	if !named && cfg != nil && cfg.Source != "" {
		key = filepath.Dir(cfg.Source)
	}
	if abs, err := filepath.Abs(key); err == nil {
		key = abs
	}
	if r, err := filepath.EvalSymlinks(key); err == nil {
		key = r
	}
	return key
}
