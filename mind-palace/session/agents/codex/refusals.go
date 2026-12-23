package codex

import "regexp"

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
	// core/src/tools/approvals.rs, core/src/exec_policy.rs, core/src/guardian
	"rejected by user",
	"rejected by configuration",
	"automatic approval review ",
	"Managed command policy requires ",
	"approval required by policy",
	"approval request failed",
	// core/src/tools/events.rs, core/src/apply_patch.rs,
	// core/src/tools/handlers/unified_exec/write_stdin.rs
	"exec command rejected by user",
	"patch rejected",
	"write_stdin rejected: ",
}

// refusedCommand is how core/src/exec_policy.rs refuses one.
var refusedCommand = regexp.MustCompile("(?s)^\\s*`.+` rejected: ")

// isRefusal reports whether the text is a refusal.
func isRefusal(text string) bool {
	return hasAnyPrefix(text, refusals) || refusedCommand.MatchString(text)
}
