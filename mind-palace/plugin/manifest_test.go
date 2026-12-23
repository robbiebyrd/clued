package plugin_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const (
	portableSchemaURL = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"
	portableMCPURL    = "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json"
)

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

// TestPortableMCP checks the root mcp.json Codex reads for an Agent Plugins
// plugin: it validates against the agent-plugins.org MCP schema (a copy in
// testdata, fetched from https://agent-plugins.org/schemas/1.0.0/mcp.schema.json
// on 2026-12-22), every stdio command is anchored to the plugin root (a
// `./` path, which Codex resolves against the plugin root and never the
// session's working directory, or a bare name looked up on PATH), and it
// names the same servers with the same arguments as Claude Code's .mcp.json.
// Codex starts the servers in the plugin cache; they choose the repository
// of each tool call from the _meta Codex sends (package mcprepo, story
// 0263-xg5).
func TestPortableMCP(t *testing.T) {
	root := repoRoot(t)
	var doc map[string]any
	readJSON(t, filepath.Join(root, "mcp.json"), &doc)
	validate(t, portableMCPURL, loadSchema(t, "agent-plugins-mcp.schema.json"), doc, "mcp.json")

	var portable struct {
		Schema     string `json:"$schema"`
		MCPServers map[string]struct {
			Type    string   `json:"type"`
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	readJSON(t, filepath.Join(root, "mcp.json"), &portable)
	if portable.Schema != portableMCPURL {
		t.Errorf("mcp.json $schema = %q, want %q (Codex rejects the whole file without it)", portable.Schema, portableMCPURL)
	}
	for name, s := range portable.MCPServers {
		if s.Type != "stdio" {
			t.Errorf("mcp.json server %s: type = %q, want stdio", name, s.Type)
		}
		if !anchoredCommand(s.Command) {
			t.Errorf("mcp.json server %s: command %q must be a ./ path inside the plugin or a bare name (never absolute, never ${…}, never relative without ./)", name, s.Command)
		}
		if strings.HasPrefix(s.Command, "./") {
			if fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(s.Command))); err != nil || fi.Mode()&0o111 == 0 {
				t.Errorf("mcp.json server %s: command %s is not an executable file in the plugin (%v)", name, s.Command, err)
			}
		}
	}

	var claude map[string]struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	readJSON(t, filepath.Join(root, ".mcp.json"), &claude)
	if got, want := keys(portable.MCPServers), keys(claude); !reflect.DeepEqual(got, want) {
		t.Fatalf("mcp.json servers = %v, .mcp.json servers = %v", got, want)
	}
	for name, c := range claude {
		p := portable.MCPServers[name]
		if !reflect.DeepEqual(p.Args, c.Args) {
			t.Errorf("server %s: mcp.json args %q, .mcp.json args %q", name, p.Args, c.Args)
		}
		if strings.TrimPrefix(p.Command, "./") != strings.TrimPrefix(c.Command, "${CLAUDE_PLUGIN_ROOT}/") {
			t.Errorf("server %s: mcp.json runs %q, .mcp.json runs %q", name, p.Command, c.Command)
		}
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

// anchoredCommand reports whether an Agent Plugins stdio command is one
// Codex resolves without the session's working directory: a `./` path that
// stays inside the plugin, or a bare executable name.
func anchoredCommand(cmd string) bool {
	if cmd == "" || strings.Contains(cmd, "$") || strings.Contains(cmd, `\`) {
		return false
	}
	if rest, ok := strings.CutPrefix(cmd, "./"); ok {
		return rest != "" && filepath.IsLocal(rest)
	}
	return !strings.Contains(cmd, "/")
}

func TestAnchoredCommand(t *testing.T) {
	for cmd, want := range map[string]bool{
		"./scripts/clued":                     true,
		"mind-palace":                         true,
		"scripts/clued":                       false,
		"/usr/bin/clued":                      false,
		"${PLUGIN_ROOT}/scripts/clued":        false,
		"${CLAUDE_PLUGIN_ROOT}/scripts/clued": false,
		"./../outside":                        false,
		"./":                                  false,
		"":                                    false,
	} {
		if got := anchoredCommand(cmd); got != want {
			t.Errorf("anchoredCommand(%q) = %v, want %v", cmd, got, want)
		}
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

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
