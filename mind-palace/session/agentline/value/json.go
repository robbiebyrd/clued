package value

import (
	"encoding/json"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// OwnOriginal is what a store answers for the original text it holds beside
// line: l, or l without a text when that text does not decode to the line. A
// server from before the original text writes a line again without touching
// it, so after a rollback the text can be that of the earlier line, and hold
// what is masked in the line now.
func OwnOriginal(l session.OriginalLine, line any) session.OriginalLine {
	if l.Original != "" && !DecodesTo(l.Original, line) {
		return session.OriginalLine{Seq: l.Seq}
	}
	return l
}

// DecodesTo reports whether text is the JSON of v. v may hold types that
// decoding does not give, such as a session.Doc; its own JSON has none.
func DecodesTo(text string, v any) bool {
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
