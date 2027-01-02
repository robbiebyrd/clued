package reposettings_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// Every key that the answer sets has one standing, and those that are in Changes the same there.
func TestEachKeyOfTheAnswerHasAStanding(t *testing.T) {
	path := machine(t, `"captureContent": false, "codeSync": true, "redactAtCapture": true, "peerGuard": false`)
	t.Setenv("CLUED_TICKET_PROJECTS", "OWN")
	c := holding(map[string]reposettings.Setting{
		"captureContent":  value("true"),
		"redactAtCapture": from(reposettings.FromPolicy, "false"),
		"peerGuard":       value("false"),
		"primeOnStart":    value("false"),
		"ticketProjects":  value(`["ACME"]`),
		"redactPatterns":  entries("CUSTOMER-[0-9]+"),
	})
	a := reposettings.Effective(path, c, true, dana, inSession())
	got := map[string]reposettings.Standing{}
	for _, st := range a.Standings {
		got[st.Key] = st
	}
	if len(a.Standings) != len(c.Answer.Settings) || len(got) != len(a.Standings) {
		t.Fatalf("Standings = %+v, want one for each of %d keys", a.Standings, len(c.Answer.Settings))
	}
	for key, want := range map[string]struct {
		applies bool
		why     string
	}{
		"captureContent":  {false, "also starts codeSync and captureLinks"},
		"redactAtCapture": {false, "policy"},
		"peerGuard":       {true, "the same value itself"},
		"primeOnStart":    {true, ""},
		"ticketProjects":  {false, "CLUED_TICKET_PROJECTS"},
		"redactPatterns":  {true, ""},
	} {
		if st := got[key]; st.Applies != want.applies || (want.why == "") != (st.Why == "") || !strings.Contains(st.Why, want.why) {
			t.Errorf("%s: %+v, want applies %v because of %q", key, st, want.applies, want.why)
		}
	}
	for _, change := range a.Changes {
		if st := got[change.Key]; st.Held != change.Held || st.Applies == change.Held || !slices.Equal(st.Brings, change.Brings) {
			t.Errorf("%s: %+v, and the change is %+v", change.Key, st, change)
		}
	}
	if set := got["ticketProjects"]; !slices.Equal(set.Value.([]string), []string{"ACME"}) || !slices.Equal(set.Own.([]string), []string{"OWN"}) {
		t.Errorf("ticketProjects = %+v, want what was set and what the variable says", set)
	}
}
