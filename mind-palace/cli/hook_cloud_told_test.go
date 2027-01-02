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

// codexTurns is a session of Codex in one checkout, with its rollout, whose hooks are run whole.
type codexTurns struct {
	*codexRelay
	cwd, path string
}

func newCodexTurns(t *testing.T, c *codexRelay, cwd string, answer reposettings.Answer) *codexTurns {
	t.Helper()
	c.answers(func(w http.ResponseWriter, req *http.Request) bool {
		if req.URL.Path != reposettings.Path(shopSlug) {
			return false
		}
		result, _ := json.Marshal(answer)
		_, _ = io.WriteString(w, `{"ok":true,"result":`+string(result)+`}`)
		return true
	}, false)
	in, _ := json.Marshal(cwd)
	return &codexTurns{c, cwd, c.write(codexFile, strings.Replace(rolloutMeta(codexSession), `"/work"`, string(in), 1))}
}

// says has Codex write a line of the user's into the rollout.
func (c *codexTurns) says(text string) { appendText(c.t, c.path, codexSays(text)) }

// run is the hook of an event, with its background run, and its message to the user.
func (c *codexTurns) run(event, turn string, more map[string]any) string {
	c.t.Helper()
	payload := map[string]any{"transcript_path": c.path}
	if turn != "" {
		payload["turn_id"] = turn
	}
	maps.Copy(payload, more)
	return waited(c.t, c.configPath, session.AgentCodex, hookPayload(event, codexSession, c.cwd, payload))
}

func (c *codexTurns) prompt(turn, text string) string {
	c.t.Helper()
	return c.run("UserPromptSubmit", turn, map[string]any{"prompt": text})
}

func (c *codexTurns) tool(turn string) {
	c.t.Helper()
	c.run("PostToolUse", turn, map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}, "tool_response": "ok"})
}

// The text of a prompt of Codex is also a line of the rollout. Codex can write it before the
// hook of the prompt runs or after that answered, and then a later hook of the turn sends it.
func TestThePromptThatToldIsStoredByTheMachinesOwnValueAsALineToo(t *testing.T) {
	for name, before := range map[string]bool{"the line before the hook": true, "the line after the hook answered": false} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("CLAUDE_SESSION_ID", "")
			detaches(t)
			c := newCodexTurns(t, newCodexRelay(t, masksItself), checkout(t, shopOrigin), unmasks())
			masked := func(when string) {
				t.Helper()
				lines := c.stored(codexSession, "")
				if !strings.Contains(lines, "use [REDACTED:github-token]") || strings.Contains(lines, secretToken) {
					t.Errorf("%s the prompt's line is stored as %q, want it masked", when, lines)
				}
				if strings.Contains(strings.Join(c.bodies, "\n"), secretToken) {
					t.Errorf("%s a request has the token", when)
				}
			}
			c.run("SessionStart", "", nil)
			if before {
				c.says("use " + secretToken)
			}
			if message := c.prompt("t1", "use "+secretToken); !strings.Contains(message, "redactAtCapture off") {
				t.Fatalf("message = %q, want the notice", message)
			}
			if !before {
				c.says("use " + secretToken)
			}
			c.tool("t1")
			masked("after a tool of the turn")
			c.run("Stop", "t1", nil)
			masked("after the end of the turn")

			c.says("then " + laterToken)
			if message := c.prompt("t2", "then "+laterToken); message != "" {
				t.Errorf("the next prompt: %q, want no message", message)
			}
			if lines := c.stored(codexSession, ""); !strings.Contains(lines, "then "+laterToken) {
				t.Errorf("stored: %q\nwant the line of the next turn by the copy's value", lines)
			}
			masked("after the next turn")
		})
	}
}

func TestAFreedFolderIsNotCapturedByTheTurnThatNamedIt(t *testing.T) {
	t.Setenv("CLAUDE_SESSION_ID", "")
	detaches(t)
	shop := checkout(t, shopOrigin)
	relay := newCodexRelay(t, nil)
	web, line := noLonger(t, relay.configPath, shop)
	c := newCodexTurns(t, relay, web, excludingAnswer(shopSlug))
	nothing := func(when string) {
		t.Helper()
		if lines := c.stored(codexSession, ""); lines != "" || strings.Contains(strings.Join(c.bodies, "\n"), "words of") {
			t.Errorf("%s the folder's lines are stored: %q, sent: %q", when, lines, c.bodies)
		}
	}
	c.run("SessionStart", "", nil)
	wantMessage(t, "the first prompt", c.prompt("t1", "words of the first prompt"), line)
	c.says("words of the first prompt")
	c.tool("t1")
	nothing("after a tool of the turn")
	c.run("Stop", "t1", nil)
	nothing("after the end of the turn")
	c.prompt("t2", "words of the second prompt")
	if lines := c.stored(codexSession, ""); !strings.Contains(lines, "words of the first prompt") {
		t.Errorf("stored after the next prompt: %q, want the lines of the session", lines)
	}
}
