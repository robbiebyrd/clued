package markdown

import (
	"errors"
	"strings"
	"testing"
)

const checkboxDoc = "# T\n\n## Steps\n\n- [ ] **Step 1: A**\n  * [x] B\n+ [~] C\n\n```\n- [ ] fenced\n```\n\n1. [ ] D\n\n## Acceptance Criteria\n\n- [ ] VERIFY: go test ./...\n"

func TestCheckboxesInOrder(t *testing.T) {
	got := Checkboxes(checkboxDoc)
	want := []Checkbox{
		{Index: 1, Line: 4, State: StateOpen, Text: "**Step 1: A**"},
		{Index: 2, Line: 5, State: StateDone, Text: "B"},
		{Index: 3, Line: 6, State: StateNotApplicable, Text: "C"},
		{Index: 4, Line: 16, State: StateOpen, Text: "VERIFY: go test ./..."},
	}
	if len(got) != len(want) {
		t.Fatalf("checkboxes = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("checkbox %d = %+v, want %+v", i+1, got[i], want[i])
		}
	}
}

func TestSetCheckboxChangesOnlyTheMarker(t *testing.T) {
	out, err := SetCheckbox(checkboxDoc, 1, StateDone, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(checkboxDoc, "- [ ] **Step 1: A**", "- [x] **Step 1: A**", 1); out != want {
		t.Errorf("content:\n%q\nwant\n%q", out, want)
	}
	out, err = SetCheckbox(checkboxDoc, 2, StateOpen, "B")
	if err != nil || out != strings.Replace(checkboxDoc, "  * [x] B", "  * [ ] B", 1) {
		t.Errorf("untick: %v\n%q", err, out)
	}
	crlf := strings.ReplaceAll(checkboxDoc, "\n", "\r\n")
	out, err = SetCheckbox(crlf, 4, StateDone, "VERIFY: go test ./...")
	if err != nil || out != strings.Replace(crlf, "- [ ] VERIFY", "- [x] VERIFY", 1) {
		t.Errorf("crlf: %v\n%q", err, out)
	}
	if got := Checkboxes(crlf)[3].Text; got != "VERIFY: go test ./..." {
		t.Errorf("crlf text = %q", got)
	}
}

func TestSetCheckboxGuard(t *testing.T) {
	if _, err := SetCheckbox(checkboxDoc, 1, StateDone, "Step 1"); !errors.Is(err, ErrCheckboxChanged) {
		t.Errorf("a different text: %v", err)
	}
	if _, err := SetCheckbox(checkboxDoc, 1, StateDone, "  **Step 1: A** "); err != nil {
		t.Errorf("the same text, spaced: %v", err)
	}
}

func TestSetCheckboxUnknownIndex(t *testing.T) {
	for _, i := range []int{0, 5, -1} {
		if _, err := SetCheckbox(checkboxDoc, i, StateDone, ""); !errors.Is(err, ErrUnknownCheckbox) {
			t.Errorf("index %d: %v", i, err)
		}
	}
}
