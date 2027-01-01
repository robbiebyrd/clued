package redact

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	apiKey   = "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123"
	awsKey   = "AKIAABCDEFGHIJKLMNOP"
	jwt      = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJl"
	ghToken  = "ghp_0123456789abcdefghijklmnopqrstuvwxyzAB"
	slackTok = "xoxb-1234567890-abcdefghij"
	patToken = "github_pat_" + "TESTFAKE" + "0a0a0a0a0a0a0a0a"
	pemKey   = "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----"
)

func TestStringMasksEachRule(t *testing.T) {
	r, errs := New([]string{`internal-[0-9]{4}`})
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	cases := []struct{ in, want, rule string }{
		{"key " + apiKey + " end", "key [REDACTED:api-key] end", "api-key"},
		{"aws " + awsKey, "aws [REDACTED:aws-key]", "aws-key"},
		{"token " + jwt, "token [REDACTED:jwt]", "jwt"},
		{"gh " + ghToken, "gh [REDACTED:github-token]", "github-token"},
		{"gh " + patToken, "gh [REDACTED:github-token]", "github-token"},
		{"slack " + slackTok, "slack [REDACTED:slack-token]", "slack-token"},
		{"pem " + pemKey + " after", "pem [REDACTED:private-key] after", "private-key"},
		{"host internal-1234", "host [REDACTED:pattern-1]", "pattern-1"},
		{"keep <private>my diary</private> this", "keep [PRIVATE] this", "private"},
		{"a <private>one\nline two</private> b", "a [PRIVATE] b", "private"},
		{"a <private>b<private>c</private>d</private> e", "a [PRIVATE] e", "private"},
		{"a <private>b<private>c</private>d\nnext line", "a [PRIVATE]", "private"},
		{"unclosed <private>to the end\nnext line", "unclosed [PRIVATE]", "private"},
		{"a <private>b</private> c</private> d", "a [PRIVATE] c</private> d", "private"},
	}
	for _, c := range cases {
		got, fired := r.String(c.in)
		if got != c.want || len(fired) != 1 || fired[0] != c.rule {
			t.Errorf("String(%q) = %q, %v; want %q, [%s]", c.in, got, fired, c.want, c.rule)
		}
	}
	for _, clean := range []string{"me@example.com wrote plain text", "a closing tag </private> alone"} {
		if got, fired := r.String(clean); got != clean || fired != nil {
			t.Errorf("clean text = %q, %v", got, fired)
		}
	}
}

func TestNewSkipsABadPattern(t *testing.T) {
	r, errs := New([]string{"(", "ok-[0-9]+"})
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "redactPatterns[0]") {
		t.Fatalf("errs = %v", errs)
	}
	if got, _ := r.String("ok-42"); got != "[REDACTED:pattern-2]" {
		t.Errorf("the good pattern after a bad one = %q", got)
	}
}

func TestValueWalksMapsAndListsAndCopies(t *testing.T) {
	r, _ := New(nil)
	in := session.Doc{
		"tool_input": map[string]any{"command": "export KEY=" + apiKey, "n": 3.0},
		"list":       []any{"plain", awsKey, map[string]any{apiKey: "a key"}},
		"cwd":        "/repo",
	}
	out, fired := r.Value(in)
	want := session.Doc{
		"tool_input": map[string]any{"command": "export KEY=[REDACTED:api-key]", "n": 3.0},
		"list":       []any{"plain", "[REDACTED:aws-key]", map[string]any{"[REDACTED:api-key]": "a key"}},
		"cwd":        "/repo",
	}
	if !reflect.DeepEqual(out, want) || !reflect.DeepEqual(fired, []string{"api-key", "aws-key"}) {
		t.Errorf("Value = %#v, %v", out, fired)
	}
	if in["tool_input"].(map[string]any)["command"] != "export KEY="+apiKey {
		t.Error("Value changed its input")
	}
	clean := map[string]any{"a": "b"}
	if got, fired := r.Value(clean); fired != nil || !reflect.DeepEqual(got, clean) {
		t.Errorf("clean value = %v, %v", got, fired)
	}
}

// madeUpSecrets are credentials of each rule that needs the start of a word,
// by the rule's name. They are put together here so that no scanner takes
// them for real ones.
func madeUpSecrets() map[string]string {
	return map[string]string{
		"api-key":      "sk-" + "TESTFAKE" + strings.Repeat("0a", 10),
		"aws-key":      "AKIA" + "TESTFAKE" + "01234567",
		"jwt":          "eyJ" + "TESTFAKE" + ".fake-body.fake_sum",
		"github-token": "ghp_" + "TESTFAKE" + strings.Repeat("0a", 14),
		"slack-token":  "xoxb-" + "TESTFAKE" + "-0a0a0a",
	}
}

// TestStringMasksBehindAWrittenEscape: the last letter of an escape in JSON,
// a program or a shell command does not hide where a credential starts.
func TestStringMasksBehindAWrittenEscape(t *testing.T) {
	r, _ := New(nil)
	for rule, secret := range madeUpSecrets() {
		mask := "[REDACTED:" + rule + "]"
		for _, escape := range []string{`\n`, `\r`, `\t`, `\b`, `\f`, `\a`, `\e`, `\v`, `\0`, `\012`, `\0012`, `\x0A`, `\u000a`, `\u003c`, `\U0000000a`, `%0A`, `%3d`, `%250A`, `\\n`, `\"`, `\\`, "\n"} {
			if escape == `\a` && rule == "api-key" {
				continue // see TestStringLeavesFolderNames
			}
			in := "printf 'a" + escape + secret + escape + secret + `\nEND'`
			want := "printf 'a" + escape + mask + escape + mask + `\nEND'`
			if got, fired := r.String(in); got != want || !reflect.DeepEqual(fired, []string{rule}) {
				t.Errorf("got %s, %v; want %s", got, fired, want)
			}
		}
		for _, no := range []string{"n", `\q`, `\nx`, `\x0`, `\u00`, `\U0000000`, `%0`, `%n`} { // no word starts there
			if in := "a" + no + secret; !unchanged(r, in) {
				t.Errorf("%s was changed", in)
			}
		}
	}
	for _, in := range []string{`{"a":"one\ntwo\u003cthree\\n"}`, `C:\new\bin\tools`, `\nsk-short`, `\n[REDACTED:api-key]`, `a\neyJ.b`} {
		if !unchanged(r, in) {
			t.Errorf("%s was changed", in)
		}
	}
}

// TestStringLeavesFolderNames: \a in front of sk- is a folder or branch named
// ask-…, not a bell.
func TestStringLeavesFolderNames(t *testing.T) {
	r, _ := New(nil)
	for _, in := range []string{
		`C:\src\ask-question-dialog-component\index.ts`,
		`{"path":"C:\\src\\ask-question-dialog-component\\index.ts"}`,
		`git checkout feat\ask-user-question-tool-support`,
		`/feat%2Fask-user-question-tool-support`,
		`LIKE '%desk-reservation-service-backend'`,
		`%ROOT%dask-distributed-cluster-setup`,
	} {
		if !unchanged(r, in) {
			got, _ := r.String(in)
			t.Errorf("%s became %s", in, got)
		}
	}
	paths := map[string]any{`C:\work\ask-question-service-backend\main.go`: `C:\work\ask-question-service-backend`}
	if got, fired := r.Value(paths); !reflect.DeepEqual(got, any(paths)) || fired != nil {
		t.Errorf("got %v, %v", got, fired)
	}
}

func unchanged(r *Redactor, s string) bool {
	got, fired := r.String(s)
	return got == s && fired == nil
}

func TestValueMasksKeys(t *testing.T) {
	r, _ := New(nil)
	for rule, secret := range madeUpSecrets() {
		mask := "[REDACTED:" + rule + "]"
		in := map[string]any{"env": map[string]any{secret: "a", "x\n" + secret: 1.0, `{"b":"\n` + secret + `"}`: nil, "/repo/a.go": "kept"}}
		want := map[string]any{"env": map[string]any{mask: "a", "x\n" + mask: 1.0, `{"b":"\n` + mask + `"}`: nil, "/repo/a.go": "kept"}}
		if got, fired := r.Value(in); !reflect.DeepEqual(got, want) || !reflect.DeepEqual(fired, []string{rule}) {
			t.Errorf("got %v, %v; want %v", got, fired, want)
		}
	}
	got, fired := r.Value(session.Doc{"a <private>b</private>": 1})
	if want := (session.Doc{"a [PRIVATE]": 1}); !reflect.DeepEqual(got, want) || !reflect.DeepEqual(fired, []string{PrivateRule}) {
		t.Errorf("a private span: %v, %v", got, fired)
	}
}

// TestValueKeepsEveryEntry: keys that are the same once masked are numbered,
// in the order of the originals, so that no entry is lost and a line masked
// again gives the same document.
func TestValueKeepsEveryEntry(t *testing.T) {
	r, _ := New(nil)
	secret := madeUpSecrets()["api-key"]
	in := map[string]any{
		secret + "c": "third", secret + "a": "first", secret + "b": secret,
		"[REDACTED:api-key]": "there before", "[REDACTED:api-key] (3)": "this too",
	}
	want := map[string]any{
		"[REDACTED:api-key]": "there before", "[REDACTED:api-key] (3)": "this too",
		"[REDACTED:api-key] (2)": "first", "[REDACTED:api-key] (4)": "[REDACTED:api-key]", "[REDACTED:api-key] (5)": "third",
	}
	for range 20 { // whatever the order of the map
		got, _ := r.Value(in)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		if again, fired := r.Value(got); fired != nil || !reflect.DeepEqual(again, want) {
			t.Fatalf("masked again: %v, %v", again, fired)
		}
	}
	if len(in) != 5 || in[secret+"a"] != "first" {
		t.Error("Value changed its input")
	}
}

// TestValueNumbersManyKeys: the time grows with the number of keys, not with
// its square, which for these would be many minutes.
func TestValueNumbersManyKeys(t *testing.T) {
	r, _ := New(nil)
	const n = 30_000
	in := make(map[string]any, n)
	for i := range n {
		in[fmt.Sprintf("<private>%d", i)] = i
	}
	start := time.Now()
	got, _ := r.Value(in)
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("%d keys took %v", n, took)
	}
	out := got.(map[string]any)
	if len(out) != n || out["[PRIVATE]"] != 0 || out[fmt.Sprintf("[PRIVATE] (%d)", n)] != 9999 {
		t.Errorf("%d entries, the first %v, the last %v", len(out), out["[PRIVATE]"], out[fmt.Sprintf("[PRIVATE] (%d)", n)])
	}
}

// TestPrivateSpansPairUp puts a few tags and lines together in every way. A
// text is private while more spans are open than closed, a closing tag alone
// is text, and the mask, StripPrivate and PrivateTexts read it the same way.
func TestPrivateSpansPairUp(t *testing.T) {
	r, _ := New(nil)
	parts := []string{openPrivate, closePrivate, "\n", "a"}
	var check func(in, masked, stripped string, spans []string, depth, more int)
	check = func(in, masked, stripped string, spans []string, depth, more int) {
		if got, _ := r.String(in); got != masked {
			t.Fatalf("%q became %q, want %q", in, got, masked)
		}
		if got := StripPrivate(in); got != stripped {
			t.Fatalf("%q was stripped to %q, want %q", in, got, stripped)
		}
		if got := PrivateTexts(in); !slices.Equal(got, spans) {
			t.Fatalf("the spans of %q are %q, want %q", in, got, spans)
		}
		if more == 0 {
			return
		}
		for _, part := range parts {
			masked, stripped, spans, depth := masked, stripped, slices.Clone(spans), depth
			switch {
			case depth == 0 && part == openPrivate:
				masked, spans, depth = masked+"[PRIVATE]", append(spans, ""), 1
			case depth == 0:
				masked, stripped = masked+part, stripped+part
			case depth == 1 && part == closePrivate:
				depth = 0
			default:
				spans[len(spans)-1] += part
				switch part {
				case openPrivate:
					depth++
				case closePrivate:
					depth--
				}
			}
			check(in+part, masked, stripped, spans, depth, more-1)
		}
	}
	check("", "", "", nil, 0, 7)
}

// The other rules run on what the private spans leave, and none of them takes
// a mark for a secret, also when a server masks what its client has masked.
func TestOtherRulesRunAfterThePrivateSpans(t *testing.T) {
	r, _ := New([]string{`corp-[0-9]+`})
	in := "corp-1 <private>corp-2 <private>" + madeUpToken + "</private> corp-3</private> " + madeUpToken + " https://me:pw@host/ <private>corp-4\n" + madeUpToken
	want := "[REDACTED:pattern-1] [PRIVATE] [REDACTED:github-token] https://[REDACTED:url-login]@host/ [PRIVATE]"
	got, fired := r.String(in)
	if got != want || !slices.Equal(fired, []string{PrivateRule, "github-token", LoginRule, "pattern-1"}) {
		t.Errorf("got %q, %q; want %q", got, fired, want)
	}
	if again, fired := r.String(got); again != got || len(fired) != 0 {
		t.Errorf("masked again: %q, %q", again, fired)
	}
}

func TestManyPrivateTagsAreReadInLinearTime(t *testing.T) {
	r, _ := New(nil)
	const n = 100_000
	for name, c := range map[string]struct{ in, want string }{
		"never closed":   {strings.Repeat("<private>a\n", n), "[PRIVATE]"},
		"in each other":  {strings.Repeat("<private>", n) + strings.Repeat("</private>", n) + "a", "[PRIVATE]a"},
		"one by one":     {strings.Repeat("<private>a</private>", n), strings.Repeat("[PRIVATE]", n)},
		"one never ends": {"<private>" + strings.Repeat("<private>a</private>", n), "[PRIVATE]"},
		"escaped":        {strings.Repeat(`\u003cprivate\u003ea\u003c/private\u003e`, n/10), strings.Repeat("[PRIVATE]", n/10)},
		"backslashes":    {strings.Repeat(`\`, n) + "private" + strings.Repeat(`\`, n) + `\74private\76`, strings.Repeat(`\`, n) + "private[PRIVATE]"},
		"the word":       {strings.Repeat(`c/private\`, n), strings.Repeat(`c/private\`, n)},
		"zeros":          {strings.Repeat(`\u{`+strings.Repeat("0", 100)+`private`, n/100), strings.Repeat(`\u{`+strings.Repeat("0", 100)+`private`, n/100)},
	} {
		start := time.Now()
		got, _ := r.String(c.in)
		StripPrivate(c.in)
		if took := time.Since(start); took > 20*time.Second {
			t.Errorf("%s: %d tags took %v", name, n, took)
		}
		if got != c.want {
			t.Errorf("%s: got %.40q…", name, got)
		}
	}
}

// TestUserPatternsKeepTheirMeaning: a match is masked whole, groups and
// all, a boundary is only what the user wrote, and a pattern never renames
// a key, because it could match the names that readers look for.
func TestUserPatternsKeepTheirMeaning(t *testing.T) {
	r, _ := New([]string{`(corp)-[0-9]+`, `\bhost-[0-9]+`, `[a-z]*type`})
	got, fired := r.Value(map[string]any{"type": `corp-1 \nhost-2 host-3`, "corp-1": "$1"})
	want := map[string]any{"type": `[REDACTED:pattern-1] \nhost-2 [REDACTED:pattern-2]`, "corp-1": "$1"}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(fired, []string{"pattern-1", "pattern-2"}) {
		t.Errorf("got %v, %v; want %v", got, fired, want)
	}
}

// A user's pattern can match no text at all, as a* does between two letters. Such
// a match is not masked, and a rule with no other has not fired.
func TestAMatchOfNoLengthIsNotMasked(t *testing.T) {
	for _, c := range []struct {
		pattern, in, want string
		fired             []string
	}{
		{`a*`, "banana", "b[REDACTED:pattern-1]n[REDACTED:pattern-1]n[REDACTED:pattern-1]", []string{"pattern-1"}},
		{`\b\d*\b`, "run 42 tests", "run [REDACTED:pattern-1] tests", []string{"pattern-1"}},
		{`x?`, "run the tests", "run the tests", nil},
	} {
		r, errs := New([]string{c.pattern})
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		if got, fired := r.String(c.in); got != c.want || !slices.Equal(fired, c.fired) {
			t.Errorf("%s on %q: %q, %q; want %q, %q", c.pattern, c.in, got, fired, c.want, c.fired)
		}
	}
	// A text with a tag is read again once it is masked. Such a pattern masks
	// there what it would if it could not match nothing.
	mark := `id=\[REDACTED:pattern-2\]\d+`
	for _, pattern := range []string{mark, `(?:` + mark + `)?`} {
		r, _ := New([]string{pattern, `secret`})
		if got, _ := r.String("id=sec<private></private>ret42"); got != "[REDACTED:pattern-1]" {
			t.Errorf("%s: %q", pattern, got)
		}
	}
}

func TestPathsExcludeADirectoryAndBelow(t *testing.T) {
	p, errs := NewPaths([]string{"/work/secret-*", "/clients/acme", "[", " "})
	if len(errs) != 1 {
		t.Fatalf("errs = %v", errs)
	}
	for path, want := range map[string]bool{
		"/work/secret-repo":         true,
		"/work/secret-repo/sub/dir": true,
		"/clients/acme":             true,
		"/clients/acme/app":         true,
		"/clients/acme-other":       false,
		"/work/open":                false,
		"":                          false,
	} {
		if got := p.Excludes(path); got != want {
			t.Errorf("Excludes(%q) = %v, want %v", path, got, want)
		}
	}
	home, _ := NewPaths([]string{"~/private"})
	if len(home) != 1 || strings.HasPrefix(home[0], "~") {
		t.Errorf("~ not expanded: %v", home)
	}
}

// TestPrivateKeyWithoutItsEnd: of a key that is cut off all that is there of its
// text is masked, and nothing after a first line that only is named.
func TestPrivateKeyWithoutItsEnd(t *testing.T) {
	const begin, mask = "-----BEGIN RSA PRIVATE KEY-----", "[REDACTED:private-key]"
	line := strings.Repeat("MADEUP0a", 8) // no key
	r, _ := New(nil)
	for in, want := range map[string]string{
		"a " + begin + "\n" + line + "\n" + line + "\nMADE==":                       "a " + mask,
		"a " + begin + " " + line + " " + line[:30] + "…":                           "a " + mask + "…",
		begin + `\n` + line + `\n` + line + `","b":"c"`:                             mask + `","b":"c"`,
		"+" + begin + "\n+" + line + "\n+" + line + "\n":                            "+" + mask + "\n",
		"-" + begin + "\n-" + line + "\n-" + line + "\n":                            "-" + mask + "\n",
		"< " + begin + "\n< " + line + "\n< " + line:                                "< " + mask,
		begin + `\\n` + line + `\\n` + line + `\",\"b\":\"c\"`:                      mask + `\",\"b\":\"c\"`,
		"     1→" + begin + "\n     2→" + line + "\n     3→" + line:                 "     1→" + mask,
		begin + "\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-128-CBC,0A0B0C\n\n" + line: mask,
		pemKey + "\n" + begin + "\n" + line:                                         mask + "\n" + mask,
		begin + "\n" + line + "\n(cut)\n" + pemKey + " b":                           mask + " b", // to the first end, as ever
		`strings.Contains(s, "` + begin + `") && isAFunctionWithALongName(s)`:       `strings.Contains(s, "` + begin + `") && isAFunctionWithALongName(s)`,
		"A key begins with " + begin + " and goes on.":                              "A key begins with " + begin + " and goes on.",
		"-----BEGIN CERTIFICATE-----\n" + line:                                      "-----BEGIN CERTIFICATE-----\n" + line,
	} {
		got, fired := r.String(in)
		if got != want || (len(fired) > 0) != (in != want) || len(fired) > 1 {
			t.Errorf("%q:\n got %q, %v\nwant %q", in, got, fired, want)
		}
		if again, _ := r.String(got); again != got {
			t.Errorf("masked again: %q", again)
		}
	}
}
