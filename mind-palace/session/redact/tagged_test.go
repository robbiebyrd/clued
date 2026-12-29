package redact

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"
)

// splitSecrets are made-up credentials in two parts, between which a tag is
// written: no rule knows the first part alone. mark is what each is masked with.
var splitSecrets = map[string]struct{ before, first, second, after, mark string }{
	"a login":               {"https://", "me:FIRST", "SECOND", "@host/", "[REDACTED:url-login]"},
	"an API key":            {"", "sk-" + "FIRST0a1b", strings.Repeat("2c3d", 5), "", "[REDACTED:api-key]"},
	"an AWS key":            {"", "AKIA" + "FIRST0A", "SECOND012", "", "[REDACTED:aws-key]"},
	"a JWT":                 {"", "eyJ" + "FIRST.abc", "SECOND.c2ln", "", "[REDACTED:jwt]"},
	"a token":               {"", "ghp_" + "FIRST", strings.Repeat("a1B2", 9), "", "[REDACTED:github-token]"},
	"a private key":         {"", "-----BEGIN PRIVATE KEY-----" + `\nFIRST`, strings.Repeat("Q9z8", 8) + `\n-----END PRIVATE KEY-----`, "", "[REDACTED:private-key]"},
	"a key without its end": {"", "-----BEGIN PRIVATE KEY-----" + `\nFIRST`, strings.Repeat("Q9z8", 8), "", "[REDACTED:private-key]"},
	"a user's pattern":      {"", "corp-FIRST", "1234", "", "[REDACTED:pattern-1]"},
}

// tagPairs are an opening and a closing tag.
var tagPairs = map[string][2]string{
	"literal": {openPrivate, closePrivate},
	"escaped": {`\u003cprivate\u003e`, `\u003c\/private\u003e`},
}

// A tag within a credential hides no less of it than the credential alone would
// lose, wherever the string stands, in the record and in its original text.
func TestATagInACredential(t *testing.T) {
	r, _ := New([]string{`corp-FIRST\d{4}`})
	places := map[string]struct{ before, after string }{
		"a string":            {`{"a":"`, `"}`},
		"a list":              {`["`, `","x"]`},
		"a content block":     {`{"content":[{"type":"text","text":"`, `"}]}`},
		"the line of an edit": {`{"structuredPatch":[{"lines":[" a","+`, `"," b"]}]}`},
		"a diff":              {`{"unified_diff":"@@ -1 +1,2 @@\n a\n+`, `\n"}`},
		"a patch":             {`{"name":"apply_patch","input":"*** Begin Patch\n*** Update File: a\n@@\n-`, `\n*** End Patch"}`},
		"a script":            {`{"name":"exec","input":"f('`, `')"}`},
		"the name of a field": {`{"`, `":1}`},
		"arguments":           {`{"name":"f","arguments":"{\"cmd\":\"`, `\"}"}`},
		"arguments, escapes":  {`{"name":"f","arguments":"{\"cmd\":\"\\n`, `\\n\"}"}`},
	}
	for secret, c := range splitSecrets {
		for spelling, tags := range tagPairs {
			for place, p := range places {
				if place == "the name of a field" && secret == "a user's pattern" {
					continue // the patterns are for texts
				}
				for form, text := range map[string]string{
					"open":                  c.before + c.first + tags[0] + c.second + c.after + " HELD",
					"closed behind it":      c.before + c.first + tags[0] + c.second + c.after + " HELD" + tags[1] + ". shown2",
					"closed at its end":     c.before + c.first + tags[0] + c.second + tags[1] + c.after + ". shown2",
					"closed in it":          c.before + c.first + tags[0] + c.second[:2] + tags[1] + c.second[2:] + c.after + ". shown2",
					"closed in it, no text": c.before + c.first + tags[0] + tags[1] + c.second + c.after + ". shown2",
					"opened before it":      tags[0] + "HELD " + c.before + c.first + tags[1] + c.second + c.after + ". shown2",
					"a closing tag alone":   c.before + c.first + tags[1] + c.second + c.after + ". shown2",
				} {
					text = "shown1 " + text
					name := strings.Join([]string{secret, spelling, place, form}, ", ")
					in := strings.Trim(quoted(text), `"`)
					got := sameAsValue(t, r, p.before+in+p.after)
					for _, part := range []string{"FIRST", "HELD"} {
						if strings.Contains(got, part) {
							t.Errorf("%s: %s", name, got)
						}
					}
					// The second part alone can be left to no rule but these.
					if strings.Contains(got, c.second[2:]) {
						t.Errorf("%s: the end shows: %s", name, got)
					}
					if !strings.Contains(got, "shown1 ") || place != "a script" && strings.Contains(text, "shown2") && !strings.Contains(got, ". shown2") {
						t.Errorf("%s: too much is hidden: %s", name, got)
					}
					if !strings.Contains(got, c.mark) && !(place == "a script" && form == "opened before it") {
						t.Errorf("%s: no %s in %s", name, c.mark, got)
					}
					if again := sameAsValue(t, r, got); again != got {
						t.Errorf("%s: %s\nmasked again %s", name, got, again)
					}
				}
			}
		}
	}
}

// What stands where a match and a span meet, and which rules are listed.
func TestAMatchAndASpan(t *testing.T) {
	r, _ := New([]string{`corp-\d{4}`, `key <priv\w+>\S+`, `secret \S+ \S+`, `ac`, `ab \w+`, `\w+ yz`})
	key := "sk-" + strings.Repeat("a1b2", 6)
	for in, want := range map[string]struct {
		text  string
		fired []string
	}{
		"a <private>b</private> c": {"a [PRIVATE] c", []string{"private"}},
		"a " + key + " c":          {"a [REDACTED:api-key] c", []string{"api-key"}},
		// They overlap: both marks. The counter-case: rules first would take the
		// opening tag and leave what follows the match in clear.
		"https://me:pa<private>ss@host and more </private> tail": {"https://[REDACTED:url-login][PRIVATE] tail", []string{"private", "url-login"}},
		"https://me:pa<private>ss@host/":                         {"https://[REDACTED:url-login][PRIVATE]", []string{"private", "url-login"}},
		"<private>https://me:pa</private>ss@host/":               {"[PRIVATE][REDACTED:url-login]@host/", []string{"private", "url-login"}},
		// The span is in the match, or the match in the span.
		"https://me:pa<private>ss</private>word@host/":     {"https://[REDACTED:url-login]@host/", []string{"private", "url-login"}},
		key[:9] + "<private>" + key[9:]:                    {"[REDACTED:api-key]", []string{"private", "api-key"}},
		"<private>" + key + "</private> c":                 {"[PRIVATE] c", []string{"private"}},
		"https://<private>me:pass</private>@host/":         {"https://[PRIVATE]@host/", []string{"private"}},
		"<private>https://me:pa<private>ss@host</private>": {"[PRIVATE]", []string{"private"}},
		// A match at each end of a span, a span at each end of a match.
		"corp-1<private>234 x corp-5</private>678 c":            {"[REDACTED:pattern-1][PRIVATE][REDACTED:pattern-1] c", []string{"private", "pattern-1"}},
		"<private>x corp-1</private>2<private>34 x</private> c": {"[PRIVATE][REDACTED:pattern-1][PRIVATE] c", []string{"private", "pattern-1"}},
		"<private>x</private>" + key:                            {"[PRIVATE][REDACTED:api-key]", []string{"private", "api-key"}},
		// A match at both ends of a span: one over all three would hide no more.
		"ab c<private></private>d yz": {"[REDACTED:pattern-5][PRIVATE][REDACTED:pattern-6]", []string{"private", "pattern-5", "pattern-6"}},
		// A rule that matches the signs of a tag, and one that matches a mark.
		"a key <private>abc</private> b":            {"a [REDACTED:pattern-2] b", []string{"private", "pattern-2"}},
		"a secret b<private> c d</private> e":       {"a [REDACTED:pattern-3]", []string{"private", "pattern-3"}},
		"a<private>b</private>c":                    {"a[PRIVATE]c", []string{"private"}},
		"https://me:pa</private>ss@host/</private>": {"https://[REDACTED:url-login]@host/</private>", []string{"url-login"}},
		// The mark of a key completes the login around it, and is gone in its mark.
		"https://me:-----BEGIN PRIVATE KEY----- MIIa</private>" + strings.Repeat("Q9z8", 5) + "@host/": {"https://[REDACTED:url-login]@host/", []string{"url-login"}},
	} {
		for _, spelling := range []string{openPrivate, `\u003cprivate\u003e`} {
			if spelling != openPrivate && strings.Contains(in, "a key <") {
				continue
			}
			text := strings.ReplaceAll(in, openPrivate, spelling)
			if spelling != openPrivate {
				text = strings.ReplaceAll(text, closePrivate, `\u003c/private\u003e`)
				want.text = strings.ReplaceAll(want.text, closePrivate, `\u003c/private\u003e`)
			}
			got, fired := r.String(text)
			if got != want.text || !reflect.DeepEqual(fired, want.fired) {
				t.Errorf("%q became\n%q, %q; want\n%q, %q", text, got, fired, want.text, want.fired)
			}
			if again, _ := r.String(got); again != got {
				t.Errorf("%q masked again is %q", got, again)
			}
		}
	}
}

// A match in a text of lines leaves the lines and what each begins with, and a
// key that is private as a whole is so as before.
func TestAMatchOverTheLinesOfAPatch(t *testing.T) {
	r, _ := New(nil)
	begin, end, text := "-----BEGIN PRIVATE KEY-----", "-----END PRIVATE KEY-----", strings.Repeat("Q9z8", 8)
	const m = "[REDACTED:private-key]"
	for in, want := range map[string]string{
		"+" + begin + "\n+MIIa<private>" + text + "\n+" + end + "\n+x</private> b\n c\n":          "+" + m + "\n+" + m + "\n+[PRIVATE]\n+[PRIVATE] b\n c\n",
		"+<private>" + begin + "\n+MIIa</private>" + text + "\n+" + text + "\n+" + end + "\n c\n": "+[PRIVATE]\n+" + m + "\n+" + m + "\n+" + m + "\n c\n",
		"+<private>\n+" + begin + "\n+" + text + "\n+" + end + "\n+</private>\n c\n":              "+[PRIVATE]\n+[PRIVATE]\n+[PRIVATE]\n+[PRIVATE]\n+[PRIVATE]\n c\n",
	} {
		for key, frame := range map[string][2]string{"unified_diff": {"@@ -1 +1,4 @@\n", ""}, "input": {"*** Begin Patch\n*** Update File: a\n@@\n", "*** End Patch"}} {
			got, _ := r.Value(map[string]any{key: frame[0] + in + frame[1], "name": "apply_patch"})
			if masked := got.(map[string]any)[key]; masked != frame[0]+want+frame[1] {
				t.Errorf("%s: got %q\nwant %q", key, masked, frame[0]+want+frame[1])
			}
			if again, _ := r.Value(got); !reflect.DeepEqual(again, got) {
				t.Errorf("%s: masked again %q", key, again)
			}
		}
	}
}

// Whatever is in a text: all that a span or a rule after the spans hides is
// hidden, and so is what the rules find in the text with its tags and without.
// Masking again changes nothing.
func TestTheUnionHidesWhatEachReadingDoes(t *testing.T) {
	parts := []string{openPrivate, openPrivate, closePrivate, closePrivate, `\u003cprivate\u003e`, `\u003c/private\u003e`, "sk-", "abcdefghij", "0123456789",
		"https://", "me:", "pw", "@", "host/", "-----BEGIN PRIVATE KEY-----", "-----END PRIVATE KEY-----", "ghp_" + strings.Repeat("a1", 18), "eyJa.", "b.c", " ", "\n", "\n+", "\n-", "\n ", "@@ -1 +1 @@", "corp-", "[PRIVATE]"}
	// The first redactor masks what it masked again to the same. The other has a
	// pattern that takes a part of a login, or its own mark, as patterns can.
	stable, _ := New([]string{`\bcorp-\w{4}\b`})
	loose, _ := New([]string{`corp-\w{4}`, `me: ?\S+ \w`})
	rnd := rand.New(rand.NewPCG(3, 7))
	more, valid := 0, 0
	for i := range 20_000 {
		r := []*Redactor{stable, loose}[i%2]
		var b strings.Builder
		for range 1 + rnd.IntN(12) {
			b.WriteString(parts[rnd.IntN(len(parts))])
		}
		s := b.String()
		at := []place{{}, {role: diff}, {role: script}, {role: patchText}, {role: text, open: &spans{after: depth{1, 1}}}, {role: nested}}[rnd.IntN(6)]
		if at.role == patchText {
			s = "*** Begin Patch\n*** Update File: a\n@@\n " + s + "\n*** End Patch"
		}
		if at.role == nested {
			s = strings.ReplaceAll(s, "\n", `\n`)
			half := strings.IndexAny(s, " @") + 1
			s = `{"a \"":"` + s[:half] + `","n":[12,"` + s[half:] + `"]}`
		}
		var before spans
		if at.open != nil {
			before = *at.open
		}
		cuts := at.cuts(s, privateMark)
		masked, done, _ := maskTagged(r.rules, s, cuts, at.role)
		was, old, _ := read(r.rules, s, cuts, at.role)
		if lines := strings.Count(was, "\n"); (at.role == diff || at.role == patchText) && strings.Count(masked, "\n") != lines {
			t.Fatalf("%q: %d lines became\n%q", s, lines, masked)
		}
		if at.role == nested && json.Valid([]byte(was)) {
			if valid++; !json.Valid([]byte(masked)) {
				t.Fatalf("%q is no JSON any more: %q", s, masked)
			}
		}
		for _, e := range old {
			if e.from < e.to && !hides(done, e) {
				t.Fatalf("%q at %v: %q was hidden, now %q", s, at.role, s[e.from:e.to], masked)
			}
		}
		if replace(s, done) != masked {
			t.Fatalf("%q: the edits make %q, not %q", s, replace(s, done), masked)
		}
		if left := unseen(r.rules, s, at.role, true, done); len(left) > 0 {
			t.Fatalf("%q at %v: %q still shows %q", s, at.role, masked, s[left[0].from:left[0].to])
		}
		if !reflect.DeepEqual(old, done) {
			more++
		}
		if at.open != nil {
			*at.open = before
			if got, _ := apply(r.rules, s, at); got != masked {
				t.Fatalf("%q: apply gives %q, maskTagged %q", s, got, masked)
			}
			at = place{}
		}
		if again, _ := apply(r.rules, masked, place{role: at.role}); again != masked && r == stable {
			t.Fatalf("%q at %v became\n%q and that\n%q", s, at.role, masked, again)
		}
	}
	if more < 300 || valid < 500 {
		t.Errorf("only %d texts of which the rules know more, and %d objects", more, valid)
	}
}

// Public leaves out the spans, and nothing of what String masks shows in it.
func TestPublicMasksWhatASpanLeavesOfACredential(t *testing.T) {
	r, _ := New([]string{`corp-\d{4}`, `ac`})
	for in, want := range map[string]string{
		"https://me:pa<private>ss@host and more </private> tail": "https://[REDACTED:url-login] tail",
		`https://me:pa\u003cprivate\u003ess@host/`:               "https://[REDACTED:url-login]",
		"<private>https://me:pa</private>ss@host/":               "[REDACTED:url-login]@host/",
		"corp-1<private>234</private> b":                         "[REDACTED:pattern-1] b",
		"b a<private>b</private>c":                               "b [REDACTED:pattern-2]", // what is left was always masked
		"corp-<private>x</private>1234":                          "[REDACTED:pattern-1]",   // as well
		"<priv<private>x</private>ate>s</private> b":             "[PRIVATE] b",            // a tag that the spans leave
		"a <private>b</private> d":                               "a  d",
		"a b":                                                    "a b",
	} {
		if got := r.PublicText(in); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
		got, changed := r.Public(map[string]any{"l": []any{in, "z"}})
		if list := got.(map[string]any)["l"].([]any); list[0] != want && !strings.HasPrefix(want, "[PRIVATE]") || changed != (in != want) {
			t.Errorf("%q in a record became %q, %v", in, got, changed)
		}
	}
	got, _ := r.Public(map[string]any{"https://me:pa<private>ss@host/": 1})
	if _, ok := got.(map[string]any)["https://[REDACTED:url-login]"]; !ok {
		t.Errorf("a key became %v", got)
	}
}

// BenchmarkTaggedText is a large text with some private spans in it.
func BenchmarkTaggedText(b *testing.B) {
	for _, extra := range [][]string{nil, {`corp-\d{4}`}} {
		r, _ := New(extra)
		for name, text := range largeTexts() {
			text = text[:1<<20]
			for i := 9; i >= 0; i-- {
				at := i * len(text) / 10
				text = text[:at] + "<private>s</private>" + text[at:]
			}
			b.Run(fmt.Sprintf("%s/%d_patterns", name, len(extra)), func(b *testing.B) {
				b.SetBytes(int64(len(text)))
				for b.Loop() {
					r.String(text)
				}
			})
		}
	}
}

// The arguments of a Codex call, JSON in a string, are read with their texts
// decoded also when a tag stands in them, and stay JSON where the spans leave it.
func TestATagInTheArgumentsOfACall(t *testing.T) {
	r, _ := New([]string{`password\s*=\s*"[^"]+"`, `corp-\d{4}`, `(?s)from.*?to`})
	for in, c := range map[string]struct {
		want string
		json bool
	}{
		`{"cmd":"clone https://me:pa<private>ss@host/</private> x"}`:                        {`{"cmd":"clone https://[REDACTED:url-login][PRIVATE] x"}`, true},
		`{"cmd":"a\nclone https://me:pa\u003cprivate\u003ess@host/\u003c/private\u003e x"}`: {`{"cmd":"a\nclone https://[REDACTED:url-login][PRIVATE] x"}`, true},
		`{"cmd":"clone https://me:pa\u003cprivate\u003ess@host/ x","n":1}`:                  {`{"cmd":"clone https://[REDACTED:url-login][PRIVATE]`, false},
		`{"cmd":"set password = \"hid<private>den\" and more</private> x"}`:                 {`{"cmd":"set [REDACTED:pattern-1][PRIVATE] x"}`, true},
		`{"cmd":"set password =\n\t\"hid\u003cprivate\u003eden\u003c\/private\u003e\" x"}`:  {`{"cmd":"set [REDACTED:pattern-1] x"}`, true},
		`{"cmd":"set password = \"hid<private>den\" x"}`:                                    {`{"cmd":"set [REDACTED:pattern-1][PRIVATE]`, false},
		`{"cmd":["a corp-1<private>2","3</private>4 \"b\""]}`:                               {`{"cmd":["a corp-1[PRIVATE]4 \"b\""]}`, true},
		`{"a":"x fr<private>om</private> \" y","n":[12,true],"b":"z to y"}`:                 {`{"a":"x [REDACTED:pattern-3]","[REDACTED:pattern-3]":["[REDACTED:pattern-3]","[REDACTED:pattern-3]"],"[REDACTED:pattern-3]":"[REDACTED:pattern-3] y"}`, true},
	} {
		text, err := json.Marshal(map[string]any{"type": "function_call", "name": "exec_command", "arguments": in})
		if err != nil {
			t.Fatal(err)
		}
		masked := sameAsValue(t, r, string(text)) // the line and its original text
		got := decoded(t, masked).(map[string]any)["arguments"].(string)
		if got != c.want || json.Valid([]byte(got)) != c.json {
			t.Errorf("%s became\n%s, want\n%s", in, got, c.want)
		}
		if again := sameAsValue(t, r, masked); again != masked {
			t.Errorf("%s masked again is %s", masked, again)
		}
	}
}

// Many tags and many matches take no longer than their number.
func TestManyTagsInCredentials(t *testing.T) {
	r, _ := New([]string{`corp-\d{4}`})
	const n = 5_000
	one := "a corp-1<private>23</private>4 https://me:p<private>w</private>w@h/ corp-1</private>234 corp-<private>1234 x</private>\\n"
	for key, text := range map[string]string{
		"text":         strings.Repeat(one, n),
		"arguments":    `{"a":"` + strings.Repeat(one, n) + `","n":1}`,
		"unified_diff": "+" + strings.Repeat(one, n),
	} {
		start := time.Now()
		got, _ := r.Value(map[string]any{key: text})
		masked := got.(map[string]any)[key].(string)
		if strings.Contains(masked, "corp") || strings.Contains(masked, "me:p") {
			t.Errorf("%s: %.300s", key, masked)
		}
		if took := time.Since(start); took > 30*time.Second {
			t.Errorf("%s: %v for %d bytes", key, took, len(text))
		} else {
			t.Logf("%s: %v for %d bytes", key, took, len(text))
		}
	}
}

// A number or a word of an object that a match takes becomes the mark as a JSON
// string, whatever the mark holds.
func TestABareValueBecomesTheMarkAsAJSONString(t *testing.T) {
	object := `{"a": 12345, "b": "x"}`
	for _, mark := range []string{"[REDACTED:api-key]", `[REDACTED:a"b\]`} {
		out := replace(object, valuesOf(object).parts(edit{6, 11, mark}))
		var got map[string]any
		if err := json.Unmarshal([]byte(out), &got); err != nil || got["a"] != mark || got["b"] != "x" {
			t.Errorf("%s with %s = %s (%v)", object, mark, out, err)
		}
	}
	if got := quoted("[PRIVATE]"); got != `"[PRIVATE]"` {
		t.Errorf("quoted = %s", got)
	}
}
