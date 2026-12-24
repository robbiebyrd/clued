package enrichers

import (
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// The login in an address is masked like a credential, and the rest of the
// address stays.
const (
	loginPw     = "pwTESTFAKE0a"
	loginIn     = "https://me:" + loginPw + "@example.com/a.git"
	loginMasked = "https://[REDACTED:url-login]@example.com/a.git"
)

func TestSearchTextMasksLoginsInArguments(t *testing.T) {
	for _, beside := range besides {
		for place, input := range inArguments(t, "x"+beside+loginIn+beside+" y") {
			want := callLines(t, inArguments(t, "x"+beside+loginMasked+beside+" y")[place])
			for agent, doc := range callLines(t, input) {
				for _, e := range []session.Enricher{SearchText, PrivacyRedact} {
					if got, want := enrichOf(t, e, doc), enrichOf(t, e, want[agent]); got != want {
						t.Errorf("%s, %s after %q in %s:\n got %s\nwant %s", e.Name, agent, beside, place, got, want)
					}
				}
			}
		}
	}
}

func TestLoginsAreMaskedBehindAnyEscape(t *testing.T) {
	for _, beside := range append([]string{"\x00", "\x1f", "\u2029"}, besides...) {
		masked := secretPlaces(t, "PATH=/bin"+beside+loginMasked+beside+"END")
		for place, doc := range secretPlaces(t, "PATH=/bin"+beside+loginIn+beside+"END") {
			for _, e := range []session.Enricher{SearchText, PrivacyRedact} {
				if got, want := enrichOf(t, e, doc), enrichOf(t, e, masked[place]); got != want {
					t.Errorf("%s after %q in %s:\n got %s\nwant %s", e.Name, beside, place, got, want)
				}
			}
		}
	}
}

// TestSearchTextOfACutLogin: a cut inside the login leaves no part of it, in
// the arguments of a call and in a part that Codex added.
func TestSearchTextOfACutLogin(t *testing.T) {
	more := strings.Repeat(" more", 20)
	for at := range len(loginIn) + 1 {
		texts := map[string]string{}
		for agent, doc := range callLines(t, map[string]any{"command": strings.Repeat("a", 487-at) + " " + loginIn + more}) {
			texts[agent] = enrichOf(t, SearchText, doc).(string)
		}
		texts["a part Codex added"] = enrichOf(t, SearchText, injectedMessage(t, strings.Repeat("a", 1023-at)+" "+loginIn+more, "Go on.")).(string)
		for place, text := range texts {
			if strings.Contains(text, "me:") || strings.Contains(text, "pw") || strings.Contains(strings.ReplaceAll(text, "[REDACTED:url-login]", ""), "[RED") {
				t.Errorf("%s, cut after %d bytes: the text ends in %q", place, at, tail(text))
			}
		}
	}
}

// TestPrivacyRedactTakesNoLoginForAnAddress: "secret@example.com" is the form
// of an e-mail address, and the user name before it would stay.
func TestPrivacyRedactTakesNoLoginForAnAddress(t *testing.T) {
	if got, want := privacyRedactOf(t, loginIn+" me@example.com"), loginMasked+" [REDACTED:email]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
