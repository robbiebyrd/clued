package redact

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// LoginRule names the built-in rule for the login in an address with a scheme:
// a user name with a password (scheme://user:password@host), or whatever is
// before the host of a web address (https://token@host). Scheme, host and path
// stay. The user name alone of another address, such as ssh://git@host, stays
// too.
//
// An address is also read as JSON, a program or a shell writes it with escapes
// (https:\/\/), and as percent codes in another address (https%3A%2F%2F). A
// login ends where an address in a text does: before a space, a quote, a "<" or
// ">", a "/", "?" or "#". A password with one of these has it as a percent code.
const LoginRule = "url-login"

// loginStarts find the "://" of an address, by how many times it is written as
// percent codes: not at all, once (%3A), twice (%253A) and so on.
var loginStarts = []*regexp.Regexp{
	regexp.MustCompile(`:(?:\\*/|\\+(?:u002|x2)[Ff]){2}`),
	regexp.MustCompile(`%3[Aa](?:%2[Ff]){2}`),
	regexp.MustCompile(`%253[Aa](?:%252[Ff]){2}`),
	regexp.MustCompile(`%25253[Aa](?:%25252[Ff]){2}`),
}

// percents begin the percent codes of an address, by the same number.
var percents = []string{"%", "%", "%25", "%2525"}

// mayHoldLogin is a fast check that is false for most texts: the "@" of an
// address is written so, or with its number.
func mayHoldLogin(s string) bool {
	return strings.IndexByte(s, '@') >= 0 || strings.Contains(s, "40")
}

// MaskLogins is s with the logins of its addresses masked. The addresses with
// the most percent codes come first: masking one can then not make a login of
// what is around it.
func MaskLogins(s string) string {
	if !mayHoldLogin(s) {
		return s
	}
	for coded := len(loginStarts) - 1; coded >= 0; coded-- {
		var b strings.Builder
		written := 0
		for _, start := range loginStarts[coded].FindAllStringIndex(s, -1) {
			if start[0] < written {
				continue // in a login
			}
			if at, _ := login(s, start, coded); at >= 0 {
				b.WriteString(s[written:start[1]])
				b.WriteString("[REDACTED:" + LoginRule + "]")
				written = at
			}
		}
		if written > 0 {
			s = b.String() + s[written:]
		}
	}
	return s
}

// LoginEnd is where to cut text instead of at cut: behind a login, and the "@"
// after it, that begins before cut and ends after it. Its first part alone
// would not be recognised, and so not be masked.
func LoginEnd(text string, cut int) int {
	if !mayHoldLogin(text) {
		return cut
	}
	for coded, re := range loginStarts {
		// Only the last address can go on behind the cut: a login has no "/".
		starts := re.FindAllStringIndex(text[:cut], -1)
		if len(starts) == 0 {
			continue
		}
		if _, end := login(text, starts[len(starts)-1], coded); end > cut {
			cut = end
		}
	}
	return cut
}

// login looks for the login of the address whose "://" is s[start[0]:start[1]]:
// it ends at at, where its "@" is, and end is behind that. at is -1 for none. As
// in a browser the last "@" counts, because a password can hold one.
func login(s string, start []int, coded int) (at, end int) {
	scheme := s[:start[0]]
	web := hasSuffixFold(scheme, "http") || hasSuffixFold(scheme, "https")
	at, end = -1, -1
	var (
		colon  = -1    // where the password begins
		digits = 0     // of a password that can still be a port
		own    = false // there is a character besides the marks of other rules
		wide   = false // there is one that is not ASCII
		brace  = false // there is a "{", as of ${USER}, that a "}" can close
	)
	for i := start[1]; i < len(s); {
		if n := markLen(s[i:]); n > 0 {
			i += n
			if colon >= 0 {
				digits = -1
			}
			continue
		}
		c, n := character(s[i:], coded)
		next := i + n
		switch {
		case c == '@' && (web || !isDigest(s[next:])):
			if colon >= 0 && i > colon || web && own && !wide {
				at, end = i, next
			}
		case c == ':' && colon < 0:
			colon = next
			i = next
			own = true
			continue
		case c == '}' && !brace && (colon < 0 || digits > 0), !inLogin(c, n, s[next:], colon >= 0, digits > 0):
			return at, end
		}
		if digits >= 0 && colon >= 0 && '0' <= c && c <= '9' && digits < 5 {
			digits++
		} else if colon >= 0 {
			digits = -1
		}
		own, wide, brace = true, wide || c >= utf8.RuneSelf, brace || c == '{'
		i = next
	}
	return at, end
}

// inLogin reports whether a login goes on with c, which is written with n bytes
// and has rest behind it. A user name has few special characters and a password
// nearly all, unless it can be a port (http://localhost:3000,me@example.com).
func inLogin(c rune, n int, rest string, password, port bool) bool {
	password = password && !port
	switch {
	case c >= utf8.RuneSelf:
		return !port && (unicode.IsLetter(c) || unicode.IsNumber(c) || unicode.IsMark(c) || password && unicode.IsSymbol(c))
	case isAlnum(c), strings.ContainsRune("-._~!$*+=^%@:", c):
		return true
	case c == '&': // HTML writes a quote and the signs around a tag so
		return !strings.HasPrefix(rest, "quot;") && !strings.HasPrefix(rest, "lt;") && !strings.HasPrefix(rest, "gt;")
	case c == '{', c == '}':
		return !port
	case c == ' ':
		return password && n > 1 // as a code
	case strings.ContainsRune(",;|()", c):
		return password
	case strings.ContainsRune("'[]", c): // a quote, a list or a link ends here, unless the word goes on
		return password && rest != "" && (isAlnum(rune(rest[0])) || strings.IndexByte("@!$%*^~_-", rest[0]) >= 0)
	}
	return false
}

// character reads the first character of s, which is n bytes long: written as
// itself, as an escape or, in an address with percent codes (coded), as one of
// these. In another address a percent code is a part of the login and only its
// "%" is read. c is -1 for what no login holds.
func character(s string, coded int) (c rune, n int) {
	switch {
	case s[0] == '%':
		prefix := percents[coded]
		value, ok := hexByte(s, len(prefix))
		if ok = ok && strings.HasPrefix(s, prefix); coded > 0 && !ok || ok && (value < ' ' || value == 0x7f) {
			return -1, 0
		}
		if coded == 0 && !(ok && value == ' ') {
			return '%', 1
		}
		if value >= utf8.RuneSelf {
			return 'é', len(prefix) + 2 // a part of some letter
		}
		return rune(value), len(prefix) + 2
	case coded > 0 && strings.IndexByte(`&+\`, s[0]) >= 0: // the end of the value that the address is
		return -1, 0
	case s[0] == '\\':
		n = len(s) - len(strings.TrimLeft(s, `\`))
		if n == len(s) {
			return -1, 0
		}
		length := map[byte]int{'u': 4, 'x': 2}[s[n]]
		if length > 0 && n+1+length <= len(s) {
			if value, err := strconv.ParseUint(s[n+1:n+1+length], 16, 32); err == nil {
				return rune(value), n + 1 + length
			}
		}
		if c = rune(s[n]); c <= ' ' || c >= 0x7f || isAlnum(c) {
			return -1, 0
		}
		return c, n + 1
	}
	c, n = utf8.DecodeRuneInString(s)
	if c == utf8.RuneError && n == 1 {
		return -1, 0
	}
	return c, n
}

func hexByte(s string, from int) (byte, bool) {
	if from+2 > len(s) {
		return 0, false
	}
	v, err := strconv.ParseUint(s[from:from+2], 16, 8)
	return byte(v), err == nil
}

// mark is what masking leaves: [REDACTED:<rule>] or [PRIVATE].
var mark = regexp.MustCompile(`^\[(?:REDACTED:[a-z0-9-]{1,40}|PRIVATE)\]`)

// markLen is the length of the mark that s begins with, 0 for none.
func markLen(s string) int {
	if s[0] != '[' {
		return 0
	}
	return len(mark.FindString(s))
}

// isDigest reports whether s goes on as an image's digest does, which has an
// "@" before it (docker://alpine:3.19@sha256:…).
func isDigest(s string) bool {
	return strings.HasPrefix(s, "sha256:") || strings.HasPrefix(s, "sha512:")
}

func isAlnum(c rune) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

func hasSuffixFold(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}
