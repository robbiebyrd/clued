package record

// Stored is the part of the record that is kept beside its line: the header
// a query needs and of each event the facts, never a text the line already
// holds. It names what it keeps, so a new field stays out until it is added
// here. It is not a valid ATIF document.
func (r Record) Stored() Record {
	out := Record{V: r.V, Agent: r.Agent, Native: r.Native, Model: r.Model, Cwd: r.Cwd}
	for _, e := range r.Events {
		var s Event
		switch {
		case e.Session != nil:
			s.Session = &Session{}
		case e.Trajectory != nil:
			s.Trajectory = &Trajectory{}
		case e.Step != nil:
			s.Step = e.Step.stored()
		case e.Action != nil:
			a := e.Action.stored()
			s.Action = &a
		case e.Extension != nil:
			s.Extension = &LineFacts{}
		}
		out.Events = append(out.Events, s)
	}
	return out
}

func (s *Step) stored() *Step {
	out := &Step{Source: s.Source, StopReason: s.StopReason}
	for _, p := range s.Content {
		out.Content = append(out.Content, Part{Type: p.Type, ActionID: p.ActionID})
	}
	for i := range s.Actions {
		out.Actions = append(out.Actions, s.Actions[i].stored())
	}
	if m := s.Metrics; m != nil {
		out.Metrics = &Metrics{
			InputTokens: m.InputTokens, OutputTokens: m.OutputTokens, CacheReadTokens: m.CacheReadTokens,
			CacheWriteTokens: m.CacheWriteTokens, ReasoningTokens: m.ReasoningTokens, ResponseID: m.ResponseID,
		}
	}
	if in := s.Extensions.Facts().Injected; in != nil {
		out.Extensions = Extend(StepFacts{Injected: in})
	}
	return out
}

func (a *Action) stored() Action {
	out := Action{ActionID: a.ActionID, Name: a.Name, Errored: a.Errored}
	if a.Canonical != nil {
		c := a.Canonical.stored()
		out.Canonical = &c
	}
	return out
}

// stored keeps the kind, of a multi the kinds in it, and the exit code.
func (c Canonical) stored() Canonical {
	out := Canonical{Type: c.Type}
	if c.ShellCommand != nil && c.ShellCommand.ExitCode != nil {
		out.ShellCommand = &ShellCommand{ExitCode: c.ShellCommand.ExitCode}
	}
	if c.Multi != nil {
		out.Multi = &Multi{Actions: make([]Canonical, len(c.Multi.Actions))}
		for i, one := range c.Multi.Actions {
			out.Multi.Actions[i] = one.stored()
		}
	}
	return out
}
