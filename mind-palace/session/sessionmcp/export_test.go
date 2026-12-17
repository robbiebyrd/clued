package sessionmcp

import "time"

// SetChild replaces the program render_context runs for a repository
// template, and the time its deadline allows beyond the template's budget.
func (t *Tools) SetChild(exe func() (string, error), grace time.Duration) {
	t.child.exe, t.child.grace = exe, grace
}

// SetChildStarted sets the function told the pid of each child
// render_context starts.
func (t *Tools) SetChildStarted(started func(pid int)) {
	t.child.started = started
}
