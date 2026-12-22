package agenthook

import (
	"regexp"
	"strings"
)

// heredocDelimRe reads what follows a <<: an optional -, then the delimiter
// quoted or bare.
var heredocDelimRe = regexp.MustCompile(`^(-?)[ \t]*(?:'([^']*)'|"([^"]*)"|\\?([^\s;&|<>()'"]+))`)

// StripHeredocBodies returns a shell script without the bodies of its
// heredocs, so a scan sees only what the shell would run. A << counts only
// when the text before it on its line has balanced quotes and holds no # and
// no ((; a << of a here-string (<<<) never does. A heredoc that is not
// terminated is left in the scan, which fails closed.
func StripHeredocBodies(script string) string {
	lines := strings.Split(script, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		out = append(out, lines[i])
		next := i + 1 // where the next body starts
		for _, d := range heredocDelims(lines[i]) {
			end := -1
			for j := next; j < len(lines); j++ {
				if strings.TrimSpace(lines[j]) == d {
					end = j
					break
				}
			}
			if end < 0 {
				break // unterminated: leave the rest in the scan
			}
			out = append(out, lines[end]) // the terminator line is kept
			next = end + 1
		}
		i = next - 1
	}
	return strings.Join(out, "\n")
}

// heredocDelims returns the delimiters of the heredocs a line starts.
func heredocDelims(line string) []string {
	var delims []string
	for from := 0; ; {
		k := strings.Index(line[from:], "<<")
		if k < 0 {
			return delims
		}
		at := from + k
		from = at + 2
		if strings.HasPrefix(line[at:], "<<<") {
			from = at + 3
			continue
		}
		before := line[:at]
		if strings.Count(before, "'")%2 != 0 || strings.Count(before, `"`)%2 != 0 ||
			strings.Contains(before, "#") || strings.Contains(before, "((") {
			continue
		}
		m := heredocDelimRe.FindStringSubmatch(line[from:])
		if m == nil {
			continue
		}
		d := m[2] + m[3] + m[4]
		if d == "" {
			continue
		}
		delims = append(delims, d)
	}
}
