package cli

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// What an event tells its user applies from the next call on. These tests run that event whole,
// the run that the agent waits for and the background run, and then a later call.

// Two made-up tokens, which the masking finds.
var (
	secretToken = "ghp_" + strings.Repeat("a1B2", 9)
	laterToken  = "ghp_" + strings.Repeat("c3D4", 9)
)

// detaches has the run of a Codex hook start its background run, which the tests of this
// package otherwise leave out, and waits for it.
func detaches(t *testing.T) {
	t.Helper()
	prev := detachSelf
	t.Cleanup(func() { detachSelf = prev })
	detachSelf = func(args []string, payload []byte) error {
		if r := execStdin(t, string(payload), args...); r.code != 0 || r.stdout != "" {
			t.Errorf("the background run: %+v", r)
		}
		return nil
	}
}

func hookPayload(event, id, cwd string, more map[string]any) string {
	p := map[string]any{"hook_event_name": event, "session_id": id, "cwd": cwd}
	if event == "SessionStart" {
		p["source"] = "startup"
	}
	maps.Copy(p, more)
	raw, _ := json.Marshal(p)
	return string(raw)
}

// waited is the run of a hook that the agent waits for, with the background run that Codex's
// starts, and its message to the user.
func waited(t *testing.T, path, agent, payload string) string {
	t.Helper()
	r := execStdin(t, payload, "hook", "run", "--agent", agent, "--config", path)
	if r.code != 0 {
		t.Fatalf("%+v", r)
	}
	_, message := hookReply(t, r.stdout)
	return message
}

// unmasks is an answer that turns the masking off, which the machines here have on.
func unmasks() reposettings.Answer {
	return repoAnswer(shopSlug, map[string]string{"redactAtCapture": "false"})
}

var masksItself = map[string]any{"redactAtCapture": true}

func TestThePromptThatTellsOfAValueIsCapturedWithoutIt(t *testing.T) {
	t.Setenv("CLAUDE_SESSION_ID", "")
	detaches(t)
	shop := checkout(t, shopOrigin)
	r := newClaudeRelay(t, masksItself)
	r.answers(shopSlug, unmasks(), 0)
	prompt := func(turn, token string) string {
		return waited(t, r.configPath, session.AgentCodex,
			hookPayload("UserPromptSubmit", "s1", shop, map[string]any{"turn_id": turn, "prompt": "use " + token}))
	}
	waited(t, r.configPath, session.AgentCodex, hookPayload("SessionStart", "s1", shop, nil))
	if message := prompt("t1", secretToken); !strings.Contains(message, "redactAtCapture off") {
		t.Fatalf("message = %q, want the notice", message)
	}
	if events, _ := r.eventsOf("s1"); strings.Contains(events, secretToken) || !strings.Contains(events, "use [REDACTED") {
		t.Errorf("the prompt that told is stored as %s\nwant it masked", events)
	}
	if message := prompt("t2", laterToken); message != "" {
		t.Errorf("the next prompt: %q", message)
	}
	if events, _ := r.eventsOf("s1"); !strings.Contains(events, laterToken) {
		t.Errorf("stored: %s\nwant the next prompt by the copy's value", events)
	}
}

func TestAWaitingEventOfAnotherCheckoutGoesWithoutTheValueInTheRunThatTold(t *testing.T) {
	for _, agent := range bothAgents {
		t.Run(agent, func(t *testing.T) {
			t.Setenv("CLAUDE_SESSION_ID", "")
			detaches(t)
			shop, clone := checkout(t, shopOrigin), checkout(t, shopOrigin)
			r := newClaudeRelay(t, masksItself)
			r.answers(shopSlug, unmasks(), 0)
			tells := hookPayload("SessionStart", "s1", shop, nil)
			if agent == session.AgentCodex {
				waited(t, r.configPath, agent, tells)
				tells = hookPayload("UserPromptSubmit", "s1", shop, map[string]any{"turn_id": "t1", "prompt": "go on"})
			}
			r.wait("sid-w", clone, map[string]any{"prompt": "use " + secretToken})
			if message := waited(t, r.configPath, agent, tells); !strings.Contains(message, "redactAtCapture off") {
				t.Fatalf("message = %q, want the notice", message)
			}
			if agent == session.AgentClaudeCode {
				runRelay(t, r.configPath, tells)
			}
			r.waiting(0)
			if events, _ := r.eventsOf("sid-w"); strings.Contains(events, secretToken) || !strings.Contains(events, "use [REDACTED") {
				t.Errorf("the waiting event is stored as %s\nwant it masked", events)
			}
			r.wait("sid-l", clone, map[string]any{"prompt": "use " + laterToken})
			r.event("PostToolUse", shop, "later")
			if events, _ := r.eventsOf("sid-l"); !strings.Contains(events, laterToken) {
				t.Errorf("stored: %s\nwant the next call by the copy's value", events)
			}
		})
	}
}

func TestTheEventThatNamesAFolderDoesNotCaptureIt(t *testing.T) {
	for name, backgroundFirst := range map[string]bool{"Claude Code, the background run first": true, "Claude Code, the background run second": false} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("CLAUDE_SESSION_ID", "")
			shop := checkout(t, shopOrigin)
			r := newClaudeRelay(t, nil)
			web, line := noLonger(t, r.configPath, shop)
			r.answers(shopSlug, excludingAnswer(shopSlug), 0)
			r.line(web, "line before")
			start := hookPayload("SessionStart", claudeSession, web, map[string]any{"transcript_path": r.transcript})
			if backgroundFirst {
				runRelay(t, r.configPath, start)
			}
			wantMessage(t, "the start", waited(t, r.configPath, session.AgentClaudeCode, start), line)
			if !backgroundFirst {
				runRelay(t, r.configPath, start)
			}
			if events, _ := r.eventsOf(claudeSession); events != "" || r.sent() != "" {
				t.Errorf("the start sent %q and %q, want nothing of the folder", events, r.sent())
			}
			r.event("PostToolUse", web, "event after")
			r.want("after | before")
		})
	}
	t.Run("Codex", func(t *testing.T) {
		t.Setenv("CLAUDE_SESSION_ID", "")
		detaches(t)
		shop := checkout(t, shopOrigin)
		c := newCodexRelay(t, nil)
		web, line := noLonger(t, c.configPath, shop)
		c.answers(func(w http.ResponseWriter, req *http.Request) bool {
			if req.URL.Path != reposettings.Path(shopSlug) {
				return false
			}
			result, _ := json.Marshal(excludingAnswer(shopSlug))
			_, _ = io.WriteString(w, `{"ok":true,"result":`+string(result)+`}`)
			return true
		}, false)
		cwd, _ := json.Marshal(web)
		path := c.write(codexFile, strings.Replace(rolloutMeta(codexSession), `"/work"`, string(cwd), 1)+codexSays("words before"))
		run := func(event, turn string) string {
			return waited(t, c.configPath, session.AgentCodex, hookPayload(event, codexSession, web, map[string]any{"turn_id": turn, "transcript_path": path, "prompt": "prompt " + turn}))
		}
		stored := func() string {
			full, err := c.backing.FullSession(context.Background(), testAccount, codexSession)
			if err != nil {
				return c.stored(codexSession, "")
			}
			raw, _ := json.Marshal(session.JSONTimes(full["hook_events"]))
			return string(raw) + c.stored(codexSession, "")
		}
		run("SessionStart", "")
		wantMessage(t, "the first prompt", run("UserPromptSubmit", "t1"), line)
		if got := stored(); got != "" {
			t.Errorf("the prompt that named the folder sent %s", got)
		}
		run("UserPromptSubmit", "t2")
		if got := stored(); !strings.Contains(got, "words before") || !strings.Contains(got, "prompt t2") || strings.Contains(got, "prompt t1") {
			t.Errorf("stored after the next prompt: %s", got)
		}
	})
}
