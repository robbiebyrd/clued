package redact

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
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

// Whatever Value does with a key, the text of the key follows it.
func TestKeysFollowValue(t *testing.T) {
	r, _ := New(nil)
	text := `{"` + madeUpToken + `" : {"k":"v"}}`
	got, ok := r.JSONText(text)
	if want, _ := r.Value(decoded(t, text)); !ok || !reflect.DeepEqual(decoded(t, got), want) {
		t.Errorf("masked = %s, %v; want what Value gives: %v", got, ok, want)
	}

	upper := func(v any) any { // masks keys and strings
		switch x := v.(type) {
		case string:
			return strings.ToUpper(x)
		case map[string]any:
			out := map[string]any{}
			for k, e := range x {
				out[strings.ToUpper(k)] = e
			}
			return out
		}
		return v
	}
	if got, ok := maskStrings(`{"key" : {"in":"v:"}, "l":["x" ,"y"]}`, upper); !ok || got != `{"KEY" : {"IN":"V:"}, "L":["X" ,"Y"]}` {
		t.Errorf("with masked keys = %s, %v", got, ok)
	}
}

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
		if got := decodesTo(c.text, c.v); got != c.want {
			t.Errorf("decodesTo(%s, %#v) = %v, want %v", c.text, c.v, got, c.want)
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
