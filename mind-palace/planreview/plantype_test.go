package planreview

import (
	"strings"
	"testing"
)

func TestOnlyDesignsAreReviewed(t *testing.T) {
	for _, ok := range []string{"dsgn", "drft"} {
		if err := CheckPlanType(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"impl", "feat", ""} {
		if err := CheckPlanType(bad); err == nil || !strings.Contains(err.Error(), "only a design") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestKind(t *testing.T) {
	for name, want := range map[string]string{
		NameCodex: KindCLI, NameClaude: KindCLI, NameAntigravity: KindCLI,
		NameOpenAI: KindAPI, NameGemini: KindAPI, NameAnthropic: KindAPI, "gemini-cli": "", "other": "",
	} {
		if got := Kind(name); got != want {
			t.Errorf("Kind(%s) = %q, want %q", name, got, want)
		}
	}
	// A dropped name is as unknown as any other.
	if _, err := Find(All(Settings{}), "gemini-cli"); err == nil || !strings.Contains(err.Error(), "unknown reviewer") {
		t.Errorf("gemini-cli: %v", err)
	}
	for _, r := range All(Settings{}) {
		if Kind(r.Name()) == "" {
			t.Errorf("%s has no kind", r.Name())
		}
	}
}
