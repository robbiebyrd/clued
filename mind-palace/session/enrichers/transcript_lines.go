package enrichers

import "github.com/robbiebyrd/clued/mind-palace/session"

// isClaudeCode reports whether the stored line is Claude Code's: it names no
// agent, or that one. An enricher that reads Claude Code's line itself, not
// its neutral record, matches no other line: it would store an empty result
// for good, while a line it does not match is only marked skipped.
func isClaudeCode(doc session.Doc) bool {
	agent, _ := doc.String("agent")
	return agent == "" || agent == session.AgentClaudeCode
}
