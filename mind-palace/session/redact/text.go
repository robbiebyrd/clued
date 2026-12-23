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
// text of which that cannot be said: one that is not JSON, or not UTF-8.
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
	masked, ok = r.maskStrings(text)
	if !ok || !decodesTo(masked, line) {
		return "", false
	}
	return masked, true
}

// maskStrings writes each string of a JSON text that masking changes as Value
// has it: a key as it is named among the keys of its object. What it makes of
// a text that is not JSON is not JSON either, or ok is false.
func (r *Redactor) maskStrings(text string) (masked string, ok bool) {
	renamed, ok := maskedKeys(text)
	if !ok {
		return "", false
	}
	var out strings.Builder
	written := 0
	ok = eachString(text, func(t jsonString) {
		m := t.s
		if !t.isKey {
			m, _ = r.String(t.s)
		} else if name, has := renamed[t.object][t.s]; has {
			m = name
		}
		if m != t.s {
			out.WriteString(text[written:t.from])
			out.WriteString(quoted(m))
			written = t.to
		}
	})
	if !ok {
		return "", false
	}
	out.WriteString(text[written:])
	return out.String(), true
}

// maskedKeys gives the new names of the keys that Value renames, for each
// object of a JSON text that has one, by the number of the object. A name
// depends on all keys of its object, also on those that follow it, so the
// text is read before anything of it is written.
func maskedKeys(text string) (renamed map[int]map[string]string, ok bool) {
	objects := map[int]map[string]any{}
	ok = eachString(text, func(t jsonString) {
		if !t.isKey {
			return
		}
		if _, fired := apply(Builtin, t.s); len(fired) > 0 {
			objects[t.object] = map[string]any{}
		}
	})
	if !ok || len(objects) == 0 {
		return nil, ok
	}
	eachString(text, func(t jsonString) {
		if x, has := objects[t.object]; has && t.isKey {
			x[t.s] = nil
		}
	})
	renamed = make(map[int]map[string]string, len(objects))
	for n, x := range objects {
		renamed[n] = keys(x, map[string]bool{})
	}
	return renamed, true
}

// jsonString is a string of a JSON text: s is what text[from:to] stands for,
// and object the number of the innermost object around it, in the order in
// which the objects begin.
type jsonString struct {
	s                string
	from, to, object int
	isKey            bool
}

// eachString calls visit with the strings of a JSON text, in order. Outside a
// string a quote begins one, a brace begins or ends an object, and only a key
// has a colon after it, so the text needs no parser that could lose its
// place. ok is false for a text that this shows not to be JSON.
func eachString(text string, visit func(jsonString)) (ok bool) {
	var open []int // the objects around i
	objects := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '{':
			objects++
			open = append(open, objects)
		case '}':
			if len(open) == 0 {
				return false
			}
			open = open[:len(open)-1]
		case '"':
			t := jsonString{from: i, to: stringEnd(text, i)}
			if t.to < 0 {
				return false
			}
			if t.s, ok = unquoted(text[t.from:t.to]); !ok {
				return false
			}
			t.isKey = strings.HasPrefix(strings.TrimLeft(text[t.to:], " \t\r\n"), ":")
			if len(open) > 0 {
				t.object = open[len(open)-1]
			}
			visit(t)
			i = t.to - 1
		}
	}
	return len(open) == 0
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
