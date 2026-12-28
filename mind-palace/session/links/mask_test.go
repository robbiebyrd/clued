package links_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

const (
	secret = "sk-abcdefghijklmnopqrstuvwxyz"
	linear = "https://linear.app/acme/issue/ENG-42/"
)

func masking(patterns ...string) session.Config {
	on := true
	return session.Config{RedactAtCapture: &on, RedactPatterns: patterns}
}

func prompt(text string) *agenthook.Event {
	return &agenthook.Event{Kind: agenthook.KindPromptSubmitted, Prompt: text}
}

func call(tool agenthook.Tool) *agenthook.Event {
	return &agenthook.Event{Kind: agenthook.KindToolPost, Tool: &tool}
}

func shell(command, output string) *agenthook.Event {
	return call(agenthook.Tool{Kind: agenthook.ToolShell, Command: command, Output: asJSON(map[string]any{"stdout": output})})
}

func mcp(name string, in, out any) *agenthook.Event {
	return call(agenthook.Tool{Kind: agenthook.ToolMCP, MCP: &agenthook.MCPCall{Server: "x", Tool: name}, Input: asJSON(in), Output: asJSON(out)})
}

func asJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

// stored is what the store of cfg holds of the links of the events: the links
// as a reader gets them, and the stored field.
func stored(t *testing.T, cfg session.Config, events ...*agenthook.Event) ([]links.Link, session.Doc) {
	t.Helper()
	inner, ctx := memsession.New(), context.Background()
	store, err := redact.FromConfig(inner, cfg, redact.Links(links.MaskStored))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc"}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if fields := links.Fields(links.ScannerFor(cfg).Event(ev), time.Now()); fields != nil {
			if err := links.Check(fields[session.LinksField]); err != nil {
				t.Errorf("a server refuses %v: %v", fields, err)
			}
			if err := store.SetSessionMeta(ctx, "acc", "s1", fields); err != nil {
				t.Fatal(err)
			}
		}
	}
	d, err := inner.GetSession(ctx, "acc", "s1")
	if err != nil {
		t.Fatal(err)
	}
	return links.Of(nil, d), d.Map(session.LinksField)
}

// show is a link in one line: id url title provider.
func show(found []links.Link) string {
	var out []string
	for _, l := range found {
		out = append(out, fmt.Sprintf("%s|%s|%s|%s", l.ID, l.URL, l.Title, l.Provider))
	}
	return strings.Join(out, "\n")
}

func TestStoredLinksHoldNothingThatIsMasked(t *testing.T) {
	const (
		masked1 = "[REDACTED:pattern-1]"
		jira    = "https://jira.acme.com/browse/ACME-1"
	)
	for name, c := range map[string]struct {
		patterns []string
		ev       *agenthook.Event
		want     string
		hidden   []string // in no field, in any case
	}{
		"a key in the title": {nil, prompt("see " + linear + secret),
			"ENG-42|" + linear + "[REDACTED:api-key]||linear", []string{"abcdefghij"}},
		"a pattern in the title": {[]string{"secret-plan"}, prompt(linear + "the-secret-plan-b"),
			"ENG-42|" + linear + "the-" + masked1 + "-b||linear", []string{"secret", "plan"}},
		"a title that masking leaves": {[]string{"secret-plan"}, prompt(linear + "log-in"),
			"ENG-42|" + linear + "log-in|log in|linear", nil},
		"a pattern that only the title has": {[]string{"secret plan"}, prompt(linear + "secret-plan"),
			"ENG-42|" + linear + "secret-plan||linear", nil},
		"a page title that the address leaves out": {[]string{"secret-plan"}, prompt("https://a.atlassian.net/wiki/spaces/E/pages/12/secret-plan"),
			"|https://a.atlassian.net/wiki/spaces/E/pages/12||confluence", []string{"secret"}},
		"a ticket after its project": {[]string{`project HID-\d+`}, shell("git commit -m 'project HID-12, ACME-1'", ""),
			"ACME-1|||", []string{"hid"}},
		"the same ticket in clear elsewhere": {[]string{`project HID-\d+`}, prompt("project HID-12 and HID-12"),
			"HID-12|||", nil},
		"a part of a ticket": {[]string{`45`}, prompt("ACME-12345 ACME-1"), "ACME-1|||", []string{"12345"}},
		"an address by its query": {[]string{`https://\S+token=\S+`}, shell("curl https://github.com/acme/hidden/pull/7?token=x https://github.com/o/r/pull/1", ""),
			"o/r#1|https://github.com/o/r/pull/1||github", []string{"acme", "hidden"}},
		"only the query":              {[]string{`token=\S+`}, prompt("https://github.com/o/r/pull/7?token=x"), "o/r#7|https://github.com/o/r/pull/7||github", nil},
		"a repository":                {[]string{"hidden"}, prompt("https://github.com/acme/hidden/pull/7"), "", []string{"acme"}},
		"a number":                    {[]string{`pull/7\d`}, prompt("https://github.com/acme/r/pull/71"), "", []string{"acme"}},
		"a selected ticket":           {[]string{`HID-\d+`}, prompt("https://a.atlassian.net/jira/issues/ACME-7?selectedIssue=HID-9"), "", []string{"hid"}},
		"a document":                  {[]string{"1AbC"}, prompt("https://docs.google.com/document/d/1AbC_d-e/edit"), "", []string{"1abc"}},
		"a host":                      {[]string{`jira\.acme\.com`}, prompt(jira), "ACME-1|||", []string{"acme.com", "jira"}},
		"a host, and in clear":        {[]string{`old\.jira\S+com`}, prompt("https://old.jira.acme.com/browse/ACME-1 " + jira), "ACME-1|" + jira + "||jira", []string{"old"}},
		"a host behind a login":       {[]string{`jira\.acme\.com`}, prompt("https://me:pw@jira.acme.com/browse/ACME-1"), "ACME-1|||", []string{"acme.com", "pw"}},
		"a mark that was pasted":      {nil, prompt(linear + "[REDACTED:api-key]/"), "ENG-42|" + linear + "[REDACTED:api-key]||linear", nil},
		"a login":                     {nil, prompt("https://me:pw@jira.acme.com/browse/ACME-1"), "ACME-1|" + jira + "||jira", []string{"pw"}},
		"a login in the path":         {nil, prompt("https://p.acme.com/https://me:pw@x.acme.com/browse/ACME-1"), "ACME-1|https://p.acme.com/https://[REDACTED:url-login]@x.acme.com/browse/ACME-1||jira", []string{"pw"}},
		"a document on a hidden host": {[]string{`wiki\.acme\.com`}, prompt("https://wiki.acme.com/spaces/E/pages/12/x"), "", []string{"wiki"}},
		"a rule for a whole text":     {[]string{`^HID-\d+$`}, prompt("see HID-12, ACME-1"), "ACME-1|||", []string{"hid"}},
		"a rule over a private span":  {[]string{`project \[PRIVATE\] HID-\d+`}, prompt("project <private>x</private> HID-12, ACME-1"), "ACME-1|||", []string{"hid"}},
		"behind a private span":       {[]string{`HID-\d+`}, prompt("<private>a longer text</private> ACME-1 HID-12"), "ACME-1|||", []string{"hid"}},
		"what a command made": {[]string{`made \S+`}, shell("gh pr create", "made https://github.com/acme/hidden/pull/7\nhttps://github.com/o/r/pull/1"),
			"o/r#1|https://github.com/o/r/pull/1||github", []string{"hidden"}},
		"a list that a span runs through": {nil, mcp("comment", map[string]any{"urls": []string{"<private>https://a.example/x", "https://github.com/acme/hidden/pull/7</private>", "https://github.com/o/r/pull/1"}}, nil),
			"o/r#1|https://github.com/o/r/pull/1||github", []string{"hidden"}},
		"blocks that a span runs through": {[]string{`\[PRIVATE\] HID-\d+`}, mcp("createIssue", nil, []any{map[string]any{"type": "text", "text": "<private>x"}, map[string]any{"type": "text", "text": `https://github.com/acme/hidden/pull/7</private> {"key":"ACME-1"}`}}),
			"ACME-1|||", []string{"hidden"}},
		"an argument": {[]string{`HID-\d+`}, mcp("getIssue", map[string]any{"issueKey": "HID-12"}, nil), "", []string{"hid"}},
		"one string of an input": {[]string{`secret \S+`}, mcp("comment", map[string]any{"a": "https://github.com/o/r/pull/1", "b": "secret https://github.com/acme/hidden/pull/7"}, nil),
			"o/r#1|https://github.com/o/r/pull/1||github", []string{"hidden"}},
		"a made ticket": {[]string{`HID-\d+`}, mcp("createIssue", nil, map[string]any{"key": "HID-12", "text": `{"key":"ACME-1"}`}), "ACME-1|||", []string{"hid"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, field := stored(t, masking(c.patterns...), c.ev)
			if show(got) != c.want {
				t.Errorf("links:\n%s\nwant:\n%s", show(got), c.want)
			}
			for _, text := range c.hidden {
				if strings.Contains(strings.ToLower(fmt.Sprint(field)), text) {
					t.Errorf("%q is stored: %v", text, field)
				}
			}
			for key := range field {
				if len(got) == 1 && got[0].Key() != key {
					t.Errorf("the key %s is not that of the masked link, %s", key, got[0].Key())
				}
			}
		})
	}
}

// The key of a hidden name can not be told from the stored one by hashing
// guesses, and that of a visible one is as before links were masked first.
func TestKeysOfMaskedLinks(t *testing.T) {
	_, field := stored(t, masking(`secret-\w+`), prompt("https://www.figma.com/design/AbC/secret-plan ACME-1 https://github.com/o/r/pull/7"))
	raw, _ := links.FromURL("https://www.figma.com/design/AbC/secret-plan")
	if field[raw.Key()] != nil {
		t.Error("the key is made from the unmasked address")
	}
	// Recorded before 0355.
	for _, key := range []string{"9d3fd7b7169ce577", "102d3d57af2d8f5b"} {
		if field[key] == nil {
			t.Errorf("no link %s in %v", key, field)
		}
	}
	if len(field) != 3 {
		t.Errorf("links = %v", field)
	}
	// Two that differ only in what is hidden are two, by what is visible.
	got, _ := stored(t, masking(`secret-\w+`), prompt("https://www.figma.com/design/AbC/secret-plan https://www.figma.com/design/XyZ/secret-plan"))
	if len(got) != 2 {
		t.Errorf("links = %+v", got)
	}
}

func TestLinksWithoutMasking(t *testing.T) {
	got, _ := stored(t, session.Config{RedactPatterns: []string{"ENG"}}, prompt(linear+secret+" <private>HID-12</private>"))
	if want := "ENG-42|" + linear + secret + "|sk abcdefghijklmnopqrstuvwxyz|linear"; show(got) != want {
		t.Errorf("links:\n%s\nwant:\n%s", show(got), want)
	}
}

// A store that masks makes a link again that a client sent, which it knows
// without its text.
func TestMaskStored(t *testing.T) {
	const figma = "https://www.figma.com/design/AbC/"
	r, _ := redact.New([]string{"secret-plan", `HID-\d+`, `wiki\.acme\.com`})
	link := func(url, title string) links.Link {
		l, ok := links.FromURL(url)
		if !ok {
			t.Fatal(url)
		}
		l.Title, l.Source = title, links.SourcePrompt
		return l
	}
	user := func(l links.Link) links.Link { l.Source = links.SourceUser; return l }
	for name, c := range map[string]struct {
		in   links.Link
		want string // as show, "" for none
	}{
		"nothing hidden":                   {link(linear+"log-in", "log in"), "ENG-42|" + linear + "log-in|log in|linear"},
		"a title from a hidden part":       {link(figma+"secret-plan", "secret plan"), "|" + figma + "[REDACTED:pattern-1]||figma"},
		"masked by an old client":          {link(figma+"[REDACTED:pattern-7]", "other plan"), "|" + figma + "[REDACTED:pattern-7]||figma"},
		"a page's title":                   {link("https://a.atlassian.net/wiki/spaces/E/pages/12", "the secret plan"), "|https://a.atlassian.net/wiki/spaces/E/pages/12||confluence"},
		"a page's title that is no secret": {link("https://a.atlassian.net/wiki/spaces/E/pages/12", "log in"), "|https://a.atlassian.net/wiki/spaces/E/pages/12|log in|confluence"},
		"a title of the user's":            {user(link(figma+"secret-plan", "Our secret-plan B")), "|" + figma + "[REDACTED:pattern-1]|Our [REDACTED:pattern-1] B|figma"},
		"a hidden host":                    {link("https://wiki.acme.com/browse/ACME-1", ""), "ACME-1|||"},
		"a hidden name":                    {links.Link{Kind: links.KindTicket, ID: "HID-12", Source: links.SourcePrompt}, ""},
		"a name that a client hid":         {links.Link{Kind: links.KindTicket, ID: "[REDACTED:pattern-7]", Source: links.SourcePrompt}, ""},
		"a hidden page":                    {link("https://wiki.acme.com/spaces/E/pages/12", "x"), ""},
	} {
		in := links.Fields([]links.Link{c.in}, time.Now())
		field := session.LinksField
		if c.in.Source == links.SourceUser {
			field = session.UserLinksField
		}
		before := fmt.Sprint(in)
		out := links.MaskStored(r, in[field]).(session.Doc)
		got := links.Of(nil, session.Doc{field: out})
		if show(got) != c.want {
			t.Errorf("%s: %q, want %q", name, show(got), c.want)
		}
		if len(got) == 1 && out[got[0].Key()] == nil {
			t.Errorf("%s: the key is not that of the link: %v", name, out)
		}
		if again := links.MaskStored(r, out); fmt.Sprint(again) != fmt.Sprint(out) {
			t.Errorf("%s: masked again: %v, before %v", name, again, out)
		}
		if fmt.Sprint(in) != before {
			t.Errorf("%s: the value given is changed", name)
		}
	}
	gone := links.Removal(link(figma+"secret-plan", ""), time.Now())[session.UserLinksField]
	if got := links.MaskStored(r, gone); fmt.Sprint(got) != fmt.Sprint(gone) {
		t.Errorf("a removal: %v, want %v", got, gone)
	}
}
