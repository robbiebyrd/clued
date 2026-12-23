package value

import (
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// The text of a line is compared with a value that may hold types decoding
// does not give.
func TestDecodesTo(t *testing.T) {
	for _, c := range []struct {
		text string
		v    any
		want bool
	}{
		{`null`, nil, true},
		{`null`, false, false},
		{`{"a":[1,"x",true,null,{}]}`, map[string]any{"a": []any{1.0, "x", true, nil, map[string]any{}}}, true},
		{`{"a":1}`, map[string]any{"a": 2.0}, false},
		{`{"a":1}`, map[string]any{"b": 1.0}, false},
		{`{"a":null}`, map[string]any{"b": nil}, false},
		{`{"a":1}`, map[string]any{"a": 1.0, "b": nil}, false},
		{`{"a":1,"b":null}`, map[string]any{"a": 1.0}, false},
		{`[1]`, []any{1.0, 2.0}, false},
		{`[1,2]`, []any{1.0}, false},
		{`["1"]`, []any{1.0}, false},
		{`[]`, map[string]any{}, false},
		{`{}`, map[string]any(nil), false}, // its JSON is null
		{`null`, map[string]any(nil), true},
		{`[]`, []any(nil), false},
		{`{"a":{"n":1},"l":["x"]}`, map[string]any{"a": session.Doc{"n": 1}, "l": []string{"x"}}, true},
		{`{"a":{"n":1},"l":["x"]}`, map[string]any{"a": session.Doc{"n": 2}, "l": []string{"x"}}, false},
	} {
		if got := DecodesTo(c.text, c.v); got != c.want {
			t.Errorf("DecodesTo(%s, %#v) = %v, want %v", c.text, c.v, got, c.want)
		}
	}
}
