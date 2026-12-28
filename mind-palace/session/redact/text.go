package redact

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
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
	if !ok || !value.DecodesTo(masked, line) {
		return "", false
	}
	return masked, true
}

// maskStrings writes each string of a JSON text that masking changes as Value
// has it: a key as it is named among the keys of its object. What it makes of
// a text that is not JSON is not JSON either, or ok is false.
func (r *Redactor) maskStrings(text string) (masked string, ok bool) {
	renamed, tools, ok := readKeys(text)
	if !ok {
		return "", false
	}
	var out strings.Builder
	written := 0
	ok = eachString(text, tools, func(t jsonString) {
		m := t.s
		if !t.isKey {
			m, _ = apply(r.rules, t.s, t.at)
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

// field is a field of an object of a JSON text, by the number of the object.
type field struct {
	object int
	key    string
}

// readKeys gives what masking a string of a JSON text needs to know of the
// fields that can follow it, so the text is read before anything of it is
// written. renamed has the new names of the keys that Value renames, for each
// object that has one: a name depends on all keys of its object. tools has the
// fields whose last value is patchTool or scriptTool, with that value.
func readKeys(text string) (renamed map[int]map[string]string, tools map[field]string, ok bool) {
	objects := map[int]map[string]any{}
	tools = map[field]string{}
	ok = eachString(text, nil, func(t jsonString) {
		if !t.isKey {
			if (t.s == patchTool || t.s == scriptTool) && t.key != "" {
				tools[field{t.object, t.key}] = t.s
			}
			return
		}
		if len(tools) > 0 { // written over
			delete(tools, field{t.object, t.s})
		}
		if _, fired := apply(Builtin, t.s, place{}); len(fired) > 0 {
			objects[t.object] = map[string]any{}
		}
	})
	if !ok || len(objects) == 0 {
		return nil, tools, ok
	}
	eachString(text, nil, func(t jsonString) {
		if x, has := objects[t.object]; has && t.isKey {
			x[t.s] = nil
		}
	})
	renamed = make(map[int]map[string]string, len(objects))
	for n, x := range objects {
		renamed[n] = keys(x, map[string]bool{})
	}
	return renamed, tools, true
}

// jsonString is a string of a JSON text: s is what text[from:to] stands for,
// and object the number of the innermost object around it, in the order in
// which the objects begin. at is the place of a string that is not a key, and
// key the one that it is the value of, "" for an item of a list.
type jsonString struct {
	s                string
	from, to, object int
	isKey            bool
	key              string
	at               place
}

// level is an object or a list of a JSON text that is open.
type level struct {
	object int // the number of the innermost object, itself included
	list   bool
	at     place  // of the object, or of each item of the list
	key    string // of the object, the last one read
}

// next is the place of the next value in l.
func (l level) next(tools map[field]string) place {
	if l.list {
		return l.at
	}
	tool := ""
	if name := nameOf(l.key); name != "" {
		tool = tools[field{l.object, name}]
	}
	return l.at.field(l.key, tool)
}

// eachString calls visit with the strings of a JSON text, in order. Outside a
// string a quote begins one, a brace or bracket begins or ends an object or
// list, and only a key has a colon after it, so the text needs no parser that
// could lose its place. ok is false for a text that this shows not to be JSON.
// The places are right only with the tools of readKeys.
func eachString(text string, tools map[field]string, visit func(jsonString)) (ok bool) {
	open := []level{{list: true}} // what is around i, first the text itself
	objects := 0
	for i := 0; i < len(text); i++ {
		in := &open[len(open)-1]
		switch c := text[i]; c {
		case '{':
			objects++
			open = append(open, level{object: objects, at: in.next(tools)})
		case '[':
			open = append(open, level{object: in.object, list: true, at: in.next(tools).items()})
		case '}', ']':
			if len(open) == 1 || in.list != (c == ']') {
				return false
			}
			open = open[:len(open)-1]
		case '"':
			t := jsonString{from: i, to: stringEnd(text, i), object: in.object}
			if t.to < 0 {
				return false
			}
			if t.s, ok = unquoted(text[t.from:t.to]); !ok {
				return false
			}
			t.isKey = strings.HasPrefix(strings.TrimLeft(text[t.to:], " \t\r\n"), ":")
			if t.isKey {
				in.key = t.s
			} else {
				t.at, t.key = in.next(tools), in.key
			}
			visit(t)
			i = t.to - 1
		}
	}
	return len(open) == 1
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
