package agenthook

import (
	"context"
	"unicode/utf8"
)

const cutMarker = "\n[clued: cut]"

// Cut shortens s to at most limit bytes, at a rune boundary, ending with a
// marker when it cut. A limit too small for the marker cuts without one.
func Cut(s string, limit int) string {
	if limit < 0 {
		limit = 0
	}
	if len(s) <= limit {
		return s
	}
	room := limit - len(cutMarker)
	marker := cutMarker
	if room < 0 {
		room, marker = limit, ""
	}
	for room > 0 && !utf8.RuneStart(s[room]) {
		room--
	}
	return s[:room] + marker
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
