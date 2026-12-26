// Adapted from github.com/speakeasy-api/agenthooks v0.7.7 (codec.go, codec_codex.go, event.go), Copyright (c) 2026 Speakeasy, MIT licence; see LICENSE.agenthooks.

// Package codex is the agenthook adapter for Codex: a Claude-shaped dialect
// (same event names, hookSpecificOutput envelope) with three deltas. Empty
// stdout means "no opinion", unknown JSON on stdout is rejected, and ask
// fails the hook run (upstream quirk #8), so ask is lowered to deny before
// Encode. A shell tool's command is an argv array, and apply_patch carries
// its edit as a patch.
package codex

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
)

// nativeEvents are the 11 events upstream knows, then the 3 clued adds.
var nativeEvents = []string{
	"SessionStart", "SessionEnd", "UserPromptSubmit", "PreToolUse", "PostToolUse",
	"PermissionRequest", "Stop", "SubagentStart", "SubagentStop", "PreCompact", "PostCompact",
	"Interrupt", "PreModelRequest", "PostModelRequest",
}

var kinds = map[string]agenthook.Kind{
	"SessionStart":      agenthook.KindSessionStart,
	"SessionEnd":        agenthook.KindSessionEnd,
	"UserPromptSubmit":  agenthook.KindPromptSubmitted,
	"PreToolUse":        agenthook.KindToolPre,
	"PostToolUse":       agenthook.KindToolPost,
	"PermissionRequest": agenthook.KindPermissionRequest,
	"Stop":              agenthook.KindAgentStop,
	"SubagentStart":     agenthook.KindSubagentStart,
	"SubagentStop":      agenthook.KindSubagentStop,
	"PreCompact":        agenthook.KindCompactPre,
	"PostCompact":       agenthook.KindCompactPost,
	"Interrupt":         agenthook.KindAgentInterrupt,
	"PreModelRequest":   agenthook.KindModelRequest,
	"PostModelRequest":  agenthook.KindModelResponse,
}

type adapter struct{}

// New returns the Codex adapter.
func New() agenthook.Adapter { return adapter{} }

func (adapter) Agent() string                        { return "codex" }
func (adapter) Capabilities() agenthook.Capabilities { return capabilities }
func (adapter) ContextLimit() int                    { return ContextLimit }
func (adapter) NativeEvents() []string               { return NativeEvents() }

// DetachesBackground: Codex runs every hook synchronously.
func (adapter) DetachesBackground() bool                { return true }
func (adapter) NoOpinion(*agenthook.Event) []byte       { return nil }
func (adapter) ToolNames(k agenthook.ToolKind) []string { return toolNames(k) }
func (adapter) KindOf(native string) agenthook.Kind     { return kindOf(native) }

// NativeEvents returns the 14 events: the 11 upstream ones, plus Interrupt,
// PreModelRequest and PostModelRequest.
func NativeEvents() []string { return append([]string(nil), nativeEvents...) }

func kindOf(native string) agenthook.Kind {
	if k, ok := kinds[native]; ok {
		return k
	}
	return agenthook.KindOther
}

func toolNames(k agenthook.ToolKind) []string {
	switch k {
	case agenthook.ToolShell:
		return []string{"shell", "local_shell", "Bash"}
	case agenthook.ToolFileEdit:
		return []string{"apply_patch"}
	}
	return nil
}

var canonicalNames = map[string]agenthook.ToolKind{
	"bash": agenthook.ToolShell, "shell": agenthook.ToolShell, "local_shell": agenthook.ToolShell,
	"exec": agenthook.ToolShell, "exec_command": agenthook.ToolShell, "container.exec": agenthook.ToolShell,
	"apply_patch": agenthook.ToolFileEdit,
	"web_search":  agenthook.ToolFetch,
}

// RunsCommand reports whether the native tool runs a shell command.
func RunsCommand(name string) bool { return toolKindFor(name) == agenthook.ToolShell }

// toolKindFor classifies a native tool name; MCP names classify as ToolMCP.
func toolKindFor(name string) agenthook.ToolKind {
	if parseMCPName(name) != nil {
		return agenthook.ToolMCP
	}
	if c, ok := canonicalNames[strings.ToLower(name)]; ok {
		return c
	}
	return agenthook.ToolOther
}

// parseMCPName decodes mcp__server__tool; nil when the name is not MCP-shaped.
func parseMCPName(name string) *agenthook.MCPCall {
	rest, ok := strings.CutPrefix(name, "mcp__")
	if !ok {
		return nil
	}
	server, tool, ok := strings.Cut(rest, "__")
	if !ok {
		return &agenthook.MCPCall{Tool: rest}
	}
	return &agenthook.MCPCall{Server: server, Tool: tool}
}

// synthesizeToolID derives a stable id for a call that has none.
func synthesizeToolID(sessionID, turnID, toolName string, input []byte) string {
	h := sha256.New()
	h.Write([]byte(sessionID))
	h.Write([]byte{'|'})
	h.Write([]byte(turnID))
	h.Write([]byte{'|'})
	h.Write([]byte(toolName))
	h.Write([]byte{'|'})
	h.Write(input)
	return "hook_synth_" + hex.EncodeToString(h.Sum(nil))[:16]
}

type in struct {
	SessionID            string          `json:"session_id"`
	TurnID               string          `json:"turn_id"`
	TranscriptPath       string          `json:"transcript_path"`
	CWD                  string          `json:"cwd"`
	HookEventName        string          `json:"hook_event_name"`
	PermissionMode       string          `json:"permission_mode"`
	Model                string          `json:"model"`
	ToolName             string          `json:"tool_name"`
	ToolInput            json.RawMessage `json:"tool_input"`
	ToolUseID            string          `json:"tool_use_id"`
	ToolResponse         json.RawMessage `json:"tool_response"`
	ToolError            string          `json:"tool_error"`
	Prompt               string          `json:"prompt"`
	LastAssistantMessage string          `json:"last_assistant_message"`
	Source               string          `json:"source"`
	Reason               string          `json:"reason"`
	StopHookActive       bool            `json:"stop_hook_active"`
	Trigger              string          `json:"trigger"`
	AgentID              string          `json:"agent_id"`
	AgentType            string          `json:"agent_type"`
	TokenUsage           json.RawMessage `json:"token_usage"`
}

// Decode parses one Codex hook payload. It never panics: malformed JSON is an
// error, and a malformed patch or empty argv gives a tool with no files or command.
func (adapter) Decode(payload []byte, now time.Time) (*agenthook.Event, error) {
	var p in
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, err
	}
	ev := &agenthook.Event{
		Agent:      "codex",
		Kind:       kindOf(p.HookEventName),
		NativeName: p.HookEventName,
		Time:       now,
		Session: agenthook.Session{
			ID: p.SessionID, TurnID: p.TurnID, CWD: p.CWD, TranscriptPath: p.TranscriptPath,
			Model: p.Model, PermissionMode: p.PermissionMode, Source: p.Source, Reason: p.Reason,
		},
		Raw: json.RawMessage(append([]byte(nil), payload...)),
	}
	if p.AgentID != "" || p.AgentType != "" {
		ev.Subagent = &agenthook.Subagent{ID: p.AgentID, Type: p.AgentType}
	}
	switch ev.Kind {
	case agenthook.KindToolPre, agenthook.KindPermissionRequest:
		ev.Tool = makeTool(&p)
	case agenthook.KindToolPost, agenthook.KindToolError:
		ev.Tool = makeTool(&p)
		ev.Tool.Output = p.ToolResponse
		ev.Tool.Error = p.ToolError
	case agenthook.KindPromptSubmitted:
		ev.Prompt = p.Prompt
	case agenthook.KindAgentStop, agenthook.KindSubagentStop:
		ev.StopActive = p.StopHookActive
		ev.LastMessage = p.LastAssistantMessage
	case agenthook.KindCompactPre, agenthook.KindCompactPost:
		ev.CompactTrigger = p.Trigger
	case agenthook.KindModelResponse:
		var u map[string]any
		if json.Unmarshal(p.TokenUsage, &u) == nil {
			ev.Usage = u
		}
	}
	return ev, nil
}

// makeTool builds a tool call. Files is best effort: it may be set on a shell
// tool (an apply_patch heredoc); paths are as written, unvalidated and
// relative to cwd (a leading `cd X &&` is not applied); an empty Files on a
// file.edit PreToolUse means the patch was unparseable, and an empty Files
// never proves a shell command edits no files.
func makeTool(p *in) *agenthook.Tool {
	input := normalizeInput(p.ToolInput)
	t := &agenthook.Tool{
		CallID: p.ToolUseID,
		Name:   p.ToolName,
		Kind:   toolKindFor(p.ToolName),
		MCP:    parseMCPName(p.ToolName),
		Input:  input,
	}
	if t.CallID == "" {
		t.CallID = synthesizeToolID(p.SessionID, p.TurnID, p.ToolName, input)
	}
	var f struct {
		Command json.RawMessage `json:"command"`
		Input   string          `json:"input"`
		Patch   string          `json:"patch"`
	}
	_ = json.Unmarshal(input, &f) // a non-object input leaves f empty
	var argv []string
	var cmdStr string
	if json.Unmarshal(f.Command, &argv) == nil {
		cmdStr = CommandString(argv)
	} else if json.Unmarshal(f.Command, &cmdStr) != nil {
		argv, cmdStr = nil, ""
	}
	switch t.Kind {
	case agenthook.ToolShell:
		t.Command = cmdStr
		patches := heredocPatches(argv, cmdStr)
		if !(len(argv) == 2 && path.Base(argv[0]) == "apply_patch") && patchWordsUnread(cmdStr, len(patches)) {
			t.FilesIncomplete = true
		}
		for _, hp := range patches {
			ops, err := ParsePatch(hp.text) // what parsed is kept, a malformed rest is dropped
			t.Files = append(t.Files, ops...)
			if err != nil || !hp.complete {
				t.FilesIncomplete = true
			}
		}
	case agenthook.ToolFileEdit:
		if strings.ToLower(p.ToolName) == "apply_patch" {
			patch := cmdStr
			if f.Input != "" {
				patch = f.Input
			} else if f.Patch != "" {
				patch = f.Patch
			}
			var err error
			t.Files, err = ParsePatch(patch) // partial ops are kept on a parse error
			if err != nil || len(t.Files) == 0 {
				t.FilesIncomplete = true
			}
		}
	}
	return t
}

// patchWordRe finds the word apply_patch or applypatch anywhere in a script.
var patchWordRe = regexp.MustCompile(`\b(?:apply_patch|applypatch)\b`)

// harmlessWords are commands that only look at or print their arguments.
var harmlessWords = map[string]bool{
	"echo": true, "printf": true, "which": true, "type": true, "grep": true, "rg": true,
	"ls": true, "cat": true, "man": true, "whereis": true,
}

// patchWordsUnread reports whether the script mentions apply_patch outside a
// heredoc body in a way the heredoc reader did not cover: more mentions than
// patches read (a mention as an argument of a harmless command excepted), or
// one whose input is a redirect, a pipe or a substitution on its own line;
// or whether it mentions apply_patch at all where the heredoc scan could not
// be settled, or in the body of a heredoc that is not a patch and goes to
// anything but a plain cat (a shell, an interpreter, a pipe), or in an
// unquoted body that runs a substitution.
func patchWordsUnread(script string, parsed int) bool {
	if !patchWordRe.MatchString(script) {
		return false
	}
	scan := agenthook.ScanShell(script)
	if !scan.Settled {
		return true
	}
	for _, h := range scan.Heredocs {
		body := strings.Join(scan.Body(h), "\n")
		if !patchWordRe.MatchString(body) || IsPatchHeredoc(scan, h) {
			continue
		}
		if !h.Quoted && (strings.Contains(body, "$(") || strings.Contains(body, "`")) {
			return true
		}
		if !scan.Inert(h) {
			return true
		}
	}
	script = scan.Stripped(nil)
	locs := patchWordRe.FindAllStringIndex(script, -1)
	live := 0
	for _, loc := range locs {
		if !harmlessMention(script[:loc[0]]) {
			live++
		}
		rest := script[loc[1]:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[:nl]
		}
		rest = strings.ReplaceAll(rest, "<<", "")
		if strings.ContainsAny(rest, "<|`") || strings.Contains(rest, "$(") {
			return true
		}
	}
	return live > parsed
}

// harmlessMention reports whether the word that follows before is only an
// argument of echo, grep, which and the like: its simple command starts with
// one of them and holds no substitution.
func harmlessMention(before string) bool {
	if i := strings.LastIndexAny(before, ";&|(\n{"); i >= 0 {
		before = before[i+1:]
	}
	if strings.Contains(before, "$(") || strings.Contains(before, "`") || strings.Contains(before, "<(") {
		return false
	}
	words := strings.Fields(before)
	if len(words) == 0 {
		return false
	}
	if words[0] == "command" {
		return len(words) > 1 && words[1] == "-v"
	}
	return harmlessWords[path.Base(words[0])]
}

// heredocPatch is one patch found in a shell call; complete is false when the
// heredoc ran out before its delimiter.
type heredocPatch struct {
	text     string
	complete bool
}

// heredocPatches finds the patches in an apply_patch shell call: argv
// ["apply_patch", "<patch>"], or every `apply_patch <<'EOF' … EOF` in the
// script (apply_patch must be the command word of the << line's simple
// command), read by agenthook.ScanShell. A patch is not complete when its
// heredoc is unterminated, shares its line with another heredoc (which one
// apply_patch reads is not settled), or is unquoted with a $, ` or \ in its
// body (bash expands those before apply_patch reads the text); a heredoc
// whose line ends in the word apply_patch without it being the command word
// (FOO=1 apply_patch, env apply_patch) counts as a patch not read. An
// unterminated heredoc yields its text without the End Patch marker, so the
// parser stops where it ran out.
func heredocPatches(argv []string, script string) []heredocPatch {
	if len(argv) == 2 && path.Base(argv[0]) == "apply_patch" {
		return []heredocPatch{{argv[1], true}}
	}
	scan := agenthook.ScanShell(script)
	perLine := map[int]int{}
	for _, h := range scan.Heredocs {
		perLine[h.Line]++
	}
	var out []heredocPatch
	for _, h := range scan.Heredocs {
		if !IsPatchHeredoc(scan, h) {
			if words := strings.Fields(h.Before); len(words) > 0 && strings.Contains(words[len(words)-1], "apply_patch") {
				out = append(out, heredocPatch{"", false})
			}
			continue
		}
		body := strings.Join(scan.Body(h), "\n")
		expands := !h.Quoted && strings.ContainsAny(body, "$`\\")
		out = append(out, heredocPatch{body, h.Terminated && perLine[h.Line] == 1 && !expands})
	}
	return out
}

// IsPatchHeredoc reports whether a heredoc is the input of apply_patch:
// apply_patch (quotes removed) is the command word of the simple command
// before its <<, followed by nothing but redirections, and its command line
// pipes nothing (Heredoc.Piped) and, quotes removed, names no shell; it is
// not inside a command substitution. (An applypatch heredoc is not read, so
// its mention leaves the call incomplete.)
func IsPatchHeredoc(scan agenthook.ShellScan, h agenthook.Heredoc) bool {
	if h.InSubst {
		return false // its output goes to another command
	}
	words := agenthook.SimpleCommand(h.Before)
	if path.Base(agenthook.CommandWord(words)) != "apply_patch" {
		return false
	}
	if h.Piped || agenthook.RunsShell(agenthook.Unquote(h.Before+h.After)) {
		return false
	}
	for i := 1; i < len(words); i++ {
		w := words[i]
		if !redirRe.MatchString(w) {
			return false
		}
		if redirOpRe.MatchString(w) {
			i++ // a bare operator: its target is the next word
		}
	}
	return true
}

// redirRe matches a redirection word (2>/dev/null, >out, 2>&1, &>log, >);
// redirOpRe one that is only the operator.
var (
	redirRe   = regexp.MustCompile(`^[0-9]*(?:>>?|<|>&|&>>?|<&)`)
	redirOpRe = regexp.MustCompile(`^[0-9]*(?:>>?|<|&>>?)$`)
)

// normalizeInput guarantees a JSON object: empty or null becomes {}, a
// non-object value is wrapped as {"value": ...}.
func normalizeInput(in json.RawMessage) json.RawMessage {
	trim := bytes.TrimSpace(in)
	if len(trim) == 0 || bytes.Equal(trim, []byte("null")) {
		return json.RawMessage("{}")
	}
	if trim[0] == '{' && json.Valid(trim) {
		return append(json.RawMessage(nil), trim...)
	}
	wrapped, err := json.Marshal(map[string]json.RawMessage{"value": trim})
	if err != nil {
		return json.RawMessage("{}")
	}
	return wrapped
}

// Encode renders a response in Codex's dialect; empty when the response
// carries nothing for this event. PermissionRequest answers with
// hookSpecificOutput.decision (behavior, message), never permissionDecision.
// Ask is not supported by Codex; if one reaches Encode unlowered it is
// written as deny, the safe side.
func (adapter) Encode(ev *agenthook.Event, r agenthook.Response) ([]byte, error) {
	if r.Permission == agenthook.PermissionAsk {
		r.Permission = agenthook.PermissionDeny
		if r.Reason == "" {
			r.Reason = "denied (Codex cannot ask)"
		}
	}
	out := map[string]any{}
	hso := map[string]any{}
	switch ev.Kind {
	case agenthook.KindPermissionRequest:
		switch r.Permission {
		case agenthook.PermissionAllow:
			hso["decision"] = map[string]any{"behavior": "allow"}
		case agenthook.PermissionDeny:
			hso["decision"] = map[string]any{"behavior": "deny", "message": r.Reason}
		}
	case agenthook.KindToolPre:
		switch r.Permission {
		case agenthook.PermissionAllow:
			hso["permissionDecision"] = "allow"
			if r.Reason != "" {
				hso["permissionDecisionReason"] = r.Reason
			}
		case agenthook.PermissionDeny:
			hso["permissionDecision"] = "deny"
			hso["permissionDecisionReason"] = r.Reason
		}
		if r.Context != "" {
			hso["additionalContext"] = r.Context
		}
	case agenthook.KindPromptSubmitted:
		if r.Permission == agenthook.PermissionDeny {
			out["decision"] = "block"
			out["reason"] = r.Reason
		}
		if r.Context != "" {
			hso["additionalContext"] = r.Context
		}
	case agenthook.KindSessionStart, agenthook.KindToolPost, agenthook.KindToolError:
		if r.Context != "" {
			hso["additionalContext"] = r.Context
		}
	case agenthook.KindAgentStop, agenthook.KindSubagentStop:
		if r.KeepGoing {
			out["decision"] = "block"
			out["reason"] = r.KeepGoingReason
		}
	}
	if r.UserMessage != "" {
		out["systemMessage"] = r.UserMessage
	}
	if r.Halt {
		out["continue"] = false
		if r.HaltReason != "" {
			out["stopReason"] = r.HaltReason
		}
	}
	if len(hso) > 0 {
		hso["hookEventName"] = ev.NativeName
		out["hookSpecificOutput"] = hso
	}
	if len(out) == 0 {
		return nil, nil
	}
	return json.Marshal(out)
}
