package session

import "strings"

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// Snippet is up to max bytes of text around the first case-insensitive
// occurrence of any of terms (the start of text when none occurs), with …
// marking cut ends and whitespace runs collapsed.
func Snippet(text string, terms []string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) <= max {
		return text
	}
	lower := strings.ToLower(text)
	at := -1
	for _, t := range terms {
		if t = strings.ToLower(strings.TrimSpace(t)); t == "" {
			continue
		}
		if i := strings.Index(lower, t); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	start := 0
	if at > max/3 {
		start = at - max/3
	}
	for start > 0 && !isRuneStart(text[start]) {
		start--
	}
	end := min(start+max, len(text))
	for end < len(text) && !isRuneStart(text[end]) {
		end--
	}
	out := text[start:end]
	if start > 0 {
		out = "…" + out
	}
	if end < len(text) {
		out += "…"
	}
	return out
}
