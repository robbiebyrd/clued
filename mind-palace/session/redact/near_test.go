package redact

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// plain masks s with the pattern of a rule on the whole text: what mask has to
// give, however it looks for the matches.
func plain(rule Rule, s string) (string, bool) {
	return rule.Re.ReplaceAllString(s, "${1}[REDACTED:"+rule.Name+"]"), rule.Re.MatchString(s)
}

// sameAsPlain compares each rule that has a pattern with plain.
func sameAsPlain(t *testing.T, s string) (matched bool) {
	t.Helper()
	for _, rule := range Builtin {
		if rule.Re == nil {
			continue
		}
		got, fired := rule.mask(s)
		want, matches := plain(rule, s)
		if got != want || fired != matches {
			t.Fatalf("%s on %q\n got %q, %v\nwant %q, %v", rule.Name, s, got, fired, want, matches)
		}
		matched = matched || matches
	}
	return matched
}

// builtin is the rule of that name.
func builtin(t *testing.T, name string) Rule {
	t.Helper()
	for _, rule := range Builtin {
		if rule.Name == name {
			return rule
		}
	}
	t.Fatalf("no rule %s", name)
	return Rule{}
}

// TestMaskAtTheBorders: matches at the ends of a text and of a word, behind an
// escape, next to each other and in one another.
func TestMaskAtTheBorders(t *testing.T) {
	const x36, u22 = "abcdefghijklmnopqrstuvwxyz0123456789", "a_cdefghijklmnopqrstuv"
	const key, m = "sk-abcdefghijklmnopqrst", "[REDACTED:api-key]"
	const aws, a = "AKIAABCDEFGHIJKLMNOP", "[REDACTED:aws-key]"
	const web, j = "eyJa.b.c", "[REDACTED:jwt]"
	const g, s = "[REDACTED:github-token]", "[REDACTED:slack-token]"
	for _, c := range []struct{ rule, in, want string }{
		{"api-key", key, m},
		{"api-key", key[:len(key)-1], key[:len(key)-1]},
		{"api-key", "é" + key + "é", "é" + m + "é"},
		{"api-key", "\xff" + key + "\xff", "\xff" + m + "\xff"},
		{"api-key", "a" + key, "a" + key},
		{"api-key", "_" + key, "_" + key},
		{"api-key", "-" + key, "-" + m},
		{"api-key", "." + key + "." + key, "." + m + "." + m},
		{"api-key", "task-list-" + key, "task-list-" + m},
		{"api-key", "ask-" + key, "ask-" + m},
		{"api-key", "sk-" + key, m},
		{"api-key", "xsk-sk-" + key[3:], "xsk-" + m},
		{"api-key", "ask-ask-ask-ask-ask-ask-ask-ask-ask", "ask-ask-ask-ask-ask-ask-ask-ask-ask"},
		{"api-key", `ask-a\n` + key + `\n` + key, `ask-a\n` + m + `\n` + m},
		{"api-key", `\a` + key + `\q` + key, `\a` + key + `\q` + key},
		{"api-key", `a\U0000000a` + key, `a\U0000000a` + m},
		{"api-key", `aU0000000a` + key, `aU0000000a` + key},
		{"api-key", "a%" + strings.Repeat("25", 40) + "0A" + key, "a%" + strings.Repeat("25", 40) + "0A" + m},
		{"api-key", "a" + strings.Repeat("25", 40) + "0A" + key, "a" + strings.Repeat("25", 40) + "0A" + key},
		{"aws-key", aws, a},
		{"aws-key", aws + aws, aws + aws},
		{"aws-key", aws + "-" + aws, a + "-" + a},
		{"aws-key", aws + `\n` + aws, a + `\n` + a},
		{"aws-key", aws + "Q", aws + "Q"},
		{"aws-key", aws + "_", aws + "_"},
		{"aws-key", "AKIAKIA" + aws[4:], "AKIAKIA" + aws[4:]},
		{"aws-key", `\a` + aws + "é", `\a` + a + "é"},
		{"jwt", web, j},
		{"jwt", "eyJ" + web, j},
		{"jwt", "eyJ." + web, "eyJ." + j},
		{"jwt", "aeyJ" + web, "aeyJ" + web},
		{"jwt", web + "." + web, j + "." + j},
		{"jwt", web + "--", j + "--"},
		{"jwt", "eyJa.b.--", "eyJa.b.--"},
		{"jwt", `eyJa.b\n` + web, `eyJa.b\n` + j},
		{"github-token", "ghp_" + x36, g},
		{"github-token", "gho_" + x36 + " ghu_" + x36 + " ghs_" + x36 + " ghr_" + x36, g + " " + g + " " + g + " " + g},
		{"github-token", "ghx_" + x36 + "gh_" + x36, "ghx_" + x36 + "gh_" + x36},
		{"github-token", "ghp_" + x36 + "_", "ghp_" + x36 + "_"},
		{"github-token", "ghp_" + x36[1:], "ghp_" + x36[1:]},
		{"github-token", "github_pat_" + u22, g},
		{"github-token", "github_pat_" + u22[1:], "github_pat_" + u22[1:]},
		{"github-token", "github_pat_ghp_" + x36, g},
		{"github-token", "ghp_github_pat_" + u22, "ghp_github_pat_" + u22},
		{"github-token", "ghp_ gho_" + x36 + " ghp_ github_pat_" + u22, "ghp_ " + g + " ghp_ " + g},
		{"slack-token", "xoxb-1234567890", s},
		{"slack-token", "xoxoxb-1234567890", "xoxoxb-1234567890"},
		{"slack-token", "xox-xoxb-1234567890-xoxb-1234567890", "xox-" + s},
		{"slack-token", `xoxoxoxc-\\nxoxp-1234567890_xoxp-1234567890`, `xoxoxoxc-\\n` + s + "_xoxp-1234567890"},
		{"private-key", pemKey + pemKey + "-----BEGIN ", "[REDACTED:private-key][REDACTED:private-key]-----BEGIN "},
	} {
		if got, _ := builtin(t, c.rule).mask(c.in); got != c.want {
			t.Errorf("%s on %q\n got %q\nwant %q", c.rule, c.in, got, c.want)
		}
		sameAsPlain(t, c.in)
	}
}

// parts are what the generated texts are made of: credentials whole and cut
// off, the texts that the rules look for, escapes, and what can be around them.
func parts() []string {
	parts := []string{
		"sk-", "AKIA", "eyJ", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "ghx_", "gh", "xox", "xoxb-", "xoxoxp-",
		"-----BEGIN ", "-----END ", "PRIVATE KEY-----", "RSA ",
		`\`, `\\`, `\n`, `\a`, `\0`, `\01`, `\012`, `\x0A`, `\x0`, `\u000a`, `\U0000000a`, `\q`, "%", "%0A", "%25", "25", "%n0", "%ab", "%2525250a",
		"a", "Z", "0", "_", "-", ".", "..", " ", "\n", "\"", "/", "+", "=", "é", "–", "\xff", "\xc3", "[REDACTED:jwt]", "abc.def", "ABCDEFGHIJKLMNOP",
	}
	for _, secret := range madeUpSecrets() {
		parts = append(parts, secret, secret, secret[:len(secret)-1], secret[1:])
	}
	return append(parts, patToken, pemKey)
}

func TestMaskIsThatOfThePlainPattern(t *testing.T) {
	rng := rand.New(rand.NewPCG(317, 1))
	parts := parts()
	const texts = 10_000
	matched := 0
	for range texts {
		var b strings.Builder
		for range 1 + rng.IntN(14) {
			b.WriteString(parts[rng.IntN(len(parts))])
		}
		if sameAsPlain(t, b.String()) {
			matched++
		}
	}
	if matched < texts/4 {
		t.Errorf("only %d of %d texts hold a credential", matched, texts)
	}
}

func FuzzMaskIsThatOfThePlainPattern(f *testing.F) {
	for _, part := range parts() {
		f.Add("a" + part + `\n` + part + "%0A" + part)
	}
	f.Fuzz(func(t *testing.T, s string) { sameAsPlain(t, s) })
}

// largeTexts are texts of 16 MiB without a private tag, as a tool writes them;
// "private" has the word of the tag in every line, as source code can.
func largeTexts() map[string]string {
	texts := map[string]string{
		"source":  "\tfor_each_task(ctx, desk_id, max_body_size) // through task-list and https://example.com/a_b\n",
		"json":    `{"time":"2026-01-01T00:00:00Z","msg":"risk-free request_id\n","user_id":17,"mail":"me@example.com"}` + "\n",
		"near":    `gh ghp_ sk- eyJ xoxb- AKIA :// a\nsk-short eyJa.b me@ `,
		"private": "\tprivate final Map<String, Integer> sizes = new HashMap<>(); // private to the class\n",
	}
	for name, line := range texts {
		texts[name] = strings.Repeat(line, 16<<20/len(line))
	}
	return texts
}

// BenchmarkLargeTexts masks large texts. The relay has five seconds to mask one
// and to send it.
func BenchmarkLargeTexts(b *testing.B) {
	r, _ := New(nil)
	for name, text := range largeTexts() {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(text)))
			for b.Loop() {
				r.String(text)
			}
		})
	}
}

// BenchmarkStripPrivateWithoutATag is the search for a tag alone.
func BenchmarkStripPrivateWithoutATag(b *testing.B) {
	for name, text := range largeTexts() {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(text)))
			for b.Loop() {
				StripPrivate(text)
			}
		})
	}
}
