package enrichers

import (
	"context"
	"regexp"
	"slices"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

// ErrorFlagResult is the stored result of the error-flag enricher. ErrorType is
// hook_error, api_error (an error of the model's provider, or one that ended a
// turn), tool_failure, error_text, or nil when the line is not an error.
// Rejected marks a tool result the harness wrote to refuse the call, which
// then never ran, with Rejection saying why (permission_denied,
// blocked_by_hook, input_validation, user_declined, symlink, other).
// ToolUseID names the call that was rejected and, on a line of another agent
// than Claude Code, any call that failed: such an agent can tell of one
// failure on several lines, which are counted once.
type ErrorFlagResult struct {
	IsError   bool    `json:"is_error" bson:"is_error"`
	ErrorType *string `json:"error_type" bson:"error_type"`
	Rejected  bool    `json:"rejected,omitempty" bson:"rejected,omitempty"`
	Rejection string  `json:"rejection,omitempty" bson:"rejection,omitempty"`
	ToolUseID string  `json:"tool_use_id,omitempty" bson:"tool_use_id,omitempty"`
}

var errorTextRe = regexp.MustCompile(`\b(Error:|ENOENT|EACCES|exception|stack trace|exit code [^0])`)

func errorOfType(errorType string) ErrorFlagResult {
	return ErrorFlagResult{IsError: true, ErrorType: &errorType}
}

// ErrorFlag flags transcript lines that report an error. Precedence: a failed
// hook, then an error of the harness's own, then a failed tool result, then
// error-looking message text.
var ErrorFlag = session.Enricher{
	Name:       "error-flag",
	Collection: "transcript_lines",
	Enabled:    true,
	Matches:    func(session.Doc) bool { return true },
	Enrich: func(_ context.Context, doc session.Doc, _ session.Lookup) (any, error) {
		return errorOf(agentline.OfDoc(doc), !isClaudeCode(doc)), nil
	},
}

func init() { session.Register(ErrorFlag) }

// errorOf is the error the line reports; withID names the call of a failed
// tool that was not refused as well.
func errorOf(line agentline.Record, withID bool) ErrorFlagResult {
	if line.Native == "attachment:hook_error" {
		return errorOfType("hook_error")
	}
	for _, e := range line.Events {
		if e.Step != nil && e.Step.Error != nil {
			return errorOfType("api_error")
		}
	}
	for _, e := range line.Events {
		if e.Action == nil {
			continue
		}
		reason, rejected := rejection(e.Action)
		if !rejected && !hasFailed(e.Action) {
			continue
		}
		r := errorOfType("tool_failure")
		r.Rejected, r.Rejection = rejected, reason
		if rejected || withID {
			r.ToolUseID = e.Action.NativeID()
		}
		return r
	}
	for _, e := range line.Events {
		if e.Step != nil && slices.ContainsFunc(e.Step.CheckedTexts(), errorTextRe.MatchString) {
			return errorOfType("error_text")
		}
	}
	return ErrorFlagResult{}
}

// rejection reports whether the harness refused the call, and why. Where the
// record does not say who refused it, the reason is RejectionOther.
func rejection(a *record.Action) (reason string, rejected bool) {
	switch {
	case a.Approval != nil && a.Approval.Decision == record.DecisionRejected:
		return a.Approval.Reason, true
	case a.Error != nil && a.Error.Code == declinedCode:
		return RejectionOther, true
	}
	return "", false
}
