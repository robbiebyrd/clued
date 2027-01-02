package reposettings

import (
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// A key without a value would never be a change, and nobody would see that it applies.
func TestEachKeyHasAValue(t *testing.T) {
	cfg := session.LoadConfig("")
	for _, key := range Keys {
		if valueOf(cfg, key.Name) == nil {
			t.Errorf("valueOf has no case for %s", key.Name)
		}
	}
}
