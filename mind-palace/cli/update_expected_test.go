package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// updatedOf is the updated in the front matter of a document's file.
func updatedOf(t *testing.T, doc string) string {
	t.Helper()
	_, rest, ok := strings.Cut(doc, "\nupdated: ")
	if !ok {
		t.Fatalf("no updated in:\n%s", doc)
	}
	line, _, _ := strings.Cut(rest, "\n")
	return strings.Trim(line, `"'`)
}

func TestCLIUpdateExpectedUpdated(t *testing.T) {
	for _, kind := range []string{"plan", "story"} {
		t.Run(kind, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "plans")
			docs, input := dir, "create-impl.json"
			if kind == "story" {
				docs, input = filepath.Join(dir, "..", "stories"), "create-story.json"
			}
			r := exec(t, dir, kind, "create", "--input", filepath.Join("..", "testdata", input))
			if r.code != 0 {
				t.Fatalf("create: %+v", r)
			}
			id := result(t, r)["frontMatter"].(map[string]any)["id"].(string)
			first := planFile(t, docs)
			body := filepath.Join(t.TempDir(), "body.md")
			if err := os.WriteFile(body, []byte(first+"\nMore.\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if r := exec(t, dir, kind, "update", id, "--content", body, "--expected-updated", updatedOf(t, first)); r.code != 0 {
				t.Fatalf("the current updated: %+v", r)
			}
			second := planFile(t, docs)
			if !strings.Contains(second, "\nMore.\n") {
				t.Errorf("not updated:\n%s", second)
			}
			r = exec(t, dir, kind, "update", id, "--content", body, "--expected-updated", updatedOf(t, first))
			if out := r.stdout + r.stderr; r.code != 9 || !strings.Contains(out, "Conflict") || !strings.Contains(out, updatedOf(t, second)) {
				t.Errorf("an older updated: %+v", r)
			}
			// An empty value, as an unset shell variable gives, is not no value.
			if r := exec(t, dir, kind, "update", id, "--content", body, "--expected-updated="); r.code != 2 {
				t.Errorf("an empty updated: %+v", r)
			}
			if planFile(t, docs) != second {
				t.Error("a refused update changed the file")
			}
			if r := exec(t, dir, kind, "update", id, "--content", body); r.code != 0 {
				t.Errorf("without the flag: %+v", r)
			}
		})
	}
}

func TestMCPUpdateExpectedUpdated(t *testing.T) {
	sessionEnv(t, nil)
	dir := t.TempDir()
	plans := filepath.Join(dir, "plans")
	if r := exec(t, plans, "plan", "create", "--input", filepath.Join("..", "testdata", "create-impl.json")); r.code != 0 {
		t.Fatalf("create: %+v", r)
	}
	files, _ := filepath.Glob(filepath.Join(plans, "*.md"))
	id := filepath.Base(files[0])[:8]
	first := planFile(t, plans)
	rc, cs, ctx := startStdioCommand(t, "--plans-dir", plans, "--stories-dir", filepath.Join(dir, "stories"), "mcp", "--no-session-tools")
	update := func(args map[string]any) (bool, string) {
		t.Helper()
		args["plan"], args["content"] = id, first
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "plan_update", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		for _, c := range res.Content {
			if c, ok := c.(*mcp.TextContent); ok {
				text.WriteString(c.Text)
			}
		}
		return res.IsError, text.String()
	}
	if failed, text := update(map[string]any{"expectedUpdated": updatedOf(t, first)}); failed {
		t.Fatalf("the current updated: %s", text)
	}
	second := planFile(t, plans)
	failed, text := update(map[string]any{"expectedUpdated": updatedOf(t, first)})
	if !failed || !strings.Contains(text, "Conflict") || !strings.Contains(text, updatedOf(t, second)) {
		t.Errorf("an older updated: error %v, %s", failed, text)
	}
	if failed, text := update(map[string]any{"expectedUpdated": ""}); !failed || !strings.Contains(text, "BadRequest") {
		t.Errorf("an empty updated: error %v, %s", failed, text)
	}
	if planFile(t, plans) != second {
		t.Error("a refused update changed the file")
	}
	if failed, text := update(map[string]any{}); failed {
		t.Errorf("without the parameter: %s", text)
	}
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
}
