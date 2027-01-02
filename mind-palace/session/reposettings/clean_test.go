package reposettings_test

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

func TestCleanText(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"plain text":                          {"Run `go test`.\n\n\tThen push.", "Run `go test`.\n\n\tThen push."},
		"Windows line ends":                   {"a\r\nb\r\n", "a\nb\n"},
		"a lone carriage return":              {"a\rb", "a\nb"},
		"the line and paragraph separators":   {"a\u2028b\u2029c", "a\nb\nc"},
		"NUL, ESC and DEL":                    {"a\x00b\x1b[31mc\x7f", "ab[31mc"},
		"a C1 control":                        {"a\u0085b\u009bc", "abc"},
		"a bidi override":                     {"a\u202eb\u202cc\u2066d", "abcd"},
		"a zero-width space in an ASCII word": {"gh\u200bp_abc", "ghp_abc"},
		"a byte order mark":                   {"\ufeffa", "a"},
		"a soft hyphen":                       {"pass\u00adword", "password"},
		"tag characters":                      {"a\U000e0041\U000e0042b\U000e007f", "ab"},
		"a Hangul filler":                     {"a\u3164b\u115fc", "abc"},
		"the grapheme joiner":                 {"a\u034fb", "ab"},

		"a joiner in an emoji sequence":               {"\U0001f468\u200d\U0001f469\u200d\U0001f467", "\U0001f468\u200d\U0001f469\u200d\U0001f467"},
		"a joiner after the selector of an emoji":     {"\u2764\ufe0f\u200d\U0001f525", "\u2764\ufe0f\u200d\U0001f525"},
		"a joiner between two Persian letters":        {"می\u200cخواهم", "می\u200cخواهم"},
		"a joiner between two ASCII characters":       {"a\u200db", "ab"},
		"a joiner after an ASCII character":           {"a\u200dب", "aب"},
		"a joiner before an ASCII character":          {"ب\u200ca", "بa"},
		"two joiners":                                 {"ب\u200d\u200cب", "بب"},
		"a joiner beside another hidden character":    {"ب\u200b\u200dب", "بب"},
		"a joiner at the start, a space and the end":  {"\u200dب\u200d ب\u200d", "ب ب"},
		"a joiner beside a space that is not ASCII":   {"ب\u200d\u3000ب", "ب\u3000ب"},
		"a selector after an emoji":                   {"\u2764\ufe0f \u2764\ufe0e", "\u2764\ufe0f \u2764\ufe0e"},
		"a second selector after an emoji":            {"\u2764\ufe0f\ufe0f\ufe0e", "\u2764\ufe0f"},
		"a selector after a symbol that is no So":     {"\u2194\ufe0f\u203c\ufe0f\u2139\ufe0f", "\u2194\ufe0f\u203c\ufe0f\u2139\ufe0f"},
		"a selector after an ASCII letter":            {"a\ufe0fb", "ab"},
		"a selector after another letter":             {"é\ufe0fب\ufe0e", "éب"},
		"a selector of another kind after an emoji":   {"\u2764\ufe00\U000e0100", "\u2764"},
		"a selector at the start":                     {"\ufe0fa", "a"},
		"a selector after a dropped character":        {"\u2764\u200b\ufe0f", "\u2764"},
		"a keycap":                                    {"1\ufe0f\u20e3 #\ufe0f\u20e3", "1\ufe0f\u20e3 #\ufe0f\u20e3"},
		"a digit with a selector and no keycap":       {"1\ufe0f2", "12"},
		"a keycap of a letter":                        {"a\ufe0f\u20e3", "a\u20e3"},
		"a keycap with the selector for text":         {"1\ufe0e\u20e3", "1\u20e3"},
		"bytes that are no character":                 {"a\xffb", "a\ufffdb"},
		"a hidden character around such a byte":       {"a\xe2\x80\xff\xaeb", "a\ufffd\ufffd\ufffd\ufffdb"},
		"a credential with every hidden kind in it":   {"g\u200dh\ufe0fp\u00ad_\U000e0061a\x00b", "ghp_ab"},
		"nothing but characters that are not visible": {"\u200b\u200d\ufe0f\x00", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := reposettings.CleanText(tc.in); got != tc.want {
				t.Errorf("CleanText(%+q) = %+q, want %+q", tc.in, got, tc.want)
			}
		})
	}
}

func TestCleanName(t *testing.T) {
	long := strings.Repeat("é", 79)
	for name, tc := range map[string]struct{ in, want string }{
		"a name":                          {"Acme & Söhne", "Acme & Söhne"},
		"line breaks, tabs and spaces":    {"  Acme\r\n\t Inc.\u2028 x ", "Acme Inc. x"},
		"hidden characters":               {"Ac\u200bme\u202e", "Acme"},
		"an emoji":                        {"Acme \u2764\ufe0f", "Acme \u2764\ufe0f"},
		"80 characters":                   {long + "x", long + "x"},
		"81 characters":                   {long + "xy", long + "x"},
		"a space where it is cut":         {long + " y", long},
		"a joiner where it is cut":        {long + "\u200dب", long},
		"a keycap where it is cut":        {long[:2*78] + "1\ufe0f\u20e3", long[:2*78] + "1"},
		"hidden characters do not count":  {"\u200b\u200b" + long + "x", long + "x"},
		"nothing that is visible is left": {" \u200b\n\t\u200d ", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := reposettings.CleanName(tc.in); got != tc.want {
				t.Errorf("CleanName(%+q) = %+q, want %+q", tc.in, got, tc.want)
			}
		})
	}
}

// What is left must hold for every mixture: cleaned again nothing changes, no visible
// character is lost from a text, and a credential's characters stand side by side.
func TestWhatIsCleanStaysAsItIs(t *testing.T) {
	signs := []rune("ab1#_ \t\n\r\"é\u00a0\u3000بم\u2764\u2194\U0001f468\u20e3\u200b\u200c\u200d\ufe00\ufe0e\ufe0f\u00ad\u202e\u2028\u2029\x00\x1b\U000e0041\U000e0100\ufffd")
	visible := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) {
				return -1
			}
			return r
		}, s)
	}
	random := rand.New(rand.NewPCG(72, 41))
	for range 20000 {
		mixed := make([]rune, random.IntN(120))
		for i := range mixed {
			mixed[i] = signs[random.IntN(len(signs))]
		}
		in := string(mixed)

		text := reposettings.CleanText(in)
		if again := reposettings.CleanText(text); again != text {
			t.Fatalf("CleanText(%+q) = %+q, and then %+q", in, text, again)
		}
		if visible(text) != visible(in) {
			t.Fatalf("CleanText(%+q) = %+q lost a visible character", in, text)
		}
		name := reposettings.CleanName(in)
		if again := reposettings.CleanName(name); again != name {
			t.Fatalf("CleanName(%+q) = %+q, and then %+q", in, name, again)
		}
		if utf8.RuneCountInString(name) > 80 || strings.ContainsAny(name, "\n\r\t\u2028\u2029") || strings.Contains(name, "  ") || strings.TrimSpace(name) != name {
			t.Fatalf("CleanName(%+q) = %+q", in, name)
		}
		left := []rune(text)
		for i, r := range left {
			if r >= utf8.RuneSelf || unicode.IsSpace(r) {
				continue
			}
			if i+1 < len(left) && strings.ContainsRune("\u200c\u200d\ufe0e\ufe0f", left[i+1]) &&
				!(left[i+1] == '\ufe0f' && i+2 < len(left) && left[i+2] == '\u20e3') {
				t.Fatalf("CleanText(%+q) = %+q has a hidden character after the ASCII %q", in, text, r)
			}
		}
	}
}
