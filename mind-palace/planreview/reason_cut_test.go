package planreview

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A reason is cut only after it is masked: half a path or half a private
// text is not recognised any more.
func TestAReasonIsMaskedBeforeItIsCut(t *testing.T) {
	const private = "the merger with Initech"
	in := input
	in.Content = "# Plan\n\n<private>" + private + "</private>\n"
	in.Dir = filepath.Join(t.TempDir(), "secret-folder")
	if err := os.Mkdir(in.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	folder, err := filepath.EvalSymlinks(in.Dir)
	if err != nil {
		t.Fatal(err)
	}
	check := func(what, reason, hidden string) {
		t.Helper()
		if len(reason) > maxReason+len("…") {
			t.Errorf("%s: the reason has %d bytes", what, len(reason))
		}
		if strings.Contains(reason, hidden[:8]) {
			t.Errorf("%s: the reason still has a part of %q: …%s", what, hidden, reason[strings.Index(reason, hidden[:8]):])
		}
	}
	for _, at := range []int{maxReason - 10, maxReason - 20} {
		for what, hidden := range map[string]string{"folder": folder, "private text": private} {
			text := strings.Repeat("x ", at/2) + hidden + " and more " + strings.Repeat("y", maxReason)
			r := mustRun(t, []Reviewer{&fake{name: "a", review: failing(errors.New(text))}}, in, Options{}).Reviews[0]
			check(what+" in an error", r.Reason, hidden)
			if !strings.HasSuffix(r.Reason, "…") {
				t.Errorf("%s: a cut does not show: %q", what, r.Reason[len(r.Reason)-20:])
			}
		}
	}
	// What a CLI says goes through cliMessage first, wherever the text stands.
	for _, at := range []int{280, 290, maxReason - 40, maxReason - 30} {
		for what, hidden := range map[string]string{"folder": folder, "private text": private} {
			fakeCLI(t, NameClaude, fakeConfig{SignedIn: true, Review: fakeAnswer{Code: 1, Stderr: strings.Repeat("x ", at/2) + hidden + " and more"}})
			r := mustRun(t, []Reviewer{claudeReviewer{}}, in, Options{}).Reviews[0]
			check(what+" from a CLI", r.Reason, hidden)
		}
	}
}
