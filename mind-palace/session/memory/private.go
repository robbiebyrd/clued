package memory

import "github.com/robbiebyrd/clued/mind-palace/session/redact"

// StripPrivate removes every <private>…</private> span, tags included.
// Spans nest, and an unclosed tag drops the rest of the text. What memory
// gives to an engine, the store or an export goes through
// redact.Redactor.PublicText, which also masks secrets.
func StripPrivate(text string) string { return redact.StripPrivate(text) }
