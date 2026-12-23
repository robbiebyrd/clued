package redact

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// JSONText masks the strings of a JSON text in place: each one that Value
// changes is written anew, and every other byte stays as it is. The result
// decodes to Value of the decoded text. ok is false, and masked empty, for a
// text of which that cannot be said: one that is not JSON, or not UTF-8, and
// one where two keys of an object become the same.
func (r *Redactor) JSONText(text string) (masked string, ok bool) {
	var v any
	if json.Unmarshal([]byte(text), &v) != nil {
		return "", false
	}
	want, _ := r.Value(v)
	return r.lineText(text, want)
}

// lineText is JSONText for a text whose masked value the caller has: ok is
// false also when the text is not the one of line.
func (r *Redactor) lineText(text string, line any) (masked string, ok bool) {
	if !utf8.ValidString(text) {
		return "", false
	}
	masked, ok = maskStrings(text, func(v any) any {
		out, _ := r.Value(v)
		return out
	})
	if !ok || !decodesTo(masked, line) {
		return "", false
	}
	return masked, true
}

// maskStrings writes each string of a JSON text that value changes as value
// has it, a key as value has the key of an object. In JSON a quote outside a
// string begins one, and only a key has a colon after it, so the text needs
// no parser that could lose its place. What it makes of a text that is not
// JSON is not JSON either, or ok is false.
func maskStrings(text string, value func(any) any) (masked string, ok bool) {
	var out strings.Builder
	rest := text
	for {
		from := strings.IndexByte(rest, '"')
		if from < 0 {
			out.WriteString(rest)
			return out.String(), true
		}
		to := stringEnd(rest, from)
		if to < 0 {
			return "", false
		}
		s, ok := unquoted(rest[from:to])
		if !ok {
			return "", false
		}
		after := strings.TrimLeft(rest[to:], " \t\r\n")
		m, ok := maskString(s, strings.HasPrefix(after, ":"), value)
		if !ok {
			return "", false
		}
		out.WriteString(rest[:from])
		if m == s {
			out.WriteString(rest[from:to])
		} else {
			out.WriteString(quoted(m))
		}
		rest = rest[to:]
	}
}

// stringEnd is the index after the string that begins at from, -1 when the
// string does not end.
func stringEnd(text string, from int) int {
	for i := from + 1; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return -1
}

// unquoted is the string that a JSON string of valid UTF-8 stands for. One
// without an escape or a control character, as most are, is what its quotes
// hold.
func unquoted(text string) (s string, ok bool) {
	s = text[1 : len(text)-1]
	for i := range len(s) {
		if s[i] == '\\' || s[i] < ' ' {
			err := json.Unmarshal([]byte(text), &s)
			return s, err == nil
		}
	}
	return s, true
}

func maskString(s string, isKey bool, value func(any) any) (string, bool) {
	if !isKey {
		m, ok := value(s).(string)
		return m, ok
	}
	object, ok := value(map[string]any{s: nil}).(map[string]any)
	if !ok || len(object) != 1 {
		return "", false
	}
	for k := range object {
		s = k
	}
	return s, true
}

// quoted is s as a JSON string, with no more escapes than JSON needs.
func quoted(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	return strings.TrimSuffix(b.String(), "\n")
}

// decodesTo reports whether text is the JSON of v. v may hold types that
// decoding does not give, such as a session.Doc; its own JSON has none.
func decodesTo(text string, v any) bool {
	var got, want any
	if json.Unmarshal([]byte(text), &got) != nil {
		return false
	}
	if sameValue(got, v) {
		return true
	}
	raw, err := json.Marshal(v)
	return err == nil && json.Unmarshal(raw, &want) == nil && sameValue(got, want)
}

// sameValue reports whether two decoded JSON values are equal, and false for
// any type that decoding does not give. For a line of many small values it
// takes a fraction of the time of reflect.DeepEqual.
func sameValue(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || y == nil || len(x) != len(y) {
			return false
		}
		for k, e := range x {
			if other, ok := y[k]; !ok || !sameValue(e, other) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || y == nil || len(x) != len(y) {
			return false
		}
		for i, e := range x {
			if !sameValue(e, y[i]) {
				return false
			}
		}
		return true
	case string:
		y, ok := b.(string)
		return ok && x == y
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	}
	return a == nil && b == nil
}
