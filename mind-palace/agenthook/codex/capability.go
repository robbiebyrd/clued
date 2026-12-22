// Adapted from github.com/speakeasy-api/agenthooks v0.7.7 (capability.go: the Codex row of capMatrix), Copyright (c) 2026 Speakeasy, MIT licence; see LICENSE.agenthooks.

package codex

import "github.com/robbiebyrd/clued/mind-palace/agenthook"

// ContextLimit is the characters of added context clued sends Codex from one
// hook, the same cut as Claude Code's. Still unverified for Codex (plan
// 0037-krm 2.2 Step 1): Codex caps a hook's additionalContext by the entry's
// additionalContextLimit, 2500 tokens by default (design 0030), which is
// about this many characters; clued writes no such key.
const ContextLimit = 10000

// capabilities is what Codex honours per event kind. Codex has no ask, so
// Lower turns ask into deny where deny exists. Fire-and-forget events have
// no entry.
var capabilities = agenthook.Capabilities{
	agenthook.KindToolPre:           agenthook.CapDeny | agenthook.CapAllow | agenthook.CapAddContext | agenthook.CapSystemMessage | agenthook.CapStopAgent,
	agenthook.KindPermissionRequest: agenthook.CapDeny | agenthook.CapAllow | agenthook.CapSystemMessage | agenthook.CapStopAgent,
	agenthook.KindPromptSubmitted:   agenthook.CapDeny | agenthook.CapAddContext | agenthook.CapSystemMessage | agenthook.CapStopAgent,
	agenthook.KindToolPost:          agenthook.CapAddContext | agenthook.CapSystemMessage,
	agenthook.KindAgentStop:         agenthook.CapContinueAgent | agenthook.CapSystemMessage,
	agenthook.KindSubagentStop:      agenthook.CapContinueAgent | agenthook.CapSystemMessage,
	agenthook.KindSessionStart:      agenthook.CapAddContext,
}
