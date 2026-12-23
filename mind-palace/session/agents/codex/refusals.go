package codex

import (
	"regexp"
	"strings"
)

// declined is the error code of a call Codex refused to run. Its records do
// not say who refused, which ATIF's approval would have to.
const declined = "declined"

// refusals are how the text begins that Codex answers a refused call with:
// first those of an MCP call, whose item has no status for it.
var refusals = []string{
	// core/src/mcp_tool_call.rs
	"MCP tool call requires approval, but approval policy is never",
	"user rejected MCP tool call",
	"user cancelled MCP tool call",
	"MCP tool call cancelled",
	"MCP tool call blocked by app configuration",
	"MCP tool approval via request_user_input requires the root thread.",
	// core/src/tools/approvals.rs, core/src/exec_policy.rs
	"rejected by user",
	"rejected by configuration",
	"Managed command policy requires ",
	"approval required by policy",
	"approval request failed",
	// core/src/tools/events.rs, core/src/apply_patch.rs,
	// core/src/tools/handlers/unified_exec/write_stdin.rs
	"exec command rejected by user",
	"patch rejected",
	"write_stdin rejected: ",
	// core/src/guardian/runtime.rs, core/src/tools/native_tool_review.rs,
	// ext/guardian-reviewer/src/completion.rs, prompts/src
	"automatic approval review ",
	"Automatic approval review failed: ",
	"The automatic permission approval review did not finish before its deadline.",
	"This action was rejected due to unacceptable risk.",
	// core/src/hook_runtime.rs
	"Command blocked by PreToolUse hook: ",
	"Tool call blocked by PreToolUse hook: ",
}

var (
	// refusedCommand is how core/src/exec_policy.rs refuses one.
	refusedCommand = regexp.MustCompile("(?s)^\\s*`.+` rejected: ")
	// refusedEscalation is how core/src/tools/handlers/mod.rs and
	// unified_exec/preparation.rs beside it refuse to leave the sandbox.
	refusedEscalation = regexp.MustCompile(`^\s*approval policy is .+; reject command`)
	// mcpHead begins every output of an MCP tool (core/src/tools/context.rs).
	mcpHead = regexp.MustCompile(`^Wall time: [\d.]+ seconds\nOutput:\n`)
)

// rejectedLaunch is what exec_command writes before a refusal, the debug
// form of its error (core/src/unified_exec/process_manager.rs). A command
// that failed to start has it too, so the text after it decides.
const rejectedLaunch = `exec_command failed: CreateProcess { message: "Rejected(\"`

// isRefusal reports whether the text is a refusal.
func isRefusal(text string) bool {
	return hasAnyPrefix(text, refusals) || refusedCommand.MatchString(text) || refusedEscalation.MatchString(text)
}

// isRefusedOutput reports whether the output of a call is a refusal; plain
// tells that it is one text, not a list of parts.
func isRefusedOutput(text string, plain bool) bool {
	if reason, ok := strings.CutPrefix(text, rejectedLaunch); ok {
		// A long command is cut in the middle, and "rejected" with it.
		return isRefusal(reason) || strings.HasPrefix(reason, "`")
	}
	if head := mcpHead.FindString(text); head != "" {
		return isRefusal(text[len(head):])
	}
	return plain && isRefusal(text)
}
