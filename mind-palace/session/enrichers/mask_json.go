package enrichers

import (
	"bytes"
	"encoding/json"
	"strings"
)

// maskStrings applies mask to every text and key of JSON as it is without
// its escapes: in "\nsk-…" the n of the escape would hide from \b where the
// credential starts. All that mask leaves alone stays byte for byte what it
// is; html tells whether a masked text is written with <, > and & escaped.
func maskStrings(encoded string, html bool, mask func(string) string) string {
	var out strings.Builder
	for {
		start := strings.IndexByte(encoded, '"')
		if start < 0 {
			break
		}
		end := start + 1
		for end < len(encoded) && encoded[end] != '"' {
			if encoded[end] == '\\' {
				end++
			}
			end++
		}
		if end >= len(encoded) { // not JSON
			break
		}
		end++
		out.WriteString(encoded[:start])
		out.WriteString(maskString(encoded[start:end], html, mask))
		encoded = encoded[end:]
	}
	out.WriteString(encoded)
	return out.String()
}

// maskString is maskStrings for one text in its quotes.
func maskString(quoted string, html bool, mask func(string) string) string {
	text := quoted[1 : len(quoted)-1]
	if strings.IndexByte(text, '\\') >= 0 && json.Unmarshal([]byte(quoted), &text) != nil {
		return quoted
	}
	masked := mask(text)
	if masked == text {
		return quoted
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(html)
	if enc.Encode(masked) != nil {
		return quoted
	}
	return strings.TrimSuffix(out.String(), "\n")
}

// maskText applies mask to text or, when text is a JSON object, list or
// string as the arguments of a Codex call are, to the texts and keys in it.
// Not to that JSON as a whole: the n of an escape is no part of an address.
func maskText(text string, mask func(string) string) string {
	start := strings.TrimLeft(text, " \t\r\n")
	if start == "" || !strings.Contains(`{["`, start[:1]) || !json.Valid([]byte(text)) {
		return mask(text)
	}
	return maskStrings(text, false, func(s string) string { return maskText(s, mask) })
}
