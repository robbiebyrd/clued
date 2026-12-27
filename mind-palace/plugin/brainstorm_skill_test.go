package plugin_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The clued-brainstorm skill is prose over two things that change without
// it: the plan schema, which decides when a design is complete, and the
// tools and commands it tells the model to call. These tests tie it to both.

func brainstormSkill(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "skills", "clued-brainstorm", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// backquoted matches the inline code spans of a line.
var backquoted = regexp.MustCompile("`([^`\n]+)`")

// tableRows returns the cells of the body rows of the Markdown table in section.
func tableRows(t *testing.T, section string) [][]string {
	t.Helper()
	var rows [][]string
	for l := range strings.SplitSeq(section, "\n") {
		if !strings.HasPrefix(l, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(l, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		rows = append(rows, cells)
	}
	if len(rows) < 3 {
		t.Fatalf("no table with rows in %q", section)
	}
	return rows[2:] // the heading and the line under it
}

// planBodySchema is what the checklist is compared with: the summary and
// design definitions, and the design parts a dsgn plan requires.
type planBodySchema struct {
	summary, design map[string]any
	requiredDesign  []any
}

func readPlanBodySchema(t *testing.T) planBodySchema {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "mind-palace", "schema", "plan.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(b, &schema); err != nil {
		t.Fatal(err)
	}
	// at walks objects by key; nil when a key is missing.
	at := func(v any, keys ...string) any {
		for _, k := range keys {
			m, _ := v.(map[string]any)
			v = m[k]
		}
		return v
	}
	var out planBodySchema
	out.summary, _ = at(schema, "$defs", "body", "properties", "summary").(map[string]any)
	out.design, _ = at(schema, "$defs", "design").(map[string]any)
	conditions, _ := schema["allOf"].([]any)
	for _, c := range conditions {
		if at(c, "if", "properties", "frontMatter", "properties", "type", "const") == "dsgn" {
			out.requiredDesign, _ = at(c, "then", "properties", "body", "properties", "design", "required").([]any)
		}
	}
	if out.summary == nil || out.design == nil || len(out.requiredDesign) == 0 {
		t.Fatal("plan.schema.json no longer holds the summary, the design or what a dsgn plan requires where this test reads them")
	}
	return out
}

// field returns the definition the dotted path names ("summary.goal",
// "scope.outOfScope"; without "summary." it is a part of the design), nil
// when there is none.
func (s planBodySchema) field(path string) map[string]any {
	def := s.design
	if rest, ok := strings.CutPrefix(path, "summary."); ok {
		def, path = s.summary, rest
	}
	for name := range strings.SplitSeq(path, ".") {
		props, _ := def["properties"].(map[string]any)
		def, _ = props[name].(map[string]any)
	}
	return def
}

// required lists the paths a dsgn plan must fill, down to the required
// properties of a required object (scope needs scope.outOfScope).
func (s planBodySchema) required() []string {
	var out []string
	var add func(prefix string, names any)
	add = func(prefix string, names any) {
		list, _ := names.([]any)
		for _, n := range list {
			path := prefix + n.(string)
			if nested := s.field(path)["required"]; nested != nil {
				add(path+".", nested)
				continue
			}
			out = append(out, path)
		}
	}
	add("summary.", s.summary["required"])
	add("", s.requiredDesign)
	return out
}

// TestBrainstormChecklistCoversTheDesignSchema: every part a dsgn plan
// requires has a required row in the skill's checklist, and every field the
// checklist names exists.
func TestBrainstormChecklistCoversTheDesignSchema(t *testing.T) {
	schema := readPlanBodySchema(t)
	needed := map[string]bool{}
	for _, row := range tableRows(t, skillSection(t, brainstormSkill(t), "Checklist")) {
		if len(row) != 3 {
			t.Errorf("checklist row %q has %d cells, want topic, field and required", row, len(row))
			continue
		}
		fields := backquoted.FindAllStringSubmatch(row[1], -1)
		if len(fields) == 0 {
			t.Errorf("checklist topic %q names no schema field", row[0])
		}
		for _, f := range fields {
			if schema.field(f[1]) == nil {
				t.Errorf("checklist topic %q names %s, which the plan schema does not have", row[0], f[1])
			}
			if strings.HasPrefix(row[2], "yes") {
				needed[f[1]] = true
			}
		}
	}
	for _, path := range schema.required() {
		if !needed[path] {
			t.Errorf("a dsgn plan requires %s, and no required row of the checklist names it", path)
		}
	}
}

// pluginTools are the tools of the plugin's MCP servers by name, started as
// mcp.json starts them, in local and in remote mode: the code tools are
// served in remote mode only (see TestCodexPluginToolBudget).
func pluginTools(t *testing.T) map[string]*mcp.Tool {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "mcp.json"))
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
	tools := map[string]*mcp.Tool{}
	for _, serverURL := range []string{"", "http://127.0.0.1:" + closedPort(t)} {
		home := remoteHome(t, serverURL, "brainstorm-token")
		cache := filepath.Join(home, ".codex", "plugins", "cache", "clued", "clued", "1.0.0")
		if err := os.MkdirAll(cache, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, server := range manifest.MCPServers {
			for _, tool := range listServer(t, server.Command, server.Args, cache, remoteEnv(t, home, closedPort(t))).tools {
				tools[tool.Name] = tool
			}
		}
	}
	return tools
}

// addProperties adds the property names of a JSON Schema, at any depth.
func addProperties(v any, names map[string]bool) {
	switch v := v.(type) {
	case map[string]any:
		if props, ok := v["properties"].(map[string]any); ok {
			for name := range props {
				names[name] = true
			}
		}
		for _, child := range v {
			addProperties(child, names)
		}
	case []any:
		for _, child := range v {
			addProperties(child, names)
		}
	}
}

// toolLike is the shape of the plugin's tool names (plan_setType,
// search_memory); a parameter (git_origin) can have it too.
var toolLike = regexp.MustCompile(`^[a-z]+(_[a-zA-Z]+)+$`)

// TestBrainstormNamesRealTools: every backquoted name in the skill that looks
// like a tool is one the plugin serves, or a parameter of one. A plan_* or
// story_* name is always a tool.
func TestBrainstormNamesRealTools(t *testing.T) {
	skill := brainstormSkill(t)
	tools := pluginTools(t)
	params := map[string]bool{}
	for _, tool := range tools {
		addProperties(tool.InputSchema, params)
	}
	named := map[string]bool{}
	for _, m := range backquoted.FindAllStringSubmatch(skill, -1) {
		name := m[1]
		if !toolLike.MatchString(name) || named[name] {
			continue
		}
		named[name] = true
		document := strings.HasPrefix(name, "plan_") || strings.HasPrefix(name, "story_")
		if tools[name] == nil && (document || !params[name]) {
			t.Errorf("the skill names %s, which neither MCP server of the plugin serves", name)
		}
	}
	for _, name := range []string{"plan_list", "plan_create", "plan_update", "plan_validate", "plan_setType", "session_links"} {
		if !named[name] {
			t.Errorf("the skill does not name %s", name)
		}
	}
}

var (
	plainWords = regexp.MustCompile(`^[a-z0-9-]+( [a-z0-9][a-z0-9-]*)*`)
	usageLine  = regexp.MustCompile(`(?m)^  mind-palace ([a-z][a-z-]*(?: [a-z][a-z-]*)*)`)
	longFlag   = regexp.MustCompile(`--[a-z-]+`)
)

// TestBrainstormFallbacksAreRealCommands: every tool the skill names has a
// row in the Fallbacks table, and each command there exists with its flags.
func TestBrainstormFallbacksAreRealCommands(t *testing.T) {
	skill := brainstormSkill(t)
	tools := pluginTools(t)
	covered := map[string]bool{}
	env := remoteEnv(t, remoteHome(t, "", ""), closedPort(t))
	for _, row := range tableRows(t, skillSection(t, skill, "Fallbacks")) {
		for _, m := range backquoted.FindAllStringSubmatch(row[0], -1) {
			covered[m[1]] = true
		}
		for _, m := range backquoted.FindAllStringSubmatch(row[1], -1) {
			words := strings.Fields(plainWords.FindString(m[1]))
			cmd := exec.Command(filepath.Join(binaryDir(t), "mind-palace"), append(words, "--help")...)
			cmd.Env = env
			out, err := cmd.CombinedOutput()
			help := string(out)
			// An unknown subcommand prints the help of its group; words
			// after a command's own name are its arguments.
			usage := usageLine.FindStringSubmatch(help)
			if err != nil || usage == nil || strings.Contains(help, "Available Commands:") ||
				!strings.HasPrefix(strings.Join(words, " ")+" ", usage[1]+" ") {
				t.Errorf("fallback %q is not a command (%v)", m[1], err)
				continue
			}
			for _, f := range longFlag.FindAllString(m[1], -1) {
				if !strings.Contains(help, " "+f+" ") {
					t.Errorf("fallback %q: no flag %s", m[1], f)
				}
			}
		}
	}
	for _, m := range backquoted.FindAllStringSubmatch(skill, -1) {
		if tools[m[1]] != nil && !covered[m[1]] {
			covered[m[1]] = true
			t.Errorf("the skill names %s, which has no row under Fallbacks", m[1])
		}
	}
}
