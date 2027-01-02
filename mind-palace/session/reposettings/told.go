package reposettings

import (
	"slices"
	"time"
)

// What an event tells the user applies from the next call on. The event itself has more than
// one run: beside the one that tells, or after it, a background run captures it, in a process
// of its own that can read the store before or after the telling was recorded. So each record
// says when the user was told and by which event, and each call says when it began and whose
// background run it is.

// Told is a telling: when, and by which event.
type Told struct {
	Event string    `json:"event,omitempty"`
	At    time.Time `json:"at,omitzero"`
}

// Call is what goes by the settings. The zero Call goes by all that was recorded.
type Call struct {
	Began time.Time
	Event string // the event whose background run it is, "" for any other call
}

// HoldFor is how far from its telling a call can be held back by one. The background run of an
// event begins within seconds, or as long after as it takes to build the binary. It is the end
// for an event that looks like an earlier one, such as the second compaction of a session, and
// for a clock that was wrong.
const HoldFor = 10 * time.Minute

// holds reports whether c does not go by what t tells: the user was told while c ran, or by
// the event that c is a run of.
func (c Call) holds(t Told) bool {
	if c.Began.IsZero() || t.At.IsZero() {
		return false
	}
	since := t.At.Sub(c.Began)
	return since.Abs() < HoldFor && (since > 0 || c.Event != "" && c.Event == t.Event)
}

func (c Call) holdsAny(told []Told) bool { return slices.ContainsFunc(told, c.holds) }
