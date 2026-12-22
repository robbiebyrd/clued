package agenthook

import (
	"context"
	"unicode/utf8"
)

const cutMarker = "\n[clued: cut]"

// Cut shortens s to at most limit characters (runes), ending with a marker
// when it cut; the marker counts toward the limit. A limit too small for the
// marker cuts without one. A UTF-8 sequence is never split.
func Cut(s string, limit int) string {
	if limit < 0 {
		limit = 0
	}
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	marker := cutMarker
	room := limit - utf8.RuneCountInString(marker)
	if room < 0 {
		room, marker = limit, ""
	}
	n := 0
	for i := range s {
		if n == room {
			return s[:i] + marker
		}
		n++
	}
	return s
}

type budgetKey struct{}

// WithContextBudget records how many characters of context may still be added.
func WithContextBudget(ctx context.Context, chars int) context.Context {
	return context.WithValue(ctx, budgetKey{}, chars)
}

// ContextBudget returns the budget left; 0 means none.
func ContextBudget(ctx context.Context) int {
	n, _ := ctx.Value(budgetKey{}).(int)
	if n < 0 {
		return 0
	}
	return n
}
