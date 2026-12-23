package agentlinetest

import (
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

func TestValidate(t *testing.T) {
	call := record.Action{ActionID: "a", Name: "Bash"}
	step := func(s record.Step) record.Event {
		if s.Source == "" {
			s.Source = record.SourceAgent
		}
		return record.Event{Step: &s}
	}
	part := record.Part{Type: record.PartAction, ActionID: "a"}

	for name, e := range map[string]record.Event{
		"a call":      step(record.Step{Content: []record.Part{part}, Actions: []record.Action{call}}),
		"a result":    {Action: &record.Action{ActionID: "a", Output: []record.Part{}}},
		"a title":     {Session: &record.Session{Title: "Coupons"}},
		"own facts":   {Extension: &record.LineFacts{Text: "a"}},
		"an MCP tool": {Action: &record.Action{ActionID: "a", Canonical: &record.Canonical{Type: record.KindMCPTool, MCP: &record.MCP{ServerName: "s", ToolName: "t"}}}},
	} {
		if err := Validate(record.Record{Events: []record.Event{e}}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	for name, e := range map[string]record.Event{
		"no payload":                       {},
		"two payloads":                     {Session: &record.Session{Title: "a"}, Extension: &record.LineFacts{Text: "a"}},
		"an unknown source":                step(record.Step{Source: "assistant"}),
		"an unknown kind":                  {Action: &record.Action{ActionID: "a", Canonical: &record.Canonical{Type: "bash"}}},
		"a kind without its object":        {Action: &record.Action{ActionID: "a", Name: "Bash", Canonical: &record.Canonical{Type: record.KindShellCommand}}},
		"a text part without text":         step(record.Step{Content: []record.Part{{Type: record.PartText}}}),
		"an approval without authority":    {Action: &record.Action{ActionID: "a", Output: []record.Part{}, Approval: &record.Approval{Decision: record.DecisionRejected}}},
		"an update that says nothing":      {Action: &record.Action{ActionID: "a"}},
		"an action the content leaves out": step(record.Step{Actions: []record.Action{call}}),
		"a part without its action":        step(record.Step{Content: []record.Part{part}}),
		"a call with an extension": step(record.Step{Content: []record.Part{part}, Actions: []record.Action{
			{ActionID: "a", Extensions: record.Extend(record.ActionFacts{ResultKind: record.ResultBash})}}}),
		"input without the cached tokens": step(record.Step{Metrics: &record.Metrics{InputTokens: 1, CacheReadTokens: 2}}),
		"a negative counter":              step(record.Step{Metrics: &record.Metrics{OutputTokens: -1}}),
	} {
		if Validate(record.Record{Events: []record.Event{e}}) == nil {
			t.Errorf("%s: valid, want an error", name)
		}
	}
}
