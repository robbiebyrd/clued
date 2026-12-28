package redact

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Every case is masked as a value and as the text that says the same: a span
// is carried on in both or in none.
func TestPrivateSpanOverSeveralStrings(t *testing.T) {
	r, _ := New([]string{`corp-[0-9]+`})
	// patch is a structured patch of hunks, each the lines of one.
	patch := func(hunks ...[]string) string {
		list := []any{}
		for i, lines := range hunks {
			list = append(list, map[string]any{"oldStart": 10 * i, "oldLines": 3, "newStart": 10 * i, "newLines": 3, "lines": lines})
		}
		raw, err := json.Marshal(map[string]any{"filePath": "/a.txt", "structuredPatch": list})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for name, c := range map[string]struct{ text, want string }{
		"the lines of a patch": {
			patch([]string{" a", "+b <private>s1", "+s2", "+", "+s3</private> c", " d"}),
			patch([]string{" a", "+b [PRIVATE]", "+[PRIVATE]", "+[PRIVATE]", "+[PRIVATE] c", " d"}),
		},
		"a patch in which the span never closes": {
			patch([]string{" <private>", "-s1", "+s2", `\ No newline at end of file`, "s3", ""}),
			patch([]string{" [PRIVATE]", "-[PRIVATE]", "+[PRIVATE]", `\[PRIVATE]`, "[PRIVATE]", "[PRIVATE]"}),
		},
		"the hunks of a patch": {
			patch([]string{" <private>", "+s1"}, []string{" s2", "+s3", " </private>", " a"}, []string{"+b"}),
			patch([]string{" [PRIVATE]", "+[PRIVATE]"}, []string{" [PRIVATE]", "+[PRIVATE]", " [PRIVATE]", " a"}, []string{"+b"}),
		},
		"a patch that replaces the closing line": {
			patch([]string{" <private>", "-s1", "-s2</private>", "+s3", "+s4</private>", " a"}),
			patch([]string{" [PRIVATE]", "-[PRIVATE]", "-[PRIVATE]", "+[PRIVATE]", "+[PRIVATE]", " a"}),
		},
		"a patch that replaces the opening line": {
			patch([]string{"-<private>", "+  <private>", " s1", " </private>", " a"}),
			patch([]string{"-[PRIVATE]", "+  [PRIVATE]", " [PRIVATE]", " [PRIVATE]", " a"}),
		},
		"a patch that makes lines private": {
			patch([]string{" a", "+<private>", " s1", "+</private>", " b"}),
			patch([]string{" a", "+[PRIVATE]", " [PRIVATE]", "+[PRIVATE]", " b"}),
		},
		"a patch that makes lines public": {
			patch([]string{"-<private>", " s1", "+a", "-</private>", " b"}),
			patch([]string{"-[PRIVATE]", " [PRIVATE]", "+a", "-[PRIVATE]", " b"}),
		},
		"arguments": {
			`{"command":["run","-m","a <private>s1","-s2","","<private>s3</private>s4","s5</private> corp-1","-b"]}`,
			`{"command":["run","-m","a [PRIVATE]","[PRIVATE]","[PRIVATE]","[PRIVATE]","[PRIVATE] [REDACTED:pattern-1]","-b"]}`,
		},
		"content blocks": {
			`{"content":[{"type":"text","text":"a <private>s1"},{"type":"image","id":"i1"},{"text":"s2","type":"text"},{"type":"text","text":"s3</private> b"},{"type":"text","text":"c"}]}`,
			`{"content":[{"type":"text","text":"a [PRIVATE]"},{"type":"image","id":"i1"},{"text":"[PRIVATE]","type":"text"},{"type":"text","text":"[PRIVATE] b"},{"type":"text","text":"c"}]}`,
		},
		"no other field of a block": {
			`{"content":[{"type":"text","text":"<private>s1"},{"type":"tool_use","id":"i1","name":"Bash","input":{"command":"ls","text":"t"}},{"type":"tool_result","content":"out"},{"type":"tool_result","content":[{"type":"text","text":"in"}]},{"text":["x"]}]}`,
			`{"content":[{"type":"text","text":"[PRIVATE]"},{"type":"tool_use","id":"i1","name":"Bash","input":{"command":"ls","text":"t"}},{"type":"tool_result","content":"out"},{"type":"tool_result","content":[{"type":"text","text":"in"}]},{"text":["x"]}]}`,
		},
		"not from field to field, nor into or out of a list": {
			`{"a":"<private>s1","b":"kept","text":"kept","l":["kept",["<private>s2","s3"],"kept"],"m":["kept"],"lines":["kept"]}`,
			`{"a":"[PRIVATE]","b":"kept","text":"kept","l":["kept",["[PRIVATE]","[PRIVATE]"],"kept"],"m":["kept"],"lines":["kept"]}`,
		},
		"a closing tag alone": {
			`{"structuredPatch":[{"lines":[" a","+b</private>"," c"]}],"l":["a</private>","b"]}`,
			`{"structuredPatch":[{"lines":[" a","+b</private>"," c"]}],"l":["a</private>","b"]}`,
		},
		"tags written with escapes": {
			`{ "l" : [ "\u003cprivate\u003es1" , 1.0, "s2", "s3<\/private>\u0020a", "\u0062" ] }`,
			`{ "l" : [ "[PRIVATE]" , 1.0, "[PRIVATE]", "[PRIVATE] a", "\u0062" ] }`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := sameAsValue(t, r, c.text)
			if got != c.want {
				t.Errorf("masked = %s\nwant     %s", got, c.want)
			}
			if again := sameAsValue(t, r, got); again != got {
				t.Errorf("masked again = %s", again)
			}
			if _, fired := r.Value(decoded(t, c.text)); slices.Contains(fired, PrivateRule) != (c.text != c.want) {
				t.Errorf("the rules that fired are %q", fired)
			}
		})
	}
}

// A list is private exactly where the text of its items, one after another, is.
func TestCarriedSpanIsThatOfTheWholeText(t *testing.T) {
	r, _ := New(nil)
	parts := []string{openPrivate, closePrivate, "a", ""}
	var check func(items []any, more int)
	check = func(items []any, more int) {
		if more == 0 {
			depth := 0
			want := make([]any, len(items))
			for i, item := range items {
				want[i] = item
				if depth > 0 || item == openPrivate {
					want[i] = "[PRIVATE]"
				}
				switch {
				case item == openPrivate:
					depth++
				case item == closePrivate && depth > 0:
					depth--
				}
			}
			if got, _ := r.Value(items); !reflect.DeepEqual(got, any(want)) {
				t.Fatalf("%q became %q, want %q", items, got, want)
			}
			return
		}
		for _, part := range parts {
			check(append(slices.Clone(items), part), more-1)
		}
	}
	check(nil, 6)
}

// Value masks a copy: the caller's list stays as it was.
func TestValueLeavesWhatItWasGiven(t *testing.T) {
	r, _ := New(nil)
	in := []any{"<private>s1", "s2"}
	if got, _ := r.Value(in); !reflect.DeepEqual(got, []any{"[PRIVATE]", "[PRIVATE]"}) || in[1] != "s2" {
		t.Errorf("got %q from %q", got, in)
	}
}

func TestManyPrivateItemsAreReadInLinearTime(t *testing.T) {
	r, _ := New(nil)
	const n = 100_000
	text := `["<private>"` + strings.Repeat(`,"<private>a","b</private>"`, n) + `]`
	if got := sameAsValue(t, r, text); got != `["[PRIVATE]"`+strings.Repeat(`,"[PRIVATE]"`, 2*n)+`]` {
		t.Errorf("got %.60s", got)
	}
}

func BenchmarkValueWithoutPrivateText(b *testing.B) {
	r, _ := New(nil)
	var lines []any
	for i := range 20_000 {
		lines = append(lines, fmt.Sprintf("+line %d of a file with nothing to hide", i))
	}
	v := map[string]any{"structuredPatch": []any{map[string]any{"lines": lines}}}
	b.ReportAllocs()
	for b.Loop() {
		r.Value(v)
	}
}
