package kind

import "testing"

func TestOnlyPlansAreReviewable(t *testing.T) {
	for _, k := range All() {
		if want := k.Name == Plan; k.Reviewable != want {
			t.Errorf("%s: Reviewable = %v, want %v", k.Name, k.Reviewable, want)
		}
	}
}
