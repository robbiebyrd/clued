package session

import (
	"strings"
	"testing"
)

func TestSnippet(t *testing.T) {
	text := strings.Repeat("filler words here ", 30) + "the OAuth migration broke login " + strings.Repeat("more filler ", 30)
	s := Snippet(text, []string{"oauth"}, 80)
	if !strings.Contains(s, "OAuth migration") || !strings.HasPrefix(s, "…") || !strings.HasSuffix(s, "…") || len(s) > 80+2*len("…") {
		t.Errorf("Snippet = %q", s)
	}
	if s := Snippet("short   text", []string{"x"}, 80); s != "short text" {
		t.Errorf("short = %q", s)
	}
	if s := Snippet(strings.Repeat("é", 100), nil, 11); !strings.HasSuffix(s, "…") {
		t.Errorf("rune boundary = %q", s)
	}
}
