package enrichers

import (
	"context"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// trackedFiles runs file-tracker-v2 on a stored Claude Code PreToolUse
// document and returns its entries.
func trackedFiles(t *testing.T, tool string, input map[string]any) []map[string]any {
	t.Helper()
	return filesOf(t, FileTrackerV2, session.Doc{"hook_event_name": "PreToolUse", "session_id": "s", "tool_name": tool, "tool_input": input})
}

// filesOf runs an enricher that returns {"files": [...]} and returns the
// entries, checking each is the map shape a stored document decodes to.
func filesOf(t *testing.T, e session.Enricher, doc session.Doc) []map[string]any {
	t.Helper()
	if !e.Matches(doc) {
		t.Fatalf("%s does not match %v", e.Name, doc)
	}
	got, err := e.Enrich(context.Background(), doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	list, ok := got.(map[string]any)["files"].([]any)
	if !ok {
		t.Fatalf("files is not []any: %#v", got)
	}
	out := make([]map[string]any, len(list))
	for i, item := range list {
		out[i] = item.(map[string]any)
	}
	return out
}

func expectArtifact(t *testing.T, path, want string) {
	t.Helper()
	files := trackedFiles(t, "Read", map[string]any{"file_path": path})
	if len(files) != 1 || files[0]["artifact_type"] != want {
		t.Errorf("%s: got %v, want %q", path, files, want)
	}
}

func expectNoArtifact(t *testing.T, path string) {
	t.Helper()
	files := trackedFiles(t, "Read", map[string]any{"file_path": path})
	if len(files) != 1 || files[0]["artifact_type"] != nil {
		t.Errorf("%s: got %v, want null", path, files)
	}
}

func TestFileTrackerV2NameAndCollection(t *testing.T) {
	if FileTrackerV2.Name != "file-tracker-v2" || FileTrackerV2.Collection != "hook_events" || !FileTrackerV2.Enabled {
		t.Errorf("unexpected metadata: %+v", FileTrackerV2)
	}
}

func TestFileTrackerV2MatchesPreToolUseWithFiles(t *testing.T) {
	for _, tool := range []string{"Read", "Edit", "Write", "Glob", "LS"} {
		doc := session.Doc{"hook_event_name": "PreToolUse", "tool_name": tool, "tool_input": map[string]any{"file_path": "/a.go", "path": "/a"}}
		if !FileTrackerV2.Matches(doc) {
			t.Errorf("%s should match", tool)
		}
	}
	for name, doc := range map[string]session.Doc{
		"bash":          {"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}},
		"post":          {"hook_event_name": "PostToolUse", "tool_name": "Read", "tool_input": map[string]any{"file_path": "/a.go"}},
		"no path":       {"hook_event_name": "PreToolUse", "tool_name": "Glob", "tool_input": map[string]any{"pattern": "**/*.ts"}},
		"empty":         {},
		"clued record":  {"hook_event_name": "LimitsSampled", "tool_name": "Read", "tool_input": map[string]any{"file_path": "/a.go"}},
		"unknown agent": {"hook_event_name": "PreToolUse", "clued_agent": "nope", "tool_name": "Read", "tool_input": map[string]any{"file_path": "/a.go"}},
	} {
		if FileTrackerV2.Matches(doc) {
			t.Errorf("%s should not match", name)
		}
	}
}

func TestFileTrackerV2ClaudeCodeTools(t *testing.T) {
	for _, c := range []struct {
		tool, op, path, language string
		input                    map[string]any
	}{
		{"Read", "read", "/src/app.ts", "typescript", map[string]any{"file_path": "/src/app.ts"}},
		{"Write", "write", "/src/util.py", "python", map[string]any{"file_path": "/src/util.py", "content": "x"}},
		{"Edit", "edit", "/src/main.go", "go", map[string]any{"file_path": "/src/main.go", "old_string": "a", "new_string": "b"}},
		{"MultiEdit", "edit", "/src/main.go", "go", map[string]any{"file_path": "/src/main.go", "edits": []any{map[string]any{"old_string": "a", "new_string": "b"}}}},
		{"LS", "list", "/src/app.ts", "typescript", map[string]any{"path": "/src/app.ts"}},
		{"Glob", "list", "/src", "", map[string]any{"path": "/src"}},
	} {
		files := trackedFiles(t, c.tool, c.input)
		if len(files) != 1 || files[0]["file_path"] != c.path || files[0]["op"] != c.op {
			t.Errorf("%s: got %v", c.tool, files)
			continue
		}
		var want any
		if c.language != "" {
			want = c.language
		}
		if files[0]["language"] != want {
			t.Errorf("%s: language %v, want %v", c.tool, files[0]["language"], want)
		}
	}
}

func TestFileTrackerV2FilePathWinsOverPath(t *testing.T) {
	files := trackedFiles(t, "Glob", map[string]any{"file_path": "/a.go", "path": "/b.py"})
	if len(files) != 1 || files[0]["file_path"] != "/a.go" {
		t.Errorf("got %v", files)
	}
}

func TestFileTrackerV2CodexPatchNamesEachFile(t *testing.T) {
	doc := session.Doc{
		"hook_event_name": "PreToolUse", "clued_agent": "codex", "session_id": "s", "turn_id": "t", "tool_use_id": "c1", "tool_name": "apply_patch",
		"tool_input": map[string]any{"command": "*** Begin Patch\n*** Update File: calc.py\n@@\n def add(a, b):\n+    return a\n*** Add File: hello.txt\n+hello\n*** Delete File: notes.txt\n*** End Patch"},
	}
	files := filesOf(t, FileTrackerV2, doc)
	want := []struct{ path, op string }{{"calc.py", "edit"}, {"hello.txt", "write"}, {"notes.txt", "delete"}}
	if len(files) != len(want) {
		t.Fatalf("got %v", files)
	}
	for i, w := range want {
		if files[i]["file_path"] != w.path || files[i]["op"] != w.op {
			t.Errorf("file %d: got %v, want %v", i, files[i], w)
		}
	}
	if files[0]["language"] != "python" || files[1]["artifact_type"] != nil {
		t.Errorf("language or artifact: %v", files)
	}
}

func TestFileTrackerV2NeverReadsTheStoredProjection(t *testing.T) {
	doc := session.Doc{
		"hook_event_name": "PreToolUse", "session_id": "s", "tool_name": "Read", "tool_input": map[string]any{"file_path": "/a.go"},
		"agent_event": map[string]any{"v": 1, "kind": "other"},
	}
	if files := filesOf(t, FileTrackerV2, doc); len(files) != 1 || files[0]["file_path"] != "/a.go" {
		t.Errorf("got %v", files)
	}
}

func TestFileTrackerV2EmptyArtifactAndLanguageAreNull(t *testing.T) {
	files := trackedFiles(t, "Read", map[string]any{"file_path": "/data/export.parquet"})
	if len(files) != 1 || files[0]["language"] != nil || files[0]["artifact_type"] != nil {
		t.Errorf("got %v", files)
	}
}

func TestFileTrackerV2ArtifactTypeTestWinsByPathPattern(t *testing.T) {
	expectArtifact(t, "test/foo.test.ts", "test")
}

func TestFileTrackerV2ArtifactTypeSpecWinsByPathSegment(t *testing.T) {
	expectArtifact(t, "docs/specs/my-design.md", "spec")
}

func TestFileTrackerV2ArtifactTypePlanWinsByPathSegmentOverDesignKeyword(t *testing.T) {
	expectArtifact(t, "docs/plans/api-design.md", "plan")
}

func TestFileTrackerV2ArtifactTypePlanWinsByFilenameKeyword(t *testing.T) {
	expectArtifact(t, "docs/plans/2026-01-01-roadmap.md", "plan")
}

func TestFileTrackerV2ArtifactTypeDocForPlainMarkdown(t *testing.T) {
	expectArtifact(t, "README.md", "doc")
}

func TestFileTrackerV2ArtifactTypeConfigForJSON(t *testing.T) {
	expectArtifact(t, "tsconfig.json", "config")
}

func TestFileTrackerV2ArtifactTypeCodeOutsideTestSpecPlan(t *testing.T) {
	expectArtifact(t, "src/daemon.ts", "code")
}

func TestFileTrackerV2ArtifactTypeNullForUnknownExtension(t *testing.T) {
	expectNoArtifact(t, "data/export.parquet")
}

func TestFileTrackerV2NoPathFieldsDoesNotMatch(t *testing.T) {
	if FileTrackerV2.Matches(session.Doc{"hook_event_name": "PreToolUse", "tool_name": "LS", "tool_input": map[string]any{}}) {
		t.Error("an LS without a path names no file")
	}
}

func TestFileTrackerV2DirectoryContextPriority(t *testing.T) {
	expectArtifact(t, "/repo/tests/plan.md", "test")
	expectArtifact(t, "/repo/test/spec.ts", "test")
	expectArtifact(t, "/repo/specs/plan.md", "spec")
	expectArtifact(t, "/repo/plan/readme.md", "plan")
	expectArtifact(t, "/repo/tests/specs/x.go", "test")
	expectArtifact(t, "/repo/specs/plans/x.go", "spec")
}

func TestFileTrackerV2FilenamePatternPriority(t *testing.T) {
	expectArtifact(t, "src/a.spec.ts", "test")
	expectArtifact(t, "src/plan.test.ts", "test")
	expectArtifact(t, "src/design.ts", "spec")
	expectArtifact(t, "ARCHITECTURE.md", "spec")
	expectArtifact(t, "my-spec.json", "spec")
	expectArtifact(t, "todo.md", "plan")
	expectArtifact(t, "roadmap.yaml", "plan")
	expectArtifact(t, "plan-spec.md", "spec")
}

func TestFileTrackerV2WordBoundariesAreAsciiLikeJavaScript(t *testing.T) {
	expectArtifact(t, "specification.md", "doc")
	expectArtifact(t, "inspector.go", "code")
	expectArtifact(t, "plans.md", "doc")
	expectArtifact(t, "my_plan.md", "doc")
	expectArtifact(t, "my\u00E9plan.md", "plan")
}

func TestFileTrackerV2PathMatchingIsCaseInsensitive(t *testing.T) {
	expectArtifact(t, "/Repo/Tests/Foo.TS", "test")
	expectArtifact(t, "DESIGN.MD", "spec")
	expectArtifact(t, "App.TSX", "code")
}

func TestFileTrackerV2ExtensionClasses(t *testing.T) {
	for _, p := range []string{"a.mdx"} {
		expectArtifact(t, p, "doc")
	}
	for _, p := range []string{"a.yaml", "a.yml", "a.toml", "a.env", "a.json"} {
		expectArtifact(t, p, "config")
	}
	for _, p := range []string{"a.tsx", "a.js", "a.jsx", "a.mjs", "a.cjs", "a.py", "a.rb", "a.go", "a.rs", "a.java", "a.c", "a.cpp", "a.cs", "a.sh", "a.bash", "a.html", "a.css", "a.scss", "a.vue", "a.svelte", "a.sql", "a.graphql"} {
		expectArtifact(t, p, "code")
	}
	expectNoArtifact(t, "Makefile")
	expectNoArtifact(t, "a.sass")
}

func TestFileTrackerV2DotInDirectoryIsNotAnExtension(t *testing.T) {
	expectNoArtifact(t, "dir.json/README")
}
