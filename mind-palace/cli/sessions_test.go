package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testSessionID = "352f2a42-91c8-4af2-a448-4a4af0bcfac6"

// planFile returns the text of the one plan file under dir.
func planFile(t *testing.T, dir string) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "*.md"))
	if len(files) != 1 {
		t.Fatalf("plan files: %v", files)
	}
	b, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCLIStampsSessionFromEnv(t *testing.T) {
	t.Setenv(sessionIDEnv, testSessionID)
	dir := filepath.Join(t.TempDir(), "plans")
	wd, _ := os.Getwd()
	r := exec(t, dir, "plan", "create", "--input", filepath.Join(wd, "..", "testdata", "create-impl.json"))
	if r.code != 0 {
		t.Fatalf("create: %+v", r)
	}
	id := result(t, r)["frontMatter"].(map[string]any)["id"].(string)
	if r := exec(t, dir, "plan", "set-status", id, "in_progress"); r.code != 0 {
		t.Fatalf("set-status: %+v", r)
	}
	doc := planFile(t, dir)
	if strings.Count(doc, testSessionID) != 1 || !strings.Contains(doc, "sessions:\n  - "+testSessionID) {
		t.Errorf("the session is not stamped once:\n%s", doc)
	}
}

func TestCLIWithoutSessionEnv(t *testing.T) {
	t.Setenv(sessionIDEnv, "")
	dir := filepath.Join(t.TempDir(), "plans")
	wd, _ := os.Getwd()
	if r := exec(t, dir, "plan", "create", "--input", filepath.Join(wd, "..", "testdata", "create-impl.json")); r.code != 0 {
		t.Fatalf("create: %+v", r)
	}
	if doc := planFile(t, dir); strings.Contains(doc, "sessions:") {
		t.Errorf("stamped without a session:\n%s", doc)
	}
}

func TestMCPStampsSessionFromEnv(t *testing.T) {
	sessionEnv(t, nil)
	t.Setenv(sessionIDEnv, testSessionID)
	dir := t.TempDir()
	rc, cs, ctx := startStdioCommand(t, "--plans-dir", filepath.Join(dir, "plans"), "--stories-dir", filepath.Join(dir, "stories"), "mcp", "--no-session-tools")
	wd, _ := os.Getwd()
	in, err := os.ReadFile(filepath.Join(wd, "..", "testdata", "create-impl.json"))
	if err != nil {
		t.Fatal(err)
	}
	var input map[string]any
	if err := json.Unmarshal(in, &input); err != nil {
		t.Fatal(err)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "plan_create", Arguments: map[string]any{"input": input}})
	if err != nil || res.IsError {
		t.Fatalf("plan_create: %v %+v", err, res)
	}
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
	if doc := planFile(t, filepath.Join(dir, "plans")); !strings.Contains(doc, testSessionID) {
		t.Errorf("the MCP write is not stamped:\n%s", doc)
	}
}

// serve is a long-running server for many clients: the session that
// happened to start it must not be credited with their writes.
func TestServeNeverStamps(t *testing.T) {
	sessionEnv(t, nil)
	t.Setenv(sessionIDEnv, testSessionID)
	dir := t.TempDir()
	rc := startCommand(t, "--plans-dir", filepath.Join(dir, "plans"), "--stories-dir", filepath.Join(dir, "stories"),
		"serve", "--addr", "127.0.0.1:0", "--no-ws", "--no-session-tools")
	var addr string
	waitFor(t, "serve to listen", func() bool {
		_, rest, ok := strings.Cut(rc.stderr.String(), "listening on http://")
		addr, _, _ = strings.Cut(rest, " ")
		return ok && strings.Contains(rest, " ")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: "http://" + addr + "/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	in, err := os.ReadFile(filepath.Join(wd, "..", "testdata", "create-impl.json"))
	if err != nil {
		t.Fatal(err)
	}
	var input map[string]any
	if err := json.Unmarshal(in, &input); err != nil {
		t.Fatal(err)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "plan_create", Arguments: map[string]any{"input": input}})
	if err != nil || res.IsError {
		t.Fatalf("plan_create: %v %+v", err, res)
	}
	_ = cs.Close()
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d", code)
	}
	if doc := planFile(t, filepath.Join(dir, "plans")); strings.Contains(doc, "sessions:") {
		t.Errorf("serve stamped a write:\n%s", doc)
	}
}
