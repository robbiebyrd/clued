package reposettings

import (
	"testing"
	"time"
)

func TestACallOfTheTurnThatToldHolds(t *testing.T) {
	at := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	after := at.Add(time.Minute)
	for name, c := range map[string]struct {
		call Call
		told Told
		want bool
	}{
		"the same turn after the telling":       {Call{Began: after, Turn: "t1"}, Told{Event: "e1", Turn: "t1", At: at}, true},
		"another turn after it":                 {Call{Began: after, Turn: "t2"}, Told{Event: "e1", Turn: "t1", At: at}, false},
		"a call without a turn":                 {Call{Began: after}, Told{Event: "e1", Turn: "t1", At: at}, false},
		"a telling without a turn":              {Call{Began: after, Turn: "t1"}, Told{Event: "e1", At: at}, false},
		"neither has a turn":                    {Call{Began: after}, Told{Event: "e1", At: at}, false},
		"neither has a turn, the same event":    {Call{Began: after, Event: "e1"}, Told{Event: "e1", At: at}, true},
		"neither has a turn, a call before it":  {Call{Began: at.Add(-time.Second)}, Told{Event: "e1", At: at}, true},
		"the same turn, eleven minutes later":   {Call{Began: at.Add(11 * time.Minute), Turn: "t1"}, Told{Event: "e1", Turn: "t1", At: at}, false},
		"the same turn, when nobody says since": {Call{Turn: "t1"}, Told{Event: "e1", Turn: "t1", At: at}, false},
	} {
		if got := c.call.holds(c.told); got != c.want {
			t.Errorf("%s: holds = %v, want %v", name, got, c.want)
		}
	}
}
