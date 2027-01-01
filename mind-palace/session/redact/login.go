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
// (https:\/\/, https\u003a\u002f\u002f, https\://), and as percent codes in
// another address (https%3A%2F%2F). An encoder may write only a part of "://"
// so: https%3A// and https:%2F%2F.
//
// A login ends where an address in a text does. A password with one of these has
// it as a percent code, or it is not recognised:
//   - a space, a control or invisible character, a quote ("), "<", ">", "/", "?"
//     and "#";
//   - a backslash, unless it begins an escape; a "%" before the number of a
//     control character; "&quot;", "&lt;" and "&gt;";
//   - "'", "`", "[", "]" and punctuation that is not ASCII, unless an ASCII letter
//     or digit or one of @!$%*^~_- follows;
//   - after up to five digits, which can be a port: any of , ; | ( ) [ ] { } ' `
//     and what is not ASCII, in an address with percent codes also & and +.
//
// A user name, or a token alone, has only letters, digits and -._~!$&*+=^%{}, a
// token alone only those of ASCII.
const LoginRule = "url-login"

// address is an address in a text whose "://" is text[from:to].
type address struct {
	from, to int
	// level is how many levels of percent codes the part of "://" with the most
	// has, 0 for none. The rest of the address can have codes of the lower levels
	// too: https%253A%2F%2Fme%253Apw%2540host is https%3A//me%3Apw%40host as a
	// value of a query.
	level int
	// plain: the ":" is no percent code. A path can hold it, "&" and "+" as they
	// are, and in a query they are codes all three.
	plain bool
}

// addresses finds the "://" of each address. Every part of one is written as
// itself, as an escape or as a percent code. The text is read by hand: a regular
// expression for this takes as long as all other rules together.
func addresses(text string) (out []address) {
	for i := 0; i < len(text); {
		n, level := sign(text[i:], ':')
		if n == 0 {
			if text[i] == '\\' {
				i = len(text) - len(strings.TrimLeft(text[i:], `\`))
			} else {
				i++
			}
			continue
		}
		a := address{from: i, to: i + n, level: level, plain: level == 0}
		i += n
		for slashes := 1; slashes <= 2; slashes++ {
			n, level = sign(text[a.to:], '/')
			if n == 0 {
				break
			}
			a.to, a.level = a.to+n, max(a.level, level)
			if slashes == 2 {
				out = append(out, a)
				i = a.to
			}
		}
	}
	return out
}

// sign reports how s begins with c: in n bytes, 0 when it does not, and with
// level levels of percent codes.
func sign(s string, c byte) (n, level int) {
	switch {
	case s == "":
	case s[0] == c:
		return 1, 0
	case s[0] == '%':
		if value, n, ok := percentCode(s, maxLevel); ok && value == c {
			return n, (n - 1) / 2
		}
	case s[0] == '\\':
		if value, n := escaped(s); value == rune(c) {
			return n, 0
		}
	}
	return 0, 0
}

// maxLevel is how many levels of percent codes are read: %3A, %253A, %25253A.
const maxLevel = 3

// mayHoldLogin is a fast check that is false for most texts: the "@" of an
// address is written so, or with its number.
func mayHoldLogin(s string) bool {
	return strings.IndexByte(s, '@') >= 0 || strings.Contains(s, "40")
}

// MaskLogins is s with the logins of its addresses masked. The addresses with
// the most levels of percent codes come first: masking one can then not make a
// login of what is around it.
func MaskLogins(s string) string { return maskLogins(s, func([]edit) {}) }

// maskLogins is MaskLogins, which calls each with the edits of every pass that
// masks something, before the next one.
func maskLogins(s string, each func([]edit)) string {
	if !mayHoldLogin(s) {
		return s
	}
	found := addresses(s)
	for level := maxLevel; level >= 0; level-- {
		var (
			b       strings.Builder
			edits   []edit
			written = 0
		)
		for _, a := range found {
			if a.level != level || a.from < written { // or in a login
				continue
			}
			if at, _ := login(s, a); at >= 0 {
				b.WriteString(s[written:a.to])
				b.WriteString("[REDACTED:" + LoginRule + "]")
				edits = append(edits, edit{a.to, at, "[REDACTED:" + LoginRule + "]"})
				written = at
			}
		}
		if written > 0 {
			each(edits)
			s = b.String() + s[written:]
			found = addresses(s)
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
	// Only the last address of a level can go on behind the cut: a login has no
	// "/" of its level or a lower one.
	var last [maxLevel + 1]address
	for _, a := range addresses(text[:cut]) {
		last[a.level] = a
	}
	for _, a := range last {
		if a.to == 0 {
			continue
		}
		if _, end := login(text, a); end > cut {
			cut = end
		}
	}
	return cut
}

// login looks for the login of an address in s: it ends at at, where its "@" is,
// and end is behind that. at is -1 for none. As in a browser the last "@"
// counts, because a password can hold one.
func login(s string, a address) (at, end int) {
	scheme := s[:a.from]
	web := hasSuffixFold(scheme, "http") || hasSuffixFold(scheme, "https")
	at, end = -1, -1
	var (
		colon  = -1    // where the password begins
		digits = 0     // of a password that can still be a port
		own    = false // there is a character besides the marks of other rules
		wide   = false // there is one that is not ASCII
		brace  = false // there is a "{", as of ${USER}, that a "}" can close
	)
	for i := a.to; i < len(s); {
		if n := markLen(s[i:]); n > 0 {
			i += n
			if colon >= 0 {
				digits = -1
			}
			continue
		}
		c, n := character(s[i:], a)
		next := i + n
		switch {
		case a.level > 0 && n == 1 && (c == '&' || c == '+') && !(a.plain && colon >= 0 && digits <= 0):
			return at, end // of the value that the address is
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
		return !port && (unicode.IsLetter(c) || unicode.IsNumber(c) || unicode.IsMark(c) ||
			password && (unicode.IsSymbol(c) || unicode.IsPunct(c) && wordGoesOn(rest)))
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
	case strings.ContainsRune("'`[]", c): // a quote, a list or a link ends here, unless the word goes on
		return password && wordGoesOn(rest)
	}
	return false
}

func wordGoesOn(rest string) bool {
	return rest != "" && (isAlnum(rune(rest[0])) || strings.IndexByte("@!$%*^~_-", rest[0]) >= 0)
}

// character reads the first character of s, which is n bytes long and a part of
// the address a: written as itself, as an escape or, in an address with percent
// codes, as one of these. In another address a percent code is a part of the
// login and only its "%" is read. c is -1 for what no login holds.
func character(s string, a address) (c rune, n int) {
	switch {
	case s[0] == '%':
		value, n, ok := percentCode(s, max(a.level, 1))
		if a.level > 0 && !ok || ok && (value < ' ' || value == 0x7f) {
			return -1, 0
		}
		if a.level == 0 && !(ok && value == ' ') {
			return '%', 1
		}
		if value >= utf8.RuneSelf {
			return 'é', n // a part of some letter
		}
		return rune(value), n
	case s[0] == '\\' && a.level > 0 && !a.plain: // the end of the text that the address is in
		return -1, 0
	case s[0] == '\\':
		return escaped(s)
	}
	c, n = utf8.DecodeRuneInString(s)
	if c == utf8.RuneError && n == 1 {
		return -1, 0
	}
	return c, n
}

// escaped reads the escape that s begins with, behind one or more backslashes: a
// number (\u0040, \x40) or a sign that stands for itself (\/). c is -1 for
// another one.
func escaped(s string) (c rune, n int) {
	n = len(s) - len(strings.TrimLeft(s, `\`))
	if n == len(s) {
		return -1, 0
	}
	length := map[byte]int{'u': 4, 'x': 2}[s[n]]
	if length > 0 && n+1+length <= len(s) {
		if value, err := strconv.ParseUint(s[n+1:n+1+length], 16, 16); err == nil {
			return rune(value), n + 1 + length
		}
	}
	if c = rune(s[n]); c <= ' ' || c >= 0x7f || isAlnum(c) {
		return -1, 0
	}
	return c, n + 1
}

// percentCode reads the percent code that s begins with, of level or a lower
// one: %40, %2540, %252540. The longest one counts.
func percentCode(s string, level int) (value byte, n int, ok bool) {
	for from := 1; level > 0; level-- {
		v, is := hexByte(s, from)
		if !is {
			break
		}
		value, n, ok = v, from+2, true
		if v != '%' {
			break
		}
		from += 2
	}
	return value, n, ok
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

// Marked reports whether something in s was masked, also when the mark is cut. Such a
// path names no folder.
func Marked(s string) bool {
	return strings.Contains(s, "[REDACTED:") || strings.Contains(s, privateMark)
}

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
