package enrichers

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	redaction "github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// PrivacyRedact masks secrets and email addresses in the raw line. It is
// disabled by default.
var PrivacyRedact = session.Enricher{
	Name:       "privacy-redact",
	Collection: "transcript_lines",
	Enabled:    false,
	Matches:    func(doc session.Doc) bool { return doc["line"] != nil },
	Enrich:     enrichPrivacyRedact,
}

// PrivacyRedactMemory masks the same patterns in the text of every memory
// record (MemorySaved hook events): the native records of session/memory
// (session notes, roll-ups, notes, handoffs, pinned notes, checkpoints),
// digests, and the claude-remember records ingested before native memory.
// Native memory is already redacted before it is stored; this enricher
// keeps a masked copy for the records stored before redaction was on. It
// belongs to the privacy-redact group, so enabling "privacy-redact"
// switches both redactors on.
var PrivacyRedactMemory = session.Enricher{
	Name:       "privacy-redact-memory",
	Group:      PrivacyRedact.Name,
	Collection: "hook_events",
	Enabled:    false,
	Matches: func(doc session.Doc) bool {
		name, _ := doc.String("hook_event_name")
		_, isText := doc.Map("memory")["text"].(string)
		return name == session.MemoryEventName && isText
	},
	Enrich: enrichPrivacyRedactMemory,
}

func init() {
	session.Register(PrivacyRedact)
	session.Register(PrivacyRedactMemory)
}

type privacyRedactResult struct {
	RedactedLine string `json:"redacted_line" bson:"redacted_line"`
}

type privacyRedactMemoryResult struct {
	RedactedText string `json:"redacted_text" bson:"redacted_text"`
}

type redactionPattern struct {
	label, has string
	re         *regexp.Regexp // its group 1 is not part of what is masked; nil for logins
}

func (p redactionPattern) mask(text string) string {
	if p.re == nil {
		return redaction.MaskLogins(text)
	}
	if !strings.Contains(text, p.has) {
		return text
	}
	return p.re.ReplaceAllString(text, "${1}[REDACTED:"+p.label+"]")
}

// The patterns are applied in order. RE2's \b is ASCII-only like JavaScript's
// non-Unicode \b. The email TLD spells out [A-Za-z] instead of using the i
// flag: RE2 folds U+212A (Kelvin sign) and U+017F to K and S under (?i),
// JavaScript's i flag does not. Every match holds the text of has, which is
// much faster to look for than the pattern. A credential also starts after an
// escape (WordStart, KeyStart), which stays in front of the mask.
var redactionPatterns = []redactionPattern{
	// Hyphens and underscores are part of real keys (sk-ant-api03-…, sk-proj-…).
	{"api-key", "sk-", regexp.MustCompile(redaction.KeyStart + `sk-[A-Za-z0-9_-]{20,}`)},
	{"aws-key", "AKIA", regexp.MustCompile(redaction.WordStart + `AKIA[0-9A-Z]{16}\b`)},
	{"jwt", "eyJ", regexp.MustCompile(redaction.WordStart + `eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b`)},
	// After the ones above, as at capture, and before the e-mail addresses: the
	// end of a password and the host look like one.
	{label: redaction.LoginRule},
	{"email", "@", regexp.MustCompile(`()\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`)},
}

func enrichPrivacyRedact(_ context.Context, doc session.Doc, _ session.Lookup) (any, error) {
	masked, err := lineText(doc["line"], func(text string) string { return maskText(text, redact) })
	if err != nil {
		return nil, err
	}
	return privacyRedactResult{RedactedLine: masked}, nil
}

func enrichPrivacyRedactMemory(_ context.Context, doc session.Doc, _ session.Lookup) (any, error) {
	text, _ := doc.Map("memory")["text"].(string)
	return privacyRedactMemoryResult{RedactedText: redact(text)}, nil
}

// redact applies the redaction patterns in order.
func redact(text string) string {
	for _, p := range redactionPatterns {
		text = p.mask(text)
	}
	return text
}

// lineText is the line itself when it is a string, else its compact JSON
// encoding as JSON.stringify writes it: no HTML escaping, no trailing
// newline, U+2028 and U+2029 left unescaped. mask is applied to it while it
// is still JSON as encoding/json writes it.
func lineText(line any, mask func(string) string) (string, error) {
	if s, ok := line.(string); ok {
		return mask(s), nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(line); err != nil {
		return "", err
	}
	text := mask(strings.TrimSuffix(buf.String(), "\n"))
	return strings.NewReplacer(` `, " ", ` `, " ").Replace(text), nil
}
