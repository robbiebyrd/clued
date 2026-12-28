package timescale

import "testing"

// What is built without the tag, as every release is, has the real budgets.
func TestBudgetsAreRealWithoutTheTag(t *testing.T) {
	if Factor != 1 {
		t.Errorf("Factor = %d, want 1", Factor)
	}
}
