package plugin_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const portableSchemaURL = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"

// The Codex facts these tests encode were observed with codex-cli 0.179.0
// and are recorded in session/agents/codex/testdata/README.md ("Plugin
// packaging" and "Environment facts").

// TestManifestVersionsAgree checks that the manifests the release job bumps
// together name one version: the Claude Code and portable plugin manifests
// and the Claude Code marketplace, plus the Codex marketplace when an entry
// of it carries a version.
func TestManifestVersionsAgree(t *testing.T) {
	root := repoRoot(t)
	want := pluginVersion(t)
	var portable struct {
		Version string `json:"version"`
	}
	readJSON(t, filepath.Join(root, "plugin.json"), &portable)
	if portable.Version != want {
		t.Errorf("plugin.json version = %q, .claude-plugin/plugin.json = %q", portable.Version, want)
	}
	type marketplace struct {
		Plugins []struct {
			Name    string  `json:"name"`
			Version *string `json:"version"`
		} `json:"plugins"`
	}
	var claude marketplace
	readJSON(t, filepath.Join(root, ".claude-plugin", "marketplace.json"), &claude)
	if len(claude.Plugins) == 0 {
		t.Fatal(".claude-plugin/marketplace.json lists no plugin")
	}
	for _, p := range claude.Plugins {
		if p.Version == nil || *p.Version != want {
			t.Errorf(".claude-plugin/marketplace.json pins %s at %v, want %q", p.Name, p.Version, want)
		}
	}
	// Codex's marketplace entry has no version field (an extra field only
	// feeds a fallback manifest; Codex reads the version from plugin.json),
	// so the Codex marketplace carries none; one added later must agree.
	var codex marketplace
	readJSON(t, filepath.Join(root, ".agents", "plugins", "marketplace.json"), &codex)
	for _, p := range codex.Plugins {
		if p.Version != nil && *p.Version != want {
			t.Errorf(".agents/plugins/marketplace.json pins %s at %q, want %q", p.Name, *p.Version, want)
		}
	}
}

// TestPortableManifest checks the root plugin.json against the
// agent-plugins.org schema (a copy in testdata, fetched from
// https://agent-plugins.org/schemas/1.0.0/plugin.schema.json on 2026-12-21,
// so the test needs no network) and the rules clued adds for Codex.
//
// The root plugin.json must exist: without it Codex treats the plugin as a
// legacy one (.claude-plugin/plugin.json) and discovers Claude Code's
// hooks/hooks.json by default. With it, Codex loads hooks only when
// extensions.com.openai.hooks names them; clued sets it to an explicit
// empty list so Codex never loads Claude Code's hooks from this plugin
// (Codex hooks are installed into ~/.codex/hooks.json instead).
func TestPortableManifest(t *testing.T) {
	root := repoRoot(t)
	if _, err := os.Stat(filepath.Join(root, "plugin.json")); err != nil {
		t.Fatalf("root plugin.json is missing (%v): without it Codex reads .claude-plugin/plugin.json as a legacy plugin and loads hooks/hooks.json", err)
	}
	var doc map[string]any
	readJSON(t, filepath.Join(root, "plugin.json"), &doc)

	raw := loadSchema(t, "agent-plugins-plugin.schema.json")
	// The name pattern uses a lookahead that Go's RE2 cannot compile; it is
	// replaced by the two checks below (no "--", no "..") plus the rest of
	// the pattern, which RE2 can run.
	props := raw.(map[string]any)["properties"].(map[string]any)
	props["name"].(map[string]any)["pattern"] = "^[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?$"
	if name, _ := doc["name"].(string); strings.Contains(name, "--") || strings.Contains(name, "..") {
		t.Errorf("plugin.json name %q contains -- or ..", name)
	}
	validate(t, portableSchemaURL, raw, doc, "plugin.json")
	if doc["$schema"] != portableSchemaURL || doc["name"] != "clued" {
		t.Errorf("plugin.json $schema/name = %v / %v", doc["$schema"], doc["name"])
	}
	ext, _ := doc["extensions"].(map[string]any)
	openai, ok := ext["com.openai"].(map[string]any)
	if !ok {
		t.Fatal("plugin.json has no extensions.com.openai")
	}
	hooks, has := openai["hooks"]
	if !has {
		t.Error("extensions.com.openai.hooks is missing: set it to [] so Codex never loads Claude Code's hooks/hooks.json from this plugin")
	} else if list, isList := hooks.([]any); !isList || len(list) != 0 {
		t.Errorf("extensions.com.openai.hooks = %#v, want [] (Codex hooks live in ~/.codex/hooks.json, never in the plugin)", hooks)
	}
	// Codex reads no other plugin manifest while the root one exists, but a
	// .codex-plugin/plugin.json would be a second place a hooks declaration
	// could hide.
	if _, err := os.Stat(filepath.Join(root, ".codex-plugin", "plugin.json")); err == nil {
		t.Error(".codex-plugin/plugin.json exists; the root plugin.json's extensions.com.openai is the only Codex manifest")
	}
}

// TestNoPortableMCP keeps the root mcp.json out for now: Codex starts a
// plugin's MCP servers in the plugin's cache folder
// (~/.codex/plugins/cache/<marketplace>/<plugin>/<version>) and tells them
// nothing about the session (no working directory, no MCP roots), so the
// plan, story, prime and code tools would act on the plugin's own copy of
// clued, not the user's repository. Codex users register the servers in
// ~/.codex/config.toml, where they start in the session's working
// directory (docs/agents.md). mcp.json returns with story 0263-xg5, which makes
// the servers work from the plugin folder.
func TestNoPortableMCP(t *testing.T) {
	if _, err := os.Stat(filepath.Join(repoRoot(t), "mcp.json")); err == nil {
		t.Error("root mcp.json exists: Codex would start the MCP servers in the plugin cache with no session working directory, so plan/story/prime/code tools would act on the plugin's copy; it returns with story 0263-xg5")
	}
}

// TestCodexMarketplace checks the Codex marketplace
// (.agents/plugins/marketplace.json, the first layout Codex looks for when
// a marketplace is added): it names the plugin clued with a local source at
// the repository root, which holds the root plugin.json.
func TestCodexMarketplace(t *testing.T) {
	root := repoRoot(t)
	var market struct {
		Name    string `json:"name"`
		Plugins []struct {
			Name   string          `json:"name"`
			Source json.RawMessage `json:"source"`
		} `json:"plugins"`
	}
	readJSON(t, filepath.Join(root, ".agents", "plugins", "marketplace.json"), &market)
	if market.Name != "clued" {
		t.Errorf(".agents/plugins/marketplace.json name = %q, want clued", market.Name)
	}
	if len(market.Plugins) != 1 || market.Plugins[0].Name != "clued" {
		t.Fatalf(".agents/plugins/marketplace.json plugins = %+v, want one plugin named clued", market.Plugins)
	}
	var src struct {
		Source string `json:"source"`
		Path   string `json:"path"`
	}
	if err := json.Unmarshal(market.Plugins[0].Source, &src); err != nil || src.Source != "local" || (src.Path != "./" && src.Path != ".") {
		t.Errorf(".agents/plugins/marketplace.json source = %s, want {\"source\": \"local\", \"path\": \"./\"}", market.Plugins[0].Source)
	}
}

func loadSchema(t *testing.T, file string) any {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	raw, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func validate(t *testing.T, url string, schema, doc any, what string) {
	t.Helper()
	c := jsonschema.NewCompiler()
	if err := c.AddResource(url, schema); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile(url)
	if err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(doc); err != nil {
		t.Errorf("%s does not validate: %v", what, err)
	}
}
