package redact

import (
	"encoding/json"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
)

// The tags without an escape.
const (
	openPrivate  = "<private>"
	closePrivate = "</private>"
)

// The ways to write the signs of a tag.
var (
	lessThans    = []string{"<", `\u003c`, `\u003C`, `\x3c`, `\x3C`, `\u{3c}`, `\u{003C}`, `\74`, `\074`, `\\u003c`, `\\\\x3c`}
	greaterThans = []string{">", `\u003e`, `\u003E`, `\x3e`, `\x3E`, `\u{3e}`, `\u{003E}`, `\76`, `\076`, `\\u003e`, `\\\\x3e`}
	slashes      = []string{"/", `\/`, `\\/`, `\u002f`, `\u002F`, `\x2f`, `\u{2f}`, `\57`, `\057`, `\\\u002f`}
)

// Every spelling of the opening tag begins a span, and every one of the closing
// tag ends it, also when the signs of one tag are written in different ways.
func TestEverySpellingOfATagCounts(t *testing.T) {
	r, _ := New(nil)
	var opening, closing []string
	for _, lt := range lessThans {
		for _, gt := range greaterThans {
			opening = append(opening, lt+"private"+gt)
			for _, slash := range slashes {
				closing = append(closing, lt+slash+"private"+gt)
			}
		}
	}
	check := func(open, end string) {
		text, want := "a "+open+"s1"+end+" b", "a [PRIVATE] b"
		if open == openPrivate && end != closePrivate {
			want = "a [PRIVATE]"
		}
		if got, fired := r.String(text); got != want || !reflect.DeepEqual(fired, []string{PrivateRule}) {
			t.Errorf("%q became %q, %q; want %q", text, got, fired, want)
		}
		if got := StripPrivate(text); got != strings.Replace(want, privateMark, "", 1) {
			t.Errorf("%q was stripped to %q", text, got)
		}
		if got := PrivateTexts(text); want == "a [PRIVATE] b" && !reflect.DeepEqual(got, []string{"s1"}) {
			t.Errorf("the spans of %q are %q", text, got)
		}
		if got := (Place{}).Text(text); r.Hidden(got) != nil || replace(got.Public, got.spans) != want {
			t.Errorf("%q read as %+v", text, got)
		}
	}
	for _, open := range opening {
		for _, end := range []string{closePrivate, `\u003c/private\u003e`, `<\/private>`} {
			check(open, end)
		}
		if got, _ := r.String("a " + open + "s1"); got != "a [PRIVATE]" {
			t.Errorf("%q alone: %q", open, got)
		}
	}
	for _, end := range closing {
		check(openPrivate, end)
		check(`\u003cprivate\u003e`, end)
		if text := "a" + end + " b"; !unchanged(r, text) { // as </private> alone
			t.Errorf("%q alone is masked", text)
		}
	}
}

// What only looks like a tag is text.
func TestWhatIsNoTag(t *testing.T) {
	r, _ := New(nil)
	for _, text := range []string{
		`u003cprivateu003e s`, `\u003cprivate s`, `private\u003e s`, `\u003cprivately\u003e s`, `\u003c private\u003e s`, `\u003cPrivate\u003e s`,
		`\u003dprivate\u003e s`, `\u003cprivate\u003d s`, `\x3cprivate\n> s`, `&lt;private&gt; s`, `%3Cprivate%3E s`, `\u003c\u0070rivate\u003e s`,
		`\u03cprivate> s`, `/private> s`, `\/private> s`, `<//private> s`, `private`, `\74 private> s`,
	} {
		if !unchanged(r, text) || SpellsPrivate(text) {
			got, _ := r.String(text)
			t.Errorf("%q became %q", text, got)
		}
	}
}

// An escaped closing tag does not end a span that <private> began: what follows
// it was masked before escapes counted, and still is.
func TestAnEscapedTagUncoversNothing(t *testing.T) {
	r, _ := New(nil)
	for text, want := range map[string]string{
		`a <private>s1\u003c/private\u003e s2`:                                              `a [PRIVATE]`,
		`a <private>s1\u003c/private\u003e s2</private> b`:                                  `a [PRIVATE] b`,
		`a <private>s1\u003cprivate\u003e s2</private> s3</private> b`:                      `a [PRIVATE] b`,
		`a <private>s1\u003cprivate\u003e s2\u003c/private\u003e s3</private> b`:            `a [PRIVATE] b`,
		`a \u003cprivate\u003es1 <private>s2\u003c/private\u003e s3\u003c/private\u003e s4`: `a [PRIVATE]`,
	} {
		if got, _ := r.String(text); got != want {
			t.Errorf("%q became %q, want %q", text, got, want)
		}
	}

	// private marks each byte of s that is in a span by the tags as they are, as
	// it was read before.
	private := func(s string) []bool {
		in, open := make([]bool, len(s)), 0
		for i := 0; i < len(s); {
			n := 1
			switch {
			case strings.HasPrefix(s[i:], openPrivate):
				open++
				n = len(openPrivate)
			case strings.HasPrefix(s[i:], closePrivate) && open > 0:
				open--
				n = len(closePrivate)
				in[i] = true
			}
			for j := i; j < i+n; j++ {
				in[j] = in[i] || open > 0
			}
			i += n
		}
		return in
	}
	parts := []string{openPrivate, closePrivate, `\u003cprivate\u003e`, `\u003c/private\u003e`, `<\/private>`, `\74private>`, `\`, "a", "\n", "private", "<", ">"}
	rnd := rand.New(rand.NewPCG(5, 6))
	for range 50_000 {
		var b strings.Builder
		for range rnd.IntN(9) {
			b.WriteString(parts[rnd.IntN(len(parts))])
		}
		s := b.String()
		in := private(s)
		at := 0
		spans, _ := privateSpans(s, depth{})
		for _, span := range append(spans, privateSpan{from: len(s)}) {
			for i := at; i < span.from; i++ {
				if in[i] {
					t.Fatalf("byte %d of %q is public", i, s)
				}
			}
			at = span.to
		}
	}
}

// Wherever a span runs, it runs the same with tags that are escaped.
func TestEscapedTagsAreReadInEveryPlace(t *testing.T) {
	const patch = "*** Begin Patch\n*** Update File: a\n@@\n shown1\n <private>\n-s1</private>\n+s2\n+s3</private>\n shown2\n@@ <private>s4\n-s5</private>\n+s6</private>\n*** Add File: <private>s7</private>b\n+<private>\n+s8\n*** End Patch"
	records := map[string]string{
		"a prompt":               `{"message":{"role":"user","content":"shown1 <private>s1</private> shown2"}}`,
		"lines":                  `{"structuredPatch":[{"lines":[" shown1"," <private>","-s1</private>","+s2"]},{"lines":["+s3</private>"," shown2"]}]}`,
		"lines without a sign":   `{"structuredPatch":[{"lines":["<private>","-s1</private>","+s2","</private>"," shown2"]}]}`,
		"a diff":                 `{"unified_diff":"@@ -1,3 +1,4 @@ <private>s\n shown1</private>\n <private>\n-s1</private>\n+s2\n+s3</private>\n shown2\n"}`,
		"content blocks":         `{"content":[{"type":"text","text":"shown1 <private>s1"},{"type":"text","text":"s2"},{"type":"text","text":"s3</private> shown2"}]}`,
		"a list":                 `["shown1 <private>s1","s2","s3</private> shown2",["shown3"]]`,
		"names of fields":        `{"/r/<private>s1</private>a":"shown1","/r/b":"shown2"}`,
		"a span in a span":       `{"a":"shown1 <private>s1 <private>s2</private> s3</private> shown2"}`,
		"a patch in other texts": `{"command":"shown1 <private>\n-s1</private>\n+shown2"}`,
	}
	for name, form := range patchForms {
		records["a patch, "+name] = inForm(t, form, patch)
	}
	for name, form := range scriptForms {
		records["a script, "+name] = inForm(t, form, "shown1 "+patch)
	}
	r, _ := New(nil)
	for name, record := range records {
		v := decoded(t, record)
		want, _ := r.Value(v)
		wantPublic, _ := WithoutPrivate(v)
		for spelling, spell := range map[string]*strings.Replacer{
			"both tags":        strings.NewReplacer(openPrivate, `\u003cprivate\u003e`, closePrivate, `\u003c\/private\u003e`),
			"twice":            strings.NewReplacer(openPrivate, `\\u003cprivate\\u003e`, closePrivate, `\\u003c/private\\u003e`),
			"the opening tags": strings.NewReplacer(openPrivate, `\x3cprivate>`),
		} {
			respell := func(s string) string { return spell.Replace(s) }
			escaped := walk{
				text: func(s string, _ place) string { return respell(s) },
				keys: func(x map[string]any) map[string]string { return rename(x, respell) },
			}.value(v, place{})
			// The text of the line is masked as the line is, and keeps its other bytes.
			text := quotedValue(t, escaped)
			if got := decoded(t, sameAsValue(t, r, text)); !reflect.DeepEqual(got, want) {
				t.Errorf("%s, %s: masked %v\nwant %v", name, spelling, got, want)
			}
			public, found := WithoutPrivate(escaped)
			if !found || !reflect.DeepEqual(public, wantPublic) {
				t.Errorf("%s, %s: without private spans %v\nwant %v", name, spelling, public, wantPublic)
			}
		}
	}
}

// quotedValue is v as a JSON text without needless escapes.
func quotedValue(t *testing.T, v any) string {
	t.Helper()
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return b.String()
}
