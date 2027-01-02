package reposettings

import (
	"os"
	"reflect"
	"strconv"
)

// Standing is a key that the answer sets, with what becomes of it on this machine.
type Standing struct {
	Change
	Applies bool   // Value is in force
	Why     string // why it is not, or not because of the answer, or not with each entry; else ""
}

// Why a value of the answer is not what this machine goes by.
const (
	whyExpired = "the server last answered more than 24 hours ago, so only what protects still applies"
	whyPolicy  = "an enforced policy never lets more leave this machine than its own configuration does"
	whyHeld    = "it lets more leave this machine, so it waits until you were told of it: at a session start of an agent that has clued's hooks, or by `mind-palace session repo-settings --accept`"
	whySame    = "this machine has the same value itself"
)

// standing is what becomes of c, the change that s makes. why is the reason for which it is left
// out of Applied.Changes, "" when it is not.
func (s setting) standing(c Change, why string) Standing {
	st := Standing{Change: c, Applies: why == "" && !c.Held, Why: why}
	switch {
	case why != "":
	case c.Held:
		st.Why = whyHeld
	case !reflect.DeepEqual(c.Value, c.Own):
	case len(c.Skipped) > 0:
		st.Applies = false // none of its entries is left
	case s.key.Env != "" && os.Getenv(s.key.Env) != "" && !reflect.DeepEqual(s.value, c.Own):
		// Value and Own are both what the variable says.
		st.Value, st.Applies, st.Why = s.value, false, s.key.Env+" is set on this machine and overrides it"
	default:
		st.Why = whySame
	}
	if len(c.Skipped) > 0 {
		var entries []string
		for _, entry := range c.Skipped {
			entries = append(entries, strconv.Quote(entry))
		}
		st.Why = "clued cannot use " + list(entries) + " here"
	}
	return st
}

// starting is st, whose value also starts brings once it applies.
func (st Standing) starting(brings []string) Standing {
	st.Brings = brings
	if st.Held && len(brings) > 0 {
		st.Why += "; it " + alsoStarts(brings)
	}
	return st
}
