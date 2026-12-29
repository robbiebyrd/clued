package links

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

func documents(found []Link) string {
	var out []string
	for _, l := range found {
		out = append(out, l.Kind+" "+l.ID+"/"+l.Source)
	}
	return strings.Join(out, ", ")
}

func TestEventFindsStoriesAndPlans(t *testing.T) {
	prompt := func(s string) *agenthook.Event {
		return &agenthook.Event{Kind: agenthook.KindPromptSubmitted, Prompt: s}
	}
	call := func(tool agenthook.Tool) *agenthook.Event {
		return &agenthook.Event{Kind: agenthook.KindToolPost, Tool: &tool}
	}
	shell := func(command, output string) *agenthook.Event {
		return call(agenthook.Tool{Name: "Bash", Kind: agenthook.ToolShell, Command: command, Output: raw(map[string]any{"stdout": output})})
	}
	mcp := func(name string, in, out any) *agenthook.Event {
		return call(agenthook.Tool{Name: "mcp__mind-palace__" + name, Kind: agenthook.ToolMCP,
			MCP: &agenthook.MCPCall{Server: "mind-palace", Tool: name}, Input: raw(in), Output: raw(out)})
	}
	file := func(kind agenthook.ToolKind, op agenthook.FileOpKind, path string) *agenthook.Event {
		return call(agenthook.Tool{Kind: kind, Files: []agenthook.FileOp{{Path: path, Op: op}}})
	}
	const made = `{"ok":true,"result":{"kind":"story","path":"0012-new-feat-x.md","frontMatter":{"id":"0012-new","links":{"stories":[["0003-old","depends"]]}}}}`
	content := map[string]any{"content": []any{map[string]any{"type": "text", "text": made}}}

	for name, c := range map[string]struct {
		ev   *agenthook.Event
		want string
	}{
		"a prompt by the word":         {prompt("Implement plan 0066-rn3, then Story `0321-lz8`."), "plan 0066-rn3/prompt, story 0321-lz8/prompt"},
		"a prompt by the file":         {prompt("see docs/stories/archive/0321-lz8-feat-x.md and @docs/plans/0066-rn3-dsgn-y.md"), "story 0321-lz8/prompt, plan 0066-rn3/prompt"},
		"a prompt, the kind not known": {prompt("0066-rn3 and call 555-1234-567"), ""},
		"a prompt with a date":         {prompt("the plan 2026-12-28 and story 2026-123-4"), ""},
		"a private prompt":             {prompt("<private>story 0001-abc</private> story 0002-abc"), "story 0002-abc/prompt"},
		"a tool that changes":          {mcp("story_setStatus", map[string]any{"story": "0321-lz8", "status": "complete"}, content), "story 0321-lz8/tool"},
		"a tool given a file":          {mcp("plan_update", map[string]any{"document": "docs/plans/0066-rn3-dsgn-y.md"}, nil), "plan 0066-rn3/tool"},
		"a tool given a short id":      {mcp("plan_update", map[string]any{"plan": "66-rn3"}, nil), "plan 0066-rn3/tool"},
		"a tool that links two":        {mcp("story_addPlanLink", map[string]any{"story": "0321-lz8", "target": "0066-rn3"}, nil), "story 0321-lz8/tool"},
		"a tool that creates":          {mcp("story_create", map[string]any{"input": map[string]any{}}, content), "story 0012-new/tool"},
		"a tool that reads":            {mcp("plan_get", map[string]any{"plan": "0066-rn3"}, nil), ""},
		"a tool that lists":            {mcp("story_list", map[string]any{"plan": "0066-rn3"}, content), ""},
		"a tool that deletes":          {mcp("story_delete", map[string]any{"story": "0321-lz8"}, nil), ""},
		"a template":                   {mcp("plan_updateTemplate", map[string]any{"document": "0066-rn3"}, nil), ""},
		"another server's tool":        {mcp("story_update", map[string]any{"story": "SC-1234"}, nil), ""},
		"a command":                    {shell("cd /w && mind-palace --compact story set-status 0321-lz8 complete; ls", ""), "story 0321-lz8/command"},
		"a command of the shim":        {shell(`"$CLAUDE_PLUGIN_ROOT/scripts/clued" plan link-story 0066-rn3 0321-lz8 included`, ""), "plan 0066-rn3/command"},
		"two commands":                 {shell("mind-palace story claim 0001-abc && mind-palace plan set-status 0002-abc ready", ""), "story 0001-abc/command, plan 0002-abc/command"},
		"a command that creates":       {shell("mind-palace story create --input x.json", made), "story 0012-new/command"},
		"a command that reads":         {shell("mind-palace story get 0321-lz8", made), ""},
		"a file edited":                {file(agenthook.ToolFileEdit, agenthook.OpEdit, "/w/docs/stories/0321-lz8-feat-x.md"), "story 0321-lz8/tool"},
		"a file on Windows":            {file(agenthook.ToolFileWrite, agenthook.OpWrite, `C:\w\docs\plans\0066-rn3-dsgn-y.md`), "plan 0066-rn3/tool"},
		"a file read":                  {file(agenthook.ToolFileRead, agenthook.OpRead, "/w/docs/stories/0321-lz8-feat-x.md"), ""},
		"another file edited":          {file(agenthook.ToolFileEdit, agenthook.OpEdit, "/w/src/0321-lz8-x.md"), ""},
	} {
		got := (&Scanner{}).Event(c.ev)
		if documents(got) != c.want {
			t.Errorf("%s: %q, want %q", name, documents(got), c.want)
		}
		if fields := Fields(got, time.Now()); fields != nil {
			if err := Check(fields[session.LinksField]); err != nil {
				t.Errorf("%s: the server refuses it: %v", name, err)
			}
		}
	}
}

func TestParseStoriesAndPlans(t *testing.T) {
	for _, c := range [][3]string{
		{"0321-lz8", "story", "story 0321-lz8/user"},
		{"66-RN3", "plan", "plan 0066-rn3/user"},
		{"docs/plans/0066-rn3-dsgn-y.md", "", "plan 0066-rn3/user"},
	} {
		l, err := Parse(c[0], c[1], "")
		if err != nil || documents([]Link{l}) != c[2] {
			t.Errorf("Parse(%q, %q) = %+v, %v", c[0], c[1], l, err)
		}
	}
	for _, c := range [][2]string{
		{"0321-lz8", ""}, {"0321-lz8", "ticket"}, {"docs/plans/0066-rn3-dsgn-y.md", "story"},
		{"ACME-1", "story"}, {"https://github.com/o/r/pull/7", "plan"},
	} {
		if l, err := Parse(c[0], c[1], ""); err == nil {
			t.Errorf("Parse(%q, %q) = %+v, want an error", c[0], c[1], l)
		}
	}
}

// Many stories leave room for the tickets, and the other way round.
func TestCapped(t *testing.T) {
	story, ticket := Link{Kind: KindStory}, Link{Kind: KindTicket}
	got := Capped([]Link{story, story, story, ticket, story, ticket}, 2, func(l Link) Link { return l })
	if !slices.Equal(got, []Link{story, story, ticket, ticket}) {
		t.Errorf("capped = %+v", got)
	}
}
