// Adapted from github.com/speakeasy-api/agenthooks v0.7.7 (capability.go: the Codex row of capMatrix), Copyright (c) 2026 Speakeasy, MIT licence; see LICENSE.agenthooks.

package codex

import "github.com/robbiebyrd/clued/mind-palace/agenthook"

// ContextLimit is the characters of added context Codex accepts from one
// hook. unverified; see plan 0037-krm 2.2 Step 1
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

// HookContextLimitTokens is what clued writes as a hook's additionalContextLimit.
// Codex's key counts tokens (default 2500; design 0030, recorded findings),
// while ContextLimit counts characters: 2500 tokens is about 10000 characters,
// so this value matches the character cut. Whether Codex reads the key in
// tokens is from the design, not observed (see the 5.4 report).
const HookContextLimitTokens = 2500
