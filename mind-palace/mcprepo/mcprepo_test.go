package mcprepo

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// recordedCall is a real tools/call Codex 0.179.0 sent a plugin MCP server
// that advertised codex/sandbox-state (sanitized; see the fixtures' README,
// "Can an MCP server find the session?").
const recordedCall = "../session/agents/codex/testdata/environment/mcp-tools-call.json"

// recordedMeta returns the recorded call's params._meta with sandboxCwd and
// the workspaces key replaced by sandbox and workspace ("" removes them).
func recordedMeta(t *testing.T, sandbox, workspace string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(recordedCall)
	if err != nil {
		t.Fatal(err)
	}
	var call struct {
		Params struct {
			Meta map[string]any `json:"_meta"`
		} `json:"params"`
	}
	if err := json.Unmarshal(b, &call); err != nil {
		t.Fatal(err)
	}
	meta := call.Params.Meta
	state := meta[SandboxStateCapability].(map[string]any)
	if got := state["sandboxCwd"]; got != "file:///work/repo" {
		t.Fatalf("recorded sandboxCwd = %v", got)
	}
	if sandbox == "" {
		delete(meta, SandboxStateCapability)
	} else {
		state["sandboxCwd"] = sandbox
	}
	turn := meta[TurnMetadataKey].(map[string]any)
	ws := turn["workspaces"].(map[string]any)
	entry := ws["/work/repo"]
	delete(ws, "/work/repo")
	if workspace != "" {
		ws[workspace] = entry
	}
	return meta
}

func fileURI(p string) string { return "file://" + filepath.ToSlash(p) }

// resolver returns a Resolver whose working directory is wd and whose home
// is home, with no CODEX_HOME.
func resolver(wd, home string, env map[string]string) *Resolver {
	return &Resolver{
		Getwd:   func() (string, error) { return wd, nil },
		Getenv:  func(k string) string { return env[k] },
		HomeDir: func() (string, error) { return home, nil },
	}
}

func TestResolveRecordedCall(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	r := resolver(a, t.TempDir(), nil)

	// sandboxCwd wins over workspaces.
	res := r.Resolve(recordedMeta(t, fileURI(b), a))
	if res.Dir != b || res.Source != SourceSandboxCwd || res.Err != nil {
		t.Errorf("sandboxCwd and workspace: %+v, want %s from sandbox-state", res, b)
	}
	// Without sandbox-state, the single workspace.
	res = r.Resolve(recordedMeta(t, "", b))
	if res.Dir != b || res.Source != SourceWorkspace || res.Err != nil {
		t.Errorf("workspace only: %+v, want %s from the workspace", res, b)
	}
	// The recorded paths do not exist here: both are skipped.
	b2, err := os.ReadFile(recordedCall)
	if err != nil {
		t.Fatal(err)
	}
	var call struct {
		Params struct {
			Meta map[string]any `json:"_meta"`
		} `json:"params"`
	}
	if err := json.Unmarshal(b2, &call); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("/work/repo"); err != nil {
		res = r.Resolve(call.Params.Meta)
		if res.Dir != a || res.Source != SourceCwd || res.Err != nil {
			t.Errorf("missing recorded paths: %+v, want the working directory %s", res, a)
		}
	}
}

func TestResolveWorkspaces(t *testing.T) {
	a, b, c := t.TempDir(), t.TempDir(), t.TempDir()
	r := resolver(a, t.TempDir(), nil)
	meta := recordedMeta(t, "", b)
	ws := meta[TurnMetadataKey].(map[string]any)["workspaces"].(map[string]any)
	ws[c] = map[string]any{"has_changes": false}
	if res := r.Resolve(meta); res.Dir != a || res.Source != SourceCwd {
		t.Errorf("two workspaces: %+v, want the working directory", res)
	}
	if res := r.Resolve(recordedMeta(t, "", "")); res.Dir != a || res.Source != SourceCwd {
		t.Errorf("no workspace: %+v, want the working directory", res)
	}
}

func TestResolveSkipsUnusableCandidates(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	file := filepath.Join(b, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := resolver(a, t.TempDir(), nil)
	for name, sandbox := range map[string]string{
		"not a URI":     "%zz",
		"https scheme":  "https://example.com" + filepath.ToSlash(b),
		"plain path":    b,
		"relative URI":  "file:repo",
		"other host":    "file://server" + filepath.ToSlash(b),
		"missing":       fileURI(filepath.Join(b, "missing")),
		"a file":        fileURI(file),
		"empty":         "file://",
		"relative path": "file://./repo",
	} {
		for wsName, ws := range map[string]string{"relative": "repo", "missing": filepath.Join(b, "gone"), "a file": file} {
			res := r.Resolve(recordedMeta(t, sandbox, ws))
			if res.Dir != a || res.Source != SourceCwd || res.Err != nil {
				t.Errorf("sandboxCwd %s, workspace %s: %+v, want the working directory %s", name, wsName, res, a)
			}
		}
	}
	// localhost is the local host.
	if res := r.Resolve(recordedMeta(t, "file://localhost"+filepath.ToSlash(b), "")); res.Dir != b {
		t.Errorf("file://localhost: %+v, want %s", res, b)
	}
	// A wrong type is ignored.
	if res := r.Resolve(map[string]any{SandboxStateCapability: "file://" + b, TurnMetadataKey: []any{b}}); res.Dir != a {
		t.Errorf("wrong types: %+v, want the working directory", res)
	}
}

func TestResolveWithoutMeta(t *testing.T) {
	a := t.TempDir()
	r := resolver(a, t.TempDir(), nil)
	if res := r.Resolve(nil); res.Dir != a || res.Source != SourceCwd || res.Err != nil {
		t.Errorf("no meta: %+v, want %s", res, a)
	}
	failing := &Resolver{Getwd: func() (string, error) { return "", errors.New("gone") }}
	if res := failing.Resolve(nil); res.Err == nil || !strings.Contains(res.Err.Error(), "gone") {
		t.Errorf("unreadable working directory: %+v, want its error", res)
	}
}

func TestResolveRefusesInsidePluginCache(t *testing.T) {
	home := t.TempDir()
	cache := filepath.Join(home, ".codex", "plugins", "cache", "clued", "clued", "1.2.50")
	repo := t.TempDir()
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	r := resolver(cache, home, nil)

	res := r.Resolve(nil)
	var refused *RefusedError
	if !errors.As(res.Err, &refused) || refused.Dir != cache || res.Dir != cache {
		t.Fatalf("no meta in the plugin cache: %+v, want a refusal", res)
	}
	for _, want := range []string{cache, "~/.codex/config.toml", "docs/other-agents.md", "codex/sandbox-state"} {
		if !strings.Contains(res.Err.Error(), want) {
			t.Errorf("refusal %q does not mention %q", res.Err, want)
		}
	}
	// Unusable metadata still refuses.
	if res := r.Resolve(recordedMeta(t, fileURI(filepath.Join(repo, "missing")), "relative")); res.Err == nil {
		t.Errorf("unusable meta in the plugin cache: %+v, want a refusal", res)
	}
	// Usable metadata is used.
	if res := r.Resolve(recordedMeta(t, fileURI(repo), "")); res.Dir != repo || res.Err != nil {
		t.Errorf("meta in the plugin cache: %+v, want %s", res, repo)
	}
	if res := r.Resolve(recordedMeta(t, "", repo)); res.Dir != repo || res.Err != nil {
		t.Errorf("workspace in the plugin cache: %+v, want %s", res, repo)
	}
	// Outside the cache (its parent, a sibling) nothing is refused.
	for _, wd := range []string{filepath.Join(home, ".codex", "plugins"), filepath.Join(home, ".codex", "plugins", "cachex")} {
		if res := resolver(wd, home, nil).Resolve(nil); res.Err != nil {
			t.Errorf("working directory %s: %v, want no refusal", wd, res.Err)
		}
	}
}

func TestResolveRespectsCodexHome(t *testing.T) {
	home, codexHome := t.TempDir(), t.TempDir()
	inCustom := filepath.Join(codexHome, "plugins", "cache", "m", "p", "1")
	inDefault := filepath.Join(home, ".codex", "plugins", "cache", "m", "p", "1")
	env := map[string]string{"CODEX_HOME": codexHome}
	if res := resolver(inCustom, home, env).Resolve(nil); res.Err == nil {
		t.Errorf("inside $CODEX_HOME/plugins/cache: %+v, want a refusal", res)
	}
	if res := resolver(inDefault, home, env).Resolve(nil); res.Err != nil {
		t.Errorf("inside ~/.codex/plugins/cache with CODEX_HOME elsewhere: %v, want no refusal", res.Err)
	}
	if got, want := resolver("", home, env).PluginCache(), filepath.Join(codexHome, "plugins", "cache"); got != want {
		t.Errorf("PluginCache = %s, want %s", got, want)
	}
	// A relative CODEX_HOME is ignored.
	if got, want := resolver("", home, map[string]string{"CODEX_HOME": "rel"}).PluginCache(), filepath.Join(home, ".codex", "plugins", "cache"); got != want {
		t.Errorf("PluginCache with a relative CODEX_HOME = %s, want %s", got, want)
	}
}

func TestInPluginCacheFollowsSymlinks(t *testing.T) {
	home := t.TempDir()
	cache := filepath.Join(home, ".codex", "plugins", "cache", "m", "p", "1")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(cache, link); err != nil {
		t.Skip(err)
	}
	if !resolver("", home, nil).InPluginCache(link) {
		t.Errorf("a symbolic link into the cache is not inside it")
	}
}

func TestCapabilitiesAndMiddleware(t *testing.T) {
	repo, wd := t.TempDir(), t.TempDir()
	r := resolver(wd, t.TempDir(), nil)
	s := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ServerOptions{Capabilities: Capabilities()})
	r.Install(s)
	s.AddTool(&mcp.Tool{Name: "where", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		dir, err := Dir(ctx)
		if err != nil {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: dir}}}, nil
	})
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	caps := cs.InitializeResult().Capabilities
	if _, ok := caps.Experimental[SandboxStateCapability]; !ok || caps.Tools == nil || caps.Logging == nil {
		t.Errorf("capabilities = %+v, want codex/sandbox-state, tools and logging", caps)
	}
	call := func(meta map[string]any) string {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Meta: meta, Name: "where", Arguments: map[string]any{}})
		if err != nil || res.IsError {
			t.Fatalf("where: %v %+v", err, res)
		}
		return res.Content[0].(*mcp.TextContent).Text
	}
	if got := call(recordedMeta(t, fileURI(repo), "")); got != repo {
		t.Errorf("with sandboxCwd: %s, want %s", got, repo)
	}
	if got := call(nil); got != wd {
		t.Errorf("without meta: %s, want %s", got, wd)
	}
}

func TestDirWithoutMiddleware(t *testing.T) {
	wd, _ := os.Getwd()
	if got, err := Dir(context.Background()); err != nil || got != wd {
		t.Errorf("Dir without a Result = %s, %v, want %s", got, err, wd)
	}
	refused := WithResult(context.Background(), Result{Dir: "/x", Source: SourceCwd, Err: &RefusedError{Dir: "/x"}})
	if _, err := Dir(refused); err == nil {
		t.Errorf("Dir of a refused call: no error")
	}
}

func TestPluginRootNamesACustomCache(t *testing.T) {
	home, codexHome := t.TempDir(), t.TempDir()
	root := filepath.Join(codexHome, "plugins", "cache", "clued", "clued", "1.2.50")
	// Codex gives a plugin's MCP server PLUGIN_ROOT but not CODEX_HOME.
	env := map[string]string{"PLUGIN_ROOT": root}
	if res := resolver(root, home, env).Resolve(nil); res.Err == nil {
		t.Errorf("working directory = PLUGIN_ROOT in a custom cache: %+v, want a refusal", res)
	}
	if res := resolver(filepath.Join(root, "sub"), home, env).Resolve(nil); res.Err == nil {
		t.Errorf("inside PLUGIN_ROOT: %+v, want a refusal", res)
	}
	repo := t.TempDir()
	if res := resolver(repo, home, env).Resolve(nil); res.Err != nil {
		t.Errorf("a repository outside the cache: %v, want no refusal", res.Err)
	}
	// A PLUGIN_ROOT that is not in a plugins/cache folder names no cache.
	other := map[string]string{"PLUGIN_ROOT": filepath.Join(codexHome, "plugins", "elsewhere", "m", "p", "1")}
	if got := resolver("", home, other).PluginCaches(); len(got) != 1 {
		t.Errorf("PluginCaches with PLUGIN_ROOT outside a cache = %v, want only the default", got)
	}
}
