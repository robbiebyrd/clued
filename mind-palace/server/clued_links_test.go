package server

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

// On a server whose store masks by account, session_links goes by the rules of
// the token's account.
func TestSessionLinksOfAServerThatMasksByAccount(t *testing.T) {
	masks, errs := redact.New([]string{"secret-plan", `HID-\d+`})
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	sessions := &sessiontest.MaskedByAccount{Store: memsession.New(), Masks: map[string]*redact.Redactor{"acct-ab": masks}}
	for account, id := range map[string]string{"acct-ab": "s-ab", "acct-star": "s-star"} {
		if err := sessions.UpsertSession(context.Background(), session.Session{SessionID: id, AccountID: account, GitBranch: "feature/HID-12-rename", LastSeen: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	c := NewClued(CluedOptions{
		Tokens: stubTokens{
			tokenAB:   {Name: "ab", AccountID: "acct-ab", Projects: []string{"a"}},
			tokenStar: {Name: "star", AccountID: "acct-star", Projects: []string{"*"}},
		},
		Sessions: sessions,
		Open:     func(_ context.Context, key string) (store.Store, error) { return memstore.New(key), nil },
		Config:   config.Default(),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	t.Cleanup(c.Close)
	ts := httptest.NewServer(c.Handler)
	t.Cleanup(ts.Close)

	call := func(token, id string, args map[string]any) (failed bool, text string) {
		t.Helper()
		sess, err := connectMCP(t, ts.URL+PathMCP, token, "a")
		if err != nil {
			t.Fatal(err)
		}
		args["session_id"] = id
		res, text := toolCall(t, sess, "session_links", args)
		return res.IsError, text
	}
	if failed, text := call(tokenAB, "s-ab", map[string]any{}); failed || strings.Contains(text, "HID-12") {
		t.Errorf("the account with the rule: %s", text)
	}
	if failed, text := call(tokenStar, "s-star", map[string]any{}); failed || !strings.Contains(text, "HID-12") {
		t.Errorf("the account without it: %s", text)
	}
	const design = "https://www.figma.com/design/AbC/secret-plan"
	add := func(ref string) map[string]any { return map[string]any{"add": []any{map[string]any{"ref": ref}}} }
	if failed, text := call(tokenAB, "s-ab", add(design)); failed || !strings.Contains(text, "[REDACTED:pattern-1]") || strings.Contains(text, "secret") {
		t.Errorf("a design is added as %s", text)
	}
	if failed, text := call(tokenAB, "s-ab", add("HID-13")); !failed || !strings.Contains(text, "hides what names the link") {
		t.Errorf("a hidden ticket is added: %s", text)
	}
	if failed, text := call(tokenAB, "s-ab", map[string]any{"remove": []any{design}}); failed || strings.Contains(text, "figma") {
		t.Errorf("after the removal: %s", text)
	}
}
