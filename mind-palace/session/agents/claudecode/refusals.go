package claudecode

import "strings"

const userDeclined = "user_declined"

// refusals are the texts Claude Code answers a call with when it refuses to
// run it, and why; the first that occurs wins. The error-flag enricher has
// the same list until it reads the record; a test compares the two.
var refusals = []struct{ text, reason string }{
	{"InputValidationError:", "input_validation"},
	{"Permission for this action was denied", "permission_denied"},
	{"Refusing to write through symlink", "symlink"},
	{"The user doesn't want to proceed", userDeclined},
	{"Tool use was rejected", userDeclined},
	{"This operation was blocked by a hook", "blocked_by_hook"},
}

// refusal reports whether a result's text is a refusal, and why.
func refusal(text string) (reason string, refused bool) {
	for _, r := range refusals {
		if strings.Contains(text, r.text) {
			return r.reason, true
		}
	}
	// An ordinary output may well hold this word further on.
	if strings.HasPrefix(strings.TrimSpace(text), "Blocked:") {
		return "other", true
	}
	return "", false
}
