package enrichers

import (
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

// isClaudeCode reports whether the stored line is Claude Code's: it names no
// agent, or that one. An enricher that reads Claude Code's line itself, not
// its neutral record, matches no other line: it would store an empty result
// for good, while a line it does not match is only marked skipped.
func isClaudeCode(doc session.Doc) bool {
	agent, _ := doc.String("agent")
	return agent == "" || agent == session.AgentClaudeCode
}

// isResult reports whether an action without a name is a result: it has
// output, or it says how a command ended or that the call failed. Without any
// of these it adds to a call something known before the result.
func isResult(a *record.Action) bool { return a.Output != nil || endsCommand(a) || endsInFailure(a) }

// endsInFailure reports whether the action only says that a call failed whose
// output, if any, is on another line. That line need not say so.
func endsInFailure(a *record.Action) bool {
	return a.Name == "" && a.Output == nil && hasFailed(a) && a.NativeID() != ""
}

// endsCommand reports whether the action only adds the exit code to a call
// whose output is on another line.
func endsCommand(a *record.Action) bool {
	return a.Name == "" && a.Output == nil && exitCode(a) != nil && a.NativeID() != ""
}

func exitCode(a *record.Action) *int {
	if a.Canonical == nil || a.Canonical.ShellCommand == nil {
		return nil
	}
	return a.Canonical.ShellCommand.ExitCode
}

// hasFailed reports whether the action is known to have failed, or to have
// been refused.
func hasFailed(a *record.Action) bool { return a.Errored || a.Error != nil }
