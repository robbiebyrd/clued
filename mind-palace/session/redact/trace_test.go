package redact

import (
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
)

func TestHidden(t *testing.T) {
	const key = "sk-abcdefghijklmnopqrstuvwxyz"
	for name, c := range map[string]struct {
		patterns []string
		text     string
		want     string // without private spans
		hidden   []string
	}{
		"nothing":                     {nil, "fix ACME-1", "fix ACME-1", nil},
		"a built-in rule":             {nil, "a " + key + " b", "a " + key + " b", []string{key + "=[REDACTED:api-key]"}},
		"an escape stays":             {nil, `a\n` + key, `a\n` + key, []string{key + "=[REDACTED:api-key]"}},
		"a login":                     {nil, "https://me:pw@host/x", "https://me:pw@host/x", []string{"me:pw=[REDACTED:url-login]"}},
		"a private span":              {nil, "a <private>b</private>c", "a c", nil},
		"a rule across a span":        {[]string{`a \[PRIVATE\]c`}, "a <private>b</private>cd", "a cd", []string{"a c=[REDACTED:pattern-1]"}},
		"a rule that a span breaks":   {[]string{"ac"}, "a<private>b</private>c", "ac", nil},
		"rules one after the other":   {[]string{"b", "d"}, "abcde", "abcde", []string{"b=[REDACTED:pattern-1]", "d=[REDACTED:pattern-2]"}},
		"a rule over an earlier mark": {[]string{"b", `a\S+d`}, "xabcde", "xabcde", []string{"abcd=[REDACTED:pattern-2]"}},
		"a rule in an earlier mark":   {[]string{"b", "ACT"}, "abc", "abc", []string{"b=[RED[REDACTED:pattern-2]ED:pattern-1]"}},
		"an empty match":              {[]string{"q*"}, "ab", "ab", nil},
	} {
		r, errs := New(c.patterns)
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		text := Place{}.Text(c.text).Public
		hidden := r.Hidden(Place{}.Text(c.text))
		var got []string
		for _, h := range hidden {
			got = append(got, text[h.From:h.To]+"="+h.Mark)
		}
		if text != c.want || !reflect.DeepEqual(got, c.hidden) {
			t.Errorf("%s: %q, %q; want %q, %q", name, text, got, c.want, c.hidden)
		}
	}
	if hidden := (*Redactor)(nil).Hidden(Place{}.Text(key)); hidden != nil {
		t.Errorf("without a redactor: %v", hidden)
	}
}

// What Hidden reports is what Value masks, for any text and any rules.
func TestHiddenIsWhatValueMasks(t *testing.T) {
	parts := []string{"<private>", "</private>", "sk-abcdefghijklmnopqrstuvwxyz", "ghp_" + strings.Repeat("a1", 18), "https://", "me:pw@", "token@", "host/",
		"https%3A%2F%2F", "me%3Apw%40", "ACME-1", "project ", " ", "\n", `\n`, "[PRIVATE]", "[REDACTED:api-key]", "é", "-", "x"}
	patterns := []string{`project ACME-\d`, `x*`, `\S+host`, `REDACTED`, `\]\S`, `(?m)^.`, `E\W`, `\[P.*?\]`, `$`}
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 1500 {
		var b strings.Builder
		for range rnd.IntN(12) {
			b.WriteString(parts[rnd.IntN(len(parts))])
		}
		var extra []string
		for range rnd.IntN(4) {
			extra = append(extra, patterns[rnd.IntN(len(patterns))])
		}
		r, _ := New(extra)
		// The parts as the strings of a list and as the lines of an edit, also of
		// one that is a single text, a diff, a patch or a script: a span runs on from one into the next.
		half := b.Len() / 2
		list := []any{b.String()[:half], b.String()[half:]}
		lists := map[string]any{"a": list, "structuredPatch": []any{map[string]any{"lines": []any{"-" + list[0].(string), "+" + list[1].(string), " x"}}},
			"unified_diff": "@@ -1 +1 @@\n-" + list[0].(string) + "\n+" + list[1].(string) + "\n x\n",
			"name":         "apply_patch", "input": "*** Begin Patch\n*** Update File: a\n@@\n-" + list[0].(string) + "\n+" + list[1].(string) + "\n x\n*** End Patch",
			"b":         map[string]any{"name": "exec", "input": b.String()},
			"arguments": `{"a":"` + strings.NewReplacer("\n", `\n`, "-", `\"`).Replace(b.String()) + `"}`}
		want, _ := r.Value(lists)
		var walk func(v, want any, at Place)
		walk = func(v, want any, at Place) {
			switch v := v.(type) {
			case string:
				text := at.Text(v)
				if masked, done := r.trace(text); masked != want || replace(text.Public, done) != want {
					t.Fatalf("%q in %q with %q:\ntrace %q\nedits %q\nValue %q", v, lists, extra, masked, replace(text.Public, done), want)
				}
			case []any:
				items := at.Items()
				for i := range v {
					walk(v[i], want.([]any)[i], items)
				}
			case map[string]any:
				for k := range v {
					walk(v[k], want.(map[string]any)[k], at.Field(v, k))
				}
			}
		}
		walk(lists, want, Place{})
	}
}
