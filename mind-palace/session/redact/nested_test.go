package redact

import (
	"encoding/json"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// The arguments of a call are JSON in a string. What a rule finds in the text of
// one of their strings is masked where it stands in the raw one, whole escapes
// at a time, and no other byte changes.
func TestRulesReadTheTextsOfNestedJSON(t *testing.T) {
	key := madeUpToken
	for name, c := range map[string]struct {
		pattern, in, want string
	}{
		"a quote":                            {`password\s*=\s*"[^"]+"`, `{"cmd":"set password = \"hidden\" now", "n" : 1.0}`, `{"cmd":"set [M] now", "n" : 1.0}`},
		"a line break":                       {`first\nhidden`, `{"cmd":"a first\nhidden b"}`, `{"cmd":"a [M] b"}`},
		"white space over a line break":      {`token:\s+\w+`, `{"cmd":"a token:\r\n\thidden b"}`, `{"cmd":"a [M] b"}`},
		"in a list":                          {`"hidden"`, `{"command":["a","b \"hidden\"\\"]}`, `{"command":["a","b [M]\\"]}`},
		"in a key":                           {`"hidden"`, `{"a \"hidden\"":1}`, `{"a [M]":1}`},
		"every escape":                       {`"\\/[\x08]\f\n\r\tA`, `{"a":"x\"\\\/\b\f\n\r\t\u0041y"}`, `{"a":"x[M]y"}`},
		"a letter that is an escape":         {`hidden`, `{"a":"x hid\u0064en y"}`, `{"a":"x [M] y"}`},
		"a surrogate pair":                   {`😀hidden`, `{"a":"x\ud83d\uDE00hidden y"}`, `{"a":"x[M] y"}`},
		"after half of a pair":               {`Ahidden`, `{"a":"x\ud83d\u0041hidden y"}`, `{"a":"x\ud83d[M] y"}`},
		"a match in the raw form":            {`hidden\\n`, `{"a":"x\nhidden\ny"}`, `{"a":"x\n[M]y"}`},
		"a raw match that begins in one":     {`\w+@host`, `{"a":"x\nhidden@host y"}`, `{"a":"x[M] y"}`},
		"a raw match that ends in one":       {`hidden\\`, `{"a":"x hidden\ny"}`, `{"a":"x [M]y"}`},
		"a raw match in one":                 {`\bu000[aA]`, `{"a":"x\u000ay"}`, `{"a":"x[M]y"}`},
		"both forms, the raw one longer":     {`hidden\W+n?hidden`, `{"a":"x hidden\nhidden y"}`, `{"a":"x [M] y"}`},
		"not over two values":                {`one"[^x]*two`, `{"a":"\"one\"","b":"two \n"}`, `{"a":"\"one\"","b":"two \n"}`},
		"over two values, as it always was":  {`one.*two`, `{"a":"\none","b":"two"}`, `{"a":"\n[M]"}`},
		"a built-in rule":                    {``, `{"a":"\n` + key + `\" y"}`, `{"a":"\n[REDACTED:github-token]\" y"}`},
		"no JSON":                            {`"hidden"`, `{"a":"\"hidden\""`, `{"a":"\"hidden\""`},
		"no object":                          {`"hidden"`, `["\"hidden\""]`, `["\"hidden\""]`},
		"a script":                           {`"hidden"`, `text("\"hidden\"")`, `text("\"hidden\"")`},
		"after a private span":               {`"hidden"`, `{"a":"\u003cprivate\u003ex\u003c/private\u003e \"hidden\""}`, `{"a":"[PRIVATE] [M]"}`},
		"around a private span":              {`"\[PRIVATE\]"`, `{"a":"x \"<private>x</private>\" y"}`, `{"a":"x [M] y"}`},
		"a private span that breaks the end": {`"hidden"`, `{"a":"\"hidden\" <private>x"}`, `{"a":"\"hidden\" [PRIVATE]`},
	} {
		var patterns []string
		if c.pattern != "" {
			patterns = []string{c.pattern}
		}
		r, errs := New(patterns)
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		want := strings.ReplaceAll(c.want, "[M]", "[REDACTED:pattern-1]")
		for place, line := range map[string]any{
			"arguments": map[string]any{"type": "function_call", "name": "exec_command", "arguments": c.in},
			"input":     map[string]any{"type": "custom_tool_call", "name": "other", "input": c.in},
			"output":    map[string]any{"type": "function_call_output", "output": c.in},
			"part":      map[string]any{"output": []any{map[string]any{"type": "input_text", "text": c.in}}},
		} {
			got, _ := r.Value(line)
			m := got.(map[string]any)
			text, _ := m[place].(string)
			if place == "part" {
				text = m["output"].([]any)[0].(map[string]any)["text"].(string)
			}
			if text != want {
				t.Errorf("%s, %s:\n got %s\nwant %s", name, place, text, want)
			}
			raw, err := json.Marshal(line)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := r.JSONText(string(raw)); !ok {
				t.Errorf("%s, %s: the original text is not masked as the line is", name, place)
			}
		}
		// A string at any other place is one text, as before.
		if got, _ := r.Value(map[string]any{"text": c.in}); got.(map[string]any)["text"] != first(r.String(c.in)) {
			t.Errorf("%s: a text elsewhere became %s", name, got)
		}
	}
}

func first(s string, _ []string) string { return s }

func TestRulesThatFireInNestedJSONAreNamed(t *testing.T) {
	r, _ := New([]string{`"hidden"`, `never`})
	_, fired := r.Value(map[string]any{"arguments": `{"a":"<private>x</private> \"hidden\" ` + madeUpToken + `"}`})
	if want := []string{"github-token", "pattern-1", PrivateRule}; !slices.Equal(fired, want) {
		t.Errorf("fired %q, want %q", fired, want)
	}
}

// For any arguments and any rules: a string is decoded as encoding/json does,
// what the rules find in the raw form is hidden as ever, nothing around the
// edits changes, and the object stays one unless a raw match goes out of a string.
func TestNestedEdits(t *testing.T) {
	parts := []string{`\"`, `\\`, `\/`, `\b`, `\f`, `\n`, `\r`, `\t`, `\u0041`, `\u000a`, `\u00e9`, `\ud83d\ude00`, `\ud83d`, `\ude00`, `\u003cprivate\u003e`, `n`, `u`, `é`, `😀`, ` `, `=`,
		`password`, `hidden`, `:`, `@host`, madeUpToken, `https://me:pw@host`, `https:\/\/me:pw@host`, `[PRIVATE]`}
	patterns := []string{`password\s*=?\s*"[^"]*"`, `hidden\s+\w`, `\w+@host`, `n+`, `x*`, `\\`, `(?s)hidden.*n`, `[^\x00-\x7f]`, `(?m)^.`, `"`, `[a-z]{3}\\`, `REDACTED`}
	rnd := rand.New(rand.NewPCG(372, 1))
	valid := 0
	for range 2_500 {
		text := func() string {
			var b strings.Builder
			for range rnd.IntN(8) {
				b.WriteString(parts[rnd.IntN(len(parts))])
			}
			return b.String()
		}
		in := `{"` + text() + `": "` + text() + `", "b":["` + text() + `",{"c":"` + text() + `"}]}`
		var extra []string
		for range rnd.IntN(4) {
			extra = append(extra, patterns[rnd.IntN(len(patterns))])
		}
		r, _ := New(extra)
		found, ok := nestedStrings(in)
		if !ok {
			if strings.Contains(in, `\`) {
				t.Fatalf("not read: %s", in)
			}
			continue
		}
		for _, n := range found {
			raw := in[n.from-1 : stringEnd(in, n.from-1)]
			var want string
			if err := json.Unmarshal([]byte(raw), &want); err != nil || n.text != want {
				t.Fatalf("%s: %q, want %q (%v)", raw, n.text, want, err)
			}
		}
		edits, _, _ := nestedEdits(r.rules, in)
		_, before := r.trace(Text{Public: in})
		at, inside := 0, true
		for _, e := range edits {
			if e.from < at || e.to < e.from || e.to > len(in) {
				t.Fatalf("%s with %q: edits %v", in, extra, edits)
			}
			at = e.to
		}
		for _, was := range before {
			if was.from < was.to && !slices.ContainsFunc(edits, func(e edit) bool { return e.from <= was.from && was.to <= e.to }) {
				t.Fatalf("%s with %q: %s is no longer hidden: %v", in, extra, in[was.from:was.to], edits)
			}
			inside = inside && inOneString(in, was)
		}
		if out := replace(in, edits); inside {
			valid++
			if !json.Valid([]byte(out)) {
				t.Fatalf("%s with %q is no JSON any more: %s", in, extra, out)
			}
		}
	}
	if valid < 900 {
		t.Errorf("only %d objects were checked", valid)
	}
}

// inOneString reports whether e is within what the quotes of one string hold.
func inOneString(s string, e edit) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			end := stringEnd(s, i)
			if i < e.from && e.to < end {
				return true
			}
			i = end - 1
		}
	}
	return false
}

// benchArguments are the arguments of a call that writes a file of 1 MiB with
// a line break, a tab and two quotes in each line, and those without an escape.
func benchArguments(end string) map[string]string {
	many := strings.Repeat(`\tlog.Printf(\"%s: task-list\", name) // through a_b\n`, 1<<20/54)
	return map[string]string{"escapes": `{"cmd":"` + many + end + `"}`, "no escapes": `{"cmd":"` + strings.ReplaceAll(many, `\`, "/") + end + `"}`}
}

func BenchmarkArguments(b *testing.B) {
	for of, end := range map[string]string{"": "", ", a match": madeUpToken} {
		for name, text := range benchArguments(end) {
			for rules, patterns := range map[string][]string{"built-in": nil, "and three patterns": {`password\s*=\s*"[^"]+"`, `\b10\.\d+\.\d+\.\d+\b`, `(?i)acme[- ]corp`}} {
				r, _ := New(patterns)
				line := map[string]any{"type": "function_call", "name": "exec_command", "arguments": text}
				b.Run(name+of+"/"+rules, func(b *testing.B) {
					b.SetBytes(int64(len(text)))
					b.ReportAllocs()
					for b.Loop() {
						r.Value(line)
					}
				})
			}
		}
	}
}
