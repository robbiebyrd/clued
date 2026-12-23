// Package agentline turns a transcript line of any agent into the neutral
// record its readers read (design 0041-he5). The original line stays the
// source of truth: Decode reads that line alone, keeps no state and can be
// run again at any time. The types are in agentline/record, and each
// agent's adapter is a package of its own (session/agents/claudecode,
// session/agents/codex).
package agentline

import (
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
)

// Record is the neutral record of one line.
type Record = record.Record

// adapter reads the lines of one agent.
type adapter struct {
	version int
	decode  func(seq int, line any) Record
}

var adapters = map[string]adapter{
	session.AgentClaudeCode: {claudecode.Version, claudecode.Decode},
	session.AgentCodex:      {codex.Version, codex.Decode},
}

// Decode is the neutral record of the line an agent wrote as number seq of
// its file; an empty agent is Claude Code. It never fails: a line of an
// unknown agent or type, or a damaged one, has a header, a note for each
// thing the adapter did not expect, and events only for what it could read.
func Decode(agent string, seq int, line any) Record {
	if agent == "" {
		agent = session.AgentClaudeCode
	}
	a, ok := adapters[agent]
	if !ok {
		return Record{Agent: agent, Notes: []string{"no adapter for this agent"}}
	}
	return a.read(agent, seq, line)
}

// read decodes the line and contains a panic of the adapter, so that no
// line can stop its reader.
func (a adapter) read(agent string, seq int, line any) (r Record) {
	defer func() {
		if recover() != nil {
			r = Record{V: a.version, Agent: agent, Notes: []string{"the adapter panicked"}}
		}
	}()
	return a.decode(seq, line)
}
