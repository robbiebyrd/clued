package links

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

func TestFromURL(t *testing.T) {
	for _, c := range []struct{ url, kind, provider, id, want, title string }{
		{"https://acme.atlassian.net/browse/ACME-123?focusedId=1", "ticket", "jira", "ACME-123", "https://acme.atlassian.net/browse/ACME-123", ""},
		{"https://jira.acme.com/jira/browse/ACME-123", "ticket", "jira", "ACME-123", "https://jira.acme.com/jira/browse/ACME-123", ""},
		{"https://acme.atlassian.net/jira/software/projects/ACME/boards/1?selectedIssue=ACME-9", "ticket", "jira", "ACME-9", "https://acme.atlassian.net/browse/ACME-9", ""},
		{"https://acme.atlassian.net/jira/software/c/projects/ACME/issues/ACME-7", "ticket", "jira", "ACME-7", "https://acme.atlassian.net/jira/software/c/projects/ACME/issues/ACME-7", ""},
		{"https://linear.app/acme/issue/ENG-42/fix-the-login", "ticket", "linear", "ENG-42", "https://linear.app/acme/issue/ENG-42/fix-the-login", "fix the login"},
		{"https://github.com/o/r/pull/7/files#diff-1", "pull_request", "github", "o/r#7", "https://github.com/o/r/pull/7", ""},
		{"https://GitHub.com/o/r/issues/8", "ticket", "github", "o/r#8", "https://github.com/o/r/issues/8", ""},
		{"https://gitlab.acme.com/g/s/r/-/merge_requests/3/diffs", "pull_request", "gitlab", "g/s/r!3", "https://gitlab.acme.com/g/s/r/-/merge_requests/3", ""},
		{"https://gitlab.com/g/r/-/issues/4", "ticket", "gitlab", "g/r#4", "https://gitlab.com/g/r/-/issues/4", ""},
		{"https://bitbucket.org/o/r/pull-requests/5/diff", "pull_request", "bitbucket", "o/r#5", "https://bitbucket.org/o/r/pull-requests/5", ""},
		{"https://acme.atlassian.net/wiki/spaces/ENG/pages/123456/Login+design", "document", "confluence", "", "https://acme.atlassian.net/wiki/spaces/ENG/pages/123456", "Login design"},
		{"https://acme.atlassian.net/wiki/spaces/ENG/pages/123456", "document", "confluence", "", "https://acme.atlassian.net/wiki/spaces/ENG/pages/123456", ""},
		{"https://acme.atlassian.net/wiki/x/AbC1", "document", "confluence", "", "https://acme.atlassian.net/wiki/x/AbC1", ""},
		{"https://wiki.acme.com/pages/viewpage.action?pageId=99&x=y", "document", "confluence", "", "https://wiki.acme.com/pages/viewpage.action?pageId=99", ""},
		{"https://docs.google.com/document/d/1AbC_d-e/edit?tab=t.0#heading", "document", "google-docs", "", "https://docs.google.com/document/d/1AbC_d-e", ""},
		{"https://www.notion.so/acme/Login-design-0123456789abcdef0123456789abcdef?pvs=4", "document", "notion", "", "https://www.notion.so/acme/Login-design-0123456789abcdef0123456789abcdef", "Login design"},
		{"https://www.figma.com/design/AbC123/Login-screen?node-id=1", "design", "figma", "", "https://www.figma.com/design/AbC123/Login-screen", "Login screen"},
	} {
		l, ok := FromURL(c.url)
		if !ok || l.Kind != c.kind || l.Provider != c.provider || l.ID != c.id || l.URL != c.want || l.Title != c.title {
			t.Errorf("%s = %+v, %v", c.url, l, ok)
		}
	}
	for _, s := range []string{
		"https://github.com/o/r", "https://github.com/o/r/pull/new/branch", "https://github.com/o/r/blob/main/a/pull/7",
		"https://acme.com/browse/news", "https://example.com/", "ftp://github.com/o/r/pull/7", "github.com/o/r/pull/7",
		"https://evilatlassian.net/wiki/x/AbC1", "https://notgithub.com/o/r/issues/8",
	} {
		if l, ok := FromURL(s); ok {
			t.Errorf("%s = %+v, want none", s, l)
		}
	}
	if l, _ := FromURL("https://user:secret@github.com/o/r/pull/7"); strings.Contains(l.URL, "secret") {
		t.Errorf("the login is kept: %s", l.URL)
	}
}

func TestParse(t *testing.T) {
	for _, c := range []struct{ ref, kind, title, wantKind, id, url string }{
		{" acme-123 ", "", "", "ticket", "ACME-123", ""},
		{"o/r#7", "", "", "pull_request", "o/r#7", "https://github.com/o/r/pull/7"},
		{"o/r#7", "ticket", "", "ticket", "o/r#7", "https://github.com/o/r/issues/7"},
		{"https://me:pw@runbooks.acme.com/x?a=b", "", "", "link", "", "https://runbooks.acme.com/x?a=b"},
		{"https://runbooks.acme.com/x", "document", "On\ncall", "document", "", "https://runbooks.acme.com/x"},
	} {
		l, err := Parse(c.ref, c.kind, c.title)
		if err != nil || l.Kind != c.wantKind || l.ID != c.id || l.URL != c.url || l.Source != SourceUser {
			t.Errorf("Parse(%q) = %+v, %v", c.ref, l, err)
		}
		if c.title != "" && l.Title != "On call" {
			t.Errorf("title = %q", l.Title)
		}
	}
	for _, c := range [][2]string{{"", ""}, {"some words", ""}, {"javascript:alert(1)", ""}, {"#7", ""}, {"ACME-1", "epic"}} {
		if l, err := Parse(c[0], c[1], ""); err == nil {
			t.Errorf("Parse(%q, %q) = %+v, want an error", c[0], c[1], l)
		}
	}
}

func names(found []Link) string {
	var out []string
	for _, l := range found {
		name := l.ID
		if name == "" {
			name = l.URL
		}
		out = append(out, name+"/"+l.Source)
	}
	return strings.Join(out, " ")
}

func raw(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

func TestEvent(t *testing.T) {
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
		return call(agenthook.Tool{Name: "mcp__x__" + name, Kind: agenthook.ToolMCP, MCP: &agenthook.MCPCall{Server: "x", Tool: name}, Input: raw(in), Output: raw(out)})
	}
	for name, c := range map[string]struct {
		ev   *agenthook.Event
		want string
	}{
		"a prompt":                 {prompt("Fix ACME-123, see (https://github.com/o/r/pull/7)."), "o/r#7/prompt ACME-123/prompt"},
		"a ticket named both ways": {prompt("ACME-1: https://a.atlassian.net/browse/ACME-1"), "ACME-1/prompt"},
		"other names":              {prompt("UTF-8, SHA-256, GPT-4.1, ISO-8601-1, CVE-2024-1234, x-ACME-1, ACME-1a, claude-ACME-2, ACME-0"), ""},
		"private":                  {prompt("<private>ACME-5</private> ACME-6"), "ACME-6/prompt"},
		"a branch":                 {shell("git checkout -b feature/ACME-9-login", ""), "ACME-9/command"},
		"a commit in a folder":     {shell(`git -C /w commit -m "ACME-9: x"`, ""), "ACME-9/command"},
		"a search":                 {shell("grep -rn ACME-9 .", "ACME-10"), ""},
		"a made pull request":      {shell("gh pr create --fill", "https://github.com/o/r/pull/8\n"), "o/r#8/command"},
		"a listed pull request":    {shell("gh pr list", "https://github.com/o/r/pull/8\n"), ""},
		"a fetch":                  {call(agenthook.Tool{Kind: agenthook.ToolFetch, Input: raw(map[string]string{"url": "https://a.atlassian.net/wiki/x/Ab"}), Output: raw("https://github.com/o/r/pull/1")}), "https://a.atlassian.net/wiki/x/Ab/tool"},
		"an issue read":            {mcp("getJiraIssue", map[string]any{"issueIdOrKey": "ACME-3"}, map[string]any{"key": "ACME-4"}), "ACME-3/tool"},
		"an issue made":            {mcp("createJiraIssue", map[string]any{"summary": "after ACME-1"}, map[string]any{"content": []any{map[string]any{"type": "text", "text": `{"id":"1","key":"ACME-4"}`}}}), "ACME-4/tool"},
		"a pull request made":      {mcp("create_pull_request", map[string]any{}, map[string]any{"html_url": "https://github.com/o/r/pull/9"}), "o/r#9/tool"},
		"a file read":              {call(agenthook.Tool{Kind: agenthook.ToolFileRead, Output: raw("ACME-1 https://github.com/o/r/pull/9")}), ""},
		"before the call":          {&agenthook.Event{Kind: agenthook.KindToolPre, Tool: &agenthook.Tool{Kind: agenthook.ToolShell, Command: "git commit -m ACME-1"}}, ""},
		"no event":                 {nil, ""},
	} {
		if got := names((&Scanner{}).Event(c.ev)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := names((&Scanner{Projects: []string{"ACME", "SHA"}}).Event(prompt("ACME-1 OTHER-2 SHA-256"))); got != "ACME-1/prompt SHA-256/prompt" {
		t.Errorf("with projects: %q", got)
	}
	var many strings.Builder
	for i := range 100 {
		many.WriteString("ACME-1" + strings.Repeat("1", i%5) + string(rune('0'+i%10)) + " ")
	}
	if got := (&Scanner{}).Event(prompt(many.String())); len(got) > maxFound {
		t.Errorf("%d links of one prompt", len(got))
	}
}

// Nothing inside a private span becomes a link, in any text the scanner reads,
// and what stands in clear beside the span still does.
func TestEventLeavesOutPrivateSpans(t *testing.T) {
	const (
		hidden = "https://github.com/acme/hidden/pull/7 HID-12"
		span   = "<private>" + hidden + "</private>"
		nested = "<private>a <private>b</private> " + hidden + "</private>"
		open   = "<private>" + hidden
		seen   = "https://github.com/o/r/pull/1"
	)
	long := "<private>" + strings.Repeat("x ", maxScan) + hidden + "</private> "
	event := func(tool agenthook.Tool) *agenthook.Event {
		return &agenthook.Event{Kind: agenthook.KindToolPost, Tool: &tool}
	}
	shell := func(command string, output any) *agenthook.Event {
		return event(agenthook.Tool{Kind: agenthook.ToolShell, Command: command, Output: raw(output)})
	}
	fetch := func(in json.RawMessage) *agenthook.Event {
		return event(agenthook.Tool{Kind: agenthook.ToolFetch, Input: in})
	}
	mcp := func(name string, in, out json.RawMessage) *agenthook.Event {
		return event(agenthook.Tool{Kind: agenthook.ToolMCP, MCP: &agenthook.MCPCall{Server: "x", Tool: name}, Input: in, Output: out})
	}
	object := func(name, text string) json.RawMessage { return raw(map[string]any{name: text}) }
	none := raw(map[string]any{})
	for name, c := range map[string]struct {
		ev   *agenthook.Event
		want string
	}{
		"a command":                     {shell("git commit -m '"+span+" ACME-1'", ""), "ACME-1/command"},
		"a command, nested":             {shell("git commit -m '"+nested+" ACME-1'", ""), "ACME-1/command"},
		"a command, unclosed":           {shell("git commit -m 'ACME-1 "+open+"'", ""), "ACME-1/command"},
		"a command, long span":          {shell("git commit -m '"+long+"ACME-1'", ""), "ACME-1/command"},
		"a command, private work":       {shell("<private>git commit</private> ACME-1", ""), ""},
		"what a command made":           {shell("gh pr create", map[string]any{"stdout": span + " " + seen}), "o/r#1/command"},
		"what a command made, unclosed": {shell("gh pr create", map[string]any{"stdout": seen + " " + open}), "o/r#1/command"},
		"what a command made, as text":  {shell("gh pr create", span+" "+seen), "o/r#1/command"},
		"a fetch":                       {fetch(raw(map[string]any{"prompt": span, "url": seen})), "o/r#1/tool"},
		"a fetch, nested":               {fetch(object("prompt", nested+" "+seen)), "o/r#1/tool"},
		"a fetch, long span":            {fetch(object("prompt", long+seen)), "o/r#1/tool"},
		"a fetch, list":                 {fetch(raw(map[string]any{"urls": []string{span, seen}})), "o/r#1/tool"},
		"a fetch, unclosed":             {fetch(raw(map[string]any{"a": open, "url": seen})), "o/r#1/tool"},
		"a fetch, no JSON":              {fetch(json.RawMessage(seen + " " + span)), "o/r#1/tool"},
		"a list":                        {fetch(raw(map[string]any{"urls": []string{open, hidden + "</private> " + seen}})), "o/r#1/tool"},
		"a list, unclosed":              {fetch(raw(map[string]any{"a": seen, "urls": []string{open, hidden}})), "o/r#1/tool"},
		"content blocks":                {mcp("comment", raw(map[string]any{"content": []any{map[string]any{"type": "text", "text": open}, map[string]any{"type": "text", "text": hidden + "</private> " + seen}}}), none), "o/r#1/tool"},
		"blocks of a result":            {mcp("create_pull_request", none, raw([]any{map[string]any{"type": "text", "text": open}, map[string]any{"type": "text", "text": hidden + "</private> " + seen}})), "o/r#1/tool"},
		"a span of one field":           {fetch(raw(map[string]any{"a": "<private>", "url": seen})), "o/r#1/tool"},
		"a command of a list":           {shell(codex.CommandString([]string{"git", "commit", "-m", open, "-m", hidden + "</private> ACME-1"}), ""), "ACME-1/command"},
		"an MCP input":                  {mcp("addComment", object("body", span+" "+seen), none), "o/r#1/tool"},
		"an MCP input, key":             {mcp("addComment", object("key", span+" "+seen), none), "o/r#1/tool"},
		"an MCP ticket":                 {mcp("getIssue", object("issueKey", "<private>HID-12</private>"), none), ""},
		"an MCP ticket and a span":      {mcp("getIssue", object("issueKey", "ACME-1<private>HID-12</private>"), none), "ACME-1/tool"},
		"an MCP result":                 {mcp("create_pull_request", none, object("text", span+" "+seen)), "o/r#1/tool"},
		"an MCP result, unclosed":       {mcp("create_pull_request", none, object("text", seen+" "+open)), "o/r#1/tool"},
		"an MCP result, key":            {mcp("createIssue", none, object("key", "<private>HID-12</private>")), ""},
		"an MCP result, key in a text":  {mcp("createIssue", none, object("text", `{"key":"ACME-1"} <private>{"key":"HID-12"}</private>`)), "ACME-1/tool"},
		"an MCP result, no JSON":        {mcp("createIssue", none, json.RawMessage(`"key":"ACME-1" <private>"key":"HID-12" `+hidden)), "ACME-1/tool"},
	} {
		if got := names((&Scanner{}).Event(c.ev)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestScannerFor(t *testing.T) {
	off := false
	if ScannerFor(session.Config{CaptureLinks: &off}) != nil || ScannerFor(session.Config{CaptureContent: &off}) != nil {
		t.Error("a scanner although links or content are not captured")
	}
	if s := ScannerFor(session.Config{TicketProjects: []string{"ACME"}}); s == nil || len(s.Projects) != 1 {
		t.Errorf("scanner = %+v", s)
	}
}

// merged applies fields to a session as the stores do.
func merged(d session.Doc, fields session.Doc) {
	session.EachMetaPath(fields, func(path []string, v any) {
		at := d
		for _, name := range path[:len(path)-1] {
			if at[name] == nil {
				at[name] = session.Doc{}
			}
			at = at[name].(session.Doc)
		}
		at[path[len(path)-1]] = v
	})
}

func TestOfJoinsWhatIsKnown(t *testing.T) {
	t0 := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	d := session.Doc{"last_seen": t0.Add(time.Hour), "git_branch": "feature/ACME-1-x", "pr_link": "https://github.com/o/r/pull/7"}
	withURL, _ := FromURL("https://a.atlassian.net/browse/ACME-1")
	withURL.Source = SourcePrompt
	merged(d, Fields([]Link{withURL}, t0))
	// Named again by its key alone, it keeps its address.
	merged(d, Fields([]Link{{Kind: KindTicket, ID: "ACME-1", Source: SourceCommand}}, t0.Add(time.Minute)))
	mine, _ := Parse("https://a.atlassian.net/wiki/x/Ab", "", "Design")
	merged(d, Fields([]Link{mine}, t0))

	got := Of(nil, d)
	if names(got) != "https://a.atlassian.net/wiki/x/Ab/user ACME-1/command o/r#7/session" {
		t.Fatalf("links = %s", names(got))
	}
	if got[1].URL != withURL.URL || got[1].Provider != "jira" || !got[1].SeenAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("ticket = %+v", got[1])
	}

	// What the user removes stays off, wherever it comes from.
	merged(d, Removal(got[1], t0))
	merged(d, Removal(got[2], t0))
	merged(d, Fields([]Link{withURL}, t0.Add(2*time.Hour)))
	if got := Of(nil, d); names(got) != "https://a.atlassian.net/wiki/x/Ab/user" {
		t.Errorf("after the removal: %s", names(got))
	}
	if len(Removed(d)) != 2 {
		t.Errorf("removed = %v", Removed(d))
	}
	// Adding it brings it back.
	back, _ := Parse("ACME-1", "", "")
	merged(d, Fields([]Link{back}, t0))
	if got := Of(nil, d); !strings.Contains(names(got), "ACME-1/user") {
		t.Errorf("after adding it: %s", names(got))
	}
	if got := Of(nil, session.Doc{"links": "x", "user_links": session.Doc{"k": 1}}); len(got) != 0 {
		t.Errorf("of a malformed record: %v", got)
	}
}

func TestCheck(t *testing.T) {
	l, _ := Parse("https://github.com/o/r/pull/7", "", "T")
	for _, f := range []session.Doc{Fields([]Link{l}, time.Now()), Removal(l, time.Now())} {
		var decoded map[string]any
		_ = json.Unmarshal(raw(f), &decoded)
		if err := Check(decoded[session.UserLinksField]); err != nil {
			t.Errorf("Check(%v) = %v", f, err)
		}
	}
	key, ok := l.Key(), map[string]any{"kind": "ticket"}
	many := map[string]any{}
	for i := range maxFields + 1 {
		many[Link{Kind: KindLink, URL: strings.Repeat("x", i+1)}.Key()] = ok
	}
	for name, v := range map[string]any{
		"text": "x", "a path": map[string]any{"a.b": ok}, "an operator": map[string]any{"$set": ok},
		"no object": map[string]any{key: "x"}, "an attribute": map[string]any{key: map[string]any{"kind": "ticket", "a.b": "x"}},
		"a number": map[string]any{key: map[string]any{"kind": "ticket", "id": 1}}, "a kind": map[string]any{key: map[string]any{"kind": "x"}},
		"a script":  map[string]any{key: map[string]any{"kind": "link", "url": "javascript:alert(1)"}},
		"long text": map[string]any{key: map[string]any{"kind": "link", "title": strings.Repeat("x", maxText+1)}},
		"many":      many,
	} {
		if Check(v) == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
