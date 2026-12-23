package cli

// The stdio MCP servers choose the repository of each tool call from the
// _meta Codex sends (story 0263-xg5, package mcprepo). These tests start
// the servers "in" a directory by replacing processDir, never os.Chdir.

import (
	"context"
	"encoding/json"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/robbiebyrd/clued/mind-palace/mcprepo"
)

// startIn makes processDir report dir for the test.
func startIn(t *testing.T, dir string) {
	t.Helper()
	prev := processDir
	processDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { processDir = prev })
}

// codexMeta is the _meta of a recorded Codex 0.179.0 tools/call
// (session/agents/codex/testdata/environment/mcp-tools-call.json) with its
// directories pointed at dir.
func codexMeta(t *testing.T, dir string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "session", "agents", "codex", "testdata", "environment", "mcp-tools-call.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ReplaceAll(string(b), `"file:///work/repo"`, `"`+"file://"+filepath.ToSlash(dir)+`"`)
	s = strings.ReplaceAll(s, `"/work/repo"`, `"`+filepath.ToSlash(dir)+`"`)
	var call struct {
		Params struct {
			Meta map[string]any `json:"_meta"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(s), &call); err != nil {
		t.Fatal(err)
	}
	return call.Params.Meta
}

const planInput = `{"frontMatter":{"title":%q,"type":"drft","priority":"1"},"body":{"summary":{"goal":"g","problem":"p"},"design":{}}}`

// seedPlan creates one plan titled title in repo's docs/plans.
func seedPlan(t *testing.T, repo, title string) {
	t.Helper()
	in, _ := json.Marshal(title)
	r := exec(t, filepath.Join(repo, "docs", "plans"), "plan", "create", "--input", strings.Replace(planInput, "%q", string(in), 1))
	if r.code != 0 {
		t.Fatalf("seed %s: %+v", title, r)
	}
}

func callText(t *testing.T, ctx context.Context, cs *mcp.ClientSession, name string, meta map[string]any, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Meta: meta, Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

func TestMCPToolCallsActOnTheRepositoryTheMetaNames(t *testing.T) {
	sessionEnv(t, nil)
	a, b := t.TempDir(), t.TempDir()
	seedPlan(t, a, "Plan in A")
	seedPlan(t, b, "Plan in B")
	startIn(t, a)
	rc, cs, ctx := startStdioCommand(t, "mcp", "--no-session-tools")

	caps := cs.InitializeResult().Capabilities
	if _, ok := caps.Experimental[mcprepo.SandboxStateCapability]; !ok {
		t.Errorf("capabilities = %+v, want experimental codex/sandbox-state", caps)
	}
	if caps.Tools == nil || caps.Resources == nil || !caps.Resources.Subscribe || caps.Logging == nil {
		t.Errorf("capabilities = %+v, want tools, resources (subscribe) and logging still advertised", caps)
	}

	text, isErr := callText(t, ctx, cs, "plan_list", codexMeta(t, b), map[string]any{})
	if isErr || !strings.Contains(text, "Plan in B") || strings.Contains(text, "Plan in A") {
		t.Errorf("plan_list with _meta naming B (error %v): %s, want B's plans only", isErr, text)
	}
	text, isErr = callText(t, ctx, cs, "plan_list", nil, map[string]any{})
	if isErr || !strings.Contains(text, "Plan in A") || strings.Contains(text, "Plan in B") {
		t.Errorf("plan_list without _meta (error %v): %s, want A's plans only", isErr, text)
	}
	// Only the workspace key (a Codex without codex/sandbox-state).
	wsOnly := codexMeta(t, b)
	delete(wsOnly, mcprepo.SandboxStateCapability)
	if text, isErr := callText(t, ctx, cs, "plan_list", wsOnly, map[string]any{}); isErr || !strings.Contains(text, "Plan in B") {
		t.Errorf("plan_list with B as the only workspace (error %v): %s, want B's plans", isErr, text)
	}

	var input map[string]any
	_ = json.Unmarshal([]byte(strings.Replace(planInput, "%q", `"Created through meta"`, 1)), &input)
	if text, isErr := callText(t, ctx, cs, "plan_create", codexMeta(t, b), map[string]any{"input": input}); isErr {
		t.Fatalf("plan_create with _meta naming B: %s", text)
	}
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
	if got := planFiles(t, filepath.Join(a, "docs", "plans")); len(got) != 1 {
		t.Errorf("A's plans = %v, want only the seeded one", got)
	}
	got := planFiles(t, filepath.Join(b, "docs", "plans"))
	if len(got) != 2 {
		t.Errorf("B's plans = %v, want the seeded one and the created one", got)
	}
}

// pluginCacheDir makes CODEX_HOME a temporary folder and returns an
// installed plugin's folder inside its plugin cache, holding a palace of its
// own (the plugin's copy of clued).
func pluginCacheDir(t *testing.T) string {
	t.Helper()
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	dir := filepath.Join(codexHome, "plugins", "cache", "clued", "clued", "1.2.50")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	seedPlan(t, dir, "Plan of the plugin copy")
	return dir
}

func TestMCPInsideACodexPluginCacheRefusesCallsWithoutMeta(t *testing.T) {
	sessionEnv(t, nil)
	cache := pluginCacheDir(t)
	repo := t.TempDir()
	seedPlan(t, repo, "Plan of the session")
	startIn(t, cache)
	rc, cs, ctx := startStdioCommand(t, "mcp", "--no-session-tools")

	names := toolNames(t, ctx, cs)
	if !contains(names, "plan_list") || !contains(names, "story_create") {
		t.Errorf("tools = %v, want the plan and story tools", names)
	}
	text, isErr := callText(t, ctx, cs, "plan_list", nil, map[string]any{})
	if !isErr || !strings.Contains(text, "Codex plugin cache") || !strings.Contains(text, "~/.codex/config.toml") || strings.Contains(text, "Plan of the plugin copy") {
		t.Errorf("plan_list without _meta (error %v): %s, want the refusal", isErr, text)
	}
	text, isErr = callText(t, ctx, cs, "plan_list", codexMeta(t, repo), map[string]any{})
	if isErr || !strings.Contains(text, "Plan of the session") || strings.Contains(text, "Plan of the plugin copy") {
		t.Errorf("plan_list with _meta (error %v): %s, want the session's plans", isErr, text)
	}
	text, isErr = callText(t, ctx, cs, "watch", nil, map[string]any{"timeoutSeconds": 0.1})
	if !isErr || !strings.Contains(text, "Codex plugin cache") {
		t.Errorf("watch inside the plugin cache (error %v): %s, want the refusal", isErr, text)
	}
	res, err := cs.ListResources(ctx, nil)
	if err == nil && len(res.Resources) > 0 {
		t.Errorf("resources = %+v, want none from the plugin's copy", res.Resources)
	}
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
}

func TestSessionMCPUsesTheMetaDirectory(t *testing.T) {
	sessionEnv(t, nil)
	a, b := t.TempDir(), t.TempDir()
	startIn(t, a)
	rc, cs, ctx := startStdioCommand(t, "session", "--config", filepath.Join(t.TempDir(), "none.json"), "mcp")

	caps := cs.InitializeResult().Capabilities
	if _, ok := caps.Experimental[mcprepo.SandboxStateCapability]; !ok || caps.Tools == nil || caps.Logging == nil {
		t.Errorf("capabilities = %+v, want experimental codex/sandbox-state, tools and logging", caps)
	}
	args := map[string]any{"no_store": true, "no_docs": true, "no_snapshot": true}
	text, isErr := callText(t, ctx, cs, "prime_context", codexMeta(t, b), args)
	if isErr || !strings.Contains(text, "cwd: "+b+"\n") {
		t.Errorf("prime_context with _meta naming B (error %v): %s, want B primed", isErr, text)
	}
	text, isErr = callText(t, ctx, cs, "prime_context", nil, args)
	if isErr || !strings.Contains(text, "cwd: "+a+"\n") {
		t.Errorf("prime_context without _meta (error %v): %s, want A, the server's directory", isErr, text)
	}
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
}

func TestSessionMCPInsideACodexPluginCache(t *testing.T) {
	sessionEnv(t, seedSessions(t))
	cache := pluginCacheDir(t)
	repo := t.TempDir()
	startIn(t, cache)
	rc, cs, ctx := startStdioCommand(t, "session", "--config", filepath.Join(t.TempDir(), "none.json"), "mcp")

	for _, call := range []struct {
		name string
		args map[string]any
	}{
		{"prime_context", map[string]any{"no_store": true, "no_snapshot": true}},
		{"list_context_templates", map[string]any{}},
		{"remember", map[string]any{"text": "a note"}},
	} {
		text, isErr := callText(t, ctx, cs, call.name, nil, call.args)
		if !isErr || !strings.Contains(text, "Codex plugin cache") {
			t.Errorf("%s without _meta (error %v): %s, want the refusal", call.name, isErr, text)
		}
	}
	if text, isErr := callText(t, ctx, cs, "list_context_templates", codexMeta(t, repo), map[string]any{}); isErr {
		t.Errorf("list_context_templates with _meta: %s", text)
	}
	// Tools over the account's store do not depend on the repository.
	if text, isErr := callText(t, ctx, cs, "find_sessions", nil, map[string]any{}); isErr || !strings.Contains(text, `"s1"`) {
		t.Errorf("find_sessions inside the plugin cache (error %v): %s, want the seeded sessions", isErr, text)
	}
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
}

// gitOrigin makes dir a git repository with origin, without changing
// directory.
func gitOrigin(t *testing.T, dir, origin string) {
	t.Helper()
	if _, err := osexec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", origin}} {
		if out, err := osexec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func TestMCPRemoteProjectComesFromTheMetaDirectory(t *testing.T) {
	clearServerEnv(t)
	clearClientEnv(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	tokens, raw, _ := tokenFile(t, "laptop", "*")
	srv := startServer(t, serverRunOptions{Addr: "127.0.0.1:0", Tokens: tokens, Version: "e2e"}, nil)
	clientConfig(t, home, srv.url(""), raw)
	noMongo(t)

	a, b := t.TempDir(), t.TempDir()
	gitOrigin(t, a, "git@github.com:acme/alpha.git")
	gitOrigin(t, b, "git@github.com:acme/beta.git")
	startIn(t, a)
	rc, cs, ctx := startStdioCommand(t, "mcp", "--no-session-tools")

	var input map[string]any
	_ = json.Unmarshal([]byte(inlinePlan), &input)
	text, isErr := callText(t, ctx, cs, "plan_create", codexMeta(t, b), map[string]any{"input": input})
	if isErr || strings.Contains(text, `"warning"`) {
		t.Fatalf("plan_create with _meta naming B: %s", text)
	}
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
	if ids := serverPlanIDs(t, srv, raw, "github.com__acme__beta"); len(ids) != 1 {
		t.Errorf("plans on the server under B's project = %v, want the created one", ids)
	}
	if ids := serverPlanIDs(t, srv, raw, "github.com__acme__alpha"); len(ids) != 0 {
		t.Errorf("plans on the server under A's project = %v, want none", ids)
	}
	if got := planFiles(t, filepath.Join(b, "docs", "plans")); len(got) != 1 {
		t.Errorf("B's plans = %v, want the created one", got)
	}
}

// Two repositories under one ancestor mind-palace.config.yaml (discovery
// walks up to it from both) share the config but not the clued server
// project: a call through _meta to B must not reuse A's palace, the bound
// one of a server started in A, nor one opened for A.
func TestMCPSharedAncestorConfigKeepsProjectsApart(t *testing.T) {
	clearServerEnv(t)
	clearClientEnv(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	tokens, raw, _ := tokenFile(t, "laptop", "*")
	srv := startServer(t, serverRunOptions{Addr: "127.0.0.1:0", Tokens: tokens, Version: "e2e"}, nil)
	clientConfig(t, home, srv.url(""), raw)
	noMongo(t)

	work := filepath.Join(home, "work")
	a, b, c := filepath.Join(work, "alpha"), filepath.Join(work, "beta"), filepath.Join(work, "gamma")
	for _, d := range []string{a, b, c} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(work, "mind-palace.config.yaml"), []byte("plans:\n  dir: docs/plans\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitOrigin(t, a, "git@github.com:acme/alpha.git")
	gitOrigin(t, b, "git@github.com:acme/beta.git")
	gitOrigin(t, c, "git@github.com:acme/gamma.git")
	startIn(t, a)
	rc, cs, ctx := startStdioCommand(t, "mcp", "--no-session-tools")

	var input map[string]any
	_ = json.Unmarshal([]byte(inlinePlan), &input)
	create := func(meta map[string]any, what string) {
		t.Helper()
		if text, isErr := callText(t, ctx, cs, "plan_create", meta, map[string]any{"input": input}); isErr || strings.Contains(text, `"warning"`) {
			t.Fatalf("plan_create %s: %s", what, text)
		}
	}
	create(nil, "without _meta (A)")
	create(codexMeta(t, b), "through _meta to B")
	create(codexMeta(t, c), "through _meta to C")
	create(codexMeta(t, b), "through _meta to B again")
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
	for project, want := range map[string]int{"github.com__acme__alpha": 1, "github.com__acme__beta": 2, "github.com__acme__gamma": 1} {
		if ids := serverPlanIDs(t, srv, raw, project); len(ids) != want {
			t.Errorf("plans on the server under %s = %v, want %d", project, ids, want)
		}
	}
	// The shared config names one plans folder, next to it, for all three.
	if got := planFiles(t, filepath.Join(work, "docs", "plans")); len(got) != 4 {
		t.Errorf("plans in the shared config's folder = %v, want 4", got)
	}
}
