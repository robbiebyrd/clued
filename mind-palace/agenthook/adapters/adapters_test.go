package adapters

import "testing"

func TestDefaultHasBothAgents(t *testing.T) {
	m := Default()
	for _, n := range []string{"claude-code", "codex"} {
		if a, ok := m[n]; !ok || a.Agent() != n {
			t.Errorf("missing %q: %v", n, m)
		}
	}
}
