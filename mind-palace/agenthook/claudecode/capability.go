// Adapted from github.com/speakeasy-api/agenthooks v0.7.7 (capability.go: the Claude Code row of capMatrix), Copyright (c) 2026 Speakeasy, MIT licence; see LICENSE.agenthooks.

package claudecode

import "github.com/robbiebyrd/clued/mind-palace/agenthook"

// ContextLimit is the characters of added context Claude Code accepts from
// one hook: verified against the hooks documentation (code.claude.com/docs/en/hooks,
// "JSON output"), a cap of 10 000 characters on each string on its own,
// systemMessage included. Claude Code measures JavaScript string length
// (UTF-16 units) while agenthook.Cut counts runes, so a character outside
// the Basic Multilingual Plane counts double there; negligible for prime text.
const ContextLimit = 10000

// capabilities is what Claude Code honours per event kind. Fire-and-forget
// events have no entry.
var capabilities = agenthook.Capabilities{
	agenthook.KindToolPre:           agenthook.CapDeny | agenthook.CapAsk | agenthook.CapAllow | agenthook.CapAddContext | agenthook.CapSystemMessage | agenthook.CapStopAgent,
	agenthook.KindPermissionRequest: agenthook.CapDeny | agenthook.CapAllow | agenthook.CapSystemMessage | agenthook.CapStopAgent,
	agenthook.KindPromptSubmitted:   agenthook.CapDeny | agenthook.CapAddContext | agenthook.CapSystemMessage | agenthook.CapStopAgent,
	agenthook.KindToolPost:          agenthook.CapAddContext | agenthook.CapSystemMessage | agenthook.CapStopAgent,
	agenthook.KindToolError:         agenthook.CapAddContext | agenthook.CapSystemMessage | agenthook.CapStopAgent,
	agenthook.KindAgentStop:         agenthook.CapContinueAgent | agenthook.CapSystemMessage,
	agenthook.KindSubagentStop:      agenthook.CapContinueAgent | agenthook.CapSystemMessage,
	agenthook.KindSessionStart:      agenthook.CapAddContext | agenthook.CapSystemMessage,
	agenthook.KindCompactPre:        agenthook.CapSystemMessage,
}
