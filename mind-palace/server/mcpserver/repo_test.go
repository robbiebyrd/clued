package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/mcprepo"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

// Without Repo (the HTTPS endpoint, Multi) nothing changes: no
// experimental capability, every call on the bound palace.
func TestNoRepoKeepsTheCapabilities(t *testing.T) {
	sess, _, _ := connect(t, "")
	caps := sess.InitializeResult().Capabilities
	if caps.Experimental != nil || caps.Tools == nil || caps.Resources == nil || caps.Logging == nil {
		t.Errorf("capabilities = %+v, want tools, resources and logging, no experimental", caps)
	}
}

func TestRepoAdvertisesSandboxStateAndRoutesCalls(t *testing.T) {
	other, err := service.NewPalace(config.Default(), memstore.New(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Plans().Create(context.Background(), json.RawMessage(`{"frontMatter":{"title":"Other palace","type":"drft","priority":"1"},"body":{"summary":{"goal":"g","problem":"p"},"design":{}}}`), ""); err != nil {
		t.Fatalf("seed: %v", err)
	}
	refusal := errors.New("refused for the test")
	sess, _, _ := connectWith(t, &Options{
		Repo: &mcprepo.Resolver{},
		PalaceFor: func(ctx context.Context) (*service.Palace, error) {
			res, ok := mcprepo.FromContext(ctx)
			if !ok {
				t.Error("no mcprepo result in the call's context")
			}
			if res.Source == mcprepo.SourceSandboxCwd {
				return other, nil
			}
			return nil, &mcprepo.RefusedError{Dir: res.Dir}
		},
		Unbound: refusal,
	})
	caps := sess.InitializeResult().Capabilities
	if _, ok := caps.Experimental[mcprepo.SandboxStateCapability]; !ok || caps.Tools == nil || caps.Logging == nil {
		t.Errorf("capabilities = %+v, want codex/sandbox-state, tools and logging", caps)
	}
	if caps.Resources != nil {
		t.Errorf("resources advertised for an unbound palace: %+v", caps.Resources)
	}
	res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "plan_list", Arguments: map[string]any{}})
	if err != nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "Codex plugin cache") {
		t.Errorf("plan_list without meta: %v %+v, want the refusal", err, res)
	}
	dir := t.TempDir()
	res, err = sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "plan_list", Arguments: map[string]any{},
		Meta: mcp.Meta{mcprepo.SandboxStateCapability: map[string]any{"sandboxCwd": "file://" + dir}}})
	if err != nil || res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "Other palace") {
		t.Errorf("plan_list with meta: %v %+v, want the other palace's plans", err, res)
	}
	res, err = sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "watch", Arguments: map[string]any{"timeoutSeconds": 0.1}})
	if err != nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, refusal.Error()) {
		t.Errorf("watch on an unbound server: %v %+v, want the Unbound error", err, res)
	}
}
