package plugin_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const portableSchemaURL = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"

// TestManifestVersionsAgree checks that the manifests the release job bumps
// together name one version: the Claude Code and portable plugin manifests
// and the Claude Code marketplace.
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
	var market struct {
		Plugins []struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"plugins"`
	}
	readJSON(t, filepath.Join(root, ".claude-plugin", "marketplace.json"), &market)
	if len(market.Plugins) == 0 {
		t.Fatal(".claude-plugin/marketplace.json lists no plugin")
	}
	for _, p := range market.Plugins {
		if p.Version != want {
			t.Errorf(".claude-plugin/marketplace.json pins %s at %q, want %q", p.Name, p.Version, want)
		}
	}
	// The Codex marketplace carries no version: it points at the plugin root.
	var codex struct {
		Name    string `json:"name"`
		Plugins []struct {
			Name   string `json:"name"`
			Source struct {
				Source string `json:"source"`
				Path   string `json:"path"`
			} `json:"source"`
			Policy struct {
				Installation   string `json:"installation"`
				Authentication string `json:"authentication"`
			} `json:"policy"`
			Category string `json:"category"`
		} `json:"plugins"`
	}
	readJSON(t, filepath.Join(root, ".agents", "plugins", "marketplace.json"), &codex)
	if codex.Name != "clued" || len(codex.Plugins) != 1 {
		t.Fatalf("Codex marketplace = %+v, want one plugin in marketplace clued", codex)
	}
	p := codex.Plugins[0]
	if p.Name != "clued" || p.Source.Source != "local" || p.Source.Path != "./" ||
		p.Policy.Installation != "AVAILABLE" || p.Policy.Authentication != "ON_INSTALL" || p.Category == "" {
		t.Errorf("Codex marketplace plugin = %+v", p)
	}
}

// TestPortableManifest checks the root plugin.json against the
// agent-plugins.org schema (a copy in testdata, fetched from
// https://agent-plugins.org/schemas/1.0.0/plugin.schema.json on 2026-12-21,
// so the test needs no network) and the rules clued adds: Codex's hooks are
// registered by setup, never by the plugin, and there is no root mcp.json.
func TestPortableManifest(t *testing.T) {
	root := repoRoot(t)
	var doc map[string]any
	readJSON(t, filepath.Join(root, "plugin.json"), &doc)

	c := jsonschema.NewCompiler()
	schema, err := os.Open(filepath.Join("testdata", "agent-plugins-plugin.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer schema.Close()
	raw, err := jsonschema.UnmarshalJSON(schema)
	if err != nil {
		t.Fatal(err)
	}
	// The name pattern uses a lookahead that Go's RE2 cannot compile; it is
	// replaced by the two checks below (no "--", no "..") plus the rest of
	// the pattern, which RE2 can run.
	props := raw.(map[string]any)["properties"].(map[string]any)
	props["name"].(map[string]any)["pattern"] = "^[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?$"
	if name, _ := doc["name"].(string); strings.Contains(name, "--") || strings.Contains(name, "..") {
		t.Errorf("plugin.json name %q contains -- or ..", name)
	}
	if err := c.AddResource(portableSchemaURL, raw); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile(portableSchemaURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(doc); err != nil {
		t.Errorf("plugin.json does not validate: %v", err)
	}
	if doc["$schema"] != portableSchemaURL || doc["name"] != "clued" {
		t.Errorf("plugin.json $schema/name = %v / %v", doc["$schema"], doc["name"])
	}
	ext, _ := doc["extensions"].(map[string]any)
	openai, ok := ext["com.openai"].(map[string]any)
	if !ok {
		t.Fatal("plugin.json has no extensions.com.openai")
	}
	if _, has := openai["hooks"]; has {
		t.Error("extensions.com.openai must not carry hooks: setup registers Codex's hooks")
	}
	if _, err := os.Stat(filepath.Join(root, ".codex-plugin", "plugin.json")); err == nil {
		t.Error(".codex-plugin/plugin.json exists; Codex would read it instead of the inline extension")
	}

	// No root mcp.json until Phase 1 (story 0209-tdt) verifies a command
	// form anchored to the plugin root: a command relative to the working
	// directory could run a scripts/clued planted in a cloned repository.
	if _, err := os.Stat(filepath.Join(root, "mcp.json")); err == nil {
		t.Error("root mcp.json exists; add it back only with a verified anchored command (story 0209-tdt)")
	}
}
