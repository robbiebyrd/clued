// Package mcprepo chooses the repository a tool call of clued's stdio MCP
// servers acts on (story 0263-xg5).
//
// Claude Code, and agents that register the servers in their own config,
// start them in the session's working directory, so the server's working
// directory is the repository. Codex starts a plugin's MCP servers in the
// installed plugin copy ($CODEX_HOME/plugins/cache/<marketplace>/<plugin>/
// <version>) and tells them nothing about the session at startup; it does
// name the session on every tools/call, in params._meta. A server that
// advertises the experimental capability codex/sandbox-state
// (Capabilities) receives _meta["codex/sandbox-state"].sandboxCwd, a
// file:// URI of the turn's working directory; every call also carries
// _meta["x-codex-turn-metadata"].workspaces, keyed by absolute git root.
//
// For each tools/call the directory is, in order (Resolve):
//
//  1. _meta["codex/sandbox-state"].sandboxCwd, a file:// URI;
//  2. the single key of _meta["x-codex-turn-metadata"].workspaces (a map
//     with no key or several keys names no directory);
//  3. the server's own working directory.
//
// A candidate that is not an absolute directory that exists (a bad URI, a
// scheme other than file, a relative path, a missing path, a file) is
// skipped, not an error. When the call falls to 3 and the server's working
// directory is inside a Codex plugin cache (InPluginCache:
// $CODEX_HOME/plugins/cache, CODEX_HOME defaulting to ~/.codex, or the cache
// PLUGIN_ROOT lies in), the call is
// refused with a *RefusedError: acting on the cached copy of clued would
// read and write the wrong repository.
//
// Middleware stores the Result of each tools/call in the call's context;
// handlers read it with Dir, which falls back to the process's working
// directory for a call no middleware resolved (the HTTPS endpoint, tests).
package mcprepo

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Keys of the metadata Codex sends.
const (
	// SandboxStateCapability is the experimental capability a server
	// advertises to receive SandboxStateMeta on every tools/call, and the
	// _meta key that carries it.
	SandboxStateCapability = "codex/sandbox-state"
	// TurnMetadataKey is the _meta key of the turn's metadata (session,
	// model, workspaces), sent without any capability.
	TurnMetadataKey = "x-codex-turn-metadata"
)

// Source says where a call's directory came from.
type Source string

const (
	// SourceSandboxCwd: _meta["codex/sandbox-state"].sandboxCwd.
	SourceSandboxCwd Source = "sandbox-state"
	// SourceWorkspace: the single key of
	// _meta["x-codex-turn-metadata"].workspaces.
	SourceWorkspace Source = "workspace"
	// SourceCwd: the server's own working directory.
	SourceCwd Source = "cwd"
)

// Result is the repository directory of one tool call.
type Result struct {
	// Dir is the absolute directory ("" when the working directory could
	// not be read).
	Dir    string
	Source Source
	// Err is set when the call must not act on Dir: a *RefusedError when
	// Dir is the server's working directory inside a Codex plugin cache,
	// or the error of reading the working directory.
	Err error
}

// RefusedError is the refusal of a repository tool call made to a server
// running inside a Codex plugin cache without metadata naming the session's
// directory.
type RefusedError struct {
	// Dir is the server's working directory, inside the plugin cache.
	Dir string
}

// RefusalFormat is the refusal's text; %s is the server's working
// directory. PROTOCOL.md quotes it.
const RefusalFormat = "this clued MCP server runs inside the Codex plugin cache (%s) and the tool call does not say which repository it is for: " +
	"the call's _meta named no usable directory (codex/sandbox-state sandboxCwd, or a single x-codex-turn-metadata workspace). " +
	"Register clued's MCP servers in ~/.codex/config.toml instead, where they start in the session's directory (see docs/other-agents.md, \"Codex\"), " +
	"or use a Codex release that sends codex/sandbox-state"

func (e *RefusedError) Error() string { return fmt.Sprintf(RefusalFormat, e.Dir) }

// Capabilities returns the server capabilities of a stdio server that
// chooses the repository per call: the experimental codex/sandbox-state,
// and logging, which the SDK advertises by default only when no
// capabilities are given. Tools, resources and prompts are still added by
// the SDK from what the server registers.
func Capabilities() *mcp.ServerCapabilities {
	return &mcp.ServerCapabilities{
		Experimental: map[string]any{SandboxStateCapability: map[string]any{}},
		Logging:      &mcp.LoggingCapabilities{},
	}
}

// Resolver resolves calls for one server process. The zero value uses the
// process's working directory, environment and home directory; tests
// inject their own.
type Resolver struct {
	// Getwd returns the server's working directory (os.Getwd when nil).
	Getwd func() (string, error)
	// Getenv reads CODEX_HOME, PLUGIN_ROOT, CLAUDE_PLUGIN_ROOT and
	// CLAUDE_CONFIG_DIR (os.Getenv when nil).
	Getenv func(string) string
	// HomeDir is the home directory CODEX_HOME defaults under
	// (os.UserHomeDir when nil).
	HomeDir func() (string, error)
}

func (r *Resolver) getwd() (string, error) {
	if r != nil && r.Getwd != nil {
		return r.Getwd()
	}
	return os.Getwd()
}

func (r *Resolver) getenv(name string) string {
	if r != nil && r.Getenv != nil {
		return r.Getenv(name)
	}
	return os.Getenv(name)
}

func (r *Resolver) homeDir() (string, error) {
	if r != nil && r.HomeDir != nil {
		return r.HomeDir()
	}
	return os.UserHomeDir()
}

// Resolve returns the directory of a call whose params._meta is meta (nil
// for a call without one).
func (r *Resolver) Resolve(meta map[string]any) Result {
	if dir, ok := SandboxCwd(meta); ok {
		return Result{Dir: dir, Source: SourceSandboxCwd}
	}
	if dir, ok := Workspace(meta); ok {
		return Result{Dir: dir, Source: SourceWorkspace}
	}
	wd, err := r.getwd()
	if err != nil {
		return Result{Source: SourceCwd, Err: fmt.Errorf("read the server's working directory: %w", err)}
	}
	if abs, err := filepath.Abs(wd); err == nil {
		wd = abs
	}
	res := Result{Dir: wd, Source: SourceCwd}
	if r.InPluginCache(wd) {
		res.Err = &RefusedError{Dir: wd}
	}
	return res
}

// SandboxCwd is the directory _meta["codex/sandbox-state"].sandboxCwd
// names, when it is a file:// URI of an existing absolute directory.
func SandboxCwd(meta map[string]any) (string, bool) {
	state, _ := meta[SandboxStateCapability].(map[string]any)
	raw, _ := state["sandboxCwd"].(string)
	if raw == "" {
		return "", false
	}
	p, ok := fileURIPath(raw)
	if !ok {
		return "", false
	}
	return usableDir(p)
}

// Workspace is the single key of _meta["x-codex-turn-metadata"].workspaces,
// when the map has exactly one and it is an existing absolute directory.
func Workspace(meta map[string]any) (string, bool) {
	turn, _ := meta[TurnMetadataKey].(map[string]any)
	ws, _ := turn["workspaces"].(map[string]any)
	if len(ws) != 1 {
		return "", false
	}
	for k := range ws {
		return usableDir(k)
	}
	return "", false
}

// fileURIPath is the local path of a file:// URI with no host (or
// localhost).
func fileURIPath(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "file") || u.Opaque != "" {
		return "", false
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", false
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:] // file:///C:/work → C:/work
	}
	return filepath.FromSlash(p), p != ""
}

// usableDir reports whether p is an absolute path to an existing
// directory, and returns it cleaned.
func usableDir(p string) (string, bool) {
	if p == "" || !filepath.IsAbs(p) {
		return "", false
	}
	p = filepath.Clean(p)
	info, err := os.Stat(p)
	if err != nil || !info.IsDir() {
		return "", false
	}
	return p, true
}

// PluginCaches are the folders Codex installs plugins into:
// PluginCache, and, when PLUGIN_ROOT (which Codex sets for a plugin's MCP
// servers) has the shape <dir>/plugins/cache/<marketplace>/<plugin>/<version>,
// <dir>/plugins/cache. Codex passes its MCP servers an allow-listed
// environment without CODEX_HOME, so the second finds the cache of a
// CODEX_HOME other than ~/.codex.
func (r *Resolver) PluginCaches() []string {
	var out []string
	if c := r.PluginCache(); c != "" {
		out = append(out, c)
	}
	if root := r.getenv("PLUGIN_ROOT"); root != "" && filepath.IsAbs(root) {
		cache := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Clean(root))))
		if filepath.Base(cache) == "cache" && filepath.Base(filepath.Dir(cache)) == "plugins" {
			out = append(out, cache)
		}
	}
	return out
}

// PluginCache is the folder Codex installs plugins into:
// $CODEX_HOME/plugins/cache, CODEX_HOME defaulting to ~/.codex ("" when
// neither is known). A relative CODEX_HOME is ignored.
func (r *Resolver) PluginCache() string {
	home := r.getenv("CODEX_HOME")
	if home == "" || !filepath.IsAbs(home) {
		h, err := r.homeDir()
		if err != nil || h == "" {
			return ""
		}
		home = filepath.Join(h, ".codex")
	}
	return filepath.Join(filepath.Clean(home), "plugins", "cache")
}

// InPluginCache reports whether dir is inside a Codex plugin cache
// (PluginCaches), compared as written and with symbolic links followed.
func (r *Resolver) InPluginCache(dir string) bool {
	if dir == "" {
		return false
	}
	for _, cache := range r.PluginCaches() {
		if inside(dir, cache) {
			return true
		}
	}
	return false
}

// CodexPluginRoot is the plugin folder Codex started this server from: the
// PLUGIN_ROOT Codex sets for a plugin's MCP servers, when it lies in a Codex
// plugin cache and the server's working directory is inside it (Codex starts
// them there). It is "" for any other server: one with CLAUDE_PLUGIN_ROOT
// (Codex passes its MCP servers none), one without PLUGIN_ROOT (a server
// registered in a config file), a folder outside a cache (a dev checkout),
// or one in Claude Code's plugins folder (~/.claude/plugins and
// $CLAUDE_CONFIG_DIR/plugins), whose cache has the same shape.
//
// Through scripts/clued, PLUGIN_ROOT is the folder the shim resolved: the
// shim assigns the variable Codex exported.
func (r *Resolver) CodexPluginRoot() string {
	root := r.getenv("PLUGIN_ROOT")
	if r.getenv("CLAUDE_PLUGIN_ROOT") != "" || !filepath.IsAbs(root) || !r.InPluginCache(root) {
		return ""
	}
	wd, err := r.getwd()
	if err != nil || !inside(wd, root) {
		return ""
	}
	var claude []string
	if h, err := r.homeDir(); err == nil && h != "" {
		claude = append(claude, filepath.Join(h, ".claude"))
	} else {
		return ""
	}
	if dir := r.getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		claude = append(claude, dir)
	}
	for _, dir := range claude {
		if inside(root, filepath.Join(dir, "plugins")) {
			return ""
		}
	}
	return filepath.Clean(root)
}

// inside reports whether p is root or lies under it, each compared as written
// and with symbolic links followed.
func inside(p, root string) bool {
	for _, c := range spellings(root) {
		for _, d := range spellings(p) {
			if within(d, c) {
				return true
			}
		}
	}
	return false
}

// spellings is p cleaned, and p with its symbolic links followed when that
// differs.
func spellings(p string) []string {
	p = filepath.Clean(p)
	out := []string{p}
	if r, err := filepath.EvalSymlinks(p); err == nil && r != p {
		out = append(out, r)
	}
	return out
}

func within(p, root string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		p, root = strings.ToLower(p), strings.ToLower(root)
	}
	return p == root || strings.HasPrefix(p, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator))
}

type resultKey struct{}

// WithResult returns ctx carrying res.
func WithResult(ctx context.Context, res Result) context.Context {
	return context.WithValue(ctx, resultKey{}, res)
}

// FromContext returns the Result Middleware stored for the call.
func FromContext(ctx context.Context) (Result, bool) {
	res, ok := ctx.Value(resultKey{}).(Result)
	return res, ok
}

// Dir is the repository directory of the call: the one Middleware
// resolved, or its refusal; for a call no middleware resolved, the
// process's working directory.
func Dir(ctx context.Context) (string, error) {
	if res, ok := FromContext(ctx); ok {
		return res.Dir, res.Err
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.Abs(wd)
}

// Middleware resolves every tools/call from its params._meta and stores the
// Result in the context its handler runs with. Other methods pass through.
func (r *Resolver) Middleware() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/call" {
				var meta map[string]any
				if p, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && p != nil {
					meta = p.GetMeta()
				}
				ctx = WithResult(ctx, r.Resolve(meta))
			}
			return next(ctx, method, req)
		}
	}
}

// Install adds the middleware to s. The capability must be given when s is
// built (mcp.ServerOptions.Capabilities = Capabilities()).
func (r *Resolver) Install(s *mcp.Server) {
	s.AddReceivingMiddleware(r.Middleware())
}
