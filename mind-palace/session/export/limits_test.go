package export

import "testing"

// SetMaxBundle sets the largest session.json for one test.
func SetMaxBundle(t *testing.T, n uint64) {
	before := maxBundle
	maxBundle = n
	t.Cleanup(func() { maxBundle = before })
}
