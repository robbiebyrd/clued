package ingest

import (
	"context"
	"fmt"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

func TestLinksAreKeptOnTheSession(t *testing.T) {
	f := newFixture(t)
	prompt := session.Doc{"session_id": "s1", "hook_event_name": "UserPromptSubmit", "clued_agent": "claude-code", "prompt": "Fix ACME-1, see https://github.com/o/r/pull/7"}
	f.handle(t, prompt)
	if got := links.Of(nil, sessionDoc(f.store, "s1")); len(got) != 0 {
		t.Fatalf("links without a scanner: %v", got)
	}
	f.svc.Links = &links.Scanner{}
	f.handle(t, prompt)
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": "PostToolUse", "clued_agent": "claude-code", "tool_name": "Bash",
		"tool_input": map[string]any{"command": "git checkout -b ACME-2-x"}, "tool_response": map[string]any{"stdout": ""}})
	ids := map[string]string{}
	for _, l := range links.Of(nil, sessionDoc(f.store, "s1")) {
		ids[l.ID] = l.Source
	}
	if len(ids) != 3 || ids["ACME-1"] != "prompt" || ids["o/r#7"] != "prompt" || ids["ACME-2"] != "command" {
		t.Errorf("links = %v", ids)
	}
}

// noLinks is a real store in front of a server from before the links.
type noLinks struct{ session.Store }

func (noLinks) SetSessionMeta(context.Context, string, string, session.Doc) error {
	return fmt.Errorf("%w: 400", session.ErrLinksUnsupported)
}

// The fixture fails on any log output: an old server is no news on each prompt.
func TestAnOldServerKeepsNoLinksAndIsNotLogged(t *testing.T) {
	f := newFixture(t)
	f.svc.Links, f.svc.Store = &links.Scanner{}, noLinks{f.store}
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": "UserPromptSubmit", "clued_agent": "claude-code", "prompt": "ACME-1"})
	if n := len(hookEvents(t, f.store)); n == 0 {
		t.Error("the event is not stored")
	}
}

func TestReplayKeepsTheLinksOfAWaitingEvent(t *testing.T) {
	f := newFixture(t)
	f.svc.Links = &links.Scanner{}
	if err := f.svc.AppendWAL(session.Doc{"session_id": "s1", "hook_event_name": "UserPromptSubmit", "clued_agent": "claude-code", "prompt": "ACME-1", "created_at": "2026-03-04T05:06:07Z"}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.FlushWAL(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := links.Of(nil, sessionDoc(f.store, "s1"))
	if len(got) != 1 || got[0].ID != "ACME-1" || got[0].SeenAt.Year() != 2026 || got[0].SeenAt.Month() != 3 {
		t.Errorf("links = %+v", got)
	}
}

func TestNoLinkComesFromAPrivateSpanOfACommand(t *testing.T) {
	event := func() session.Doc {
		return session.Doc{"session_id": "s1", "hook_event_name": "PostToolUse", "clued_agent": "claude-code", "tool_name": "Bash",
			"tool_input":    map[string]any{"command": "git commit -m 'ACME-1 <private>https://github.com/acme/hidden/pull/7 HID-12</private>'"},
			"tool_response": map[string]any{"stdout": ""}}
	}
	for name, store := range map[string]func(*testing.T, *fixture){
		"as it comes": func(t *testing.T, f *fixture) { f.handle(t, event()) },
		"replayed": func(t *testing.T, f *fixture) {
			ev := event()
			ev["created_at"] = "2026-03-04T05:06:07Z"
			if err := f.svc.AppendWAL(ev); err != nil {
				t.Fatal(err)
			}
			if err := f.svc.FlushWAL(context.Background()); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.svc.Links = &links.Scanner{}
			store(t, f)
			if got := links.Of(nil, sessionDoc(f.store, "s1")); len(got) != 1 || got[0].ID != "ACME-1" {
				t.Errorf("links = %+v", got)
			}
		})
	}
}

// No field of a link holds what masking hides in the event it came from.
func TestLinksOfAMaskedEvent(t *testing.T) {
	on := true
	cfg := session.Config{RedactAtCapture: &on, RedactPatterns: []string{`project HID-\d+`, `https://\S+token=\S+`}}
	f := newFixture(t)
	store, err := redact.FromConfig(f.store, cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Store, f.svc.Links = store, links.ScannerFor(cfg)
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": "PostToolUse", "clued_agent": "claude-code", "tool_name": "Bash",
		"tool_input": map[string]any{"command": "git commit -m 'project HID-12 https://github.com/acme/hidden/pull/7?token=x " +
			"https://linear.app/acme/issue/ENG-42/sk-abcdefghijklmnopqrstuvwxyz'"},
		"tool_response": map[string]any{"stdout": ""}})
	got := links.Of(nil, sessionDoc(f.store, "s1"))
	if len(got) != 1 || got[0].ID != "ENG-42" || got[0].URL != "https://linear.app/acme/issue/ENG-42/[REDACTED:api-key]" || got[0].Title != "" {
		t.Errorf("links = %+v", got)
	}
}
