package markdown

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

// The cases vscode-extension/test/checkboxes.test.ts runs too: the panel
// numbers checkboxes the way set-checkbox does.
func TestCheckboxesSharedFixture(t *testing.T) {
	b, err := os.ReadFile("testdata/checkboxes.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name    string     `json:"name"`
		Content string     `json:"content"`
		Want    []Checkbox `json:"want"`
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 10 {
		t.Fatalf("%d cases", len(cases))
	}
	for _, c := range cases {
		got := Checkboxes(c.Content)
		if len(got) != len(c.Want) {
			t.Errorf("%s: %+v, want %+v", c.Name, got, c.Want)
			continue
		}
		for i := range got {
			if got[i] != c.Want[i] {
				t.Errorf("%s: checkbox %d = %+v, want %+v", c.Name, i+1, got[i], c.Want[i])
			}
		}
	}
}

func text(s string) *string { return &s }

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
	out, err := SetCheckbox(checkboxDoc, 1, StateDone, Guard{})
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(checkboxDoc, "- [ ] **Step 1: A**", "- [x] **Step 1: A**", 1); out != want {
		t.Errorf("content:\n%q\nwant\n%q", out, want)
	}
	out, err = SetCheckbox(checkboxDoc, 2, StateOpen, Guard{Text: text("B")})
	if err != nil || out != strings.Replace(checkboxDoc, "  * [x] B", "  * [ ] B", 1) {
		t.Errorf("untick: %v\n%q", err, out)
	}
	crlf := strings.ReplaceAll(checkboxDoc, "\n", "\r\n")
	out, err = SetCheckbox(crlf, 4, StateDone, Guard{Text: text("VERIFY: go test ./..."), Count: 4})
	if err != nil || out != strings.Replace(crlf, "- [ ] VERIFY", "- [x] VERIFY", 1) {
		t.Errorf("crlf: %v\n%q", err, out)
	}
	if got := Checkboxes(crlf)[3].Text; got != "VERIFY: go test ./..." {
		t.Errorf("crlf text = %q", got)
	}
}

func TestSetCheckboxGuard(t *testing.T) {
	if _, err := SetCheckbox(checkboxDoc, 1, StateDone, Guard{Text: text("Step 1")}); !errors.Is(err, ErrCheckboxChanged) {
		t.Errorf("a different text: %v", err)
	}
	if _, err := SetCheckbox(checkboxDoc, 1, StateDone, Guard{Text: text("  **Step 1: A** ")}); err != nil {
		t.Errorf("the same text, spaced: %v", err)
	}
}

func TestSetCheckboxGuardsTheCountAndAnEmptyText(t *testing.T) {
	// Items added or removed above shift the indexes, even onto an identical text.
	if _, err := SetCheckbox(checkboxDoc, 1, StateDone, Guard{Text: text("**Step 1: A**"), Count: 5}); !errors.Is(err, ErrCheckboxChanged) {
		t.Errorf("another count: %v", err)
	}
	if _, err := SetCheckbox(checkboxDoc, 1, StateDone, Guard{Count: 4}); err != nil {
		t.Errorf("the same count: %v", err)
	}
	empty := "- [ ] \n- [ ] b\n"
	if _, err := SetCheckbox(empty, 2, StateDone, Guard{Text: text("")}); !errors.Is(err, ErrCheckboxChanged) {
		t.Errorf("an empty expected text is a guard: %v", err)
	}
	if out, err := SetCheckbox(empty, 1, StateDone, Guard{Text: text("")}); err != nil || out != "- [x] \n- [ ] b\n" {
		t.Errorf("an empty text that matches: %v %q", err, out)
	}
}

func TestSetCheckboxUnknownIndex(t *testing.T) {
	for _, i := range []int{0, 5, -1} {
		if _, err := SetCheckbox(checkboxDoc, i, StateDone, Guard{}); !errors.Is(err, ErrUnknownCheckbox) {
			t.Errorf("index %d: %v", i, err)
		}
	}
}
