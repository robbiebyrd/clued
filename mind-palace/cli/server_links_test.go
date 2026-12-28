package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// A server that masks makes the title and the key of a link from its masked
// address, for a client that does not mask and for its own MCP tool.
func TestAServerThatMasksKeepsNothingHiddenOfALink(t *testing.T) {
	clearServerEnv(t)
	tokens, raw, account := tokenFile(t, "laptop", "alpha")
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"redactAtCapture":true,"redactPatterns":["secret-plan","HID-\\d+"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store := memsession.New()
	newMemorySessionStore = func() session.Store { return store }
	defer func() { newMemorySessionStore = func() session.Store { return memsession.New() } }()
	r := startServer(t, serverRunOptions{Addr: "127.0.0.1:0", Tokens: tokens, SessionConfig: cfgPath}, nil)
	if status, body := r.call(t, "PUT", "/api/v1/session/sessions", raw, session.Session{SessionID: "s1", Cwd: "/w", LastSeen: time.Now()}); status != http.StatusOK {
		t.Fatalf("upsert = %d %v", status, body)
	}
	const figma, masked = "https://www.figma.com/design/AbC/secret-plan", "https://www.figma.com/design/AbC/[REDACTED:pattern-1]"
	check := func(t *testing.T, field string) {
		t.Helper()
		d, err := store.GetSession(context.Background(), account, "s1")
		if err != nil {
			t.Fatal(err)
		}
		want := links.Link{Kind: links.KindDesign, URL: masked}.Key()
		entries := d.Map(field)
		if link := entries.Map(want); len(entries) != 1 || link["url"] != masked || link["title"] != nil {
			t.Errorf("%s = %v, want one link, %s", field, entries, want)
		}
		for _, text := range []string{"secret", "HID"} {
			if strings.Contains(fmt.Sprint(entries), text) {
				t.Errorf("%q is stored: %v", text, entries)
			}
		}
	}

	t.Run("from a client", func(t *testing.T) {
		design, _ := links.FromURL(figma)
		design.Source = links.SourcePrompt
		if design.Title != "secret plan" {
			t.Fatalf("link = %+v", design)
		}
		fields := links.Fields([]links.Link{design, {Kind: links.KindTicket, ID: "HID-12", Source: links.SourcePrompt}}, time.Now())
		if status, body := r.call(t, "POST", "/api/v1/session/sessions/s1/meta", raw, map[string]any{"fields": fields}); status != http.StatusOK {
			t.Fatalf("meta = %d %v", status, body)
		}
		check(t, session.LinksField)
	})

	t.Run("from the MCP tool", func(t *testing.T) {
		cs := connectStreamable(t, r.url("/mcp"), raw, "alpha")
		defer cs.Close()
		add := func(ref string) (string, bool) {
			res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "session_links", Arguments: map[string]any{"session_id": "s1", "add": []any{map[string]any{"ref": ref}}}})
			if err != nil {
				t.Fatal(err)
			}
			text, _ := json.Marshal(res.Content)
			return string(text), res.IsError
		}
		if text, failed := add(figma); failed {
			t.Fatal(text)
		}
		if text, failed := add("HID-12"); !failed || !strings.Contains(text, "hides what names the link") {
			t.Errorf("a hidden ticket is added: %s", text)
		}
		check(t, session.UserLinksField)
	})

	t.Run("from the branch", func(t *testing.T) {
		const branch = "feature/HID-12-rename"
		if status, body := r.call(t, "PUT", "/api/v1/session/sessions", raw, session.Session{SessionID: "s2", Cwd: "/w", GitBranch: branch, LastSeen: time.Now()}); status != http.StatusOK {
			t.Fatalf("upsert = %d %v", status, body)
		}
		if d, err := store.GetSession(context.Background(), account, "s2"); err != nil || d["git_branch"] != branch {
			t.Errorf("the branch is stored as %v, %v", d["git_branch"], err)
		}
		cs := connectStreamable(t, r.url("/mcp"), raw, "alpha")
		defer cs.Close()
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "session_links", Arguments: map[string]any{"session_id": "s2"}})
		if err != nil {
			t.Fatal(err)
		}
		if text, _ := json.Marshal(res.Content); res.IsError || strings.Contains(string(text), "HID-12") {
			t.Errorf("links = %s", text)
		}
	})
}
