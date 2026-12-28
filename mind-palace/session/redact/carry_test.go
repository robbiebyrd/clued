package redact

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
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

// Codex records an edit as one text, a unified diff. It is masked as the same
// edit is when it is recorded line by line.
func TestPrivateSpanInAUnifiedDiff(t *testing.T) {
	r, _ := New([]string{`corp-[0-9]+`})
	for name, c := range map[string]struct{ diff, want string }{
		"a removed closing tag": {
			"@@ -1,4 +1,5 @@\n <private>\n-s1</private>\n+s2\n+s3</private>\n a\n",
			"@@ -1,4 +1,5 @@\n [PRIVATE]\n-[PRIVATE]\n+[PRIVATE]\n+[PRIVATE]\n a\n",
		},
		"an added closing tag": {
			"@@ -1,3 +1,3 @@\n <private>\n+s1</private>\n-s2\n+a\n s3\n",
			"@@ -1,3 +1,3 @@\n [PRIVATE]\n+[PRIVATE]\n-[PRIVATE]\n+a\n [PRIVATE]\n",
		},
		"a removed opening tag": {
			"@@ -1,3 +1,2 @@\n-<private>\n+a\n s1\n-</private>\n b\n",
			"@@ -1,3 +1,2 @@\n-[PRIVATE]\n+a\n [PRIVATE]\n-[PRIVATE]\n b\n",
		},
		"the hunks of a file": {
			"@@ -1 +1,2 @@\n a <private>s1\n+s2\n@@ -9,2 +10,2 @@\n-s3</private>\n+s4</private> corp-1\n b\n",
			"@@ -1 +1,2 @@\n a [PRIVATE]\n+[PRIVATE]\n@@ -9,2 +10,2 @@\n-[PRIVATE]\n+[PRIVATE] [REDACTED:pattern-1]\n b\n",
		},
		"the text of a header is an unchanged line": {
			"@@ -1 +1 @@ a <private>s1\n-s2\n+s3\n@@ -9 +9 @@ -s4</private><private>\n s5</private>\n@@ -19 +19 @@ b\n+c\n",
			"@@ -1 +1 @@ a [PRIVATE]\n-[PRIVATE]\n+[PRIVATE]\n@@ -9 +9 @@ [PRIVATE][PRIVATE]\n [PRIVATE]\n@@ -19 +19 @@ b\n+c\n",
		},
		"what only begins as a header": {
			"@@ -1 +1 @@\n+<private>\n@@ s1 @@\n@@ -1 +1 @@s2\n",
			"@@ -1 +1 @@\n+[PRIVATE]\n[PRIVATE]\n[PRIVATE]\n",
		},
		"lines that look like those of a file": {
			"@@ -1,2 +1,2 @@\n <private>\n--- s1</private>\n+++ s2\n",
			"@@ -1,2 +1,2 @@\n [PRIVATE]\n-[PRIVATE]\n+[PRIVATE]\n",
		},
		"no newline at the end": {
			"@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+<private>s1\n\\ No newline at end of file\n",
			"@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+[PRIVATE]\n\\[PRIVATE]\n",
		},
		"a diff that is cut off":  {"@@ -1 +1,2 @@\n+<private>\n+s1", "@@ -1 +1,2 @@\n+[PRIVATE]\n+[PRIVATE]"},
		"a span within a line":    {"@@ -1 +1 @@\n-a <private>s1</private> b\n+c\n", "@@ -1 +1 @@\n-a [PRIVATE] b\n+c\n"},
		"a closing tag alone":     {"@@ -1 +1 @@\n-a</private>\n+b\n", "@@ -1 +1 @@\n-a</private>\n+b\n"},
		"a moved file, unchanged": {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			// Nothing runs on into the diff of the other file.
			text := func(diff string) string {
				raw, err := json.Marshal(map[string]any{"changes": map[string]any{
					"/a": map[string]any{"type": "update", "unified_diff": diff, "move_path": "/c"},
					"/b": map[string]any{"type": "update", "unified_diff": "@@ -1 +1 @@\n-kept\n+kept\n", "move_path": nil},
				}})
				if err != nil {
					t.Fatal(err)
				}
				return string(raw)
			}
			got := sameAsValue(t, r, text(c.diff))
			if !reflect.DeepEqual(decoded(t, got), decoded(t, text(c.want))) {
				t.Errorf("masked = %s\nwant     %s", got, text(c.want))
			}
			if again := sameAsValue(t, r, got); again != got {
				t.Errorf("masked again = %s", again)
			}
		})
	}
}

// The two ways to record an edit are masked alike, whatever its lines are.
func TestUnifiedDiffIsMaskedAsItsLinesAre(t *testing.T) {
	r, _ := New(nil)
	rnd := rand.New(rand.NewPCG(1, 2))
	parts := []string{openPrivate, closePrivate, "a", "b", " ", "-", "+", "@@"}
	for range 5_000 {
		diff, lines := "", []any{}
		for range rnd.IntN(8) {
			line := []string{" ", "+", "-", `\`}[rnd.IntN(4)]
			for range rnd.IntN(4) {
				line += parts[rnd.IntN(len(parts))]
			}
			diff, lines = diff+line+"\n", append(lines, line)
		}
		got, _ := r.Value(map[string]any{"unified_diff": diff, "structuredPatch": []any{map[string]any{"lines": lines}}})
		want := ""
		for _, line := range got.(map[string]any)["structuredPatch"].([]any)[0].(map[string]any)["lines"].([]any) {
			want += line.(string) + "\n"
		}
		if masked := got.(map[string]any)["unified_diff"]; masked != want {
			t.Fatalf("%q\nbecame %q\nwant   %q", diff, masked, want)
		}
	}
}

// Only the field that Codex writes a diff to is read as one.
func TestNoOtherTextIsReadAsADiff(t *testing.T) {
	r, _ := New(nil)
	const diff = "@@ -1,2 +1,2 @@\n <private>\n-s1</private>\n+a\n"
	got, _ := r.Value(map[string]any{"diff": diff, "unified_diff": []any{diff}})
	const want = "@@ -1,2 +1,2 @@\n [PRIVATE]\n+a\n"
	if !reflect.DeepEqual(got, any(map[string]any{"diff": want, "unified_diff": []any{want}})) {
		t.Errorf("got %q", got)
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
