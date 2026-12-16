package sessionmcp

import "time"

// SetChild replaces the program render_context runs for a repository
// template, and the time its deadline allows beyond the template's budget.
func (t *Tools) SetChild(exe func() (string, error), grace time.Duration) {
	t.child = repoChild{exe: exe, grace: grace}
}
