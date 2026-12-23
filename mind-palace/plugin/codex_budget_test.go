package plugin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Codex's limits on the MCP tools of agent plugins, from codex-cli 0.179.0
// (openai/codex tag rust-v0.179.0).
const (
	// MAX_AGENT_PLUGIN_MCP_SPEC_BYTES, codex-rs/core/src/mcp_tool_exposure.rs:
	// a tool whose spec is larger is hidden.
	codexToolSpecMax = 8_000
	// MAX_AGENT_PLUGIN_MCP_TOTAL_BYTES, codex-rs/core/src/mcp_tool_exposure.rs:
	// the specs of every installed plugin's tools together; tools past it
	// are hidden.
	codexTotalMax = 64_000
	// MAX_AGENT_PLUGIN_MCP_NAMESPACE_DESCRIPTION_BYTES,
	// codex-rs/core/src/tools/handlers/mcp.rs: the server's instructions,
	// repeated in every tool's spec, are cut to this many bytes.
	codexNamespaceDescriptionMax = 1_000
	// MAX_MCP_TOOL_DESCRIPTION_BYTES, codex-rs/tools/src/mcp_tool.rs: a
	// tool's description (with the plugin note) is cut to this many bytes.
	codexToolDescriptionMax = 1_000
	// cluedCodexBudget is clued's share of codexTotalMax: it leaves 8,000
	// bytes for the tools of other plugins.
	cluedCodexBudget = 56_000
)

// codexSpec is a tool as Codex 0.179.0 puts it in front of the model:
// ToolSpec::Namespace with one function tool (create_tool_spec,
// codex-rs/core/src/tools/handlers/mcp.rs), serialized with serde_json.
type codexSpec struct {
	Type        string              `json:"type"`
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Tools       []codexFunctionTool `json:"tools"`
}

type codexFunctionTool struct {
	Type        string `json:"type"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Strict      bool   `json:"strict"`
	Parameters  any    `json:"parameters"`
}

// takeBytes is codex_utils_string::take_bytes_at_char_boundary: the longest
// prefix of s of at most n bytes that ends on a rune boundary.
func takeBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// codexNamespace is the callable namespace of a server key:
// mcp__<key, every byte outside [A-Za-z0-9_] as _>__.
func codexNamespace(server string) string {
	return "mcp__" + regexp.MustCompile(`[^A-Za-z0-9_]`).ReplaceAllString(server, "_") + "__"
}

// codexToolDescription is the description with the plugin note
// (add_plugin_provenance_to_tool, codex-rs/codex-mcp/src/rmcp_client.rs),
// cut to codexToolDescriptionMax (parse_agent_plugin_mcp_tool).
func codexToolDescription(description string) string {
	note := "This tool is part of plugin `clued`."
	d := strings.TrimSpace(description)
	switch {
	case d == "":
		d = note
	case strings.ContainsAny(d[len(d)-1:], ".!?"):
		d += " " + note
	default:
		d += ". " + note
	}
	return takeBytes(d, codexToolDescriptionMax)
}

// codexSpecBytes is model_spec_bytes of one tool: serde_json::to_vec of its
// spec. The parameters are the raw input schema with "properties" added
// when absent; Codex sends its parsed form of it
// (parse_external_tool_input_schema), which keeps only the keywords it
// knows, so the raw schema over-approximates it.
func codexSpecBytes(t *testing.T, server, instructions string, tool *mcp.Tool) int {
	t.Helper()
	params := map[string]any{}
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		t.Fatalf("%s: input schema is not an object: %v", tool.Name, err)
	}
	if params["properties"] == nil {
		params["properties"] = map[string]any{}
	}
	spec := codexSpec{
		Type:        "namespace",
		Name:        codexNamespace(server),
		Description: strings.TrimSpace(takeBytes(instructions, codexNamespaceDescriptionMax)),
		Tools: []codexFunctionTool{{
			Type:        "function",
			Name:        tool.Name,
			Description: codexToolDescription(tool.Description),
			Parameters:  params,
		}},
	}
	// serde_json writes <, > and & as they are.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(spec); err != nil {
		t.Fatal(err)
	}
	return len(bytes.TrimRight(buf.Bytes(), "\n"))
}

// listedServer is what one server of mcp.json offers: its instructions and
// tools.
type listedServer struct {
	instructions string
	tools        []*mcp.Tool
}

// listServer starts a server of the Codex manifest as Codex does (its
// command and args, run from the plugin's copy in the plugin cache) and
// lists its instructions and tools.
func listServer(t *testing.T, command string, args []string, dir string, env []string) listedServer {
	t.Helper()
	if !filepath.IsAbs(command) {
		command = filepath.Join(repoRoot(t), command)
	}
	cmd := exec.Command(command, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stderr = os.Stderr
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "codex-budget", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("%s %v: %v", command, args, err)
	}
	defer cs.Close()
	out := listedServer{instructions: cs.InitializeResult().Instructions}
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			t.Fatalf("%s %v: tools/list: %v", command, args, err)
		}
		out.tools = append(out.tools, tool)
	}
	return out
}

// TestCodexPluginToolBudget: both MCP servers of the Codex plugin, started
// as mcp.json starts them inside Codex's plugin cache, fit Codex's cap on
// agent-plugin tools: every tool's spec is at most codexToolSpecMax bytes
// and all of them together at most cluedCodexBudget. Over the cap Codex
// hides tools without a word. The servers are counted in local and in
// remote mode (the code tools are listed in remote mode only), the larger
// of the two.
func TestCodexPluginToolBudget(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.MCPServers) == 0 {
		t.Fatal("mcp.json names no server")
	}
	names := make([]string, 0, len(manifest.MCPServers))
	for name := range manifest.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)

	modes := map[string]string{"local": "", "remote": "http://127.0.0.1:" + closedPort(t)}
	total := 0
	for _, name := range names {
		server := manifest.MCPServers[name]
		best, bestMode := 0, ""
		var bestSizes map[string]int
		var bestTools int
		for _, mode := range []string{"local", "remote"} {
			home := remoteHome(t, modes[mode], "codex-budget-token")
			cache := filepath.Join(home, ".codex", "plugins", "cache", "clued", "clued", "1.0.0")
			if err := os.MkdirAll(cache, 0o700); err != nil {
				t.Fatal(err)
			}
			listed := listServer(t, server.Command, server.Args, cache, remoteEnv(t, home, closedPort(t)))
			sizes := map[string]int{}
			sum := 0
			for _, tool := range listed.tools {
				n := codexSpecBytes(t, name, listed.instructions, tool)
				sizes[tool.Name] = n
				sum += n
				if n > codexToolSpecMax {
					t.Errorf("%s (%s mode): tool %s is %d bytes in Codex's spec, over %d: Codex hides it", name, mode, tool.Name, n, codexToolSpecMax)
				}
			}
			t.Logf("%s, %s mode: %d tools, %d bytes (instructions %d bytes)", name, mode, len(listed.tools), sum, len(listed.instructions))
			if name == "clued" && mode == "remote" && sizes["code_search"] == 0 {
				t.Errorf("clued lists no code tools in remote mode inside the plugin cache, so the count leaves them out")
			}
			if sum > best {
				best, bestMode, bestSizes, bestTools = sum, mode, sizes, len(listed.tools)
			}
		}
		if bestTools == 0 {
			t.Errorf("%s lists no tools", name)
		}
		t.Logf("%s counted in %s mode: %d tools, %d bytes; largest: %s", name, bestMode, bestTools, best, largest(bestSizes, 5))
		total += best
	}
	t.Logf("all servers: %d bytes (budget %d of Codex's %d)", total, cluedCodexBudget, codexTotalMax)
	if total > cluedCodexBudget {
		t.Errorf("the plugin's MCP tools take %d bytes of Codex's agent-plugin tool cap, over clued's budget of %d (Codex hides the tools past %d): shorten tool descriptions, parameter descriptions or server instructions", total, cluedCodexBudget, codexTotalMax)
	}
}

// largest names the n largest tools of sizes with their bytes.
func largest(sizes map[string]int, n int) string {
	names := make([]string, 0, len(sizes))
	for name := range sizes {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if sizes[names[i]] != sizes[names[j]] {
			return sizes[names[i]] > sizes[names[j]]
		}
		return names[i] < names[j]
	})
	if len(names) > n {
		names = names[:n]
	}
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = fmt.Sprintf("%s %d", name, sizes[name])
	}
	return strings.Join(parts, ", ")
}
