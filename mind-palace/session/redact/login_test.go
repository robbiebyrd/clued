package redact

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// urlMask is what stands for a login in an address.
const urlMask = "[REDACTED:url-login]"

// fakePw is a password that no scanner takes for a real one.
const fakePw = "TESTFAKE-pw"

func TestLoginInAnAddressIsMasked(t *testing.T) {
	r, _ := New(nil)
	// P is the password and M the mask.
	for in, want := range map[string]string{
		"https://me:P@example.com/a.git":                "https://M@example.com/a.git",
		"git clone https://me:P@example.com/a.git x":    "git clone https://M@example.com/a.git x",
		"https://P@example.com/a.git":                   "https://M@example.com/a.git",
		"HTTPS://P@example.com":                         "HTTPS://M@example.com",
		"https://me:@example.com/a":                     "https://M@example.com/a",
		"http://:P@example.com/a":                       "http://M@example.com/a",
		"git+https://P@example.com/a.git@v1.2":          "git+https://M@example.com/a.git@v1.2",
		"codecommit::https://me:P@example.com/a":        "codecommit::https://M@example.com/a",
		"https://proxy.example/https://me:P@host/a.git": "https://proxy.example/https://M@host/a.git",
		"ssh://me:P@example.com:22/a.git":               "ssh://M@example.com:22/a.git",
		"postgres://app:P@db:5432/shop?sslmode=off":     "postgres://M@db:5432/shop?sslmode=off",
		"mongodb://app:P@h1:27017,h2:27017/shop":        "mongodb://M@h1:27017,h2:27017/shop",
		"redis://:P@cache:6379/0":                       "redis://M@cache:6379/0",
		"ftp://me@example.org:P@ftp.example.com/a":      "ftp://M@ftp.example.com/a",
		"https://me:P@[::1]:8080/a":                     "https://M@[::1]:8080/a",
		"https://me:P@example.com?a=b@c":                "https://M@example.com?a=b@c",
		"https://me:P@a.example,https://me:P@b.example": "https://M@a.example,https://M@b.example",
		`"https://me:P@a.example","me@example.com"`:     `"https://M@a.example","me@example.com"`,
		"[a](https://me:P@example.com/a)":               "[a](https://M@example.com/a)",
		"<https://me:P@example.com/a>":                  "<https://M@example.com/a>",
		"https://me:P@":                                 "https://M@",
		"://me:P@example.com/a":                         "://M@example.com/a",
		"https://${USER}:P@example.com/a":               "https://M@example.com/a",
		// Characters that a password should have as percent codes.
		"https://me:P%40x%2Fy%20z@example.com/a":   "https://M@example.com/a",
		"https://me:P@x@example.com/a@b":           "https://M@example.com/a@b",
		"https://me:P%w,;|(x)!$&*=+~^@example.com": "https://M@example.com",
		"https://me:P'x@example.com":               "https://M@example.com",
		"https://me:P[1]x@example.com":             "https://M@example.com",
		"https://me:P{x}@example.com":              "https://M@example.com",
		"https://me:P`x@example.com":               "https://M@example.com",
		"https://me:P`@example.com":                "https://M@example.com",
		"https://jörg:Pß€@example.com":             "https://M@example.com",
		"https://me:P§1@example.com":               "https://M@example.com",
		"https://me:P–x…y¿@example.com":            "https://M@example.com",
		"https://me:12345P@example.com":            "https://M@example.com",
		"https://me:8080@example.com":              "https://M@example.com",
		// Marks of other rules, also from an earlier version.
		"https://me:[REDACTED:github-token]@example.com": "https://M@example.com",
		"https://me:x[PRIVATE]@example.com":              "https://M@example.com",
	} {
		fill := strings.NewReplacer("REDACTED", "REDACTED", "PRIVATE", "PRIVATE", "HTTPS", "HTTPS", "USER", "USER", "P", fakePw, "M", urlMask)
		in, want = fill.Replace(in), fill.Replace(want)
		got, fired := r.String(in)
		if got != want || !reflect.DeepEqual(fired, []string{"url-login"}) {
			t.Errorf("%s\nbecame %s, %v\nwant   %s", in, got, fired, want)
		}
		if again, fired := r.String(got); again != got || fired != nil {
			t.Errorf("masked again, %s became %s, %v", got, again, fired)
		}
	}
}

func TestTextWithoutALoginStays(t *testing.T) {
	r, _ := New(nil)
	for _, in := range []string{
		"me@example.com", "mailto:me@example.com", "Mail: me@example.com, or see https://example.com.",
		"https://example.com/@user/x", "https://example.com/a@b", "https://host:8080/a@b", "https://host:/o/a@b.git",
		"https://example.com?u=me@example.org", "https://example.com#me@example.org", "https://example.com:443?u=a:b@c",
		"https://[::1]:8080/a@b", "http://localhost:3000", "http://localhost:3000/@vite/client", "http://localhost:${port}/@vite/client",
		"ssh://git@example.com/a.git", "ssh://git@example.com:22/a@b", "git@example.com:a/b.git", "me:pw@example.com:a/b.git", "sftp://me@example.com/a",
		"https://registry.example/@scope/pkg", "npm i @scope/pkg@1.2.3", "go get example.com/a/b@v1.2.3", "https://esm.example/react@18.2.0",
		"See https://example.com: ask me@example.org", "It runs on http://localhost:3000, ask me@example.org",
		"https://example.com,me@example.org", "http://localhost:3000,me@example.org", "|https://example.com|me@example.org|", "|http://localhost:3000|me@example.org|",
		"(http://localhost:3000)me@example.org", "[http://localhost:3000](mailto:me@example.org)", `\href{https://example.com}{me@example.org}`,
		"{@link https://example.com}@see me", "\\href{http://localhost:3000}{me@example.org}", "{https://example.com}me@example.org",
		`{"url":"http://localhost:3000","mail":"me@example.org"}`, `{'url':'http://localhost:3000','mail':'me@example.org'}`,
		`{\"url\":\"http://localhost:3000\",\"mail\":\"me@example.org\"}`, `{&quot;url&quot;:&quot;http://localhost:3000&quot;,&quot;mail&quot;:&quot;me@example.org&quot;}`,
		`http://localhost:3000\nme@example.org`, `http://localhost:3000%0Ame@example.org`, "mailto:x?body=https://example.com%20me@example.org",
		`<a href="http://localhost:3000">me@example.org</a>`, `http://localhost:3000\u003c/a\u003eme@example.org`,
		"`http://localhost:3000`me@example.org", "`https://example.com`me@example.org", "http://localhost:3000–me@example.org", "http://localhost:3000、me@example.org",
		"https://example.comを見て、me@example.orgへ", "docker://alpine:3.19@sha256:0a0a",
		"?u=https%3A%2F%2Fexample.com%2F%40user", "?u=https%3A%2F%2Fexample.com%3A8080%2Fa%40b", "?u=https%3A%2F%2Fexample.com&mail=me%40example.org",
		"?u=ssh%3A%2F%2Fgit%40example.com%2Fa", "?u=http%3A%2F%2Flocalhost%3A3000+me%40example.org", "?u=http%3A%2F%2Flocalhost%3A3000%0Ame%40example.org",
		"?u=https%3A//example.com/%40user", "?u=https%3A//example.com%3A8080/a%40b", "?u=https%3A//example.com&mail=me%40example.org", "?u=ssh%3A//git%40example.com/a",
		"/p/https:%2F%2Fexample.com%2F@user", "/p/https:%2F%2Fexample.com:8080%2Fa@b", "/p/ssh:%2F%2Fgit@example.com%2Fa",
		"?u=https:%2F%2Fexample.com&mail=me@example.org", "?u=http:%2F%2Flocalhost:3000&mail=me@example.org", "?u=http:%2F%2Flocalhost:3000+me@example.org",
		"?u=https%253A//example.com/%2540user", "?u=https%253A%2F%2Fexample.com%2F%2540user", "?u=https%3A%252F%252Fexample.com%252F%40user",
		`https\://example.com/a@b`, `http\://localhost\:3000 me@example.org`, `ssh\://git@example.com`, `https\u003a\u002f\u002fexample.com\u002f\u0040user`, `https?\://([^:@/]+)@`,
		`https?://([^:@/]+)(?::([^@]+))?@(.*)`, "std::vector<a>://b", "://@", "https://@example.com", "ssh://git:@example.com",
		"https://" + urlMask + "@example.com/a", "https://" + urlMask + "@example.com:3000,me@example.org", "https://[REDACTED:github-token]@example.com/a", "ssh://[REDACTED:pattern-1]@example.com", "https://[PRIVATE]@example.com",
	} {
		if !unchanged(r, in) {
			got, _ := r.String(in)
			t.Errorf("%s became %s", in, got)
		}
	}
}

// TestLoginBehindAndAmongEscapes: an address held in JSON, a program or
// another address is written with escapes or percent codes of its own.
func TestLoginBehindAndAmongEscapes(t *testing.T) {
	r, _ := New(nil)
	mask := func(in, want string) {
		t.Helper()
		fill := strings.NewReplacer("P", fakePw, "M", urlMask)
		in, want = fill.Replace(in), fill.Replace(want)
		if got, fired := r.String(in); got != want || !reflect.DeepEqual(fired, []string{"url-login"}) {
			t.Errorf("%s\nbecame %s, %v\nwant   %s", in, got, fired, want)
		}
		if !unchanged(r, want) {
			t.Errorf("%s is masked again", want)
		}
	}
	for _, escape := range []string{`\n`, `\a`, `\0`, `\012`, `\x0A`, `\u000a`, `\U0000000a`, `%0A`, `%250A`, `\\n`, `\"`, `\\`, "\n", "n", "é"} {
		mask("a"+escape+"https://me:P@host/a"+escape+"https://P@host"+escape+"b", "a"+escape+"https://M@host/a"+escape+"https://M@host"+escape+"b")
	}
	for in, want := range map[string]string{
		`https:\/\/me:P@host\/a`:                           `https:\/\/M@host\/a`,
		`https:\\/\\/me:P@host\\/a`:                        `https:\\/\\/M@host\\/a`,
		`https:\u002F\u002Fme:P@host\u002Fa@b`:             `https:\u002F\u002FM@host\u002Fa@b`,
		`https://me:P\u0026x\u0027y@host`:                  `https://M@host`,
		`https://me:P\\u0026x@host`:                        `https://M@host`,
		`https://me\u003aP\u0040host/a`:                    `https://M\u0040host/a`,
		`https://me:P\$x\!y@host`:                          `https://M@host`,
		"?u=https%3A%2F%2Fme%3AP%40host%2Fa":               "?u=https%3A%2F%2FM%40host%2Fa",
		"?u=https%3a%2f%2fP%40host%2fa&b=c":                "?u=https%3a%2f%2fM%40host%2fa&b=c",
		"?u=https%3A%2F%2Fme:P@host%2Fa":                   "?u=https%3A%2F%2FM@host%2Fa",
		"?u=https%3A%2F%2Fme%3AP%252Fx%40host%2Fa%40b":     "?u=https%3A%2F%2FM%40host%2Fa%40b",
		"?u=https%253A%252F%252Fme%253AP%2540host%252Fa":   "?u=https%253A%252F%252FM%2540host%252Fa",
		"https://me:P@host/?u=https%3A%2F%2Fme%3AP%40host": "https://M@host/?u=https%3A%2F%2FM%40host",
		// A part of "://" can be written as it is and another one not.
		`https\u003a\u002f\u002fme\u003aP\u0040host/a`: `https\u003a\u002f\u002fM\u0040host/a`,
		`https\u003A//P@host/a`:                        `https\u003A//M@host/a`,
		`https\x3A\x2F\x2Fme\x3AP\x40host`:             `https\x3A\x2F\x2FM\x40host`,
		`https\\x3a/\\x2fme:P@host`:                    `https\\x3a/\\x2fM@host`,
		`distributionUrl=https\://P@host/g.zip`:        `distributionUrl=https\://M@host/g.zip`,
		`url=https\\://P@host/g.zip`:                   `url=https\\://M@host/g.zip`,
		`url=https\://me\:P@host/g.zip`:                `url=https\://M@host/g.zip`,
		// Python's quote, once, twice and in a query.
		"?u=https%3A//me%3AP%40host/a%40b":              "?u=https%3A//M%40host/a%40b",
		"?u=https%3A//P%40host/a.git&b=c":               "?u=https%3A//M%40host/a.git&b=c",
		`?u=https%3A\/\/me%3AP%40host\/a`:               `?u=https%3A\/\/M%40host\/a`,
		"?u=https%253A//me%253AP%2540host/a":            "?u=https%253A//M%2540host/a",
		"?u=https%253A%2F%2Fme%253AP%2540host%2Fa%2540": "?u=https%253A%2F%2FM%2540host%2Fa%2540",
		// Go's PathEscape, once, twice and in a query. It leaves "&" and "+".
		"/p/https:%2F%2Fme:P@host%2Fa@b":              "/p/https:%2F%2FM@host%2Fa@b",
		"/p/https:%2F%2FP@host%2Fa":                   "/p/https:%2F%2FM@host%2Fa",
		"/p/https:%2F%2Fme:P&x+y@host%2Fa":            "/p/https:%2F%2FM@host%2Fa",
		"/p/https:%2F%2Fme:P%2523@host%2Fa":           "/p/https:%2F%2FM@host%2Fa",
		"/p/https:%252F%252Fme:P@host%252Fa":          "/p/https:%252F%252FM@host%252Fa",
		"?u=https%3A%252F%252Fme%3AP%40host%252Fa%40": "?u=https%3A%252F%252FM%40host%252Fa%40",
	} {
		mask(in, want)
	}
}

// TestUnusualPasswords: a password of any printable ASCII characters is masked,
// unless it is one that LoginRule and PROTOCOL.md say is not recognised.
func TestUnusualPasswords(t *testing.T) {
	r, _ := New(nil)
	named := regexp.MustCompile("[ \"<>/?#\\\\]" + // the end of an address
		"|%(?:[01][0-9A-Fa-f]|7[Ff])|&(?:quot|lt|gt);" + // as a code
		"|['`\\[\\]][^A-Za-z0-9@!$%*^~_-]" + // before another sign
		"|^[0-9]{1,5}[,;|()\\[\\]{}'`]") // like a port
	likePort := regexp.MustCompile("^[0-9]{1,5}[&+]") // before an address with percent codes ends
	masked := regexp.MustCompile(`^(\?u=|/p/)?https(:|%3A)(/|%2F|%252F){2}` + regexp.QuoteMeta(urlMask) + `(@|%40)host(/|%2F|%252F)a$`)
	rnd := rand.New(rand.NewPCG(5, 6))
	for range 30_000 {
		pw := make([]byte, 16)
		for i := range pw {
			pw[i] = byte(' ' + 1 + rnd.IntN('~'-' '))
		}
		// As git expects it, also as a value or a part of another address.
		address := "https://me:" + url.QueryEscape(string(pw)) + "@host/a"
		ins := []string{address, "?u=" + url.QueryEscape(address), "?u=" + url.QueryEscape(url.PathEscape(address)), "/p/" + url.PathEscape(address)}
		if !named.Match(pw) {
			address = "https://me:" + string(pw) + "@host/a"
			ins = append(ins, address, "?u="+url.QueryEscape(address))
			if !likePort.Match(pw) {
				ins = append(ins, "/p/"+url.PathEscape(address))
			}
		}
		for _, in := range ins {
			got, _ := r.String(in)
			if !masked.MatchString(got) {
				t.Fatalf("the password %s\n%s\nbecame %s", pw, in, got)
			}
		}
	}
}

func TestLoginInKeysAndNestedJSON(t *testing.T) {
	r, _ := New(nil)
	address, masked := "https://me:"+fakePw+"@host/a", "https://"+urlMask+"@host/a"
	arguments, _ := json.Marshal(map[string]any{"cmd": "git clone " + address + "\nmail me@example.com", address: 1, "p": "https://me:" + fakePw + "&<x@host"})
	in := map[string]any{address: address, "https://you:" + fakePw + "@host/a": []any{address}, "arguments": string(arguments)}
	got, fired := r.Value(in)
	out := got.(map[string]any)
	if out[masked] != masked || !reflect.DeepEqual(out[masked+" (2)"], []any{masked}) || !reflect.DeepEqual(fired, []string{"url-login"}) {
		t.Errorf("got %v, %v", out, fired)
	}
	var nested map[string]any
	if err := json.Unmarshal([]byte(out["arguments"].(string)), &nested); err != nil {
		t.Fatalf("%v: %s", err, out["arguments"])
	}
	if nested["cmd"] != "git clone "+masked+"\nmail me@example.com" || nested[masked] != 1.0 {
		t.Errorf("nested = %v", nested)
	}
	if again, fired := r.Value(out); fired != nil || !reflect.DeepEqual(again, got) {
		t.Errorf("masked again: %v, %v", again, fired)
	}
}

// TestLoginInTheOriginalOfALine: only the login leaves the exact text.
func TestLoginInTheOriginalOfALine(t *testing.T) {
	r, _ := New(nil)
	text := `{ "n":1.0, "payload":{"git":{"repository_url":"https:\/\/me:P@host/a.git"}, "u":"\u00e9"} }`
	want := `{ "n":1.0, "payload":{"git":{"repository_url":"https://M@host/a.git"}, "u":"\u00e9"} }`
	text, want = strings.Replace(text, "P", fakePw, 1), strings.Replace(want, "M", urlMask, 1)
	l := session.TranscriptLine{Line: decoded(t, text), Original: text}
	r.line(&l.Line, &l.Redacted, &l.Original, &l.OriginalBytes)
	if l.Original != want || l.OriginalBytes != len(text) || !reflect.DeepEqual(l.Redacted, []string{"url-login"}) {
		t.Errorf("original = %s, %d, %v", l.Original, l.OriginalBytes, l.Redacted)
	}
}

// Texts put together at random from what the rule has to tell apart: masking
// twice is masking once, and JSON stays JSON that decodes to the same as the
// masked value.
func TestLoginMaskingIsStable(t *testing.T) {
	r, _ := New(nil)
	rnd := rand.New(rand.NewPCG(3, 4))
	parts := []string{"https://", "ssh://", "x://", "://", `https:\/\/`, `:\\/\\/`, "https%3A%2F%2F", "x%3a%2f%2f", "https%253A%252F%252F", `http:\u002f\u002f`,
		":", "@", "%3A", "%40", "%253A", "%2540", "%2F", "%252F", `\u0040`, `\u003a`, "/", "?", "#", " ", "\n", "%0A", "%20", ",", ";", "'", `"`, `\`, `\"`, `\n`, `\$`, "&", "&quot;", "&amp;",
		"[", "]", "{", "}", "(", ")", "é", "。", "\u2028", "12", ":3000", "me", "pw", "host", ".", "%", "sha256:", "[REDACTED:pattern-1]", "ghp_" + strings.Repeat("a1B2", 9), "<private>", "</private>", "[PRIVATE]", urlMask, "[REDACTED:"}
	parts = append(parts, "https%3A//", "x%253A//", "https:%2F%2F", "https%253A%2F%2F", "http%3A%252F/", `https\://`, `https\u003a\u002f\u002f`, `x\\x3A\/%2F`, `\u003A`, `\x40`, `\:`, "`", "§", "–", "+", "%25", "%2523")
	masked := 0
	for range 50_000 {
		var b strings.Builder
		for range 1 + rnd.IntN(12) {
			b.WriteString(parts[rnd.IntN(len(parts))])
		}
		in := b.String()
		got, fired := r.String(in)
		if len(fired) > 0 {
			masked++
		}
		if again, fired := r.String(got); again != got || fired != nil {
			t.Fatalf("%q\nbecame %q\nthen   %q, %v", in, got, again, fired)
		}
		text, _ := json.Marshal(map[string]any{"a": in, in: "b"})
		inner, _ := r.String(string(text)) // JSON held in a text
		// A private span can run over the end of a string in it.
		if !SpellsPrivate(string(text)) && !json.Valid([]byte(inner)) {
			t.Fatalf("%s\nbecame %s", text, inner)
		}
		if rnd.IntN(10) == 0 {
			sameAsValue(t, r, string(text))
		}
	}
	if masked < 5_000 {
		t.Errorf("only %d texts had something to mask", masked)
	}
}

// Every byte of a long text is read a fixed number of times.
func TestLoginInVeryLongTexts(t *testing.T) {
	r, _ := New(nil)
	const n = 100_000
	for _, part := range []string{"https://me:pw", "https://me:pw@", "https://me:pw@host/", "x:a", "@", "://", ":", `\`, `:\`, "%3A%2F%2F", "%253A%252F%252F%3A%2F%2F", "%3A%2F%2Fa%3Ab%40", "[REDACTED:", "https://[", "'", "%25", "https://a:b,c@d ",
		"https%3A//me%3Apw%40", "https:%2F%2Fme:pw@", "https:%252F%2F", `\\\:`, `\u003a\u002f`, `x\://a:b`, "%3A", "`", "–", "%252525"} {
		for _, head := range []string{"", "https://me:pw", "https%3A%2F%2Fme%3Apw", "https%253A//me%253Apw"} {
			start := time.Now()
			text := head + strings.Repeat(part, n)
			r.String(text)
			LoginEnd(text, len(text)/2)
			if took := time.Since(start); took > 20*time.Second {
				t.Errorf("%q and %q many times took %v", head, part, took)
			}
		}
	}
}

// TestLoginEnd: a cut inside a login moves behind it, so that what is left is
// recognised.
func TestLoginEnd(t *testing.T) {
	r, _ := New(nil)
	for _, address := range []string{"https://me:PW@host/a@b", "https://PW@host/a", "x https%3A%2F%2Fme%3APW%40host%2Fa", `https:\/\/me:PW\u0040host`, "https://a.example/https://me:PW@host",
		"https%3A//me%3APW%40host/a", "https:%2F%2Fme:PW@host%2Fa", `https\u003a\u002f\u002fme\u003aPW\u0040host`, `https\://PW@host`, "https://me:PW%3A%2F%2Fx@host"} {
		login, _ := r.String(address)
		for cut := range len(address) + 1 {
			end := LoginEnd(address, cut)
			left, _ := r.String(address[:end])
			if end < cut || strings.Contains(left, "me:") || strings.Contains(left, "P") {
				t.Errorf("%s cut at %d gives %s", address, cut, left)
			}
			if end != cut && !strings.HasPrefix(login, left) {
				t.Errorf("%s cut at %d gives %s, want the start of %s", address, cut, left, login)
			}
		}
	}
	for _, text := range []string{"http://localhost:3000 me@example.org", "https://example.com/a@b", ""} {
		for cut := range len(text) + 1 {
			if end := LoginEnd(text, cut); end != cut {
				t.Errorf("%s cut at %d moves to %d", text, cut, end)
			}
		}
	}
}

func ExampleRedactor_String() {
	r, _ := New(nil)
	fmt.Println(r.String("git clone https://me:pw@example.com/a.git"))
	// Output: git clone https://[REDACTED:url-login]@example.com/a.git [url-login]
}
