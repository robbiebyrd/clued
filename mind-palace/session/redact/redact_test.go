package redact

import (
	"fmt"
	"reflect"
	"regexp"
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
		{"unclosed <private>to the end\nnext line", "unclosed [PRIVATE]\nnext line", "private"},
	}
	for _, c := range cases {
		got, fired := r.String(c.in)
		if got != c.want || len(fired) != 1 || fired[0] != c.rule {
			t.Errorf("String(%q) = %q, %v; want %q, [%s]", c.in, got, fired, c.want, c.rule)
		}
	}
	if got, fired := r.String("me@example.com wrote plain text"); got != "me@example.com wrote plain text" || fired != nil {
		t.Errorf("clean text = %q, %v", got, fired)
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

// TestStringMasksPrivateSpans: the result is that of the regular expression
// the spans once had, for every way to put a few tags and lines together.
func TestStringMasksPrivateSpans(t *testing.T) {
	r, _ := New(nil)
	span := regexp.MustCompile(`<private>(?s:.*?)</private>|<private>[^\n]*`)
	parts := []string{"<private>", "</private>", "\n", "a"}
	texts := []string{""}
	for range 6 {
		for _, text := range texts {
			for _, part := range parts {
				texts = append(texts, text+part)
			}
		}
		texts = slices.Compact(slices.Sorted(slices.Values(texts)))
	}
	for _, in := range texts {
		if got, _ := r.String(in); got != span.ReplaceAllLiteralString(in, "[PRIVATE]") {
			t.Fatalf("%q became %q", in, got)
		}
	}
}

func TestStringMasksManyUnclosedSpans(t *testing.T) {
	r, _ := New(nil)
	const n = 100_000
	start := time.Now()
	got, _ := r.String(strings.Repeat("<private>a\n", n))
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("%d spans took %v", n, took)
	}
	if got != strings.Repeat("[PRIVATE]\n", n) {
		t.Errorf("got %.40q…", got)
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
