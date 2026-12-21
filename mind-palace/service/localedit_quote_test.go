package service

import "testing"

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"0205-odj":              "0205-odj",
		"/home/me/notes/a-b.md": "/home/me/notes/a-b.md",
		"/tmp/it's here.md":     `'/tmp/it'\''s here.md'`,
		"a; rm -rf ~":           `'a; rm -rf ~'`,
		"":                      "''",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}
