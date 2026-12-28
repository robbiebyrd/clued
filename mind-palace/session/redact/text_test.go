package redact

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// madeUpToken has the form of a GitHub token.
var madeUpToken = "ghp_" + strings.Repeat("a1B2", 9)

func decoded(t *testing.T, text string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	return v
}

// span is a string of a JSON text with its quotes.
type span struct{ from, to int }

// valueStrings finds the strings of a JSON text that are not keys, with the
// decoder of the standard library.
func valueStrings(t *testing.T, text string) (out []span) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(text))
	type level struct{ object, value bool }
	var open []level
	for {
		before := int(dec.InputOffset())
		tok, err := dec.Token()
		if err != nil {
			return out
		}
		if d, is := tok.(json.Delim); is && (d == '}' || d == ']') {
			open = open[:len(open)-1]
			continue
		}
		isKey := false
		if n := len(open); n > 0 && open[n-1].object {
			isKey = !open[n-1].value
			open[n-1].value = isKey
		}
		if d, is := tok.(json.Delim); is {
			open = append(open, level{object: d == '{'})
			continue
		}
		if _, is := tok.(string); is && !isKey {
			to := int(dec.InputOffset())
			out = append(out, span{before + strings.IndexByte(text[before:to], '"'), to})
		}
	}
}

func TestTextIsMaskedInPlace(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "agents", "codex", "testdata", "rollouts", "*", "*.jsonl"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no recorded rollouts: %v", err)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
				maskedInPlace(t, i, line)
			}
		})
	}
}

// maskedInPlace puts a secret into one string of the line, another one for
// each line of a file.
func maskedInPlace(t *testing.T, i int, line string) {
	t.Helper()
	r, _ := New(nil)
	if i%8 == 0 {
		if got, ok := r.JSONText(line); !ok || got != line {
			t.Fatalf("line %d has no secret and is changed (ok %v)", i, ok)
		}
	}
	spans := valueStrings(t, line)
	if len(spans) == 0 {
		t.Fatalf("line %d has no string", i)
	}
	at := spans[i%len(spans)]
	text := line[:at.to-1] + " " + madeUpToken + line[at.to-1:]
	got, ok := r.JSONText(text)
	if !ok {
		t.Fatalf("line %d: not masked", i)
	}
	if strings.Contains(got, madeUpToken) || !strings.Contains(got, "[REDACTED:github-token]") {
		t.Fatalf("line %d: the secret is not replaced", i)
	}
	if want, _ := r.Value(decoded(t, text)); !reflect.DeepEqual(decoded(t, got), want) {
		t.Fatalf("line %d: the text does not decode to the masked value", i)
	}
	if !strings.HasPrefix(got, line[:at.from]) || !strings.HasSuffix(got, line[at.to:]) {
		t.Fatalf("line %d: bytes outside the masked string changed", i)
	}
}

// A masker that loses its place when an object closes takes the value after
// it for a key.
func TestSecretAfterANestedObject(t *testing.T) {
	r, _ := New(nil)
	text := `{ "b":{"c":{"d":"x"}} , "a":"S", "l":[{"e":1},"S",{"f":{}},["S"]],"z":{"y":"S"},"é":"\u00e9<\/a>" }`
	got, ok := r.JSONText(strings.ReplaceAll(text, "S", madeUpToken))
	if want := strings.ReplaceAll(text, "S", "[REDACTED:github-token]"); !ok || got != want {
		t.Errorf("masked = %s, %v\nwant     %s", got, ok, want)
	}
}

func TestGreedyPattern(t *testing.T) {
	r, _ := New([]string{`password=.*`})
	got, ok := r.JSONText(`{"arguments":"{\"cmd\":\"login password=hunter2\",\"n\":1}","after":"kept"}`)
	if want := `{"arguments":"{\"cmd\":\"login [REDACTED:pattern-1]","after":"kept"}`; !ok || got != want {
		t.Errorf("masked = %s, %v; want %s", got, ok, want)
	}
}

func TestEscapedQuote(t *testing.T) {
	r, _ := New([]string{`pw "[^"]+"`, `[a-z]+\\$`})
	for text, want := range map[string]string{
		`{"cmd":"say pw \"hunter2\" now","n":1}`: `{"cmd":"say [REDACTED:pattern-1] now","n":1}`,
		`{"dir":"C:\\secret\\","n":"\\\"kept"}`:  `{"dir":"C:\\[REDACTED:pattern-2]","n":"\\\"kept"}`,
	} {
		if got, ok := r.JSONText(text); !ok || got != want {
			t.Errorf("masked = %s, %v; want %s", got, ok, want)
		}
	}
}

// Decoding keeps the last value of a key, but the text has them all.
func TestValueOfARepeatedKeyIsMasked(t *testing.T) {
	r, _ := New(nil)
	got, ok := r.JSONText(`{"a":"` + madeUpToken + `","a":"last"}`)
	if want := `{"a":"[REDACTED:github-token]","a":"last"}`; !ok || got != want {
		t.Errorf("masked = %s, %v; want %s", got, ok, want)
	}
}

func TestTextThatIsNoJSONIsNotMasked(t *testing.T) {
	r, _ := New(nil)
	for _, text := range []string{"", "plain " + madeUpToken, `{"a":"b`, `{"a":"b\`, `{"a":1} "x"`, "{\"a\":\"\xff\"}", "{\"a\":\"\xff" + madeUpToken + "\"}", "{\"a\":\"<private>\xff</private>\"}"} {
		if got, ok := r.JSONText(text); ok || got != "" {
			t.Errorf("JSONText(%q) = %q, %v; want no text", text, got, ok)
		}
	}
}

// sameAsValue masks a JSON text and checks that the result decodes to Value of
// what the text decodes to.
func sameAsValue(t *testing.T, r *Redactor, text string) string {
	t.Helper()
	got, ok := r.JSONText(text)
	if !ok {
		t.Fatalf("not masked: %.300s", text)
	}
	if want, _ := r.Value(decoded(t, text)); !reflect.DeepEqual(decoded(t, got), want) {
		t.Fatalf("%.300s\nbecame %.300s\nwhich is not %.300v", text, got, want)
	}
	return got
}

// The name of a masked key depends on the other keys of its object, also on
// those that come later in the text.
func TestKeysFollowValue(t *testing.T) {
	r, _ := New([]string{`type|kept`}) // a pattern of the user's renames no key
	key := func(end string) string { return "sk-" + strings.Repeat("0a", 12) + end }
	for name, c := range map[string]struct{ text, want string }{
		"one key":                  {`{"C" : {"k":"v"}}`, `{"[REDACTED:api-key]" : {"k":"v"}}`},
		"three that become one":    {`{"C":1, "A":2 ,"B":3}`, `{"[REDACTED:api-key] (3)":1, "[REDACTED:api-key]":2 ,"[REDACTED:api-key] (2)":3}`},
		"a name taken later":       {`{"A":1,"[REDACTED:api-key]":2,"B":3,"[REDACTED:api-key] (3)":4}`, `{"[REDACTED:api-key] (2)":1,"[REDACTED:api-key]":2,"[REDACTED:api-key] (4)":3,"[REDACTED:api-key] (3)":4}`},
		"a key written twice":      {`{"A":1,"B":2,"A":"A"}`, `{"[REDACTED:api-key]":1,"[REDACTED:api-key] (2)":2,"[REDACTED:api-key]":"[REDACTED:api-key]"}`},
		"objects in objects":       {`{"B":{"B":[{"A":1},{"C":2,"B":3}]},"A":{}}`, `{"[REDACTED:api-key] (2)":{"[REDACTED:api-key]":[{"[REDACTED:api-key]":1},{"[REDACTED:api-key] (2)":2,"[REDACTED:api-key]":3}]},"[REDACTED:api-key]":{}}`},
		"an object that is hidden": {`{"a":{"B":1,"A":2},"a":0}`, `{"a":{"[REDACTED:api-key] (2)":1,"[REDACTED:api-key]":2},"a":0}`},
		"private spans":            {`{"<private>1</private>":1,"<private>0":2}`, `{"[PRIVATE] (2)":1,"[PRIVATE]":2}`},
		"behind an escape":         {`{"x\\nA":1,"x\nA":2,"{\"b\":\"\\nA\"}":3}`, `{"x\\n[REDACTED:api-key]":1,"x\n[REDACTED:api-key]":2,"{\"b\":\"\\n[REDACTED:api-key]\"}":3}`},
		"a key with escapes":       {`{"\u0058 A":1,"\u0058":"\/"}`, `{"X [REDACTED:api-key]":1,"\u0058":"\/"}`},
		"braces in strings":        {`{"}{":"{[","A":["}"],"B":"]"}`, `{"}{":"{[","[REDACTED:api-key]":["}"],"[REDACTED:api-key] (2)":"]"}`},
		"the user's pattern":       {`{"type":"type","kept":1}`, `{"type":"[REDACTED:pattern-1]","kept":1}`},
	} {
		t.Run(name, func(t *testing.T) {
			// A, B and C stand for a credential each, but not in the masks.
			fill := strings.NewReplacer("REDACTED", "REDACTED", "PRIVATE", "PRIVATE", "A", key("a"), "B", key("b"), "C", key("c"))
			if got := sameAsValue(t, r, fill.Replace(c.text)); got != fill.Replace(c.want) {
				t.Errorf("masked = %s\nwant     %s", got, fill.Replace(c.want))
			}
		})
	}
}

// Texts put together at random from what masking has to tell apart: the
// result is always that of Value, and has nothing left to mask.
func TestTextIsMaskedAsValueIs(t *testing.T) {
	r, _ := New([]string{`pw=\S+`})
	rnd := rand.New(rand.NewPCG(1, 2))
	secrets := []string{"sk-" + strings.Repeat("0a", 12), "sk-" + strings.Repeat("0b", 12), madeUpToken, "pw=hunter2"}
	// Parts of a string as JSON writes them.
	parts := []string{`\n`, `\\n`, `\\u000a`, `%0A`, `\"`, `\\`, `\/`, `\u003c`, `\ud83d\ude00`, `\ud800`, "\ufffd", "\u2028", "é", "<private>", "</private>", "{", "}", "[", "]", ":", ",", " ", "[PRIVATE]", "[REDACTED:api-key]", " (2)"}
	str := func() string {
		var b strings.Builder
		b.WriteByte('"')
		for range rnd.IntN(4) {
			if rnd.IntN(3) == 0 {
				b.WriteString(secrets[rnd.IntN(len(secrets))])
			} else {
				b.WriteString(parts[rnd.IntN(len(parts))])
			}
		}
		b.WriteByte('"')
		return b.String()
	}
	unquote := func(s string) string { return s[1 : len(s)-1] }
	space := func() string { return []string{"", "", " ", "\n\t"}[rnd.IntN(4)] }
	scripts := 0
	var value func(depth int) string
	value = func(depth int) string {
		var items []string
		if depth > 0 && rnd.IntN(8) == 0 { // what a span is carried through
			for range rnd.IntN(5) {
				items = append(items, `{"text":`+str()+`,"lines":[`+str()+`,"+`+str()[1:]+`,"-`+str()[1:]+`],"id":`+value(depth-1)+`}`)
			}
			return []string{"", `{"structuredPatch":`}[len(items)%2] + "[" + strings.Join(items, ",") + "]" + []string{"", "}"}[len(items)%2]
		}
		if depth > 0 && rnd.IntN(8) == 0 { // a diff
			var diff strings.Builder
			for range rnd.IntN(6) {
				diff.WriteString([]string{"", " ", "+", "-", "@@ -1,2 +3 @@", "@@ -1 +1 @@ "}[rnd.IntN(6)] + unquote(str()) + []string{"", `\n`}[min(rnd.IntN(6), 1)])
			}
			return `{"unified_diff":"` + diff.String() + `"}`
		}
		if depth > 0 && rnd.IntN(8) == 0 { // the patch of a tool call, the same in a script, or elsewhere
			patch := `*** Begin Patch\n*** Update File: `
			for range rnd.IntN(8) {
				patch += []string{"", " ", "+", "-", "@@", "@@ ", "*** Add File: ", "*** Update File: ", "*** End Patch"}[rnd.IntN(9)] + unquote(str()) + []string{"", `\n`, `\r\n`}[min(rnd.IntN(8), 2)]
			}
			tool := []string{"apply_patch", "apply_patch", "exec", "exec", "other"}[rnd.IntN(5)]
			if tool == "exec" { // a patch in a script, with a closing tag in a removed line
				patch = `const p = \"` + strings.ReplaceAll(patch, `*** Update File: `, `*** Update File: a\\n <private>\\n-`+unquote(str())+`</private>\\n+`) + `\";\n` + unquote(str())
			}
			fields := [][]string{
				{`"name":"` + tool + `"`, `"input":"` + patch + `"`},
				{`"tool_name":"` + tool + `"`, `"tool_input":{"command":"` + patch + `"}`},
			}[rnd.IntN(2)]
			if rnd.IntN(4) == 0 { // the last of them counts
				fields = append(fields, []string{`"name":"exec"`, `"name":1`, `"name":"apply_patch"`}[rnd.IntN(3)])
			} else if tool == "exec" && strings.HasPrefix(fields[0], `"name"`) {
				scripts++
			}
			rnd.Shuffle(len(fields), func(i, j int) { fields[i], fields[j] = fields[j], fields[i] })
			return "{" + strings.Join(fields, ",") + "}"
		}
		switch n := rnd.IntN(6); {
		case n < 2 && depth > 0:
			for range rnd.IntN(6) {
				items = append(items, space()+str()+space()+":"+space()+value(depth-1))
			}
			return "{" + strings.Join(items, ",") + space() + "}"
		case n == 2 && depth > 0:
			for range rnd.IntN(4) {
				items = append(items, space()+value(depth-1))
			}
			return "[" + strings.Join(items, ",") + space() + "]"
		case n == 3:
			return []string{"1.0", "-0", "1e3", "true", "null"}[rnd.IntN(5)]
		}
		return str()
	}
	keysMasked := 0
	for range 3_000 {
		text := "{" + str() + ":" + value(4) + "," + str() + ":" + value(4) + "," + str() + ":" + value(4) + "}"
		got := sameAsValue(t, r, text)
		if strings.Contains(got, " (2)\":") {
			keysMasked++
		}
		if again := sameAsValue(t, r, got); again != got {
			t.Fatalf("masked again, %s became %s", got, again)
		}
	}
	if keysMasked < 20 {
		t.Errorf("only %d texts had keys to number", keysMasked)
	}
	if scripts < 100 {
		t.Errorf("only %d scripts", scripts)
	}
}

// Every byte of a long text is read a fixed number of times, whatever it is
// made of. With time that grows with the square these would take minutes.
func TestLongTextsAreMaskedInLinearTime(t *testing.T) {
	r, _ := New(nil)
	const n = 100_000
	many := func(item func(i int) string) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(item(i))
		}
		return b.String()
	}
	for name, text := range map[string]string{
		"keys that become one":      "{" + many(func(i int) string { return fmt.Sprintf(`"<private>%d":1,`, i) }) + `"":0}`,
		"objects with such a key":   "[" + many(func(int) string { return `{"<private>":1},` }) + "0]",
		"a diff in a span":          `{"unified_diff":"+<private>\n` + many(func(int) string { return `+a\n` }) + `"}`,
		"a diff before a span":      `{"unified_diff":"` + many(func(int) string { return `+a\n` }) + `+<private>"}`,
		"a patch in a span":         `{"input":"*** Begin Patch\n*** Add File: a\n+<private>\n` + many(func(int) string { return `+a\n` }) + `","name":"apply_patch"}`,
		"many patches":              "[" + many(func(int) string { return `{"name":"apply_patch","input":"<private>"},` }) + "0]",
		"a script in a span":        `{"input":"<private>` + many(func(int) string { return `<private></private>` }) + `","name":"exec"}`,
		"many scripts":              "[" + many(func(int) string { return `{"name":"exec","input":"<private>"},` }) + "0]",
		"unclosed spans":            `{"a":"` + many(func(int) string { return `<private>a\n` }) + `"}`,
		"escapes":                   `{"a":"` + many(func(int) string { return `\\n\"` }) + madeUpToken + `"}`,
		"escapes in arguments":      `{"arguments":"{\"a\":\"` + many(func(int) string { return `\\n\\\"` }) + madeUpToken + `\"}"}`,
		"matches in arguments":      `{"arguments":"{\"a\":\"` + strings.Repeat(`\\n`+madeUpToken+` `, n/4) + `\"}"}`,
		"spaces after strings":      "[" + many(func(int) string { return `"a"      ,` }) + "0]",
		"objects that do not end":   many(func(int) string { return `{"a":` }),
		"objects that do not begin": many(func(int) string { return `}` }),
	} {
		start := time.Now()
		invalid := strings.HasPrefix(name, "objects that")
		mask := r.JSONText
		if invalid { // past the decoder, which refuses it first
			mask = func(text string) (string, bool) { return r.lineText(text, nil) }
		}
		got, ok := mask(text)
		if took := time.Since(start); took > 20*time.Second {
			t.Errorf("%s: %d bytes took %v", name, len(text), took)
		}
		if ok == invalid {
			t.Errorf("%s: ok = %v", name, ok)
		}
		if len(got) > 3*len(text) {
			t.Errorf("%s: %d bytes became %d", name, len(text), len(got))
		}
	}
}

// BenchmarkManySmallValues is a line of 8 MiB with as many small values as
// fit: a server has to mask it well within the time its client waits.
func BenchmarkManySmallValues(b *testing.B) {
	r, _ := New(nil)
	text := "[" + strings.Repeat(`{"ab":1},`, 8<<20/9) + "1]"
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, ok := r.lineText(text, v); !ok {
			b.Fatal("not masked")
		}
	}
}
