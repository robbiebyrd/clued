package enrichers

import (
	"context"
	"regexp"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	redaction "github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// searchTextLimit caps the text indexed for one transcript line.
const searchTextLimit = 16 << 10

// SearchText stores the readable text of each transcript line (its message
// text, tool calls and tool results, without thinking, and only the start of
// a text Codex added, and without a picture it wrote as text) for the
// transcript search: the Mongo store keeps a text index on it. Credentials
// that the privacy-redact patterns recognise (API keys, AWS keys, JWTs, the
// login in an address) are masked whether or not that enricher runs, so the
// index is never the easiest place to find a secret; e-mail addresses stay
// searchable.
var SearchText = session.Enricher{
	Name:       "search-text",
	Collection: "transcript_lines",
	Enabled:    true,
	Matches:    func(session.Doc) bool { return true },
	Enrich: func(_ context.Context, doc session.Doc, _ session.Lookup) (any, error) {
		r := agentline.OfDoc(doc)
		text := searchText(r)
		if r.Agent != session.AgentClaudeCode {
			text = agentline.WithoutPictures(text)
		}
		if len(text) > searchTextLimit {
			text = text[:searchTextLimit]
			for len(text) > 0 && text[len(text)-1]&0xC0 == 0x80 {
				text = text[:len(text)-1]
			}
			if len(text) > 0 && text[len(text)-1] >= 0xC0 {
				text = text[:len(text)-1]
			}
		}
		return text, nil
	},
}

func init() { session.Register(SearchText) }

// searchText is the readable text of the line with its credentials masked:
// in the arguments of a call before they are cut, and in the whole text.
func searchText(r agentline.Record) string {
	var masked string // the last arguments that held a credential
	arguments := func(encoded string) string {
		text := maskStrings(encoded, r.Agent == session.AgentClaudeCode, func(s string) string { return maskText(s, redactSecrets) })
		if text != encoded {
			masked = text
		}
		return text
	}
	end := func(text string, at int) int {
		if text == masked {
			at = pastMask(text, at)
		}
		return pastSecret(text, at)
	}
	return redactSecrets(agentline.LineTextCut(r, end, arguments))
}

// secretMask is what redactSecrets writes for a credential.
var secretMask = regexp.MustCompile(`\[REDACTED:[a-z-]+\]`)

// pastMask is where to cut text instead of at at: behind a mask that starts
// before at and ends after it.
func pastMask(text string, at int) int {
	for _, loc := range secretMask.FindAllStringIndex(text, -1) {
		if loc[0] < at && at < loc[1] {
			return loc[1]
		}
	}
	return at
}

// pastSecret is where to cut text instead of at at: behind a credential that
// starts before at and ends after it. Its first half alone would not be
// recognised, and so not be masked.
func pastSecret(text string, at int) int {
	at = redaction.LoginEnd(text, at)
	run := at // the end of the word a credential around at is in
	for run < len(text) && isSecretByte(text[run]) {
		run++
	}
	if run == at {
		return at
	}
	for _, p := range redactionPatterns {
		if p.label == "email" || p.re == nil {
			continue
		}
		for _, loc := range p.re.FindAllStringIndex(text[:run], -1) {
			if loc[0] < at && at < loc[1] {
				at = loc[1]
			}
		}
	}
	return at
}

// isSecretByte reports whether the credential patterns can match b.
func isSecretByte(b byte) bool {
	return b == '-' || b == '_' || b == '.' || '0' <= b && b <= '9' || 'A' <= b && b <= 'Z' || 'a' <= b && b <= 'z'
}

// redactSecrets applies the credential patterns of redactionPatterns (not
// the e-mail one).
func redactSecrets(text string) string {
	for _, p := range redactionPatterns {
		if p.label != "email" {
			text = p.mask(text)
		}
	}
	return text
}
