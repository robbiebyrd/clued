// Adapted from github.com/speakeasy-api/agenthooks v0.7.7 (install/trust.go), Copyright (c) 2026 Speakeasy, MIT licence; see LICENSE.agenthooks.

package codex

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// eventLabels are the snake_case labels Codex uses in hook state keys and in
// the normalized identity it hashes (codex-rs hook_event_key_label).
var eventLabels = map[string]string{
	"PreToolUse":        "pre_tool_use",
	"PermissionRequest": "permission_request",
	"PostToolUse":       "post_tool_use",
	"PreCompact":        "pre_compact",
	"PostCompact":       "post_compact",
	"SessionStart":      "session_start",
	"SessionEnd":        "session_end",
	"UserPromptSubmit":  "user_prompt_submit",
	"SubagentStart":     "subagent_start",
	"SubagentStop":      "subagent_stop",
	"Stop":              "stop",
	// Not in upstream. Their labels follow the snake_case rule of the
	// recorded labels (session_start, user_prompt_submit) and of Codex's
	// hook_event_key_label; no recording shows a state key for them (the trust
	// experiments registered SessionStart and UserPromptSubmit only).
	"Interrupt":        "interrupt",
	"PreModelRequest":  "pre_model_request",
	"PostModelRequest": "post_model_request",
}

// EventLabel is Codex's snake_case label for a native event name, "" if unknown.
func EventLabel(event string) string { return eventLabels[event] }

// matcherHonoured are the events whose matcher Codex keeps; on any other
// event it is ignored and so left out of the hash (observed with codex-cli
// 0.179.0: session/agents/codex/testdata/README.md, "Hook events").
var matcherHonoured = map[string]bool{
	"PreToolUse": true, "PermissionRequest": true, "PostToolUse": true,
	"PreCompact": true, "PostCompact": true, "SessionStart": true, "SessionEnd": true,
	"SubagentStart": true, "SubagentStop": true,
}

// defaultTimeout is the timeout of a handler that sets none: 600 s, but 1 s
// for SessionEnd and Interrupt (README, "What the hash covers", from source).
func defaultTimeout(event string) int {
	if event == "SessionEnd" || event == "Interrupt" {
		return 1
	}
	return 600
}

// DefinitionHash reimplements Codex's hook definition fingerprint so installs
// can pre-seed trusted hashes. Codex hashes a normalized identity rather than
// source text: sha256 over the compact, recursively key-sorted JSON of
//
//	{"event_name": <label>, "matcher": <m>?, "hooks": [
//	  {"async": false, "command": <cmd>, "timeout": <secs>, "type": "command"}]}
//
// prefixed "sha256:". The matcher is included only when present and only for
// the events that honour one (matcherHonoured); an absent timeout defaults per
// defaultTimeout. The inputs match the recorded findings: event label,
// matcher, command as written, timeout, async=false.
func DefinitionHash(event, matcher, command string, timeoutSeconds int) string {
	return DefinitionHashLimit(event, matcher, command, timeoutSeconds, 0)
}

// DefinitionHashLimit is DefinitionHash for a handler that sets
// additionalContextLimit (tokens; the hash covers it when set, README "What
// the hash covers"); 0 leaves it out.
func DefinitionHashLimit(event, matcher, command string, timeoutSeconds, contextLimit int) string {
	if timeoutSeconds <= 0 {
		timeoutSeconds = defaultTimeout(event)
	}
	identity := map[string]any{
		"event_name": EventLabel(event),
		"hooks": []any{map[string]any{
			"type":    "command",
			"command": command,
			"timeout": timeoutSeconds,
			"async":   false,
		}},
	}
	if contextLimit > 0 {
		identity["hooks"].([]any)[0].(map[string]any)["additionalContextLimit"] = contextLimit
	}
	if matcher != "" && matcherHonoured[event] {
		identity["matcher"] = matcher
	}
	// encoding/json sorts map keys; serde_json does not HTML-escape, so
	// neither may we.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(identity); err != nil {
		panic(err) // plain strings and ints cannot fail to marshal
	}
	sum := sha256.Sum256(bytes.TrimRight(buf.Bytes(), "\n"))
	return "sha256:" + hex.EncodeToString(sum[:])
}
