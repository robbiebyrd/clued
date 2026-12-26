package session

import (
	"strings"
	"testing"
)

func TestWorkflowAgentID(t *testing.T) {
	long := strings.Repeat("a", 300)
	for _, c := range []struct{ run, agent, want string }{
		{"wf_1a2b-3c", "agent-a1b2", "wf_1a2b-3c.agent-a1b2"},
		{"wf_x", "agent-a_side-1", "wf_x.agent-a_side-1"},
		{"run", "agent-a", ""},
		{"wf_", "agent-a", ""},
		{"wf_x", "journal", ""},
		{"wf_x", "agent-", ""},
		{"wf_x", "agent-a.b", ""},
		{"wf_x.agent-a", "agent-b", ""},
		{"wf_x/..", "agent-a", ""},
		{`wf_x\..`, "agent-a", ""},
		{"wf_x", "agent-a\n", ""},
		{"wf_x", "agent-a/../../b", ""},
		{"..", "agent-a", ""},
		{"", "agent-a", ""},
		{"wf_" + long, "agent-a", ""},
		{"wf_x", "agent-" + long, ""},
	} {
		id, ok := WorkflowAgentID(c.run, c.agent)
		if id != c.want || ok != (c.want != "") {
			t.Errorf("WorkflowAgentID(%q, %q) = %q, %v; want %q", c.run, c.agent, id, ok, c.want)
		}
		if !ok {
			continue
		}
		if !SafeID(id) {
			t.Errorf("%q is not a safe id", id)
		}
		if run, agent, ok := SplitWorkflowAgentID(id); !ok || run != c.run || agent != c.agent {
			t.Errorf("SplitWorkflowAgentID(%q) = %q, %q, %v", id, run, agent, ok)
		}
	}
	// A file named after the longest id has a name that a file system takes.
	id, ok := WorkflowAgentID("wf_x", "agent-"+strings.Repeat("a", 234))
	if !ok || len(id+".meta.json") != 255 {
		t.Errorf("the longest id: %d bytes, %v", len(id), ok)
	}
	if _, ok := WorkflowAgentID("wf_x", "agent-"+strings.Repeat("a", 235)); ok {
		t.Error("an id that is one byte too long is taken")
	}
	for _, id := range []string{"agent-a1b2", "wf_x", "wf_x.agent-a.agent-b", "xwf_x.agent-a", "../wf_x.agent-a", "wf_../x.agent-a", ""} {
		if run, agent, ok := SplitWorkflowAgentID(id); ok || run != "" || agent != "" {
			t.Errorf("SplitWorkflowAgentID(%q) = %q, %q, %v; want none", id, run, agent, ok)
		}
	}
}
