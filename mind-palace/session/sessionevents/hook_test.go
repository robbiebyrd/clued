package sessionevents

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

func hookEv(name string, extra map[string]any) session.Doc {
	d := session.Doc{
		"hook_event_name": name, "session_id": sid, "account_id": acct,
		"created_at": t0,
	}
	for k, v := range extra {
		d[k] = v
	}
	return d
}

func TestHookEventPublished(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, hookEv("PreToolUse", map[string]any{
		"tool_name": "Bash", "tool_use_id": "toolu_1",
		"tool_input": map[string]any{"command": "ls"},
	}))
	got := r.rec.all()
	if len(got) != 1 || got[0].Type != "cloud.clued.hook.pre_tool_use" {
		t.Fatalf("got %v", r.rec.types())
	}
	e := got[0]
	if e.Payload != events.TierFull || e.Topic != "hook" || e.Project != slug || e.Session != sid {
		t.Errorf("envelope %+v", e)
	}
	d := data(t, e)
	if _, ok := d["account_id"]; ok {
		t.Error("account_id leaked into the data")
	}
	if d["hook_event_name"] != "PreToolUse" || d["tool_name"] != "Bash" {
		t.Errorf("data %v", d)
	}
	r.rec.validateAll(t)
}

func TestOversizeHookIsPreview(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	big := strings.Repeat("x", 20<<10)
	r.hook(t, hookEv("PreToolUse", map[string]any{
		"tool_name": "Write", "tool_use_id": "toolu_2",
		"tool_input": map[string]any{"content": big},
	}))
	got := r.rec.all()
	if len(got) != 1 {
		t.Fatalf("got %v", r.rec.types())
	}
	e := got[0]
	if e.Payload != events.TierPreview {
		t.Fatalf("tier %s", e.Payload)
	}
	d := data(t, e)
	ex, _ := d["excerpt"].(string)
	if len([]rune(ex)) != 512 {
		t.Errorf("excerpt length %d", len([]rune(ex)))
	}
	if d["hook_event_name"] != "PreToolUse" || d["tool_name"] != "Write" || d["tool_use_id"] != "toolu_2" || d["created_at"] == nil {
		t.Errorf("preview %v", d)
	}
	ae, _ := d["agent_event"].(map[string]any)
	aeTool, _ := ae["tool"].(map[string]any)
	if ae["kind"] != "tool.pre" || aeTool["name"] != "Write" {
		t.Errorf("agent_event preview = %v", d["agent_event"])
	}
	f, _ := d["fetch"].(map[string]any)
	mcp, _ := f["mcp"].(map[string]any)
	args, _ := mcp["args"].(map[string]any)
	if mcp["tool"] != "get_activities" || args["session_id"] != sid {
		t.Errorf("fetch %v", d["fetch"])
	}
	r.rec.validateAll(t)
}

func TestOversizePromptExcerpt(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, hookEv("UserPromptSubmit", map[string]any{"prompt": strings.Repeat("p", 20<<10)}))
	d := data(t, r.rec.all()[0])
	if ex, _ := d["excerpt"].(string); !strings.HasPrefix(ex, `"ppp`) || len([]rune(ex)) != 512 {
		t.Errorf("excerpt %q", ex)
	}
}

func TestUnknownHookIsOther(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, hookEv("BrandNewThing", nil))
	got := r.rec.all()
	if len(got) != 1 || got[0].Type != "cloud.clued.hook.other" {
		t.Fatalf("got %v", r.rec.types())
	}
	if data(t, got[0])["hook_event_name"] != "BrandNewThing" {
		t.Errorf("data %v", data(t, got[0]))
	}
	r.rec.validateAll(t)
}

func TestSyntheticNamesNotHook(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, stateEv(acct, "", "working", t0))
	for _, ty := range r.rec.types() {
		if strings.HasPrefix(ty, "hook.") {
			t.Errorf("synthetic event published as %s", ty)
		}
	}
	for _, n := range []string{session.ModelChangedEventName, session.LimitsEventName, session.MemoryEventName, "ContextCollected"} {
		r.hook(t, hookEv(n, nil))
	}
	for _, ty := range r.rec.types() {
		if strings.HasPrefix(ty, "hook.") {
			t.Errorf("synthetic event published as %s", ty)
		}
	}
}

func TestHookWithoutAccountPublishesNothing(t *testing.T) {
	r := newRig(t)
	d := hookEv("Stop", nil)
	delete(d, "account_id")
	r.hook(t, d)
	if len(r.rec.all()) != 0 {
		t.Errorf("published %v", r.rec.types())
	}
}

func TestSnake(t *testing.T) {
	for in, want := range map[string]string{
		"UserPromptSubmit": "user_prompt_submit", "PreToolUse": "pre_tool_use",
		"Stop": "stop", "MCPServerStart": "mcp_server_start", "Setup2Go": "setup2_go",
	} {
		if got := snake(in); got != want {
			t.Errorf("snake(%q) = %q, want %q", in, got, want)
		}
	}
}

// Every event registered in hooks/hooks.json has a catalogue type.
func TestEveryRegisteredHookHasType(t *testing.T) {
	raw, err := os.ReadFile("../../../hooks/hooks.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Hooks map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &f); err != nil || len(f.Hooks) == 0 {
		t.Fatalf("hooks.json: %v (%d events)", err, len(f.Hooks))
	}
	for name := range f.Hooks {
		typ := events.TypePrefix + "hook." + snake(name)
		ti, ok := events.Lookup(typ)
		if !ok || ti.Topic != events.TopicHook || !ti.HighVolume {
			t.Errorf("%s: no high-volume hook type %s", name, typ)
		}
		if hookType(name) != typ {
			t.Errorf("hookType(%s) = %s", name, hookType(name))
		}
	}
}

func TestOversizeToolNameStaysBounded(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	big := strings.Repeat("n", 20<<10)
	r.hook(t, hookEv("PreToolUse", map[string]any{
		"tool_name": big, "tool_use_id": big, "tool_input": map[string]any{"c": big},
		"created_at": map[string]any{"x": big},
	}))
	e := r.rec.all()[0]
	if len(e.Data) > events.MaxFullBytes || e.Payload != events.TierPreview {
		t.Fatalf("tier %s, %d bytes", e.Payload, len(e.Data))
	}
	d := data(t, e)
	if n, _ := d["tool_name"].(string); len([]rune(n)) > 256 {
		t.Errorf("tool_name %d runes", len([]rune(n)))
	}
	r.rec.validateAll(t)
}

func TestPreviewExcerptEmptyWithoutInput(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, hookEv("Notification", map[string]any{"message": strings.Repeat("m", 20<<10)}))
	if ex := data(t, r.rec.all()[0])["excerpt"]; ex != "" {
		t.Errorf("excerpt %q", ex)
	}
}

func TestOversizeCodexHookPreviewCarriesTheNeutralKindAndTool(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, hookEv("PostToolUse", map[string]any{
		"clued_agent": "codex", "tool_name": "apply_patch", "tool_use_id": "exec-1",
		"tool_input": map[string]any{"command": "*** Begin Patch\n*** Add File: a.txt\n+" + strings.Repeat("x", 20<<10) + "\n*** End Patch"},
	}))
	got := r.rec.all()
	if len(got) != 1 || got[0].Payload != events.TierPreview {
		t.Fatalf("got %v", r.rec.types())
	}
	ae, _ := data(t, got[0])["agent_event"].(map[string]any)
	aeTool, _ := ae["tool"].(map[string]any)
	if ae["kind"] != "tool.post" || aeTool["name"] != "apply_patch" {
		t.Errorf("agent_event preview = %v", ae)
	}
	r.rec.validateAll(t)
}

// The preview reads the projection the document carries (agentstore.Wrap
// is outermost, so it is there) and decodes the payload only without one.
func TestOversizeHookPreviewReadsTheStoredProjection(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, hookEv("PreToolUse", map[string]any{
		"tool_name": "Write", "tool_use_id": "toolu_p",
		"tool_input":  map[string]any{"content": strings.Repeat("x", 20<<10)},
		"agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.post", "tool": map[string]any{"name": "Projected", "kind": "file"}},
	}))
	got := r.rec.all()
	if len(got) != 1 || got[0].Payload != events.TierPreview {
		t.Fatalf("got %v", r.rec.types())
	}
	ae, _ := data(t, got[0])["agent_event"].(map[string]any)
	aeTool, _ := ae["tool"].(map[string]any)
	if ae["kind"] != "tool.post" || aeTool["name"] != "Projected" {
		t.Errorf("agent_event preview = %v, want the stored projection's kind and tool", ae)
	}
	r.rec.validateAll(t)
}
