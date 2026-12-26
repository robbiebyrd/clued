package session

import (
	"regexp"
	"strings"
)

// WorkflowsDir is the folder, in that of a session's subagents, in which Claude
// Code keeps one folder per run of a workflow with the files of its agents.
const WorkflowsDir = "workflows"

// SubagentMetaExt is what the name of a subagent's meta file has after the
// subagent id.
const SubagentMetaExt = ".meta.json"

// maxWorkflowAgentID keeps the name of a file named after an id within the 255
// bytes that file systems take: an older clued restores it so.
const maxWorkflowAgentID = 255 - len(SubagentMetaExt)

// workflowAgentID has a dot between the run and the agent, and neither has one.
var workflowAgentID = regexp.MustCompile(`^(wf_[A-Za-z0-9_-]+)\.(agent-[A-Za-z0-9_-]+)$`)

// WorkflowAgentID is the subagent id of an agent that a workflow started: the
// name of the run's folder (wf_…), a dot, and the name of the agent's file
// without its extension (agent-…). It is a single safe path element (SafeID),
// so every server takes it. Not ok for names that do not have that form or are
// too long: such a file is not stored.
func WorkflowAgentID(run, agent string) (id string, ok bool) {
	id = run + "." + agent
	if _, _, ok := SplitWorkflowAgentID(id); !ok {
		return "", false
	}
	return id, true
}

// SplitWorkflowAgentID gives the names that WorkflowAgentID joined, each a
// single safe path element. Not ok for the id of any other subagent.
func SplitWorkflowAgentID(id string) (run, agent string, ok bool) {
	if len(id) > maxWorkflowAgentID || !workflowAgentID.MatchString(id) {
		return "", "", false
	}
	return strings.Cut(id, ".")
}
