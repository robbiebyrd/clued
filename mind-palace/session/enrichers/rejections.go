package enrichers

// The reasons a tool call was rejected and never ran. The adapter of the
// agent tells a refusal by its text: session/agents/claudecode/refusals.go,
// session/agents/codex/refusals.go.
const (
	RejectionPermissionDenied = "permission_denied"
	RejectionBlockedByHook    = "blocked_by_hook"
	RejectionInputValidation  = "input_validation"
	RejectionUserDeclined     = "user_declined"
	RejectionSymlink          = "symlink"
	RejectionOther            = "other"
)

// declinedCode is the error code of a call that was refused where the agent
// does not say by whom.
const declinedCode = "declined"
