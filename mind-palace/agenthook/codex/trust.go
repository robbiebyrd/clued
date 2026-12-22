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
	// Not in upstream; the labels are assumed from the naming rule.
	"Interrupt":        "interrupt",
	"PreModelRequest":  "pre_model_request",
	"PostModelRequest": "post_model_request",
}

// EventLabel is Codex's snake_case label for a native event name, "" if unknown.
func EventLabel(event string) string { return eventLabels[event] }

// DefinitionHash reimplements Codex's hook definition fingerprint so installs
// can pre-seed trusted hashes. Codex hashes a normalized identity rather than
// source text: sha256 over the compact, recursively key-sorted JSON of
//
//	{"event_name": <label>, "matcher": <m>?, "hooks": [
//	  {"async": false, "command": <cmd>, "timeout": <secs>, "type": "command"}]}
//
// prefixed "sha256:". The matcher is included only when present and never for
// UserPromptSubmit/Stop (Codex forces it absent there); an absent timeout
// defaults to 600.
func DefinitionHash(event, matcher, command string, timeoutSeconds int) string {
	if timeoutSeconds <= 0 {
		timeoutSeconds = 600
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
	if matcher != "" && event != "UserPromptSubmit" && event != "Stop" {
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
