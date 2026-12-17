package eventstream

import (
	"errors"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/events"
)

// A-M3: projects narrow an account-scope subscription only; on a
// project-scope one (named or defaulted) they are refused, not ignored.
func TestCheckRefusesProjectsInProjectScope(t *testing.T) {
	for _, scope := range []string{"", events.ScopeProject} {
		sel := events.Selector{Topics: []string{"story"}, Scope: scope, Projects: []string{"p1"}}
		if err := Check(&sel); !errors.Is(err, events.ErrInvalidSelector) {
			t.Errorf("scope %q with projects: %v, want ErrInvalidSelector", scope, err)
		}
	}
	sel := events.Selector{Topics: []string{"story"}, Scope: events.ScopeAccount, Projects: []string{"p1"}}
	if err := Check(&sel); err != nil {
		t.Errorf("account scope with projects: %v", err)
	}
}
