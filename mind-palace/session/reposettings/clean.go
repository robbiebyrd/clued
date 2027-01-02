package reposettings

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxShownName is the most characters of a name from an answer.
const maxShownName = 80

// The characters that hide text and have a use in it all the same.
const (
	nonJoiner     = '\u200c'
	joiner        = '\u200d'
	textSelector  = '\ufe0e'
	emojiSelector = '\ufe0f'
	keycap        = '\u20e3'
)

// lineBreaks makes every line break an LF.
var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n")

// CleanText is a text of an answer without what a reader would not see: every line break
// is an LF, a tab stays, and every other control character and every character that hides
// or reorders text is dropped. Two kinds of those stay, so that scripts and emoji do: a
// joiner between two visible characters of which neither is ASCII, and the one variation
// selector of an emoji, which of ASCII only a keycap has. So nothing hidden splits a
// credential from its mask. A byte that is no character becomes U+FFFD. Clued Cloud cleans
// by the same rule what it saves, and a clean text is left as it is.
func CleanText(s string) string {
	runes := []rune(lineBreaks.Replace(s))
	at := func(i int) rune { // 0, which is hidden, outside the text
		if i < 0 || i >= len(runes) {
			return 0
		}
		return runes[i]
	}
	var b strings.Builder
	for i, r := range runes {
		switch {
		case r == nonJoiner || r == joiner:
			before := at(i - 1)
			if selects(at(i-2), before, r) {
				before = at(i - 2) // the two are one character to a reader
			}
			if !joins(before) || !joins(at(i+1)) {
				continue
			}
		case hidden(r) && r != '\n' && r != '\t' && !selects(at(i-1), r, at(i+1)):
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// CleanName is a name of an answer: cleaned as CleanText does, on one line without
// needless spaces, and at most 80 characters of it. It is empty when nothing is left.
func CleanName(s string) string {
	name := oneLine(s)
	if utf8.RuneCountInString(name) > maxShownName {
		// The cut can leave a space, or a joiner without its second character.
		name = oneLine(string([]rune(name)[:maxShownName]))
	}
	return name
}

// oneLine is CleanName without a limit.
func oneLine(s string) string { return strings.Join(strings.Fields(CleanText(s)), " ") }

// usable is what applies of texts, the notes or the guidance of an answer: the first of the
// workspace and the first of the project, each cleaned, and cut at limit characters with a
// last line that says so. One that is empty then is left out.
func usable(texts []Text, limit int) []Text {
	var use []Text
	for _, source := range []string{FromWorkspace, FromProject} {
		i := slices.IndexFunc(texts, func(t Text) bool { return t.From == source })
		if i < 0 {
			continue
		}
		text := texts[i]
		text.Name, text.UpdatedBy, text.Text = CleanName(text.Name), CleanName(text.UpdatedBy), CleanText(text.Text)
		if strings.TrimSpace(text.Text) == "" {
			continue
		}
		if runes := []rune(text.Text); len(runes) > limit {
			// The cut can leave a joiner without its second character.
			text.Text = CleanText(string(runes[:limit])) + fmt.Sprintf("\n[cut by clued: longer than %d characters]", limit)
		}
		use = append(use, text)
	}
	return use
}

// hidden reports whether r is a control character, or hides or reorders text.
func hidden(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// joins reports whether a joiner may stand beside r.
func joins(r rune) bool { return r >= utf8.RuneSelf && !hidden(r) && !unicode.IsSpace(r) }

// selects reports whether r is the variation selector of the emoji before it. after is
// what follows r.
func selects(before, r, after rune) bool {
	if r != textSelector && r != emojiSelector {
		return false
	}
	if before < utf8.RuneSelf {
		return r == emojiSelector && after == keycap && strings.ContainsRune("0123456789#*", before)
	}
	// Every emoji with a selector is a symbol, but for ‼, ⁉, ℹ, 〰 and 〽.
	return unicode.In(before, unicode.So, unicode.Sm) || strings.ContainsRune("\u203c\u2049\u2139\u3030\u303d", before)
}
